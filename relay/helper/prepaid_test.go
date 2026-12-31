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
package helper

import (
	"bytes"
	"errors"
	"io"
	"math"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepaidDefaultBeforeStrictPricing(t *testing.T) {
	t.Setenv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS", "128")
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"prepaid-expensive":300000}`))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := &dto.GeneralOpenAIRequest{}
	info := &relaycommon.RelayInfo{OriginModelName: "prepaid-expensive", UsingGroup: "default", Request: request, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI}
	meta := request.GetTokenCountMeta()
	require.NoError(t, PreparePrepaidPrice(c, info, 500, meta))
	require.NotNil(t, info.PriceData.PreConsumeDetail)
	assert.Zero(t, info.PriceData.PreConsumeDetail.RequestMaxTokens)
	assert.Zero(t, meta.MaxTokens)
	assert.Nil(t, request.MaxTokens)
	require.NoError(t, ApplyPrepaidBudget(info, 500, meta))
	require.NotNil(t, request.MaxTokens)
	assert.Equal(t, uint(128), *request.MaxTokens)
	assert.GreaterOrEqual(t, info.PriceData.QuotaToPreConsume, (500+128)*300000)

	// An explicit limit still takes precedence and must fail if too expensive.
	request.MaxTokens = common.GetPointer(uint(8192))
	require.Error(t, PreparePrepaidPrice(c, info, 500, request.GetTokenCountMeta()))
}

func TestPrepaidBoundedVisionInput(t *testing.T) {
	for _, tc := range []struct {
		name, model, detail string
		bound               int
	}{
		{"low", "gpt-4o", "low", 85},
		{"mini", "gpt-4o-mini", "low", 2833},
		{"automatic", "gpt-4o", "auto", 0},
		{"high", "gpt-4o", "high", 0},
		{"unknown", "unpriced-vision", "low", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.GeneralOpenAIRequest
			raw := `{"model":"` + tc.model + `","max_tokens":40,"messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://example.org/img.png","detail":"` + tc.detail + `"}}]}]}`
			require.NoError(t, common.UnmarshalJsonStr(raw, &req))
			meta := req.GetTokenCountMeta()
			require.Len(t, meta.Files, 1)
			info := &relaycommon.RelayInfo{OriginModelName: tc.model, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, Request: &req, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
			err := ApplyPrepaidBudget(info, 0, meta)
			if tc.bound == 0 {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, max(common.PreConsumedQuota, len(meta.CombineText)+tc.bound)+40, info.PriceData.QuotaToPreConsume)
			hold := &prepaidWireHold{reserved: info.PriceData.QuotaToPreConsume, available: common.MaxQuota}
			info.Billing = hold
			body, closer, err := relaycommon.NewOutboundJSONBody([]byte(raw))
			require.NoError(t, err)
			defer closer.Close()
			require.Nil(t, ValidatePrepaidBody(info, body))
			assert.Equal(t, max(common.PreConsumedQuota, len(raw)+tc.bound)+40, hold.reserved)
		})
	}
}

func TestPrepaidImageCacheOverlap(t *testing.T) {
	const raw = `{"model":"gpt-4o","max_tokens":1,"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.org/image","detail":"low"}}]}]}`
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(raw, &req))
	info := &relaycommon.RelayInfo{OriginModelName: req.Model, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, Request: &req,
		PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, ImageRatio: 4, CacheRatio: 1, CacheCreationRatio: 2, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 1200, req.GetTokenCountMeta()))
	// All 85 image tokens may also be read from and written to cache.
	want := 1200*4 + 85*(1+2) + 1
	assert.Equal(t, want, info.PriceData.QuotaToPreConsume)
	// An override can inject the same image into a text-only request
	// without increasing the estimated prompt size.
	info.Prepaid = nil
	info.Request = &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(1))}
	require.NoError(t, ApplyPrepaidBudget(info, 1200, &types.TokenCountMeta{}))
	hold := &prepaidWireHold{reserved: info.PriceData.QuotaToPreConsume, available: want - 1}
	info.Billing = hold
	body, closer, err := relaycommon.NewOutboundJSONBody([]byte(raw))
	require.NoError(t, err)
	defer closer.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, 1200*4+1, hold.reserved)
	hold.available = want
	require.Nil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, want, hold.reserved)
}

func TestPrepaidWireMediaOverrides(t *testing.T) {
	req := &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(10))}
	info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o-mini", RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, Request: req, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 0, req.GetTokenCountMeta()))
	initial := info.PriceData.QuotaToPreConsume
	hold := &prepaidWireHold{reserved: initial, available: initial}
	info.Billing = hold
	const image = `{"type":"image_url","image_url":{"url":"https://example.org/img.png","detail":"low"}}`
	for _, part := range []string{
		`{"type":"image_url","image_url":{"url":"x","detail":"high"}}`,
		`{"type":"image_url","image_url":{"url":"x","detail":"low","detail":"high"}}`,
		`{"type":"input_audio","input_audio":{"data":"x"}}`,
		`{"type":"video_url","video_url":{"url":"x"}}`,
		`{"type":"input_file","file_id":"x"}`,
		`{"type":"image","source":{"type":"url","url":"x"}}`,
		`{"inlineData":{"data":"x"}}`, `{"file_data":{"file_uri":"x"}}`,
	} {
		body, closer, err := relaycommon.NewOutboundJSONBody([]byte(`{"model":"gpt-4o-mini","max_tokens":10,"messages":[{"role":"user","content":[` + part + `]}]}`))
		require.NoError(t, err)
		assert.NotNil(t, ValidatePrepaidBody(info, body), part)
		require.NoError(t, closer.Close())
	}
	raw := `{"model":"gpt-4o-mini","max_tokens":10,"messages":[{"role":"user","content":[` + image + "," + image + `]}]}`
	body, closer, err := relaycommon.NewOutboundJSONBody([]byte(raw))
	require.NoError(t, err)
	defer closer.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, initial, hold.reserved)
	hold.available = len(raw) + 2*2833 + 10
	require.Nil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, hold.available, hold.reserved)
}

func TestPrepaidResponsesMiniImageCount(t *testing.T) {
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"gpt-4o-mini","input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.org/image","detail":"low"}]}]}`, &req))
	meta := PrepaidTokenCountMeta(&req)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
	previous := constant.GetMediaToken
	constant.GetMediaToken = false
	t.Cleanup(func() { constant.GetMediaToken = previous })
	info := &relaycommon.RelayInfo{Request: &req, OriginModelName: req.Model, RelayFormat: types.RelayFormatOpenAIResponses}
	count, err := service.CountRequestToken(c, meta, info)
	require.NoError(t, err)
	assert.Equal(t, 2833, count)
}

