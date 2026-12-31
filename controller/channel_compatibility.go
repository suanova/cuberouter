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
package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

// Only return controlled values. Upstream errors, bodies, headers, resolved URLs
// and request IDs can include credentials or arbitrary third-party content.
type compatibilityEvidence struct {
	RequestSummary string            `json:"request_summary,omitempty"`
	UpstreamModel  string            `json:"upstream_model,omitempty"`
	Direct         bool              `json:"protocol_direct,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	Status         int               `json:"upstream_status,omitempty"`
	Elapsed        int64             `json:"elapsed_ms"`
	ConvertedTo    types.RelayFormat `json:"converted_to,omitempty"`
	ShapeOK        bool              `json:"shape_ok"`
	EndEvent       string            `json:"end_event,omitempty"`
	UsageSource    string            `json:"usage_source,omitempty"`
	Input          *int              `json:"input_tokens,omitempty"`
	Output         *int              `json:"output_tokens,omitempty"`
	Preview        *int              `json:"preview_quota,omitempty"`
}

func TestChannelCompatibility(c *gin.Context) {
	var req struct {
		Model    string                `json:"model"`
		Endpoint constant.EndpointType `json:"endpoint_type"`
		Stream   bool                  `json:"stream"`
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 || common.DecodeJson(c.Request.Body, &req) != nil || strings.TrimSpace(req.Model) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "reason": "invalid_request"})
		return
	}
	switch req.Endpoint {
	case constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse, constant.EndpointTypeAnthropic, constant.EndpointTypeGemini:
	case constant.EndpointTypeEmbeddings, constant.EndpointTypeJinaRerank, constant.EndpointTypeImageGeneration, constant.EndpointTypeOpenAIResponseCompact:
		if req.Stream {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "reason": "unsupported"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "reason": "unsupported"})
		return
	}
	channel, err := model.GetChannelById(id, true)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "reason": "channel"})
		return
	}
	if !slices.Contains(channel.GetModels(), req.Model) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "reason": "model"})
		return
	}
	if common.IsOpenAIVideoModel(req.Model) {
		c.JSON(http.StatusOK, gin.H{"success": false, "data": compatibilityEvidence{Reason: "video_model"}})
		return
	}
	if channel.Type == constant.ChannelTypeStudioReview || channel.Type == constant.ChannelTypeSora {
		c.JSON(http.StatusOK, gin.H{"success": false, "data": compatibilityEvidence{Reason: "unsupported"}})
		return
	}
	userID, err := resolveChannelTestUserID(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "reason": "user"})
		return
	}

	evidence := compatibilityEvidence{}
	start := time.Now()
	result := runChannelTest(c.Request.Context(), channel, userID, req.Model, string(req.Endpoint), req.Stream, &evidence)
	evidence.Elapsed = time.Since(start).Milliseconds()
	if result.localErr != nil || result.newAPIError != nil {
		evidence.Reason = evidence.failure(result)
	} else if !evidence.ShapeOK {
		evidence.Reason = "invalid_response"
	} else if req.Stream && evidence.EndEvent == "" {
		evidence.Reason = "incomplete"
	}
	evidence.Direct = evidence.Direct && evidence.Reason == ""
	c.JSON(http.StatusOK, gin.H{"success": evidence.Reason == "", "data": evidence})
}

var safeTestModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
var sensitiveTestModelName = regexp.MustCompile(`(?i)(?:sk-|api[_-]?key|bearer|secret|credential|password|access[_-]?token|://|[a-z0-9]{32,})`)

// Only describe the synthetic client request. The upstream URL, query, headers
// and payload can contain credentials, including after redirects and overrides.
func (e *compatibilityEvidence) observeRequest(resp *http.Response, endpoint constant.EndpointType, stream bool, modelName, channelKey string) {
	e.Status = resp.StatusCode
	if safeTestModelName.MatchString(modelName) && !sensitiveTestModelName.MatchString(modelName) && (channelKey == "" || !strings.Contains(modelName, channelKey)) {
		e.UpstreamModel = modelName
	}
	route, ok := common.GetDefaultEndpointInfo(endpoint)
	if !ok {
		return
	}
	if stream && endpoint == constant.EndpointTypeGemini {
		route.Path = strings.Replace(route.Path, ":generateContent", ":streamGenerateContent", 1)
	}
	e.RequestSummary = route.Method + " " + route.Path + " · stream=" + strconv.FormatBool(stream)
	req := resp.Request
	if e.Status != http.StatusOK || e.ConvertedTo != "" || req == nil || req.URL == nil || req.Method != route.Method {
		return
	}
	if endpoint == constant.EndpointTypeGemini && e.UpstreamModel == "" {
		return
	}
	e.Direct = req.URL.Path == strings.Replace(route.Path, "{model}", e.UpstreamModel, 1)
}

func (e compatibilityEvidence) failure(result testResult) string {
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "auth"
	case http.StatusTooManyRequests:
		return "rate_limit"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "rejected"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "timeout"
	}
	if e.Status >= 400 {
		return "upstream"
	}
	if errors.Is(result.localErr, context.DeadlineExceeded) {
		return "timeout"
	}
	if result.newAPIError != nil {
		switch result.newAPIError.GetErrorCode() {
		case types.ErrorCodeModelPriceError:
			return "pricing"
		case types.ErrorCodeChannelModelMappedError:
			return "mapping"
		case types.ErrorCodeChannelNoAvailableKey, types.ErrorCodeChannelInvalidKey:
			return "auth"
		case types.ErrorCodeInvalidApiType:
			return "unsupported"
		case types.ErrorCodeConvertRequestFailed:
			return "conversion"
		case types.ErrorCodeChannelParamOverrideInvalid, types.ErrorCodeChannelHeaderOverrideInvalid:
			return "override"
		case types.ErrorCodeDoRequestFailed:
			return "connection"
		case types.ErrorCodeStreamIncomplete:
			return "incomplete"
		case types.ErrorCodeStreamIdleTimeout:
			return "timeout"
		}
	}
	if e.Reason != "" {
		return e.Reason
	}
	if e.Status == http.StatusOK {
		return "invalid_response"
	}
	return "channel"
}

// Sample only the original upstream wire format, before the relay may add
// estimates. Never block the response handler waiting for the rest of a stream.
type compatibilitySample struct {
	io.ReadCloser
	mu   sync.Mutex
	body bytes.Buffer

	// Non-nil only while waiting for the upstream Gemini finishReason.
	// The adaptor can synthesize [DONE] even on plain EOF.
	pendingGeminiLine *bytes.Buffer
}

func (s *compatibilitySample) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	const maxBytes = 256 << 10
	if remaining := maxBytes - s.body.Len(); remaining > 0 {
		s.body.Write(p[:min(n, remaining)])
	}
	// A terminal event can arrive after the bounded usage sample. Keep at
	// most one bounded SSE line across reads and stop once it is confirmed.
	if pending := s.pendingGeminiLine; pending != nil {
		for part := range bytes.Lines(p[:n]) {
			pending.Write(part[:min(len(part), maxBytes-pending.Len())])
			if part[len(part)-1] != '\n' {
				break
			}
			if geminiFinishLine(pending.Bytes()) {
				s.pendingGeminiLine = nil
				break
			}
			pending.Reset()
		}
	}
	return n, err
}

