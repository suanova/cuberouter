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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

func TestChannelCompatibilitySavedModel(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	oldPrice := ratio_setting.ModelPrice2JSONString()
	oldTimeout, oldLogging, oldSelfUse := constant.StreamingTimeout, common.LogConsumeEnabled, operation_setting.SelfUseModeEnabled
	t.Cleanup(func() {
		constant.StreamingTimeout, common.LogConsumeEnabled, operation_setting.SelfUseModeEnabled = oldTimeout, oldLogging, oldSelfUse
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
	})
	constant.StreamingTimeout, common.LogConsumeEnabled, operation_setting.SelfUseModeEnabled = 30, false, false
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"public-model":0.01,"stream-model":0.01,"partial-usage":0.01,"estimated-usage":0.01}`))
	require.NoError(t, db.Create(&model.User{Id: 8123, Username: "compatibility-admin", Group: "default", Quota: 100000, Status: common.UserStatusEnabled}).Error)

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		if gjson.GetBytes(raw, "model").String() == "stream-model" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"hello"}}]}`+"\n\ndata: "+`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`+"\n\ndata: [DONE]\n\n")
			return
		}
		if gjson.GetBytes(raw, "model").String() == "estimated-usage" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"a reply without provider usage"}}]}`)
			return
		}
		if gjson.GetBytes(raw, "model").String() == "partial-usage" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"partial usage"}}],"usage":{"prompt_tokens":10}}`)
			return
		}
		assert.Equal(t, "private-model", gjson.GetBytes(raw, "model").String())
		if r.URL.Path == "/v1/responses" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"secret-key-123","type":"quota"}}`)
			return
		}
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		if gjson.GetBytes(raw, "stream").Bool() {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"partial reply"}}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"private response"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	}))
	defer upstream.Close()
	mapping := `{"public-model":"private-model"}`
	require.NoError(t, db.Create(&model.Channel{Id: 42, Name: "compatibility", Type: constant.ChannelTypeOpenAI, Key: "secret-key-123", Models: "public-model,unpriced-model,stream-model,partial-usage,estimated-usage", ModelMapping: &mapping, BaseURL: &upstream.URL, Group: "default", Status: common.ChannelStatusManuallyDisabled}).Error)
	for _, tc := range []struct {
		name, body string
		status     int
		reason     string
		wantCalls  int32
	}{
		{"rejects a model outside the saved list", `{"model":"private-model","endpoint_type":"openai"}`, 400, "model", 0},
		{"rejects unsupported endpoint", `{"model":"public-model","endpoint_type":"other"}`, 400, "unsupported", 0},
		{"rejects streaming image tests", `{"model":"public-model","endpoint_type":"image-generation","stream":true}`, 400, "unsupported", 0},
		{"stops before a call when pricing is missing", `{"model":"unpriced-model","endpoint_type":"openai"}`, 200, "pricing", 0},
		{"reports rate limiting separately from protocol support", `{"model":"public-model","endpoint_type":"openai-response"}`, 200, "rate_limit", 1},
		{"uses saved mapping and previews usage without leaking content", `{"model":"public-model","endpoint_type":"openai"}`, 200, "", 1},
		{"local output estimates do not invent input counts", `{"model":"estimated-usage","endpoint_type":"openai"}`, 200, "", 1},
		{"partial upstream usage is reported as unverified", `{"model":"partial-usage","endpoint_type":"openai"}`, 200, "", 1},
		{"records a complete stream and its upstream usage", `{"model":"stream-model","endpoint_type":"openai","stream":true}`, 200, "", 1},
		{"Messages uses conversion even when the gateway test passes", `{"model":"public-model","endpoint_type":"anthropic"}`, 200, "", 1},
		{"Gemini uses conversion even when the gateway test passes", `{"model":"public-model","endpoint_type":"gemini"}`, 200, "", 1},
		{"incomplete streams do not settle a real user charge", `{"model":"public-model","endpoint_type":"openai","stream":true}`, 200, "incomplete", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/42", strings.NewReader(tc.body))
			c.Params = gin.Params{{Key: "id", Value: "42"}}
			c.Set("id", 8123)
			TestChannelCompatibility(c)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Equal(t, tc.wantCalls, calls.Load())
			res := gjson.ParseBytes(w.Body.Bytes())
			assert.Equal(t, tc.reason == "", res.Get("success").Bool(), w.Body.String())
			assert.NotContains(t, w.Body.String(), "secret-key-123")
			assert.NotContains(t, w.Body.String(), "private response")
			assert.NotContains(t, w.Body.String(), upstream.URL)
			if tc.status == 400 {
				assert.Equal(t, tc.reason, res.Get("reason").String())
				return
			}
			assert.Equal(t, tc.reason, res.Get("data.reason").String(), w.Body.String())
			endpoint := gjson.Get(tc.body, "endpoint_type").String()
			assert.Equal(t, tc.reason == "" && endpoint == "openai", res.Get("data.protocol_direct").Bool())
			if tc.wantCalls > 0 && gjson.Get(tc.body, "model").String() == "public-model" {
				assert.Equal(t, "private-model", res.Get("data.upstream_model").String())
				assert.Contains(t, res.Get("data.request_summary").String(), "POST /v1")
			}
			if gjson.Get(tc.body, "model").String() == "estimated-usage" {
				assert.Equal(t, "estimated", res.Get("data.usage_source").String())
				assert.False(t, res.Get("data.input_tokens").Exists())
				assert.Positive(t, res.Get("data.output_tokens").Int())
			} else if tc.reason == "" {
				assert.True(t, res.Get("data.shape_ok").Bool())
				if gjson.Get(tc.body, "model").String() == "partial-usage" {
					assert.Equal(t, "unverified", res.Get("data.usage_source").String())
					assert.False(t, res.Get("data.output_tokens").Exists())
				} else {
					assert.Equal(t, "upstream", res.Get("data.usage_source").String())
					assert.Equal(t, int64(2), res.Get("data.output_tokens").Int())
				}
				assert.Equal(t, int64(10), res.Get("data.input_tokens").Int())
				assert.Equal(t, int64(common.QuotaFromFloat(0.01*common.QuotaPerUnit)), res.Get("data.preview_quota").Int())
				if gjson.Get(tc.body, "stream").Bool() {
					assert.Equal(t, "[DONE]", res.Get("data.end_event").String())
				}
				if gjson.Get(tc.body, "endpoint_type").String() != "openai" {
					assert.Equal(t, "openai", res.Get("data.converted_to").String())
				}
			}
			var user model.User
			require.NoError(t, db.First(&user, 8123).Error)
			assert.Equal(t, 100000, user.Quota)
			assert.Zero(t, user.UsedQuota)
			assert.Zero(t, user.RequestCount)
			var channel model.Channel
			require.NoError(t, db.First(&channel, 42).Error)
			assert.Equal(t, common.ChannelStatusManuallyDisabled, channel.Status)
			assert.Zero(t, channel.UsedQuota)
		})
	}
}

func TestCompatibilityRequiresProtocolSpecificStreamCompletion(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint constant.EndpointType
		frames   []string
		ok       bool
		end      string
	}{
		{"Chat requires an event before DONE", constant.EndpointTypeOpenAI, []string{"[DONE]"}, false, ""},
		{"Chat delta without an ending", constant.EndpointTypeOpenAI, []string{`{"choices":[{"delta":{"content":"hi"}}]}`}, true, ""},
		{"Chat delta and DONE", constant.EndpointTypeOpenAI, []string{`{"choices":[{"delta":{"content":"hi"}}]}`, "[DONE]"}, true, "[DONE]"},
		{"Responses completion", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.completed","response":{"output":[]}}`}, true, "response.completed"},
		{"Responses done", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.done","response":{"output":[]}}`}, true, "response.done"},
		{"Responses completed status", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.completed","response":{"output":[],"status":"completed","error":null}}`}, true, "response.completed"},
		{"Responses failed done", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.output_text.delta","delta":"partial"}`, `{"type":"response.done","response":{"status":"failed","output":[]}}`}, false, ""},
		{"Responses incomplete completion", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.completed","response":{"status":"incomplete","output":[]}}`}, false, ""},
		{"Responses cancelled done", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.done","response":{"status":"cancelled","output":[]}}`}, false, ""},
		{"Responses error despite completion", constant.EndpointTypeOpenAIResponse, []string{`{"type":"response.completed","response":{"status":"completed","output":[],"error":{"code":"server_error"}}}`}, false, ""},
		{"Messages ending", constant.EndpointTypeAnthropic, []string{`{"type":"message_start","message":{}}`, `{"type":"message_stop"}`}, true, "message_stop"},
		{"Gemini finish reason", constant.EndpointTypeGemini, []string{`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}]}`}, true, "finishReason"},
		{"late SSE errors override a valid prefix", constant.EndpointTypeOpenAI, []string{`{"choices":[{"delta":{"content":"hi"}}]}`, `{"error":{"message":"failed"}}`}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var evidence compatibilityEvidence
			evidence.inspectResponse([]byte("data: "+strings.Join(tc.frames, "\n\ndata: ")+"\n\n"), tc.endpoint, true)
			assert.Equal(t, tc.ok, evidence.ShapeOK)
			assert.Equal(t, tc.end, evidence.EndEvent)
		})
	}
}

func TestCompatibilitySummaryNeverLeaksCredentialsOrAssumesNativeSupport(t *testing.T) {
	for _, modelName := range []string{"sk-not-a-model", "private-key-123", "alias?token=secret", "https://provider.example", "gpt/secret-model"} {
		req := httptest.NewRequest(http.MethodPost, "https://provider.example/private/path?key=private-key-123", nil)
		var evidence compatibilityEvidence
		evidence.observeRequest(&http.Response{StatusCode: 200, Request: req}, constant.EndpointTypeOpenAI, true, modelName, "private-key-123")
		assert.False(t, evidence.Direct)
		assert.Empty(t, evidence.UpstreamModel)
		assert.Equal(t, "POST /v1/chat/completions · stream=true", evidence.RequestSummary)
	}
}

func TestChannelCompatibilityCubeStackModels(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	oldPrice := ratio_setting.ModelPrice2JSONString()
	oldLogging := common.LogConsumeEnabled
	t.Cleanup(func() {
		common.LogConsumeEnabled = oldLogging
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
	})
	common.LogConsumeEnabled = false
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"public-alias":0.01,"sora-2":0.01,"minimax-h3-context-ir":0.01}`))
	require.NoError(t, db.Create(&model.User{Id: 8132, Username: "cube-admin", Group: "default", Quota: 100000, Status: common.UserStatusEnabled}).Error)

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	}))
	defer upstream.Close()
	mapping := `{"public-alias":"SORA-2"}`
	require.NoError(t, db.Create(&model.Channel{Id: 43, Name: "mixed", Type: constant.ChannelTypeCubeStack, Key: "test", Models: "public-alias,sora-2,minimax-h3-context-ir", ModelMapping: &mapping, BaseURL: &upstream.URL, Group: "default", Status: common.ChannelStatusEnabled}).Error)
	for _, tc := range []struct {
		name, reason string
		wantCalls    int32
	}{
		{"sora-2", "video_model", 0},
		{"public-alias", "video_model", 0},
		{"minimax-h3-context-ir", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			body, err := common.Marshal(gin.H{"model": tc.name, "endpoint_type": "openai"})
			require.NoError(t, err)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/43", strings.NewReader(string(body)))
			c.Params = gin.Params{{Key: "id", Value: "43"}}
			c.Set("id", 8132)
			TestChannelCompatibility(c)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, tc.wantCalls, calls.Load())
			res := gjson.ParseBytes(w.Body.Bytes())
			assert.Equal(t, tc.reason == "", res.Get("success").Bool(), w.Body.String())
			assert.Equal(t, tc.reason, res.Get("data.reason").String(), w.Body.String())
		})
	}
}

func TestChannelCompatibilityLookupFailures(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"missing", http.StatusNotFound},
		{"storage failure", http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.status == http.StatusInternalServerError {
				require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:compatibility-failure", func(tx *gorm.DB) {
					tx.AddError(errors.New("private backend error"))
				}))
				t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove("test:compatibility-failure")) })
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/31", strings.NewReader(`{"model":"sample","endpoint_type":"openai"}`))
			c.Params = gin.Params{{Key: "id", Value: "31"}}
			TestChannelCompatibility(c)
			assert.Equal(t, tc.status, w.Code)
			assert.JSONEq(t, `{"success":false,"reason":"channel"}`, w.Body.String())
		})
	}
}

func TestChannelCompatibilityConvertedChatStreams(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	oldPrice := ratio_setting.ModelPrice2JSONString()
	oldLogging, oldTimeout, oldSelfUse := common.LogConsumeEnabled, constant.StreamingTimeout, operation_setting.SelfUseModeEnabled
	t.Cleanup(func() {
		common.LogConsumeEnabled, constant.StreamingTimeout, operation_setting.SelfUseModeEnabled = oldLogging, oldTimeout, oldSelfUse
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
	})
	common.LogConsumeEnabled, constant.StreamingTimeout, operation_setting.SelfUseModeEnabled = false, 30, false
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gemini-sample":0.01,"claude-sample":0.01}`))
	require.NoError(t, db.Create(&model.User{Id: 8137, Username: "stream-admin", Group: "default", Quota: 100000, Status: common.UserStatusEnabled}).Error)
	const partial = "data: " + `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"partial"}]}}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1,"totalTokenCount":3}}` + "\n\n"
	const finish = "data: " + `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":" done"}]},"finishReason":"STOP"}]}` + "\n\n"
	const geminiError = "data: " + `{"error":{"code":500,"message":"upstream failure","status":"INTERNAL"}}` + "\n\n"
	const geminiMetadata = "data: " + `{"error":null,"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1,"totalTokenCount":3},"extra":{"error":"nested"}}` + "\n\n"
	const claudePartial = `data: {"type":"message_start","message":{"id":"msg_1","role":"assistant","model":"claude-sample","content":[],"usage":{"input_tokens":2,"output_tokens":1}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}

`
	const claudeFinish = "data: " + `{"type":"message_stop"}` + "\n\n"
	const claudeError = "data: " + `{"type":"error","error":{"type":"api_error","message":"upstream failure"}}` + "\n\n"
	const claudeReply = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sample","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":3}}`
	largeFinish := strings.Replace(finish, " done", strings.Repeat("p", 256<<10), 1)
	split := strings.Index(largeFinish, "Reason")
	for _, tc := range []struct {
		name        string
		channelType int
		chunks      []string
		truncate    bool
		nonStream   bool
		wantReason  string
	}{
		{name: "broken transport", channelType: constant.ChannelTypeGemini, chunks: []string{partial}, truncate: true, wantReason: "incomplete"},
		{name: "Gemini EOF without finishReason", channelType: constant.ChannelTypeGemini, chunks: []string{partial}, wantReason: "incomplete"},
		{name: "Gemini complete stream", channelType: constant.ChannelTypeGemini, chunks: []string{partial, finish}},
		{name: "Gemini valid metadata after finish", channelType: constant.ChannelTypeGemini, chunks: []string{partial, finish, geminiMetadata}},
		{name: "Gemini error before finish", channelType: constant.ChannelTypeGemini, chunks: []string{partial, geminiError, finish}, wantReason: "invalid_response"},
		{name: "Gemini error after finish", channelType: constant.ChannelTypeGemini, chunks: []string{partial, finish, geminiError}, wantReason: "invalid_response"},
		{name: "terminal frame beyond the usage sample", channelType: constant.ChannelTypeGemini, chunks: []string{partial, ": " + strings.Repeat("p", 256<<10) + "\n\n", finish}},
		{name: "one large Gemini terminal event split inside finishReason", channelType: constant.ChannelTypeGemini, chunks: []string{partial, largeFinish[:split], largeFinish[split:]}},
		{name: "transport error despite a terminal event", channelType: constant.ChannelTypeGemini, chunks: []string{partial, finish}, truncate: true, wantReason: "incomplete"},
		{name: "Claude EOF after message_delta without message_stop", channelType: constant.ChannelTypeAnthropic, chunks: []string{claudePartial}, wantReason: "incomplete"},
		{name: "Claude message_stop across reads", channelType: constant.ChannelTypeAnthropic, chunks: []string{claudePartial, claudeFinish[:20], claudeFinish[20:]}},
		{name: "upstream error takes precedence over missing message_stop", channelType: constant.ChannelTypeAnthropic, chunks: []string{claudePartial, claudeError}, wantReason: "invalid_response"},
		{name: "nonstreaming Claude needs no event", channelType: constant.ChannelTypeAnthropic, chunks: []string{claudeReply}, nonStream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if tc.nonStream {
					w.Header().Set("Content-Type", "application/json")
				} else {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				if tc.truncate {
					w.Header().Set("Content-Length", "2048")
				}
				for _, chunk := range tc.chunks {
					_, _ = io.WriteString(w, chunk)
					w.(http.Flusher).Flush()
				}
			}))
			defer upstream.Close()
			modelName := "gemini-sample"
			if tc.channelType == constant.ChannelTypeAnthropic {
				modelName = "claude-sample"
			}
			channel := &model.Channel{
				Name: "converted-chat", Type: tc.channelType,
				Key: "test", Models: modelName, BaseURL: &upstream.URL,
				Group: "default", Status: common.ChannelStatusEnabled,
			}
			require.NoError(t, db.Create(channel).Error)
			id := strconv.Itoa(channel.Id)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			request, err := common.Marshal(gin.H{"model": modelName, "endpoint_type": "openai", "stream": !tc.nonStream})
			require.NoError(t, err)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/"+id, bytes.NewReader(request))
			c.Params = gin.Params{{Key: "id", Value: id}}
			c.Set("id", 8137)
			TestChannelCompatibility(c)
			require.Equal(t, int32(1), calls.Load())
			require.Equal(t, http.StatusOK, w.Code)
			res := gjson.ParseBytes(w.Body.Bytes())
			assert.Equal(t, tc.wantReason == "", res.Get("success").Bool(), w.Body.String())
			assert.Equal(t, tc.wantReason, res.Get("data.reason").String(), w.Body.String())
			if tc.wantReason == "" && !tc.nonStream {
				assert.Equal(t, "[DONE]", res.Get("data.end_event").String())
			} else {
				assert.Empty(t, res.Get("data.end_event").String())
			}
			assert.NotContains(t, w.Body.String(), "upstream failure")
		})
	}
}
