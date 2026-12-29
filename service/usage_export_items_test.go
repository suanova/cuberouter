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
	"encoding/base64"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exportLinesByType(t *testing.T, lines []usageExportLine) map[string]usageExportLine {
	t.Helper()
	byType := make(map[string]usageExportLine, len(lines))
	for _, line := range lines {
		_, exists := byType[line.Type]
		require.False(t, exists, "duplicate line type %s", line.Type)
		byType[line.Type] = line
	}
	return byType
}

func encodeTestExpr(expr string) string {
	return base64.StdEncoding.EncodeToString([]byte(expr))
}

func TestBuildTokenExportLinesRatioModel(t *testing.T) {
	log := model.UsageExportLogRow{
		PromptTokens:     1000,
		CompletionTokens: 200,
		CacheTokens:      400,
		Other:            `{"model_ratio":1,"completion_ratio":5,"cache_ratio":0.1}`,
	}
	lines, requestBilled := buildTokenExportLines(log)
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	require.Len(t, byType, 3)
	assert.Equal(t, 600.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 600.0, byType[usageItemInputToken].Weight, 1e-9)
	assert.Equal(t, 400.0, byType[usageItemCacheRead].Quantity)
	assert.InDelta(t, 40.0, byType[usageItemCacheRead].Weight, 1e-9)
	assert.Equal(t, 200.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 1000.0, byType[usageItemOutputToken].Weight, 1e-9)
}

func TestBuildTokenExportLinesClaudeCacheCreationSplit(t *testing.T) {
	log := model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 50,
		CacheTokens:      200,
		Other: `{"claude":true,"usage_semantic":"anthropic","model_ratio":1,"completion_ratio":5,` +
			`"cache_ratio":0.1,"cache_creation_tokens":70,"cache_creation_tokens_5m":30,` +
			`"cache_creation_tokens_1h":40,"cache_creation_ratio":2,"cache_creation_ratio_5m":2,` +
			`"cache_creation_ratio_1h":4}`,
	}
	lines, requestBilled := buildTokenExportLines(log)
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	require.Len(t, byType, 5)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 200.0, byType[usageItemCacheRead].Quantity)
	assert.InDelta(t, 20.0, byType[usageItemCacheRead].Weight, 1e-9)
	assert.Equal(t, 30.0, byType[usageItemCacheCreation5m].Quantity)
	assert.InDelta(t, 60.0, byType[usageItemCacheCreation5m].Weight, 1e-9)
	assert.Equal(t, 40.0, byType[usageItemCacheCreation1h].Quantity)
	assert.InDelta(t, 160.0, byType[usageItemCacheCreation1h].Weight, 1e-9)
	assert.Equal(t, 50.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 250.0, byType[usageItemOutputToken].Weight, 1e-9)
}

func TestBuildTokenExportLinesTieredExprUsesLogClock(t *testing.T) {
	expr := `hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 21 ? tier("peak", p * 6 + c * 10) : tier("offpeak", p * 2 + c * 20)`
	other := `{"billing_mode":"tiered_expr","expr_b64":"` + encodeTestExpr(expr) + `","usage_semantic":"openai"}`
	shanghai := time.FixedZone("CST", 8*3600)
	dayTS := time.Date(2026, 11, 19, 10, 0, 0, 0, shanghai).Unix()
	nightTS := time.Date(2026, 11, 19, 22, 0, 0, 0, shanghai).Unix()

	dayLines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		CreatedAt: dayTS, PromptTokens: 1000, CompletionTokens: 500, Other: other,
	})
	require.False(t, requestBilled)
	day := exportLinesByType(t, dayLines)
	require.Len(t, day, 2)
	assert.Equal(t, 1000.0, day[usageItemInputToken].Quantity)
	assert.Equal(t, 500.0, day[usageItemOutputToken].Quantity)
	assert.InDelta(t, 6000.0, day[usageItemInputToken].Weight, 1e-6)
	assert.InDelta(t, 5000.0, day[usageItemOutputToken].Weight, 1e-6)

	nightLines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		CreatedAt: nightTS, PromptTokens: 1000, CompletionTokens: 500, Other: other,
	})
	require.False(t, requestBilled)
	night := exportLinesByType(t, nightLines)
	assert.InDelta(t, 2000.0, night[usageItemInputToken].Weight, 1e-6)
	assert.InDelta(t, 10000.0, night[usageItemOutputToken].Weight, 1e-6)
}

