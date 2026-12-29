/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package middleware

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const policyContextKey = "relay.rate.policy"

var localLimits = ratelimit.NewEngine(nil)

// ModelLimits is bound after Distribute has resolved the public model and
// before channel retries can remap it.
type ModelLimits struct {
	rules  []ratelimit.Rule
	output int64
}

func RequestLimits(c *gin.Context, model string) ModelLimits {
	v, _ := c.Get(policyContextKey)
	policy, ok := v.(*service.RateLimitPolicy)
	if !ok {
		return ModelLimits{}
	}
	actor := common.GetContextKeyInt(c, constant.ContextKeyActorUserId)
	if actor <= 0 {
		actor = c.GetInt("id")
	}
	matches := policy.Rules.Match(actor, model)
	limits := ModelLimits{rules: matches}
	for _, rule := range matches {
		if rule.Metric == ratelimit.Tokens {
			limits.output = policy.OutputBudget
			break
		}
	}
	return limits
}

func (m ModelLimits) NeedsTokens() bool { return m.output > 0 }

func (m ModelLimits) Admit(c *gin.Context, req dto.Request, input, output int) bool {
	if len(m.rules) == 0 {
		return true
	}
	var tokens int64
	if m.NeedsTokens() {
		candidates := 1
		switch r := req.(type) {
		case *dto.GeneralOpenAIRequest:
			if r.N != nil {
				candidates = *r.N
			}
		case *dto.GeminiChatRequest:
			if r.GenerationConfig.CandidateCount != nil {
				candidates = *r.GenerationConfig.CandidateCount
			}
		case *dto.ClaudeRequest:
			if r.MaxTokensToSample != nil && *r.MaxTokensToSample > uint(output) {
				output = int(*r.MaxTokensToSample)
			}
		}
		budget := int64(output)
		if output == 0 {
			budget = m.output
		}
		switch req.(type) {
		case *dto.EmbeddingRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest, *dto.RerankRequest:
			budget = 0
		}
		if input < 0 || int64(input) > ratelimit.MaxCount || budget < 0 || candidates < 1 ||
			budget > (ratelimit.MaxCount-int64(input))/int64(candidates) {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "invalid token reservation")
			return false
		}
		tokens = int64(input) + budget*int64(candidates)
	}
	engine := localLimits
	if common.RedisEnabled {
		if common.RDB == nil {
			return RateLimitResult(c, nil, fmt.Errorf("rate limit Redis client unavailable"))
		}
		engine = ratelimit.NewEngine(common.RDB)
	}
	lease, deny, err := engine.Reserve(c.Request.Context(), m.rules, tokens)
	if !RateLimitResult(c, deny, err) {
		return false
	}
	c.Set(service.RateLeaseKey, lease)
	return true
}

func RateLimitResult(c *gin.Context, deny *ratelimit.Denial, err error) bool {
	if err != nil {
		logger.LogWarn(c, "rate limit check failed: "+err.Error())
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "rate_limit_check_failed")
		return false
	}
	if deny == nil {
		return true
	}
	message, details := RecordLimitDenial(c, deny)
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "rate_limit_exceeded", "message": message, "limits": details}})
	return false
}

// RecordLimitDenial leaves the response body to the protocol presenter.
func RecordLimitDenial(c *gin.Context, deny *ratelimit.Denial) (string, []string) {
	details := make([]string, 0, len(deny.Rules))
	for _, r := range deny.Rules {
		scope := "user"
		if r.Subject.ID == 0 {
			scope = "model"
		} else if r.Resource.ID != "" {
			scope = "user_model"
		}
		metric := "RPM"
		if r.Metric == ratelimit.Tokens {
			metric = "TPM"
		}
		details = append(details, fmt.Sprintf("%s/%s #%d", scope, metric, r.ID))
	}
	message := "Rate limit exceeded: " + strings.Join(details, ", ")
	perfmetrics.RecordRateLimitReject()
	SetRequestErrorCode(c, "rate_limit_exceeded")
	logger.LogWarn(c, fmt.Sprintf("%s actor=%d model=%q retry_after=%d", message, common.GetContextKeyInt(c, constant.ContextKeyActorUserId), c.GetString("original_model"), deny.RetryAfter))
	c.Header("Retry-After", strconv.FormatInt(deny.RetryAfter, 10))
	return message, details
}
