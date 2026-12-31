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
package service

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

// Only the relay goroutine updates these records. Logs get value snapshots,
// never a reference to the mutable request or the provider response.
const upstreamAttemptsKey = "billing.upstream_attempts"

type upstreamAttempt struct {
	Number      int           `json:"attempt"`
	ChannelID   int           `json:"channel_id"`
	RequestID   string        `json:"upstream_request_id,omitempty"`
	Status      int           `json:"upstream_status,omitempty"`
	Evidence    string        `json:"evidence"`
	Reason      string        `json:"reason,omitempty"`
	Cost        *float64      `json:"provider_cost"`
	CostSource  string        `json:"cost_source"`
	Usage       *attemptUsage `json:"usage"`
	NeedsReview bool          `json:"needs_review,omitempty"`
	dispatches  int
}

type attemptUsage struct {
	Input  int    `json:"input_tokens"`
	Output int    `json:"output_tokens"`
	Source string `json:"source"`
}

func upstreamAttempts(c *gin.Context) []upstreamAttempt {
	if c == nil {
		return nil
	}
	value, _ := c.Get(upstreamAttemptsKey)
	attempts, _ := value.([]upstreamAttempt)
	return attempts
}

func currentUpstreamAttempt(c *gin.Context) *upstreamAttempt {
	attempts := upstreamAttempts(c)
	if len(attempts) == 0 {
		return nil
	}
	return &attempts[len(attempts)-1]
}

// BeginUpstreamAttempt counts logical relay attempts independently of the
// channel selector's group-local retry index. Missing instrumentation is
// ambiguous, never proof that the provider did not receive a request.
func BeginUpstreamAttempt(c *gin.Context, channelID int) {
	attempts := upstreamAttempts(c)
	c.Set(common.UpstreamRequestIdKey, "")
	c.Set(upstreamAttemptsKey, append(attempts, upstreamAttempt{
		Number: len(attempts) + 1, ChannelID: channelID,
		Evidence: "unknown", CostSource: "unknown",
	}))
}

// MarkUpstreamNotSent applies only before dispatch. The HTTP transport has
// separate evidence for failure while acquiring its first connection.
func MarkUpstreamNotSent(c *gin.Context) {
	if a := currentUpstreamAttempt(c); a != nil && a.dispatches == 0 {
		a.Evidence = "not_sent"
		a.Cost = new(float64)
		a.CostSource = "no_execution"
	}
}

// ConfirmUpstreamRejection is for a trusted adapter with an explicit guarantee
// of both non-execution and zero cost. Never infer this from a status alone.
func ConfirmUpstreamRejection(c *gin.Context) {
	if a := currentUpstreamAttempt(c); a != nil && a.dispatches == 1 && a.Evidence == "unknown" && a.Usage == nil && a.Cost == nil {
		a.Evidence = "rejected_unbilled"
		a.Cost = new(float64)
		a.CostSource = "no_execution"
	}
}

func UpstreamAttemptMayHaveRun(c *gin.Context) bool {
	a := currentUpstreamAttempt(c)
	return a == nil || (a.Evidence != "not_sent" && a.Evidence != "rejected_unbilled") ||
		a.Usage != nil || a.Cost == nil || *a.Cost != 0 || c.Writer.Written()
}

var attemptIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

func safeAttemptID(id string) string {
	if !attemptIdentifier.MatchString(id) || strings.HasPrefix(strings.ToLower(id), "sk-") {
		return ""
	}
	return id
}

// Only stable error codes belong here, never upstream bodies, URLs or headers.
func FailUpstreamAttempt(c *gin.Context, reason string) {
	a := currentUpstreamAttempt(c)
	if a == nil || a.Reason != "" {
		return
	}
	a.RequestID = safeAttemptID(c.GetString(common.UpstreamRequestIdKey))
	a.Reason = safeAttemptID(reason)
	if a.Reason == "" {
		a.Reason = "relay_error"
	}
	a.NeedsReview = UpstreamAttemptMayHaveRun(c)
	data, _ := common.Marshal(*a)
	if a.NeedsReview {
		logger.LogWarn(c, "billing_attempt_review %s", data)
	} else {
		logger.LogInfo(c, "billing_attempt "+string(data))
	}
}

