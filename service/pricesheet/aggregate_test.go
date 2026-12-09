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

package pricesheet

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func f64p(v float64) *float64 { return &v }

func TestNormalizeModelName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Qwen/Qwen3-Coder", "qwen3-coder"},
		{"GPT-4o", "gpt-4o"},
		{"deepseek-ai/DeepSeek-R1", "deepseek-r1"},
		{"plain-model", "plain-model"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, NormalizeModelName(tc.in), tc.in)
	}
}

func starSources(models ...SourceModel) []SourceSnapshot {
	return []SourceSnapshot{{Key: "astraflow", Label: "星图", Models: models}}
}

// starLocal marks a local model as served by a 星图-base channel, which is what
// makes it comparable with the AstraFlow price list.
func starLocal(model LocalModel) LocalModel {
	model.SourceKey = "astraflow"
	model.SourceLabel = "星图"
	return model
}

func tokenSourceModel(input, output float64) SourceModel {
	return SourceModel{
		ModelName:    "Qwen/Qwen3-Coder",
		Manufacturer: "alibaba",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: input, Unit: "token"},
				{ChargeItem: "output", Price: output, Unit: "token"},
			},
		}},
	}
}

func TestBuildQuoteMatchesEqualPrices(t *testing.T) {
	sources := starSources(tokenSourceModel(6, 24))
	rows := BuildQuote(sources, []LocalModel{starLocal(LocalModel{ModelName: "qwen3-coder", Input: 6, Output: 24})}, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, "qwen3-coder", row.ModelName)
	assert.Equal(t, "星图", row.Source)
	assert.Equal(t, "astraflow", row.SourceKey)
	assert.Equal(t, "astraflow|qwen3-coder", row.Key)
	assert.True(t, row.DiscountAllowed)
	assert.Equal(t, StatusOK, row.Status)
	require.NotNil(t, row.PriceIn)
	require.NotNil(t, row.PriceOut)
	assert.Equal(t, 6.0, *row.PriceIn)
	assert.Equal(t, 24.0, *row.PriceOut)
	require.NotNil(t, row.SourceDetail)
	assert.Equal(t, "Qwen/Qwen3-Coder", row.SourceDetail.ModelName)
	require.NotNil(t, row.LocalDetail)
	assert.Equal(t, "qwen3-coder", row.LocalDetail.ModelName)
}

func TestBuildQuoteIgnoresRoundingNoise(t *testing.T) {
	sources := starSources(tokenSourceModel(350, 350))
	local := []LocalModel{starLocal(LocalModel{ModelName: "qwen3-coder", Input: 349.99996, Output: 350})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusOK, rows[0].Status)
}

func TestBuildQuoteFlagsRealMismatch(t *testing.T) {
	sources := starSources(tokenSourceModel(350, 350))
	local := []LocalModel{starLocal(LocalModel{ModelName: "qwen3-coder", Input: 355, Output: 350})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusPriceMismatch, rows[0].Status)
	assert.Contains(t, rows[0].MismatchMsg, "350")
	assert.Contains(t, rows[0].MismatchMsg, "355")
}

func TestBuildQuoteSkipsWhenSourceHasNoTokenPrices(t *testing.T) {
	sources := starSources(SourceModel{
		ModelName: "seedance-video",
		Tiers: []SourceTier{{
			Condition: "720P",
			Rates:     []SourceRate{{ChargeItem: "video_duration", Price: 0.25, Unit: "second"}},
		}},
	})
	local := []LocalModel{starLocal(LocalModel{ModelName: "seedance-video"})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, StatusOK, row.Status)
	assert.Nil(t, row.PriceIn)
	assert.Nil(t, row.PriceOut)
	require.Len(t, row.PriceItems, 1)
	assert.Equal(t, "视频生成时长", row.PriceItems[0].Label)
	assert.Equal(t, 0.25, row.PriceItems[0].Price)
	assert.Equal(t, "秒", row.PriceItems[0].Unit)
}