func geminiFinishLine(line []byte) bool {
	payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
	return ok && gjson.ValidBytes(payload) && gjson.GetBytes(payload, "candidates.0.finishReason").Str != ""
}

func (s *compatibilitySample) missingGeminiFinish() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingGeminiLine != nil && !geminiFinishLine(s.pendingGeminiLine.Bytes())
}

// OpenAI's non-streaming handler fills in missing completion tokens locally
// without setting the stream-only local-count flag. Require a complete raw
// response before inferring that usage was absent.
func (s *compatibilitySample) estimatedChatOutput() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	body := s.body.Bytes()
	return gjson.ValidBytes(body) && gjson.GetBytes(body, "choices.0.message").IsObject() &&
		gjson.GetBytes(body, "usage.prompt_tokens").Int() == 0 && gjson.GetBytes(body, "usage.completion_tokens").Int() == 0
}

// Requests may receive only part of their usage from the provider. Only label
// both counts as upstream when the wire values corroborate the displayed pair.
func (s *compatibilitySample) matchesUsage(input, output int) bool {
	if input <= 0 || output < 0 {
		return false
	}
	var hasInput, hasOutput bool
	s.mu.Lock()
	defer s.mu.Unlock()
	for line := range bytes.Lines(s.body.Bytes()) {
		line = bytes.TrimSpace(line)
		data := bytes.HasPrefix(line, []byte("data:"))
		if data {
			line = bytes.TrimSpace(line[5:])
		} else {
			if !bytes.HasPrefix(line, []byte("{")) {
				continue
			}
			line = s.body.Bytes()
		}
		for _, path := range []string{"usage.prompt_tokens", "usage.input_tokens", "response.usage.input_tokens", "message.usage.input_tokens", "usageMetadata.promptTokenCount"} {
			if v := gjson.GetBytes(line, path); v.Type == gjson.Number {
				hasInput = v.Int() == int64(input)
				break
			}
		}
		for _, path := range []string{"usage.completion_tokens", "usage.output_tokens", "response.usage.output_tokens", "message.usage.output_tokens", "usageMetadata.candidatesTokenCount"} {
			if v := gjson.GetBytes(line, path); v.Type == gjson.Number {
				hasOutput = v.Int() == int64(output)
				break
			}
		}
		if output == 0 && gjson.GetBytes(line, "data.0.embedding").IsArray() {
			hasOutput = true
		}
		if !data {
			break
		}
	}
	return hasInput && hasOutput
}