func TestPrepaidResponsesLowDetailImage(t *testing.T) {
	raw := `{"model":"gpt-4o","max_output_tokens":10,"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.org/image","detail":"low"}]}]}`
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(raw, &req))
	meta := req.GetTokenCountMeta()
	require.Len(t, meta.Files, 1)
	info := &relaycommon.RelayInfo{OriginModelName: req.Model, RelayFormat: types.RelayFormatOpenAIResponses, Request: &req, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 0, meta))
	for _, tc := range []struct {
		body    string
		allowed bool
	}{
		{raw, true},
		{strings.Replace(raw, `"low"`, `"high"`, 1), false},
		{strings.Replace(raw, "gpt-4o", "gpt-4o-mini", 1), false},
		{strings.Replace(raw, `"detail":"low"`, `"detail":"low","file_id":"file"`, 1), false},
	} {
		body, closer, err := relaycommon.NewOutboundJSONBody([]byte(tc.body))
		require.NoError(t, err)
		assert.Equal(t, tc.allowed, ValidatePrepaidBody(info, body) == nil, tc.body)
		require.NoError(t, closer.Close())
	}
}

func TestPrepaidNativeMediaInjection(t *testing.T) {
	for _, tc := range []struct {
		format  types.RelayFormat
		payload string
	}{
		{types.RelayFormatGemini, `{"generationConfig":{"maxOutputTokens":10},"contents":[{"parts":[{"fileData":{"fileUri":"gs://test/image"}}]}]}`},
		{types.RelayFormatClaude, `{"max_tokens":10,"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"image","source":{"type":"url","url":"x"}}]}]}]}`},
	} {
		body, closer, err := relaycommon.NewOutboundJSONBody([]byte(tc.payload))
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{RelayFormat: tc.format, Prepaid: &relaycommon.PrepaidBudget{MaxTokens: 10, Candidates: 1, PromptTokens: 1000}, PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		assert.NotNil(t, ValidatePrepaidBody(info, body), tc.payload)
		require.NoError(t, closer.Close())
	}
}

func TestPrepaidOutboundLimits(t *testing.T) {
	t.Setenv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS", "128")
	for _, tc := range []struct {
		format     types.RelayFormat
		request    dto.Request
		candidates int
		expected   int
		changed    string
	}{
		{types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{N: common.GetPointer(2)}, 2, 128, `{"n":3,"max_tokens":128}`},
		{types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{MaxCompletionTokens: common.GetPointer(uint(64))}, 1, 64, `{"max_completion_tokens":65}`},
		{types.RelayFormatClaude, &dto.ClaudeRequest{}, 1, 128, `{"messages":[]}`},
		{types.RelayFormatGemini, &dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{CandidateCount: common.GetPointer(3)}}, 3, 128, `{"generationConfig":{"candidateCount":3,"maxOutputTokens":256}}`},
		{types.RelayFormatOpenAIResponses, &dto.OpenAIResponsesRequest{}, 1, 128, `{"max_output_tokens":129}`},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			info := &relaycommon.RelayInfo{RelayFormat: tc.format, RelayMode: relayconstant.RelayModeChatCompletions, Request: tc.request, PriceData: hosttypes.PriceData{ModelRatio: 2, CompletionRatio: 3, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0.5}}}
			require.NoError(t, ApplyPrepaidBudget(info, 1200, &types.TokenCountMeta{}))
			assert.Equal(t, max(1200, common.PreConsumedQuota)+tc.expected*tc.candidates*3, info.PriceData.QuotaToPreConsume)
			data, err := common.Marshal(tc.request)
			require.NoError(t, err)
			body, closer, err := relaycommon.NewOutboundJSONBody(data)
			require.NoError(t, err)
			defer closer.Close()
			require.Nil(t, ValidatePrepaidBody(info, body))
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, data, wire)
			changed, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(tc.changed))
			require.NoError(t, err)
			defer cleanup.Close()
			require.NotNil(t, ValidatePrepaidBody(info, changed))
		})
	}
}