func TestBuildTokenExportLinesTieredExprCacheNormalization(t *testing.T) {
	expr := `tier("base", p * 3 + c * 15 + cr * 0.3 + cc * 3.75)`
	other := `{"billing_mode":"tiered_expr","expr_b64":"` + encodeTestExpr(expr) + `","usage_semantic":"openai","cache_creation_tokens":100}`
	lines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens:     1000,
		CompletionTokens: 500,
		CacheTokens:      200,
		Other:            other,
	})
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	require.Len(t, byType, 4)
	assert.Equal(t, 700.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 2100.0, byType[usageItemInputToken].Weight, 1e-6)
	assert.Equal(t, 200.0, byType[usageItemCacheRead].Quantity)
	assert.InDelta(t, 60.0, byType[usageItemCacheRead].Weight, 1e-6)
	assert.Equal(t, 100.0, byType[usageItemCacheCreation].Quantity)
	assert.InDelta(t, 375.0, byType[usageItemCacheCreation].Weight, 1e-6)
	assert.Equal(t, 500.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 7500.0, byType[usageItemOutputToken].Weight, 1e-6)
}

func TestBuildTokenExportLinesImageTokensAndFallback(t *testing.T) {
	imageLines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens: 1000,
		Other:        `{"model_ratio":1,"image_output":50,"image_ratio":2}`,
	})
	require.False(t, requestBilled)
	byType := exportLinesByType(t, imageLines)
	assert.Equal(t, 950.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 50.0, byType[usageItemImageInput].Quantity)
	assert.InDelta(t, 100.0, byType[usageItemImageInput].Weight, 1e-9)

	legacyLines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 40,
	})
	require.False(t, requestBilled)
	legacy := exportLinesByType(t, legacyLines)
	require.Len(t, legacy, 2)
	assert.Equal(t, 100.0, legacy[usageItemInputToken].Quantity)
	assert.Equal(t, 100.0, legacy[usageItemInputToken].Weight)
	assert.Equal(t, 40.0, legacy[usageItemOutputToken].Quantity)
	assert.Equal(t, 40.0, legacy[usageItemOutputToken].Weight)

	requestLines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens: 120,
		Other:        `{"model_price":0.04}`,
	})
	require.True(t, requestBilled)
	assert.Empty(t, requestLines)
}

func TestBuildTokenExportLinesClaudePreservesUnclassifiedCacheRemainder(t *testing.T) {
	log := model.UsageExportLogRow{
		PromptTokens: 100,
		Other: `{"claude":true,"usage_semantic":"anthropic","model_ratio":1,"completion_ratio":5,` +
			`"cache_creation_tokens":70,"cache_creation_tokens_5m":30,` +
			`"cache_creation_ratio":3,"cache_creation_ratio_5m":2}`,
	}
	lines, requestBilled := buildTokenExportLines(log)
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 30.0, byType[usageItemCacheCreation5m].Quantity)
	assert.InDelta(t, 60.0, byType[usageItemCacheCreation5m].Weight, 1e-9)
	assert.Equal(t, 40.0, byType[usageItemCacheCreation].Quantity)
	assert.InDelta(t, 120.0, byType[usageItemCacheCreation].Weight, 1e-9)
}

