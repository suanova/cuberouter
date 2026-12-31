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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
		{`"tools":[{"function":{"name":"free","parameters":{"type":"object"}}}]`, true},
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