func TestPrepaidInvalidQuantityAndFreeModel(t *testing.T) {
	for _, request := range []dto.Request{
		&dto.GeneralOpenAIRequest{N: common.GetPointer(-1)},
		&dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(0))},
		&dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(maxTokensLimit)), N: common.GetPointer(2)},
		&dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{CandidateCount: common.GetPointer(math.MaxInt)}},
		&dto.OpenAIResponsesRequest{Tools: []byte(`[{"type":"web_search"}]`)},
	} {
		info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeChatCompletions, Request: request, PriceData: hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		require.Error(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	}
	t.Setenv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS", "bad")
	request := &dto.GeneralOpenAIRequest{}
	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeChatCompletions, Request: request, PriceData: hosttypes.PriceData{ModelRatio: 1}}
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	assert.Nil(t, request.MaxTokens)
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	require.Error(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	info.PriceData.UsePrice = true
	info.PriceData.ModelPrice = 0.01
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	assert.Nil(t, request.MaxTokens)
}

func TestPrepaidToolReservation(t *testing.T) {
	r := &dto.OpenAIResponsesRequest{MaxOutputTokens: common.GetPointer(uint(100)), MaxToolCalls: common.GetPointer(uint(3)), Tools: []byte(`[{"type":"web_search"}]`)}
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, Request: r, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 2, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	rate := operation_setting.GetToolPriceForModel("web_search", "")
	require.Positive(t, rate)
	assert.Equal(t, max(100, common.PreConsumedQuota)+200+common.QuotaFromFloat(math.Ceil(rate*3/1000*common.QuotaPerUnit)), info.PriceData.QuotaToPreConsume)
	body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"max_output_tokens":100,"max_tool_calls":4,"tools":[{"type":"web_search"}]}`))
	require.NoError(t, err)
	defer cleanup.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
}

func TestPrepaidWebSearchPreviewRequiresReservedCalls(t *testing.T) {
	const model = "gpt-4o"
	r := &dto.OpenAIResponsesRequest{MaxOutputTokens: common.GetPointer(uint(100)), MaxToolCalls: common.GetPointer(uint(2)), Tools: []byte(`[{"type":"web_search_preview"}]`)}
	info := &relaycommon.RelayInfo{OriginModelName: model, RelayFormat: types.RelayFormatOpenAIResponses, Request: r, PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.5, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	rate := operation_setting.GetToolPriceForModel("web_search_preview", model)
	require.Positive(t, rate)
	assert.Equal(t, common.QuotaFromFloat(math.Ceil((0.5+2*rate/1000)*common.QuotaPerUnit)), info.PriceData.QuotaToPreConsume)
	body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"max_output_tokens":100,"max_tool_calls":2,"tools":[{"type":"web_search_preview"}]}`))
	require.NoError(t, err)
	defer cleanup.Close()
	require.Nil(t, ValidatePrepaidBody(info, body))

	// A channel override introduces the same tool after pricing a tool-free request.
	info.Prepaid = nil
	r.Tools = nil
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	require.NotNil(t, ValidatePrepaidBody(info, body))
}

type prepaidWireHold struct {
	relaycommon.BillingSettler
	reserved  int
	available int
}

func (h *prepaidWireHold) GetPreConsumedQuota() int { return h.reserved }
func (h *prepaidWireHold) Reserve(amount int) error {
	if amount > h.available {
		return errors.New("insufficient funds")
	}
	h.reserved = max(h.reserved, amount)
	return nil
}

func TestPrepaidFinalPromptNeedsFunding(t *testing.T) {
	r := &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(10))}
	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, Request: r, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 10, &types.TokenCountMeta{}))
	initial := info.PriceData.QuotaToPreConsume
	hold := &prepaidWireHold{reserved: initial, available: initial}
	info.Billing = hold
	raw := []byte(`{"max_tokens":10,"messages":[{"role":"system","content":"` + strings.Repeat("X", initial) + `"}]}`)
	body, cleanup, err := relaycommon.NewOutboundJSONBody(raw)
	require.NoError(t, err)
	defer cleanup.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, initial, hold.reserved)
	hold.available = len(raw) + 10
	require.Nil(t, ValidatePrepaidBody(info, body))
	assert.Equal(t, len(raw)+10, hold.reserved)
}

func TestPrepaidTieredZeroEstimateStillReserves(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, Request: &dto.OpenAIResponsesRequest{MaxOutputTokens: common.GetPointer(uint(100))}, TieredBillingSnapshot: &billingexpr.BillingSnapshot{ExprString: `c > 50 ? 0 : 500`, QuotaPerUnit: 1_000_000}, PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	assert.Equal(t, 500, info.PriceData.QuotaToPreConsume)
	assert.False(t, info.PriceData.FreeModel)
}