func TestBuildTokenExportLinesTieredClaudePreservesUnclassifiedCacheRemainder(t *testing.T) {
	expr := `tier("base", p * 3 + c * 15 + cc * 3.75 + cc1h * 6)`
	other := `{"claude":true,"usage_semantic":"anthropic","billing_mode":"tiered_expr","expr_b64":"` + encodeTestExpr(expr) + `",` +
		`"cache_creation_tokens":70,"cache_creation_tokens_5m":30}`
	lines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 10,
		Other:            other,
	})
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	assert.Equal(t, 30.0, byType[usageItemCacheCreation5m].Quantity)
	assert.InDelta(t, 112.5, byType[usageItemCacheCreation5m].Weight, 1e-6)
	assert.Equal(t, 40.0, byType[usageItemCacheCreation].Quantity)
	assert.InDelta(t, 0.0, byType[usageItemCacheCreation].Weight, 1e-6)
}

func TestBuildTokenExportLinesRatioModelAudioQuantitiesAndWeights(t *testing.T) {
	audioLog := model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 50,
		Other: `{"model_ratio":1,"completion_ratio":2,"audio_ratio":10,"audio_completion_ratio":4,` +
			`"audio_input":40,"audio_output":20,"text_input":60,"text_output":30}`,
	}
	lines, requestBilled := buildTokenExportLines(audioLog)
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	require.Len(t, byType, 4)
	assert.Equal(t, 60.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 60.0, byType[usageItemInputToken].Weight, 1e-9)
	assert.Equal(t, 30.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 60.0, byType[usageItemOutputToken].Weight, 1e-9)
	assert.Equal(t, 40.0, byType[usageItemAudioInput].Quantity)
	assert.InDelta(t, 400.0, byType[usageItemAudioInput].Weight, 1e-9)
	assert.Equal(t, 20.0, byType[usageItemAudioOutput].Quantity)
	assert.InDelta(t, 800.0, byType[usageItemAudioOutput].Weight, 1e-9)

	geminiLog := model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 50,
		Other: `{"model_ratio":1,"completion_ratio":2,"audio_input_price":2,` +
			`"audio_input_token_count":40}`,
	}
	geminiLines, requestBilled := buildTokenExportLines(geminiLog)
	require.False(t, requestBilled)
	gemini := exportLinesByType(t, geminiLines)
	assert.Equal(t, 60.0, gemini[usageItemInputToken].Quantity)
	assert.InDelta(t, 60.0, gemini[usageItemInputToken].Weight, 1e-9)
	assert.Equal(t, 50.0, gemini[usageItemOutputToken].Quantity)
	assert.InDelta(t, 100.0, gemini[usageItemOutputToken].Weight, 1e-9)
	assert.Equal(t, 40.0, gemini[usageItemAudioInput].Quantity)
	assert.InDelta(t, 40.0, gemini[usageItemAudioInput].Weight, 1e-9)
}

func TestBuildTokenExportLinesTieredImageOutputRequiresReliableBreakdown(t *testing.T) {
	expr := `tier("base", p * 1 + c * 2 + img_o * 10)`
	otherWithoutBreakdown := `{"billing_mode":"tiered_expr","expr_b64":"` + encodeTestExpr(expr) + `","usage_semantic":"openai"}`
	lines, requestBilled := buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 50,
		Other:            otherWithoutBreakdown,
	})
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	_, hasImageOutput := byType[usageItemImageOutput]
	assert.False(t, hasImageOutput)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 100.0, byType[usageItemInputToken].Weight, 1e-6)
	assert.Equal(t, 50.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 100.0, byType[usageItemOutputToken].Weight, 1e-6)

	otherWithBreakdown := `{"billing_mode":"tiered_expr","expr_b64":"` + encodeTestExpr(expr) + `","usage_semantic":"openai","text_output":20}`
	lines, requestBilled = buildTokenExportLines(model.UsageExportLogRow{
		PromptTokens:     100,
		CompletionTokens: 50,
		Other:            otherWithBreakdown,
	})
	require.False(t, requestBilled)
	byType = exportLinesByType(t, lines)
	require.Len(t, byType, 3)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 100.0, byType[usageItemInputToken].Weight, 1e-6)
	assert.Equal(t, 20.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 40.0, byType[usageItemOutputToken].Weight, 1e-6)
	assert.Equal(t, 30.0, byType[usageItemImageOutput].Quantity)
	assert.InDelta(t, 300.0, byType[usageItemImageOutput].Weight, 1e-6)
}

