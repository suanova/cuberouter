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
	"net/http"
	"net/http/httptrace"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

const RateLeaseKey = "relay.rate.lease"

type rateLeaseContextKey struct{}

func MarkRateLimitSent(c *gin.Context) {
	if lease := RateLease(c); lease != nil {
		lease.Sent()
	}
}

func RateLease(c *gin.Context) *ratelimit.Lease {
	if c == nil {
		return nil
	}
	value, _ := c.Get(RateLeaseKey)
	l, _ := value.(*ratelimit.Lease)
	return l
}

// Keep billing's attempted marker separate from evidence that an HTTP
// request actually left the gateway (a dial failure is not a send).
func TraceRateLimitSend(c *gin.Context, req *http.Request) *http.Request {
	l := RateLease(c)
	if l == nil {
		return req
	}
	trace := &httptrace.ClientTrace{WroteHeaders: l.Sent}
	ctx := context.WithValue(req.Context(), rateLeaseContextKey{}, l)
	return req.WithContext(httptrace.WithClientTrace(ctx, trace))
}

// Gorilla writes the upgrade request with http.Request.Write. A successful
// write is dispatch evidence even when the peer closes without responding.
func DialRateLimitedWebsocket(c *gin.Context, dialer *websocket.Dialer, url string, header http.Header) (*websocket.Conn, *http.Response, error) {
	lease := RateLease(c)
	if lease == nil {
		return dialer.Dial(url, header)
	}
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			lease.Sent()
		}
	}}
	conn, resp, err := dialer.DialContext(httptrace.WithClientTrace(c.Request.Context(), trace), url, header)
	if resp != nil || err == nil {
		lease.Sent()
	}
	return conn, resp, err
}

// Failed HTTP attempts can still carry authoritative usage. A partial
// snapshot can increase usage but cannot refund the unused output budget.
func observeFailedResponse(ctx context.Context, resp *http.Response, body []byte) {
	if resp.Request == nil {
		return
	}
	l, _ := resp.Request.Context().Value(rateLeaseContextKey{}).(*ratelimit.Lease)
	if l == nil {
		return
	}
	u := gjson.GetBytes(body, "usage")
	if !u.IsObject() {
		return
	}
	var usage struct {
		Prompt     *int64 `json:"prompt_tokens"`
		Completion *int64 `json:"completion_tokens"`
		Input      *int64 `json:"input_tokens"`
		Output     *int64 `json:"output_tokens"`
		Total      *int64 `json:"total_tokens"`
	}
	if common.UnmarshalJsonStr(u.Raw, &usage) != nil {
		return
	}
	input, output := usage.Prompt, usage.Completion
	if input == nil {
		input = usage.Input
	}
	if output == nil {
		output = usage.Output
	}
	var count int64
	for _, n := range []*int64{input, output} {
		if n != nil {
			if *n < 0 || *n > ratelimit.MaxCount {
				return
			}
			count += *n
		}
	}
	complete := input != nil && output != nil
	if usage.Total != nil {
		if *usage.Total < count {
			return
		}
		count, complete = *usage.Total, true
	}
	if err := l.Observe(count, complete); err != nil {
		logger.LogWarn(ctx, "failed response rate limit correction failed: "+err.Error())
	}
}

func ObserveRateUsage(c *gin.Context, usage *dto.Usage, final bool) {
	if usage == nil {
		return
	}
	l := RateLease(c)
	if l == nil {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) || c.GetBool("relay.rate.estimated") {
		final = false
	}
	input, output := usage.PromptTokens, usage.CompletionTokens
	if input == 0 {
		input = usage.InputTokens
	}
	if output == 0 {
		output = usage.OutputTokens
	}
	if input < 0 || output < 0 || usage.TotalTokens < 0 {
		return
	}
	// An empty normalized DTO cannot distinguish missing usage from zero.
	// Only a reported total or both components can justify a refund.
	tokens := min(int64(input), ratelimit.MaxCount) + min(int64(output), ratelimit.MaxCount)
	if (input == 0 || output == 0) && usage.TotalTokens == 0 {
		final = false
	}
	tokens = max(tokens, int64(usage.TotalTokens))
	if err := l.Observe(tokens, final); err != nil {
		logger.LogWarn(c, "rate limit usage correction failed: "+err.Error())
	}
}

// Observe only upstream usage frames, independent of client include_usage.
// Protocol aliases describe the same tokens and must never be added twice.
func ObserveStreamRateUsage(c *gin.Context, data string) {
	if !strings.Contains(data, "usage") || RateLease(c) == nil {
		return
	}
	root := gjson.Parse(data)
	usage := root.Get("usage")
	if !usage.Exists() {
		usage = root.Get("response.usage")
	}
	if !usage.Exists() {
		usage = root.Get("message.usage")
	}
	if usage.Exists() {
		var u dto.Usage
		if common.UnmarshalJsonStr(usage.Raw, &u) != nil {
			return
		}
		if root.Get("type").String() == "message_start" {
			c.Set("relay.rate.stream_input", u.InputTokens)
		} else if root.Get("type").String() == "message_delta" && u.InputTokens == 0 {
			u.InputTokens = c.GetInt("relay.rate.stream_input")
		}
		ObserveRateUsage(c, &u, false)
		return
	}
	if meta := root.Get("usageMetadata"); meta.Exists() {
		ObserveRateUsage(c, &dto.Usage{TotalTokens: int(meta.Get("totalTokenCount").Int())}, false)
	}
}