func TestPrepaidRejectsAmbiguousWireLimits(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, Prepaid: &relaycommon.PrepaidBudget{MaxTokens: 10, Candidates: 1, PromptTokens: 1000}}
	for _, raw := range []string{
		`{"max_tokens":1000,"max_tokens":10}`,
		`{"max_tokens":1000,"MAX_TOKENS":10}`,
		`{"max_tokens":10,"n":10,"N":1}`,
		`{"max_tokens":10,"n":1,"\u006e":1}`,
	} {
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(raw))
		require.NoError(t, err)
		require.NotNil(t, ValidatePrepaidBody(info, body))
		require.NoError(t, cleanup.Close())
	}
}

func TestPrepaidPricedCustomToolsNeedAnEnforceableBound(t *testing.T) {
	const toolName = "ticket_lookup_prepaid"
	operation_setting.SetToolPriceForTest(toolName, 8)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(toolName) })
	for _, req := range []dto.Request{
		&dto.ClaudeRequest{Tools: []map[string]any{{"name": toolName}}},
		&dto.OpenAIResponsesRequest{Tools: []byte(`[{"type":"function","name":"ticket_lookup_prepaid"}]`), MaxToolCalls: common.GetPointer(uint(1))},
		&dto.OpenAIResponsesRequest{Tools: []byte(`[{"type":"custom","name":"ticket_lookup_prepaid"}]`)},
		&dto.GeneralOpenAIRequest{Tools: []dto.ToolCallRequest{{Type: "function", Function: dto.FunctionRequest{Name: toolName}}}},
	} {
		info := &relaycommon.RelayInfo{Request: req, RelayMode: relayconstant.RelayModeChatCompletions, PriceData: hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		require.ErrorIs(t, ApplyPrepaidBudget(info, 20, &types.TokenCountMeta{}), errUnboundedCustomTool)
	}
	info := &relaycommon.RelayInfo{Request: &dto.ClaudeRequest{Tools: []map[string]any{{"name": "unpriced_fn"}}, MaxTokens: common.GetPointer(uint(10))}, RelayFormat: types.RelayFormatClaude, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	for _, raw := range []string{
		`{"max_tokens":10,"tools":[{"name":"ticket_lookup_prepaid"}]}`,
		`{"max_tokens":10,"tools":[{"function":{"name":"ticket_lookup_prepaid"}}]}`,
		`{"max_tokens":10,"tools":[{"functionDeclarations":[{"name":"ticket_lookup_prepaid"}]}]}`,
	} {
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(raw))
		require.NoError(t, err)
		require.NotNil(t, ValidatePrepaidBody(info, body))
		require.NoError(t, cleanup.Close())
	}
}

func TestPrepaidAlphaSearchAndMeteredAudio(t *testing.T) {
	info := &relaycommon.RelayInfo{Request: &dto.AlphaSearchRequest{}, OriginModelName: "gpt-4o", PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 2}, FreeModel: true}}
	require.NoError(t, ApplyPrepaidBudget(info, 0, &types.TokenCountMeta{}))
	rate := operation_setting.GetToolPriceForModel(dto.BuildInToolWebSearchPreview, info.OriginModelName)
	require.Positive(t, rate)
	assert.Equal(t, common.QuotaFromFloat(math.Ceil(rate/1000*common.QuotaPerUnit*2)), info.PriceData.QuotaToPreConsume)
	assert.False(t, info.PriceData.FreeModel)
	for _, mode := range []int{relayconstant.RelayModeAudioTranslation, relayconstant.RelayModeAudioTranscription} {
		info = &relaycommon.RelayInfo{RelayMode: mode, PriceData: hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		require.Error(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
		info.PriceData.UsePrice = true
		info.PriceData.ModelPrice = 0.1
		require.NoError(t, ApplyPrepaidBudget(info, 100, &types.TokenCountMeta{}))
	}
}

func TestPrepaidFreeToPaidTieredRetryFreezesOutputLimit(t *testing.T) {
	t.Setenv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS", "100")
	req := &dto.OpenAIResponsesRequest{}
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, Request: req, TieredBillingSnapshot: &billingexpr.BillingSnapshot{ExprString: `c * 2`, QuotaPerUnit: 1_000_000}, PriceData: hosttypes.PriceData{FreeModel: true}}
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	assert.Nil(t, req.MaxOutputTokens)
	info.PriceData.GroupRatioInfo.GroupRatio = 3
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	require.NotNil(t, req.MaxOutputTokens)
	assert.Equal(t, uint(100), *req.MaxOutputTokens)
	assert.Equal(t, 600, info.PriceData.QuotaToPreConsume)
	assert.False(t, info.PriceData.FreeModel)
	body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"model":"unbounded"}`))
	require.NoError(t, err)
	defer cleanup.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
}

func TestPrepaidImagePricingAcrossChannelAndTariffChanges(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAli)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://yike.cn-shanghai.aliyuncs.com")
	var request dto.ImageRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"n":1,"parameters":{"n":4}}`, &request))
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations, RelayFormat: types.RelayFormatOpenAIImage,
		Request: &request, PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.25, FreeModel: true},
	}
	meta := request.GetTokenCountMeta()
	info.PriceData.AddOtherRatio("quality", 1.5)
	require.NoError(t, PreparePrepaidChannel(c, info, 0, meta))
	assert.Nil(t, info.Prepaid)
	assert.Zero(t, info.PriceData.QuotaToPreConsume)

	// Re-selecting a paid channel must restore its own count without
	// replacing the independent quality multiplier.
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	require.NoError(t, PreparePrepaidChannel(c, info, 0, meta))
	assert.Equal(t, common.QuotaFromFloat(1.5*common.QuotaPerUnit), info.PriceData.QuotaToPreConsume)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://dashscope.aliyuncs.com")
	require.NoError(t, PreparePrepaidChannel(c, info, 0, meta))
	assert.Equal(t, common.QuotaFromFloat(0.375*common.QuotaPerUnit), info.PriceData.QuotaToPreConsume)

	info.PriceData.GroupRatioInfo.GroupRatio = 0
	require.NoError(t, PreparePrepaidChannel(c, info, 0, meta))
	assert.Nil(t, info.Prepaid)
	info.PriceData = hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}
	// Recounting tokens may rebuild the metadata. Metered images still
	// have no enforceable output cap and must not create a hold.
	require.Error(t, ApplyPrepaidBudget(info, 0, request.GetTokenCountMeta()))
	assert.Nil(t, info.Prepaid)
}

