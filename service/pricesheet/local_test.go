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
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBusinessDateUsesUTCPlus8(t *testing.T) {
	assert.Equal(t, "2026-12-01", BusinessDate(time.Date(2026, 12, 1, 15, 59, 59, 0, time.UTC)))
	assert.Equal(t, "2026-12-02", BusinessDate(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)))
}

func TestBuildLocalModelsUsesBillingExprFirst(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "m",
		BillingExpr: `tier("base", p * 1 + c * 3)`,
		ModelRatio:  1.25,
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.InDelta(t, 7.3, models[0].Input, 1e-9)
	assert.InDelta(t, 21.9, models[0].Output, 1e-9)
}

func TestBuildLocalModelsSamplesTokenLanes(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "m",
		BillingExpr: `tier("base", p * 2 + c * 4 + cr * 0.5)`,
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.InDelta(t, 14.6, models[0].Input, 1e-9)
	assert.InDelta(t, 29.2, models[0].Output, 1e-9)
	assert.InDelta(t, 3.65, models[0].CacheRead, 1e-9)
}

func TestBuildLocalModelsExtractsTaskUnitPrices(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "kling",
		BillingExpr: `tier("base", u("seconds") * 0.4)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"seconds": {Type: "number", Unit: "second"},
		},
	}}, nil, 7.3)

	require.Len(t, models, 1)
	require.Len(t, models[0].UnitPrices, 1)
	assert.Equal(t, "seconds", models[0].UnitPrices[0].Label)
	assert.InDelta(t, 2.92, models[0].UnitPrices[0].Price, 1e-9)
	assert.Equal(t, "秒", models[0].UnitPrices[0].Unit)
}

func TestBuildLocalModelsTaskEnumsAndConstant(t *testing.T) {
	enumModels := BuildLocalModels([]model.Pricing{{
		ModelName: "kling",
		BillingExpr: `u("resolution") == "1080p" ? tier("pro", u("seconds") * 0.8) : ` +
			`tier("std", u("seconds") * 0.4)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"seconds":    {Type: "number", Unit: "second"},
			"resolution": {Type: "string", Enum: []string{"720p", "1080p"}},
		},
	}}, nil, 7.3)

	require.Len(t, enumModels, 1)
	require.Len(t, enumModels[0].UnitPrices, 2)
	byLabel := map[string]float64{}
	for _, item := range enumModels[0].UnitPrices {
		byLabel[item.Label] = item.Price
	}
	assert.InDelta(t, 2.92, byLabel["seconds - 720p"], 1e-9)
	assert.InDelta(t, 5.84, byLabel["seconds - 1080p"], 1e-9)

	constantModels := BuildLocalModels([]model.Pricing{{
		ModelName:   "kling",
		BillingExpr: `tier("base", u("units") * 2 + 1)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"units": {Type: "number", Unit: "count"},
		},
	}}, nil, 7.3)

	require.Len(t, constantModels, 1)
	require.Len(t, constantModels[0].UnitPrices, 2)
	byLabel = map[string]float64{}
	for _, item := range constantModels[0].UnitPrices {
		byLabel[item.Label] = item.Price
	}
	assert.InDelta(t, 7.3, byLabel["固定费用"], 1e-9)
	assert.InDelta(t, 14.6, byLabel["units"], 1e-9)
}

func TestBuildLocalModelsPerRequestAndTables(t *testing.T) {
	perRequest := BuildLocalModels([]model.Pricing{{
		ModelName:  "mj",
		QuotaType:  1,
		ModelPrice: 2,
	}}, nil, 7.3)
	require.Len(t, perRequest, 1)
	require.Len(t, perRequest[0].UnitPrices, 1)
	assert.Equal(t, UnitPriceItem{Label: "按次", Price: 14.6, Unit: "次"}, perRequest[0].UnitPrices[0])

	video := BuildLocalModels([]model.Pricing{{
		ModelName: "video",
		VideoPrices: &ratio_setting.VideoPriceTable{Rows: []ratio_setting.VideoPriceRow{
			{Resolution: "720P", NormalPrice: 0.2, OffPeakPrice: 0.1},
		}},
	}}, nil, 7.3)
	require.Len(t, video, 1)
	require.Len(t, video[0].UnitPrices, 1)
	assert.Equal(t, "视频生成 - 720P", video[0].UnitPrices[0].Label)
	assert.InDelta(t, 1.46, video[0].UnitPrices[0].Price, 1e-9)
	assert.Equal(t, "秒", video[0].UnitPrices[0].Unit)
	require.Len(t, video[0].VideoPrices, 1)
	assert.InDelta(t, 0.73, video[0].VideoPrices[0].OffPeak, 1e-9)

	image := BuildLocalModels([]model.Pricing{{
		ModelName: "img",
		ImagePrices: &ratio_setting.ImagePriceTable{Rows: []ratio_setting.ImagePriceRow{
			{Tier: "standard", Price: 0.1},
		}},
	}}, nil, 7.3)
	require.Len(t, image, 1)
	require.Len(t, image[0].UnitPrices, 1)
	assert.Equal(t, "图片 - standard", image[0].UnitPrices[0].Label)
	assert.InDelta(t, 0.73, image[0].UnitPrices[0].Price, 1e-9)
	assert.Equal(t, "张", image[0].UnitPrices[0].Unit)
}

func TestBuildLocalModelsSkipsPlaceholderRatio(t *testing.T) {
	// 不能 t.Parallel()：InitRatioSettings 写全局 ratio map（AddAll 幂等，
	// 与 service/channel_csv_import_test.go 的既有用法一致）。
	ratio_setting.InitRatioSettings()

	models := BuildLocalModels([]model.Pricing{
		{ModelName: "unregistered-xyz", ModelRatio: 37.5},
		{ModelName: "gpt-4o", ModelRatio: 1.25, CompletionRatio: 4},
	}, nil, 7.3)

	require.Len(t, models, 1)
	assert.Equal(t, "gpt-4o", models[0].ModelName)
	assert.InDelta(t, 18.25, models[0].Input, 1e-9)
	assert.InDelta(t, 73, models[0].Output, 1e-9)
}

func TestBuildLocalModelsMarksUnresolvedTaskExpr(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "widget",
		BillingExpr: `tier("base", u("x") * 2)`,
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.True(t, models[0].UnresolvedExpr)
	assert.Empty(t, models[0].UnitPrices)
}

func TestBuildLocalModelsTaskInteractionMarksUnresolved(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "widget",
		BillingExpr: `tier("base", u("seconds") * u("units") * 0.4)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"seconds": {Type: "number", Unit: "second"},
			"units":   {Type: "number", Unit: "count"},
		},
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.True(t, models[0].UnresolvedExpr)
	assert.Empty(t, models[0].UnitPrices)
}

func TestBuildLocalModelsQuadraticTaskExprMarksUnresolved(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "widget",
		BillingExpr: `tier("base", u("seconds") * u("seconds") * 0.4)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"seconds": {Type: "number", Unit: "second"},
		},
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.True(t, models[0].UnresolvedExpr)
	assert.Empty(t, models[0].UnitPrices)
}

func TestBuildLocalModelsPiecewiseTaskExprMarksUnresolved(t *testing.T) {
	// The rate changes after 2 seconds, so probing at 0/1/2 sees a constant
	// unit price that does not hold for the whole domain.
	models := BuildLocalModels([]model.Pricing{{
		ModelName:   "widget",
		BillingExpr: `tier("base", u("seconds") > 2 ? u("seconds") * 0.8 : u("seconds") * 0.4)`,
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"seconds": {Type: "number", Unit: "second"},
		},
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.True(t, models[0].UnresolvedExpr)
	assert.Empty(t, models[0].UnitPrices)
}

func TestBuildLocalModelsMarksFreeRatioAsTokenPriced(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:       "gpt-4o",
		ModelRatio:      0,
		CompletionRatio: 1,
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.True(t, models[0].TokenPriced)
	assert.Zero(t, models[0].Input)
	assert.Zero(t, models[0].Output)
}

func TestBuildLocalModelsEmptyPriceTablesFallThrough(t *testing.T) {
	ratio_setting.InitRatioSettings()

	models := BuildLocalModels([]model.Pricing{{
		ModelName:       "gpt-4o",
		ModelRatio:      1.25,
		CompletionRatio: 4,
		ImagePrices:     &ratio_setting.ImagePriceTable{},
		VideoPrices:     &ratio_setting.VideoPriceTable{},
	}}, nil, 7.3)

	require.Len(t, models, 1)
	assert.InDelta(t, 18.25, models[0].Input, 1e-9)
	assert.Empty(t, models[0].UnitPrices)
}

func TestFillRatioPricesSkipsInvalidFactors(t *testing.T) {
	negativeCache := -0.5
	local := LocalModel{}
	fillRatioPrices(&local, model.Pricing{
		ModelRatio:      1,
		CompletionRatio: -2,
		CacheRatio:      &negativeCache,
	}, 7.3)
	assert.InDelta(t, 14.6, local.Input, 1e-9)
	assert.Zero(t, local.Output)
	assert.Zero(t, local.CacheRead)

	invalid := LocalModel{}
	fillRatioPrices(&invalid, model.Pricing{ModelRatio: math.NaN()}, 7.3)
	assert.Zero(t, invalid.Input)
}

func TestBuildLocalModelsAcceptsFreePerRequestPrice(t *testing.T) {
	models := BuildLocalModels([]model.Pricing{{
		ModelName:  "free-per-request",
		QuotaType:  1,
		ModelPrice: 0,
	}}, nil, 7.3)

	require.Len(t, models, 1)
	require.Len(t, models[0].UnitPrices, 1)
	assert.Equal(t, UnitPriceItem{Label: "按次", Price: 0, Unit: "次"}, models[0].UnitPrices[0])
}