func RecordUpstreamResponse(c *gin.Context, resp *http.Response) {
	if resp == nil {
		return
	}
	CaptureUpstreamRequestId(c, resp.Header)
	if a := currentUpstreamAttempt(c); a != nil {
		// Error parsers receive the response, not necessarily a Gin context.
		// Bind the evidence to that response only, never to client input.
		if resp.StatusCode >= 400 && resp.Request != nil && a.dispatches == 1 {
			ctx := context.WithValue(resp.Request.Context(), failureAttemptKey{}, a)
			resp.Request = resp.Request.WithContext(ctx)
		}
		a.Status = resp.StatusCode
		a.RequestID = safeAttemptID(c.GetString(common.UpstreamRequestIdKey))
	}
}

type failureAttemptKey struct{}

// CaptureUpstreamErrorUsage reads only bounded, complete provider error
// envelopes already consumed by the relay. These values are for reconciliation
// only; even a reported cost of zero is not permission to repeat execution.
func CaptureUpstreamErrorUsage(resp *http.Response, body []byte) {
	if resp == nil || resp.Request == nil || len(body) > upstreamErrorBodyPreviewLimit {
		return
	}
	a, _ := resp.Request.Context().Value(failureAttemptKey{}).(*upstreamAttempt)
	if a == nil || a.dispatches != 1 || a.Status != resp.StatusCode || a.Reason != "" {
		return
	}
	var envelope struct {
		Usage *struct {
			Input  *int     `json:"prompt_tokens"`
			Output *int     `json:"completion_tokens"`
			Cost   *float64 `json:"cost"`
		} `json:"usage"`
	}
	if common.Unmarshal(body, &envelope) != nil || envelope.Usage == nil {
		return
	}
	u := envelope.Usage
	if u.Cost != nil && *u.Cost >= 0 && !math.IsInf(*u.Cost, 0) && !math.IsNaN(*u.Cost) {
		a.Cost = u.Cost
		a.CostSource = "usage.cost"
	}
	if u.Input != nil && u.Output != nil && *u.Input >= 0 && *u.Output >= 0 {
		a.Usage = &attemptUsage{Input: *u.Input, Output: *u.Output, Source: "provider"}
	}
}

// Do not replace missing supplier costs with a retail charge or a zero.
// The provider's numeric usage.cost is reported in its own billing units.
func recordUpstreamUsage(c *gin.Context, usage *dto.Usage, partial bool) {
	a := currentUpstreamAttempt(c)
	if a == nil {
		return
	}
	a.Evidence = "completed"
	if partial {
		a.Evidence = "partial"
	}
	if usage != nil {
		if cost, ok := usage.Cost.(float64); ok && !math.IsNaN(cost) && !math.IsInf(cost, 0) && cost >= 0 {
			a.Cost = &cost
			a.CostSource = "usage.cost"
		}
		if usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.TotalTokens > 0 {
			source := "observed"
			if common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) {
				source = "estimated"
			}
			a.Usage = &attemptUsage{Input: usage.PromptTokens, Output: usage.CompletionTokens, Source: source}
		}
	}
	if partial {
		FailUpstreamAttempt(c, "abnormal_stream")
	}
}

func RecordUpstreamAcceptance(c *gin.Context) {
	if a := currentUpstreamAttempt(c); a != nil {
		a.Evidence = "accepted"
	}
}

// AttachUpstreamAttempts preserves existing log cardinality and redaction.
func AttachUpstreamAttempts(c *gin.Context, other map[string]interface{}) {
	attempts := upstreamAttempts(c)
	if len(attempts) == 0 || other == nil {
		return
	}
	latest := &attempts[len(attempts)-1]
	latest.RequestID = safeAttemptID(c.GetString(common.UpstreamRequestIdKey))
	admin, _ := other["admin_info"].(map[string]interface{})
	if admin == nil {
		admin = make(map[string]interface{})
		other["admin_info"] = admin
	}
	admin["upstream_attempts"] = append([]upstreamAttempt(nil), attempts...)
}
