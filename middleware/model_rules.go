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
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/sjson"
)

const policyContextKey = "relay.rate.policy"
const unsupportedOutputLimit = "This request cannot enforce a TPM output limit. Use an endpoint that supports output limits."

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
	if !ok || policy == nil || policy.Rules == nil {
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

// ValidateOutputChannel runs after defaults are applied and again when a
// retry changes adaptors. A zero is explicit and must not be silently
// rewritten to a provider default that can exceed the reservation.
func (m ModelLimits) ValidateOutputChannel(c *gin.Context, req dto.Request, channelType int) error {
	if !m.NeedsTokens() {
		return nil
	}
	var limit *uint
	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeModerations {
			return nil
		}
		limit = r.MaxTokens
		if r.MaxCompletionTokens != nil {
			limit = r.MaxCompletionTokens
			if r.MaxTokens != nil && *r.MaxTokens < *limit {
				limit = r.MaxTokens
			}
		}
	case *dto.OpenAIResponsesRequest:
		limit = r.MaxOutputTokens
	case *dto.ClaudeRequest:
		limit = r.MaxTokens
	case *dto.GeminiChatRequest:
		limit = r.GenerationConfig.MaxOutputTokens
	default:
		return nil
	}
	// Some converters omit zero or use it to request their own default.
	// Require a positive cap even if a retry changes the target protocol.
	if limit == nil || *limit == 0 {
		return errors.New(unsupportedOutputLimit)
	}
	switch channelType {
	case constant.ChannelTypeAws:
		// The public name can map to Nova after channel selection. Its
		// converter reads only max_tokens and raw Chat bodies bypass it.
		if chat, ok := req.(*dto.GeneralOpenAIRequest); ok {
			settings, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
			if chat.MaxTokens == nil || settings.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled {
				return errors.New("This AWS Chat route cannot enforce a TPM output limit. Use max_tokens with request conversion enabled.")
			}
		}
	case constant.ChannelTypeCodex, constant.ChannelTypeCoze, constant.ChannelTypeDify,
		constant.ChannelTypeTencent, constant.ChannelTypeZhipu:
		// These generation adaptors remove or do not map the output cap.
		return errors.New(unsupportedOutputLimit)
	case constant.ChannelTypeBaidu:
		if *limit < 2 { // The legacy Baidu converter rounds one up to two.
			return errors.New(unsupportedOutputLimit)
		}
	}
	return nil
}

// Requests without a per-generation cap must not start billable work
// against a token reservation that the protocol cannot enforce.
func (m ModelLimits) AdmitUncappedGeneration(c *gin.Context) bool {
	if m.NeedsTokens() {
		abortWithOpenAiMessage(c, http.StatusBadRequest, unsupportedOutputLimit)
		return false
	}
	return m.Admit(c, nil, 0, 0)
}

// ApplyDefaultOutputLimit keeps the validated DTO and replayable request in
// sync before token counting. Retries can switch between conversion and raw
// forwarding, so both must use the same per-candidate limit.
func (m ModelLimits) ApplyDefaultOutputLimit(c *gin.Context, req dto.Request) error {
	if !m.NeedsTokens() {
		return nil
	}
	var field **uint
	var path string
	limit := m.output
	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeModerations {
			return nil
		}
		if r.MaxTokens != nil || r.MaxCompletionTokens != nil {
			return nil
		}
		field, path = &r.MaxTokens, "max_tokens"
		if dto.IsOpenAIReasoningOModel(r.Model) || dto.IsOpenAIGPT5Model(r.Model) {
			field, path = &r.MaxCompletionTokens, "max_completion_tokens"
		}
	case *dto.OpenAIResponsesRequest:
		field, path = &r.MaxOutputTokens, "max_output_tokens"
	case *dto.ClaudeRequest:
		if r.MaxTokens == nil && r.MaxTokensToSample != nil {
			// Otherwise the Messages adaptor inserts its own model default.
			limit = int64(*r.MaxTokensToSample)
		}
		field, path = &r.MaxTokens, "max_tokens"
	case *dto.GeminiChatRequest:
		if len(r.Requests) != 0 {
			// The token estimator only understands top-level Contents.
			return fmt.Errorf("Gemini batch generation is unsupported under a token limit")
		}
		field, path = &r.GenerationConfig.MaxOutputTokens, "generationConfig.maxOutputTokens"
	case *dto.EmbeddingRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest, *dto.RerankRequest, *dto.AlphaSearchRequest:
		return nil
	default:
		return errors.New(unsupportedOutputLimit)
	}
	if *field != nil {
		return nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return err
	}
	raw, err := storage.Bytes()
	if err != nil {
		return err
	}
	patched, err := sjson.SetBytes(raw, path, limit)
	if err != nil {
		return err
	}
	replacement, err := common.CreateBodyStorage(patched)
	if err != nil {
		return err
	}
	*field = common.GetPointer(uint(limit))
	_ = storage.Close()
	c.Set(common.KeyBodyStorage, replacement)
	c.Set(common.KeyRequestBody, nil)
	c.Request.Body = io.NopCloser(replacement)
	c.Request.ContentLength = int64(len(patched))
	return nil
}

// AdmitCountOnly checks request limits without reserving tokens for a
// local utility call that will never run inference.
func (m ModelLimits) AdmitCountOnly(c *gin.Context) bool {
	var limits ModelLimits
	for _, rule := range m.rules {
		if rule.Metric == ratelimit.Requests {
			limits.rules = append(limits.rules, rule)
		}
	}
	return limits.Admit(c, nil, 0, 0)
}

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
		case *dto.EmbeddingRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest, *dto.RerankRequest, *dto.AlphaSearchRequest:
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