func TestBuildTokenExportLinesLegacyClaudeDerivedKeepsTextPromptAndSplitCreation(t *testing.T) {
	log := model.UsageExportLogRow{
		PromptTokens:     62,
		CompletionTokens: 95,
		CacheTokens:      3544,
		Other: `{"model_ratio":1,"completion_ratio":5,"cache_ratio":0.1,` +
			`"cache_write_tokens":586,"cache_creation_tokens_5m":586,"cache_creation_ratio_5m":1.25}`,
	}
	lines, requestBilled := buildTokenExportLines(log)
	require.False(t, requestBilled)
	byType := exportLinesByType(t, lines)
	require.Len(t, byType, 4)
	assert.Equal(t, 62.0, byType[usageItemInputToken].Quantity)
	assert.InDelta(t, 62.0, byType[usageItemInputToken].Weight, 1e-9)
	assert.Equal(t, 3544.0, byType[usageItemCacheRead].Quantity)
	assert.InDelta(t, 354.4, byType[usageItemCacheRead].Weight, 1e-9)
	assert.Equal(t, 586.0, byType[usageItemCacheCreation5m].Quantity)
	assert.InDelta(t, 732.5, byType[usageItemCacheCreation5m].Weight, 1e-9)
	assert.Equal(t, 95.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 475.0, byType[usageItemOutputToken].Weight, 1e-9)
}

func TestIsSettleFailedLog(t *testing.T) {
	assert.True(t, isSettleFailedLog(`{"settle_failed":true}`))
	assert.False(t, isSettleFailedLog(`{"settle_failed":false}`))
	assert.False(t, isSettleFailedLog(``))
	assert.False(t, isSettleFailedLog(`not-json`))
}

func TestAllocateUsageLineQuotasKeepsExactSums(t *testing.T) {
	lines := []usageExportLine{
		{Type: usageItemInputToken, Quantity: 10, Weight: 1},
		{Type: usageItemCacheRead, Quantity: 20, Weight: 1},
		{Type: usageItemOutputToken, Quantity: 30, Weight: 1},
	}
	allocated := allocateUsageLineQuotas(decimal.NewFromInt(100), decimal.NewFromInt(77), lines)
	require.Len(t, allocated, 3)
	sumOriginal := decimal.Zero
	sumQuota := decimal.Zero
	for _, line := range allocated {
		sumOriginal = sumOriginal.Add(line.OriginalQuota)
		sumQuota = sumQuota.Add(line.Quota)
	}
	assert.True(t, sumOriginal.Equal(decimal.NewFromInt(100)), "original sum = %s", sumOriginal)
	assert.True(t, sumQuota.Equal(decimal.NewFromInt(77)), "quota sum = %s", sumQuota)
	assert.Equal(t, 10.0, allocated[0].Quantity)
	assert.Equal(t, 20.0, allocated[1].Quantity)
	assert.Equal(t, 30.0, allocated[2].Quantity)

	zeroWeight := allocateUsageLineQuotas(decimal.NewFromInt(10), decimal.NewFromInt(5), []usageExportLine{
		{Type: usageItemInputToken, Quantity: 3},
		{Type: usageItemOutputToken, Quantity: 1},
	})
	require.Len(t, zeroWeight, 2)
	assert.True(t, zeroWeight[0].OriginalQuota.Add(zeroWeight[1].OriginalQuota).Equal(decimal.NewFromInt(10)))
	assert.True(t, zeroWeight[0].Quota.Equal(decimal.NewFromFloat(3.75)))
	assert.True(t, zeroWeight[1].Quota.Equal(decimal.NewFromFloat(1.25)))
}