func TestBuildQuoteSkipsWhenLocalHasNoTokenPrices(t *testing.T) {
	sources := starSources(tokenSourceModel(6, 24))
	local := []LocalModel{starLocal(LocalModel{
		ModelName:  "qwen3-coder",
		UnitPrices: []UnitPriceItem{{Label: "按次", Price: 5, Unit: "次"}},
	})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusOK, rows[0].Status)
	require.NotNil(t, rows[0].PriceIn)
	assert.Equal(t, 6.0, *rows[0].PriceIn)
}

func TestBuildQuoteLeavesLocalOnlyRowsWithoutPurchaseSource(t *testing.T) {
	local := []LocalModel{
		{ModelName: "glm-5-a", Input: 1, Output: 2},
		{ModelName: "gpt-5.6-luna", Input: 1, Output: 2},
	}

	rows := BuildQuote(nil, local, nil)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Empty(t, row.Source, row.ModelName)
		assert.Equal(t, StatusOK, row.Status)
	}
}

func TestBuildQuoteUsesLocalUnitPricesForLocalOnly(t *testing.T) {
	local := []LocalModel{{
		ModelName:  "wan-video-z",
		UnitPrices: []UnitPriceItem{{Label: "按次", Price: 5, Unit: "次"}},
	}}

	rows := BuildQuote(nil, local, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, StatusOK, row.Status)
	assert.Nil(t, row.PriceIn)
	assert.Nil(t, row.PriceOut)
	require.Len(t, row.PriceItems, 1)
	assert.Equal(t, PriceItem{Label: "按次", Price: 5, Unit: "次"}, row.PriceItems[0])
}

func TestBuildQuoteMarksSourceOnly(t *testing.T) {
	sources := starSources(SourceModel{
		ModelName: "star-only",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 1, Unit: "token"},
				{ChargeItem: "output", Price: 2, Unit: "token"},
			},
		}},
	})

	rows := BuildQuote(sources, nil, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, "star-only", row.ModelName)
	assert.Equal(t, "星图", row.Source)
	assert.Equal(t, StatusNotInLocal, row.Status)
	require.NotNil(t, row.PriceIn)
	assert.Equal(t, 1.0, *row.PriceIn)
	assert.Nil(t, row.LocalDetail)
}

func TestApplyDiscountRecomputesAndClears(t *testing.T) {
	tokenRow := Row{DiscountAllowed: true, PriceIn: f64p(6), PriceOut: f64p(24)}
	discount := 0.9
	tokenRow.ApplyDiscount(&discount)
	require.NotNil(t, tokenRow.Discount)
	require.NotNil(t, tokenRow.DiscountedIn)
	require.NotNil(t, tokenRow.DiscountedOut)
	assert.InDelta(t, 5.4, *tokenRow.DiscountedIn, 1e-9)
	assert.InDelta(t, 21.6, *tokenRow.DiscountedOut, 1e-9)

	tokenRow.ApplyDiscount(nil)
	assert.Nil(t, tokenRow.Discount)
	assert.Nil(t, tokenRow.DiscountedIn)
	assert.Nil(t, tokenRow.DiscountedOut)

	unitRow := Row{DiscountAllowed: true, PriceItems: []PriceItem{
		{Label: "视频生成时长", Price: 0.25, Unit: "秒"},
		{Label: "视频输出", Price: 8, Unit: "秒"},
	}}
	unitRow.ApplyDiscount(&discount)
	require.Len(t, unitRow.DealItems, 2)
	assert.InDelta(t, 0.225, unitRow.DealItems[0].Price, 1e-9)
	assert.InDelta(t, 7.2, unitRow.DealItems[1].Price, 1e-9)

	unitRow.ApplyDiscount(nil)
	assert.Nil(t, unitRow.Discount)
	assert.Empty(t, unitRow.DealItems)
}