func TestPrepaidImageCount(t *testing.T) {
	request := &dto.ImageRequest{N: common.GetPointer(uint(2))}
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIImage, Request: request, PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 0, request.GetTokenCountMeta()))
	assert.Equal(t, common.QuotaFromFloat(math.Ceil(0.2*common.QuotaPerUnit)), info.PriceData.QuotaToPreConsume)
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{"n":2}`, true},
		{`{"parameters":{"n":2}}`, true},
		{`{"parameters":{"sampleCount":2},"instances":[{"prompt":"a"}]}`, true},
		{`{"batch_size":2}`, true},
		{`{"input":{"num_outputs":2}}`, true},
		{`{"n":3}`, false},
		{`{"n":3,"n":2}`, false},
		{`{"n":3,"N":2}`, false},
		{`{"N":2}`, false},
		{`{"parameters":{"sampleCount":2,"sample_count":8}}`, false},
		{`{"parameters":{"n":5},"n":2}`, false},
		{`{"parameters":{"sampleCount":2},"instances":[{},{}]}`, false},
		{`{"input":{"num_outputs":8}}`, false},
		{`{"batch_size":8}`, false},
		{`{}`, false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(tc.body))
			require.NoError(t, err)
			defer cleanup.Close()
			assert.Equal(t, tc.valid, ValidatePrepaidImageBody(info, body, "application/json", "") == nil)
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, tc.body, string(wire))
		})
	}
	for _, tc := range []struct {
		values []string
		valid  bool
	}{
		{[]string{"2"}, true}, {[]string{"3"}, false}, {[]string{"3", "2"}, false}, {nil, false},
	} {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		require.NoError(t, writer.WriteField("prompt", "edit"))
		for _, value := range tc.values {
			require.NoError(t, writer.WriteField("n", value))
		}
		require.NoError(t, writer.Close())
		before := body.String()
		assert.Equal(t, tc.valid, ValidatePrepaidImageBody(info, &body, writer.FormDataContentType(), "") == nil)
		assert.Equal(t, before, body.String())
	}
	const yike = "https://example.test/?Action=SubmitImageGenerationJob&N=2"
	require.Nil(t, ValidatePrepaidImageBody(info, &bytes.Buffer{}, "", yike))
	require.NotNil(t, ValidatePrepaidImageBody(info, &bytes.Buffer{}, "", yike+"&N=3"))
	require.NotNil(t, ValidatePrepaidImageBody(info, &bytes.Buffer{}, "", yike+"&n=1"))
	info.PriceData.AddOtherRatio("n", 4)
	require.NotNil(t, ValidatePrepaidImageBody(info, bytes.NewBufferString(`{"n":2}`), "application/json", ""))
}

func TestPrepaidGeminiSearchRequiresEnforceableBound(t *testing.T) {
	const model = "prepaid-gemini"
	const rule = dto.BuildInToolGoogleSearch + ":" + model
	operation_setting.SetToolPriceForTest(rule, 14)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(rule) })
	req := &dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{MaxOutputTokens: common.GetPointer(uint(64))}}
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, OriginModelName: model, Request: req, PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	for _, tool := range []string{`[{"googleSearch":{}}]`, `[{"googleSearchRetrieval":{}}]`} {
		req.Tools = []byte(tool)
		require.Error(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	}
	req.Tools = nil
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"generationConfig":{"maxOutputTokens":64},"tools":[{"googleSearch":{}}]}`))
	require.NoError(t, err)
	defer cleanup.Close()
	require.NotNil(t, ValidatePrepaidBody(info, body))
	operation_setting.SetToolPriceForTest(rule, 0)
	info.Prepaid = nil
	req.Tools = []byte(`[{"googleSearch":{}}]`)
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	require.Nil(t, ValidatePrepaidBody(info, body))
}

