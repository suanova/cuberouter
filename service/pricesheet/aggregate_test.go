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
	local := []LocalModel{{ModelName: "qwen3-coder", Input: 6, Output: 24}}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, "qwen3-coder", row.ModelName)
	assert.Equal(t, "星图", row.Source)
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
	local := []LocalModel{{ModelName: "qwen3-coder", Input: 349.99996, Output: 350}}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusOK, rows[0].Status)
}

func TestBuildQuoteFlagsRealMismatch(t *testing.T) {
	sources := starSources(tokenSourceModel(350, 350))
	local := []LocalModel{{ModelName: "qwen3-coder", Input: 355, Output: 350}}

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
	local := []LocalModel{{ModelName: "seedance-video"}}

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
	local := []LocalModel{{
		ModelName:  "qwen3-coder",
		UnitPrices: []UnitPriceItem{{Label: "按次", Price: 5, Unit: "次"}},
	}}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusOK, rows[0].Status)
	require.NotNil(t, rows[0].PriceIn)
	assert.Equal(t, 6.0, *rows[0].PriceIn)
}

func TestBuildQuoteClassifiesLocalOnlySources(t *testing.T) {
	local := []LocalModel{
		{ModelName: "glm-5-a", Input: 1, Output: 2},
		{ModelName: "kimi-k3-j", Input: 1, Output: 2},
		{ModelName: "mm-m", Input: 1, Output: 2},
		{ModelName: "gpt-5.6-luna", Input: 1, Output: 2},
	}
	want := map[string]string{
		"glm-5-a":      "阿里",
		"kimi-k3-j":    "京东",
		"mm-m":         "蚂蚁",
		"gpt-5.6-luna": "其他",
	}

	rows := BuildQuote(nil, local, nil)
	require.Len(t, rows, 4)
	for _, row := range rows {
		assert.Equal(t, want[row.ModelName], row.Source, row.ModelName)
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
	tokenRow := Row{PriceIn: f64p(6), PriceOut: f64p(24)}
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

	unitRow := Row{PriceItems: []PriceItem{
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
		"Second":         "秒",
		"Minute":         "分钟",
		"Hour":           "小时",
		"Time":           "次",
		"Image":          "张",
		"Character":      "字符",
		"Page":           "页",
		"Million Pixels": "百万像素",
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
	local := []LocalModel{{ModelName: "m", Input: 7, Output: 24}}

	rows := BuildQuote(sources, local, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, StatusPriceMismatch, rows[0].Status)
}

func TestBuildQuoteIgnoresRelativeRoundingOnLargePrices(t *testing.T) {
	sources := starSources(tokenSourceModel(200, 0))
	local := []LocalModel{{ModelName: "qwen3-coder", Input: 200.00029, Output: 0}}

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
	local := []LocalModel{{ModelName: "speech", Input: 349.99996, Output: 0}}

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