func TestApplyDiscountIgnoresRowsWithoutSourcePrices(t *testing.T) {
	row := Row{PriceIn: f64p(6), PriceOut: f64p(24)}
	discount := 0.9

	row.ApplyDiscount(&discount)

	assert.Nil(t, row.Discount)
	assert.Nil(t, row.DiscountedIn)
	assert.Nil(t, row.DiscountedOut)
}

func TestBuildQuoteSourceDetailHasNonNullTiers(t *testing.T) {
	sources := starSources(SourceModel{ModelName: "no-tiers"})

	rows := BuildQuote(sources, nil, nil)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].SourceDetail)
	assert.NotNil(t, rows[0].SourceDetail.Tiers)
	assert.Empty(t, rows[0].SourceDetail.Tiers)
}

func TestUnitTextMapsUpstreamUnits(t *testing.T) {
	cases := map[string]string{
		"Million Tokens": "",
		"百万 Token":       "",
		"百万token":        "",
		"Second":         "秒",
		"秒":              "秒",
		"Minute":         "分钟",
		"分钟":             "分钟",
		"Hour":           "小时",
		"小时":             "小时",
		"Time":           "次",
		"次":              "次",
		"Image":          "张",
		"张":              "张",
		"Character":      "字符",
		"字符":             "字符",
		"Page":           "页",
		"页":              "页",
		"Million Pixels": "百万像素",
		"百万像素":           "百万像素",
		"":               "",
	}
	for unit, want := range cases {
		assert.Equal(t, want, UnitText(unit), unit)
	}
}

func TestChargeItemLabelMapsUpstreamItems(t *testing.T) {
	cases := map[string]string{
		"request_count":          "请求次数",
		"audio_count":            "音频数量",
		"image_count":            "图片数量",
		"web_search_count":       "联网搜索",
		"web_fetch_count":        "网页抓取",
		"cache_write_tokens":     "缓存写入",
		"cache_write_12h_tokens": "缓存写入（12h）",
		"output_text_tokens":     "输出",
		"unknown_item":           "unknown_item",
	}
	for item, want := range cases {
		assert.Equal(t, want, ChargeItemLabel(item), item)
	}
}

func TestBuildQuoteMatchesOnlyWithinTheSameSource(t *testing.T) {
	sources := starSources(SourceModel{
		ModelName: "shared",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 1, Unit: "token"},
				{ChargeItem: "output", Price: 2, Unit: "token"},
			},
		}},
	})
	local := []LocalModel{
		{ModelName: "shared", Input: 9, Output: 9},
		starLocal(LocalModel{ModelName: "star-model", Input: 1, Output: 2}),
	}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 3)
	byKey := make(map[string]Row, len(rows))
	for _, row := range rows {
		byKey[row.Key] = row
	}

	localRow, ok := byKey["local|shared"]
	require.True(t, ok)
	assert.Empty(t, localRow.Source)
	assert.Equal(t, StatusOK, localRow.Status)

	sourceOnly, ok := byKey["astraflow|shared"]
	require.True(t, ok)
	assert.Equal(t, "星图", sourceOnly.Source)
	assert.Equal(t, StatusNotInLocal, sourceOnly.Status)

	matched, ok := byKey["astraflow|star-model"]
	require.True(t, ok)
	assert.Equal(t, StatusOK, matched.Status)
}