func TestPrepaidNestedToolNames(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, Prepaid: &relaycommon.PrepaidBudget{MaxTokens: 10, Candidates: 1, PromptTokens: 1000}}
	for _, tc := range []struct {
		fields string
		valid  bool
	}{
		{`"tools":[{"type":"function","function":{"name":"free","parameters":{"type":"object","properties":{"n":{"type":"integer"}}}}}]`, true},
		{`"tools":[{"function":{"name":"paid","name":"free"}}]`, false},
		{`"tools":[{"custom":{"name":"paid","Name":"free"}}]`, false},
		{`"functions":[{"name":"paid","NAME":"free"}]`, false},
		{`"tools":[{"functionDeclarations":[{"name":"paid","na\u006de":"free"}]}]`, false},
		{`"tools":[{"function_declarations":[{"name":"paid","name":"free"}]}]`, false},
	} {
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"max_tokens":10,` + tc.fields + `}`))
		require.NoError(t, err)
		assert.Equal(t, tc.valid, ValidatePrepaidBody(info, body) == nil, tc.fields)
		require.NoError(t, cleanup.Close())
	}
}

func TestPrepaidFreeBaseRejectsInjectedToolCharge(t *testing.T) {
	const name = "priced_custom_override"
	operation_setting.SetToolPriceForTest(name, 5)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(name) })
	info := &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{}, RelayMode: relayconstant.RelayModeChatCompletions, PriceData: hosttypes.PriceData{FreeModel: true, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 10, &types.TokenCountMeta{}))
	assert.Nil(t, info.Prepaid)
	for _, tc := range []struct {
		raw     string
		allowed bool
	}{
		{`{"tools":[{"googleSearch":{}}]}`, false},
		{`{"tools":[{"function":{"name":"priced_custom_override"}}]}`, false},
		{`{"tools":[{"function":{"name":"unpriced"}}]}`, true},
		{`{"messages":[]}`, true},
	} {
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(tc.raw))
		require.NoError(t, err)
		assert.Equal(t, tc.allowed, ValidatePrepaidBody(info, body) == nil, tc.raw)
		info.PriceData.GroupRatioInfo.GroupRatio = 0
		require.Nil(t, ValidatePrepaidBody(info, body))
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		require.NoError(t, cleanup.Close())
	}
}

func TestPrepaidUpperBound(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want float64
	}{
		{`tier("simple", p*2 + c*5)`, 300},
		{`c > 10 ? tier("cheap",0) : tier("short",p*3+c*2)`, 340},
		{`(p+c)*(hour("UTC")<8 ? 6 : 1)`, 720},
		{`(p+c)*(param("mode")=="fast" ? 0.2 : 1)`, 120},
		{`len > 300 ? p * 5 : c * 2`, 500},
		{`(cr+cc+cc1h+img+ai+ao+img_o)/10`, 54},
		{`ceil(max(p*0.2, c*2.03))`, 41},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			cost, err := billingexpr.PrepaidUpperBound(tc.expr, 100, 20)
			require.NoError(t, err)
			assert.InDelta(t, tc.want, cost, 1e-8)
		})
	}
	for _, expr := range []string{`p / c`, `1000 - c`, `p * hour("UTC")`, `c > 10 ? 0 : (p - c)`, `c * -1`} {
		_, err := billingexpr.PrepaidUpperBound(expr, 100, 20)
		require.Error(t, err, expr)
	}
}

func TestPrepaidInputOverridesFollowSelectedChannel(t *testing.T) {
	for _, req := range []dto.Request{
		&dto.EmbeddingRequest{Input: []any{1, 2, 3}},
		&dto.RerankRequest{Query: "query", Documents: []any{"first", "second"}},
		&dto.GeminiEmbeddingRequest{}, &dto.GeminiBatchEmbeddingRequest{},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/embeddings", nil)
		channel := &model.Channel{Id: 5, Type: constant.ChannelTypeOpenAI, Name: "first", Key: "test", ParamOverride: common.GetPointer(`{"input":"expanded","documents":["expanded"]}`)}
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, channel, "test"))
		info := &relaycommon.RelayInfo{Request: req, PriceData: hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		meta := req.GetTokenCountMeta()
		require.NoError(t, ApplyPrepaidBudget(info, 10, meta))
		// Initial selection is in Gin, not in the per-attempt channel metadata.
		require.Nil(t, info.ChannelMeta)
		require.Error(t, PreparePrepaidChannel(c, info, 10, meta))
		info.InitChannelMeta(c)
		require.NotEmpty(t, info.ParamOverride)
		clean := &model.Channel{Id: 6, Type: constant.ChannelTypeOpenAI, Name: "retry", Key: "test"}
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, clean, "test"))
		require.NoError(t, PreparePrepaidChannel(c, info, 10, meta))
		info.InitChannelMeta(c)
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, channel, "test"))
		require.Error(t, PreparePrepaidChannel(c, info, 10, meta))
		info.PriceData.GroupRatioInfo.GroupRatio = 0
		require.NoError(t, PreparePrepaidChannel(c, info, 10, meta))
		for _, price := range []hosttypes.PriceData{
			{UsePrice: true, ModelPrice: 0.1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			{FreeModel: true, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
		} {
			fresh := &relaycommon.RelayInfo{Request: req, PriceData: price}
			require.NoError(t, PreparePrepaidChannel(c, fresh, 10, meta))
		}
	}
}

func TestPrepaidOverlappingCacheCharges(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		Request:   &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(1))},
		PriceData: hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 2, CacheRatio: 8, CacheCreationRatio: 5, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
	}
	require.NoError(t, ApplyPrepaidBudget(info, 1200, &types.TokenCountMeta{}))
	// A single prefix may be both read and written, leaving no uncached input.
	assert.Equal(t, max(1200, common.PreConsumedQuota)*(8+5)+2, info.PriceData.QuotaToPreConsume)
}

func TestPrepaidStoredContextAfterConversion(t *testing.T) {
	for _, tc := range []struct {
		format types.RelayFormat
		body   string
		reject bool
	}{
		{types.RelayFormatOpenAIResponses, `{"max_output_tokens":10,"previous_response_id":"resp_1"}`, true},
		{types.RelayFormatOpenAIResponses, `{"max_output_tokens":10,"conversation":{"id":"conv_1"}}`, true},
		{types.RelayFormatOpenAIResponses, `{"max_output_tokens":10,"prompt":{"id":"pmpt_1"}}`, true},
		{types.RelayFormatGemini, `{"generationConfig":{"maxOutputTokens":10},"cachedContent":"cachedContents/1"}`, true},
		{types.RelayFormatGemini, `{"generationConfig":{"maxOutputTokens":10},"cached_content":"cachedContents/1"}`, true},
		{types.RelayFormatOpenAI, `{"max_tokens":10,"prompt":"complete this"}`, false},
		{types.RelayFormatOpenAIResponses, `{"max_output_tokens":10,"previous_response_id":"","conversation":null}`, false},
	} {
		body, closer, err := relaycommon.NewOutboundJSONBody([]byte(tc.body))
		require.NoError(t, err)
		defer closer.Close()
		info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, FinalRequestRelayFormat: tc.format, Request: &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(10))}}
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.ModelRatio = 1
		require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
		assert.Equal(t, tc.reject, ValidatePrepaidBody(info, body) != nil, tc.body)
		info.Prepaid = nil
		info.PriceData.ModelRatio = 0
		require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
		assert.Nil(t, ValidatePrepaidBody(info, body), tc.body)
		info.PriceData.UsePrice = true
		info.PriceData.ModelPrice = 1
		require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
		assert.Nil(t, ValidatePrepaidBody(info, body), tc.body)
	}
}

func TestPrepaidComponentPriceCeiling(t *testing.T) {
	for _, tc := range []struct {
		name                                                     string
		image, audio, audioOutput, expectedInput, expectedOutput float64
	}{
		{"image", 8, 1, 1, 8, 2},
		{"audio", 1, 4, 3, 4, 12},
		{"cache", 1, 1, 1, 3, 2},
	} {
		info := &relaycommon.RelayInfo{Request: &dto.ClaudeRequest{MaxTokens: common.GetPointer(uint(20))}, PriceData: hosttypes.PriceData{ModelRatio: 2, CompletionRatio: 2, ImageRatio: tc.image, AudioRatio: tc.audio, AudioCompletionRatio: tc.audioOutput, CacheCreation1hRatio: 3, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
		require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
		assert.Equal(t, common.QuotaFromFloat((float64(max(1000, common.PreConsumedQuota))*tc.expectedInput+20*tc.expectedOutput)*2), info.PriceData.QuotaToPreConsume, tc.name)
	}
	info := &relaycommon.RelayInfo{OriginModelName: "gemini-2.5-flash", Request: &dto.EmbeddingRequest{Input: "text"}, PriceData: hosttypes.PriceData{ModelRatio: 0.01, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}}
	require.NoError(t, ApplyPrepaidBudget(info, 1000, &types.TokenCountMeta{}))
	expected := float64(max(1000, common.PreConsumedQuota)) * operation_setting.GetGeminiInputAudioPricePerMillionTokens(info.OriginModelName) / 1_000_000 * common.QuotaPerUnit
	assert.Equal(t, common.QuotaFromFloat(math.Ceil(expected)), info.PriceData.QuotaToPreConsume)
}

func TestPrepaidAlternateGenerationLimits(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, Prepaid: &relaycommon.PrepaidBudget{PromptTokens: 1000, MaxTokens: 10, Candidates: 1}}
	for _, field := range []string{
		`"max_tokens_to_sample":8000`, `"MAX_TOKENS_TO_SAMPLE":10`, `"maxTokensToSample":1000`,
		`"max_new_tokens":900`, `"maxOutputTokens":100`, `"options":{"num_predict":20}`,
		`"max_gen_len":900`, `"generationConfig":{"max_tokens":500}`, `"num_return_sequences":10`,
	} {
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(`{"max_tokens":10,` + field + `}`))
		require.NoError(t, err)
		require.NotNil(t, ValidatePrepaidBody(info, body), field)
		require.NoError(t, cleanup.Close())
	}
}

func TestPrepaidResponsesCompaction(t *testing.T) {
	for _, previous := range []string{"", "resp_1"} {
		req := &dto.OpenAIResponsesCompactionRequest{Model: "compact", PreviousResponseID: previous}
		info := &relaycommon.RelayInfo{Request: req, RelayMode: relayconstant.RelayModeResponsesCompact}
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.ModelRatio = 1
		require.Error(t, ApplyPrepaidBudget(info, 100, req.GetTokenCountMeta()))
		assert.Nil(t, info.Prepaid)
		info.PriceData.ModelRatio = 0
		require.NoError(t, ApplyPrepaidBudget(info, 100, req.GetTokenCountMeta()))
		assert.Nil(t, info.Prepaid)
		info.PriceData.UsePrice = true
		info.PriceData.ModelPrice = 1
		require.NoError(t, ApplyPrepaidBudget(info, 100, req.GetTokenCountMeta()))
		assert.Positive(t, info.PriceData.QuotaToPreConsume)
	}
}

func TestPrepaidNativeGenerationCaps(t *testing.T) {
	for _, tc := range []struct {
		channel     int
		model, body string
	}{
		{constant.ChannelTypeOllama, "local", `{"options":{"temperature":0.3,"num_predict":10}}`},
		{constant.ChannelTypeAws, "amazon.nova-lite-v1:0", `{"inferenceConfig":{"maxTokens":10,"topP":0.5}}`},
		{constant.ChannelTypeBaidu, "ernie", `{"max_output_tokens":10}`},
	} {
		t.Run(tc.model, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: tc.channel, UpstreamModelName: tc.model},
				Prepaid: &relaycommon.PrepaidBudget{PromptTokens: 1000, MaxTokens: 10, Candidates: 1},
			}
			body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(tc.body))
			require.NoError(t, err)
			defer cleanup.Close()
			require.Nil(t, ValidatePrepaidBody(info, body))
			info.Prepaid.Candidates = 2
			require.NotNil(t, ValidatePrepaidBody(info, body))
			info.Prepaid.Candidates = 1
			for _, raw := range []string{
				`{}`, `{"max_tokens":10}`,
				strings.Replace(tc.body, ":10", ":11", 1),
				strings.Replace(tc.body, ":10", `:"10"`, 1),
				strings.Replace(tc.body, ":10", ":10.5", 1),
				strings.TrimSuffix(tc.body, "}") + `,"max_tokens":10}`,
				strings.TrimSuffix(tc.body, "}") + `,"generationConfig":{"maxOutputTokens":10}}`,
				strings.TrimSuffix(tc.body, "}") + `,"n":2}`,
			} {
				changed, closer, err := relaycommon.NewOutboundJSONBody([]byte(raw))
				require.NoError(t, err)
				assert.NotNil(t, ValidatePrepaidBody(info, changed), raw)
				require.NoError(t, closer.Close())
			}
			info.ChannelType = constant.ChannelTypeOpenAI
			require.NotNil(t, ValidatePrepaidBody(info, body), "native cap must not enable a generic OpenAI body")
		})
	}
}

func TestPrepaidRejectsAmbiguousOrUnsupportedNativeCaps(t *testing.T) {
	for _, tc := range []struct {
		channel     int
		model, body string
	}{
		{constant.ChannelTypeOllama, "local", `{"options":{"num_predict":50,"num_predict":10}}`},
		{constant.ChannelTypeOllama, "local", `{"options":{"num_predict":10,"numPredict":50}}`},
		{constant.ChannelTypeOllama, "local", `{"options":{"num_predict":10},"options":{"num_predict":50}}`},
		{constant.ChannelTypeAws, "nova-lite-v1:0", `{"inferenceConfig":{"maxTokens":10,"max_new_tokens":500}}`},
		{constant.ChannelTypeAws, "nova-lite-v1:0", `{"inference_config":{"maxTokens":10}}`},
		{constant.ChannelTypeAws, "claude", `{"inferenceConfig":{"maxTokens":10}}`},
		{constant.ChannelTypeBaiduV2, "ernie", `{"max_output_tokens":10}`},
		{constant.ChannelTypeCoze, "bot", `{"max_tokens":10}`},
		{constant.ChannelTypeDify, "bot", `{"max_tokens":10}`},
		{constant.ChannelTypeCodex, "codex", `{"max_output_tokens":10}`},
	} {
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: tc.channel, UpstreamModelName: tc.model},
			Prepaid: &relaycommon.PrepaidBudget{PromptTokens: 1000, MaxTokens: 10, Candidates: 1},
		}
		if tc.channel == constant.ChannelTypeCodex {
			info.RelayFormat = types.RelayFormatOpenAIResponses
		}
		body, cleanup, err := relaycommon.NewOutboundJSONBody([]byte(tc.body))
		require.NoError(t, err)
		assert.NotNil(t, ValidatePrepaidBody(info, body), tc.body)
		require.NoError(t, cleanup.Close())
	}
}