// Validate what the gateway delivered to the client. A converted response
// can satisfy this contract even if the provider lacks that native endpoint.
func (e *compatibilityEvidence) inspectResponse(body []byte, endpoint constant.EndpointType, stream bool) {
	if !stream {
		if !gjson.ValidBytes(body) {
			return
		}
		root := gjson.ParseBytes(body)
		switch endpoint {
		case constant.EndpointTypeOpenAI:
			e.ShapeOK = root.Get("choices.0.message").IsObject()
		case constant.EndpointTypeOpenAIResponse, constant.EndpointTypeOpenAIResponseCompact:
			e.ShapeOK = root.Get("output").IsArray() && root.Get("status").Str != "failed"
		case constant.EndpointTypeAnthropic:
			e.ShapeOK = root.Get("content").IsArray() && root.Get("role").Str == "assistant"
		case constant.EndpointTypeGemini:
			e.ShapeOK = root.Get("candidates.0.content.parts").IsArray()
		case constant.EndpointTypeEmbeddings:
			e.ShapeOK = root.Get("data.0.embedding").IsArray()
		case constant.EndpointTypeJinaRerank:
			e.ShapeOK = root.Get("results.0.relevance_score").Type == gjson.Number
		case constant.EndpointTypeImageGeneration:
			e.ShapeOK = root.Get("data.0.url").Str != "" || root.Get("data.0.b64_json").Str != ""
		}
		return
	}
	for line := range bytes.Lines(body) {
		payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		payload = bytes.TrimSpace(payload)
		if bytes.Equal(payload, []byte("[DONE]")) {
			if endpoint == constant.EndpointTypeOpenAI && e.ShapeOK {
				e.EndEvent = "[DONE]"
			}
			continue
		}
		if !gjson.ValidBytes(payload) || detectErrorMessageFromJSONBytes(payload) != "" {
			e.ShapeOK = false
			return
		}
		root := gjson.ParseBytes(payload)
		event := root.Get("type").Str
		if event == "error" || event == "response.failed" || event == "response.incomplete" {
			e.ShapeOK = false
			return
		}
		switch endpoint {
		case constant.EndpointTypeOpenAI:
			e.ShapeOK = e.ShapeOK || root.Get("choices.0.delta").IsObject()
			if e.ShapeOK && root.Get("choices.0.finish_reason").Str != "" {
				e.EndEvent = "finish_reason"
			}
		case constant.EndpointTypeOpenAIResponse:
			completed := event == "response.completed" || event == "response.done"
			if completed && (relaycommon.IsNonBillableResponsesStatus([]byte(root.Get("response.status").Raw)) || root.Get("response.error").String() != "") {
				e.ShapeOK = false
				e.EndEvent = ""
				return
			}
			e.ShapeOK = e.ShapeOK || (event == "response.output_text.delta" && root.Get("delta").Type == gjson.String) || (completed && root.Get("response.output").IsArray())
			if completed && e.ShapeOK {
				e.EndEvent = event
			}
		case constant.EndpointTypeAnthropic:
			e.ShapeOK = e.ShapeOK || event == "message_start" && root.Get("message").IsObject() || event == "content_block_delta" && root.Get("delta").IsObject()
			if event == "message_stop" && e.ShapeOK {
				e.EndEvent = event
			}
		case constant.EndpointTypeGemini:
			e.ShapeOK = e.ShapeOK || root.Get("candidates.0.content.parts").IsArray()
			if e.ShapeOK && root.Get("candidates.0.finishReason").Str != "" {
				e.EndEvent = "finishReason"
			}
		}
	}
}
