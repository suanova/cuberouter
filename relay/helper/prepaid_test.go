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
	"errors"
	"io"
	"math"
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