func TestBuildQuoteAppliesDiscountsOnlyToSourcePriceRows(t *testing.T) {
	sources := starSources(
		tokenSourceModel(10, 20),
		SourceModel{ModelName: "star-only", Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 3, Unit: "token"},
				{ChargeItem: "output", Price: 4, Unit: "token"},
			},
		}}},
	)
	local := []LocalModel{
		starLocal(LocalModel{ModelName: "qwen3-coder", Input: 10, Output: 20}),
		{ModelName: "local-only", Input: 5, Output: 6},
		starLocal(LocalModel{ModelName: "star-but-not-listed", Input: 3, Output: 4}),
	}
	discounts := map[string]map[string]float64{"astraflow": {
		"qwen3-coder":         0.5,
		"star-only":           0.5,
		"local-only":          0.5,
		"star-but-not-listed": 0.5,
	}}

	rows := BuildQuote(sources, local, discounts)
	require.Len(t, rows, 4)
	byKey := make(map[string]Row, len(rows))
	for _, row := range rows {
		byKey[row.Key] = row
	}

	matched := byKey["astraflow|qwen3-coder"]
	require.NotNil(t, matched.Discount)
	assert.InDelta(t, 0.5, *matched.Discount, 1e-9)

	sourceOnly := byKey["astraflow|star-only"]
	require.NotNil(t, sourceOnly.Discount)
	assert.InDelta(t, 0.5, *sourceOnly.Discount, 1e-9)

	localOnly := byKey["local|local-only"]
	assert.Nil(t, localOnly.Discount)
	assert.False(t, localOnly.DiscountAllowed)

	starUnlisted := byKey["astraflow|star-but-not-listed"]
	assert.Equal(t, "星图", starUnlisted.Source)
	assert.Nil(t, starUnlisted.Discount)
	assert.False(t, starUnlisted.DiscountAllowed)
}

func TestBuildQuoteComparesFreeTokenPrices(t *testing.T) {
	sources := starSources(tokenSourceModel(1, 2))
	local := []LocalModel{starLocal(LocalModel{
		ModelName:   "qwen3-coder",
		TokenPriced: true,
		Input:       0,
		Output:      0,
	})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusPriceMismatch, rows[0].Status)
}

func TestBuildQuoteComparesInputTextTokensAlias(t *testing.T) {
	sources := starSources(SourceModel{
		ModelName: "m",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input_text_tokens", Price: 6, Unit: "token"},
				{ChargeItem: "output_text_tokens", Price: 24, Unit: "token"},
			},
		}},
	})
	local := []LocalModel{starLocal(LocalModel{ModelName: "m", Input: 7, Output: 24})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusPriceMismatch, rows[0].Status)
}

func TestBuildQuoteIgnoresRelativeRoundingOnLargePrices(t *testing.T) {
	sources := starSources(tokenSourceModel(200, 0))
	local := []LocalModel{starLocal(LocalModel{ModelName: "qwen3-coder", Input: 200.00029, Output: 0})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusOK, rows[0].Status)
}

func TestBuildQuoteSkipsPerCharacterInputPrices(t *testing.T) {
	sources := starSources(SourceModel{
		ModelName: "speech",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 0.00035, Unit: "Character"},
				{ChargeItem: "output_text_tokens", Price: 0, Unit: "Million Tokens"},
			},
		}},
	})
	local := []LocalModel{starLocal(LocalModel{ModelName: "speech", Input: 349.99996, Output: 0})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, StatusOK, row.Status)
	assert.Nil(t, row.PriceIn)
	require.Len(t, row.PriceItems, 1)
	assert.Equal(t, "输入", row.PriceItems[0].Label)
	assert.Equal(t, 0.00035, row.PriceItems[0].Price)
	assert.Equal(t, "字符", row.PriceItems[0].Unit)
}

func TestBuildQuoteSkipsPerPixelInputPrices(t *testing.T) {
	// 百万像素 is a per-pixel unit; it must not be read as a token price even
	// though it contains 百万.
	sources := starSources(SourceModel{
		ModelName: "seedream",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 0.5, Unit: "百万像素"},
				{ChargeItem: "output", Price: 2, Unit: "Million Pixels"},
			},
		}},
	})
	local := []LocalModel{starLocal(LocalModel{ModelName: "seedream", Input: 7, Output: 14})}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, StatusOK, row.Status)
	assert.Nil(t, row.PriceIn)
	assert.Nil(t, row.PriceOut)
	require.Len(t, row.PriceItems, 2)
	assert.Equal(t, PriceItem{Label: "输入", Price: 0.5, Unit: "百万像素"}, row.PriceItems[0])
	assert.Equal(t, PriceItem{Label: "输出", Price: 2, Unit: "百万像素"}, row.PriceItems[1])
}
