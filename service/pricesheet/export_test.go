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
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestExportQuoteXLSXWritesHeaderAndTokenRow(t *testing.T) {
	row := Row{
		ModelName: "qwen3-coder",
		Source:    "星图",
		SourceDetail: &SourceDetail{
			ModelName: "Qwen/Qwen3-Coder",
			Tiers: []SourceTier{{
				Condition: "base",
				Rates: []SourceRate{
					{ChargeItem: "input", Price: 6, Unit: "token"},
					{ChargeItem: "output", Price: 24, Unit: "token"},
				},
			}},
		},
		Discount: f64p(0.9),
	}

	data, err := ExportQuoteXLSX([]Row{row})
	require.NoError(t, err)

	file, err := excelize.OpenReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer file.Close()

	assert.Equal(t, "模型需求清单", mustCell(t, file, "A1"))
	assert.Equal(t, "序号", mustCell(t, file, "A2"))
	assert.Equal(t, "模型名称", mustCell(t, file, "B2"))
	assert.Equal(t, "列表价（元/百万Token）", mustCell(t, file, "C2"))
	assert.Equal(t, "折扣", mustCell(t, file, "D2"))
	assert.Equal(t, "成交价（元/百万Token）", mustCell(t, file, "E2"))
	assert.Equal(t, "备注", mustCell(t, file, "F2"))

	assert.Equal(t, "1", mustCell(t, file, "A3"))
	assert.Equal(t, "qwen3-coder", mustCell(t, file, "B3"))
	assert.Equal(t, "输入：6\n输出：24", mustCell(t, file, "C3"))
	assert.Equal(t, "0.9", mustCell(t, file, "D3"))
	assert.Equal(t, "输入：5.4\n输出：21.6", mustCell(t, file, "E3"))
	assert.Equal(t, "", mustCell(t, file, "F3"))
}

func TestExportQuoteXLSXUnitRowsUseUnitsAndOrder(t *testing.T) {
	row := Row{
		ModelName: "seedance-video",
		Source:    "星图",
		SourceDetail: &SourceDetail{
			ModelName: "seedance-video",
			Tiers: []SourceTier{{
				Condition: "base",
				Rates: []SourceRate{
					{ChargeItem: "video_duration", Price: 0.25, Unit: "second"},
					{ChargeItem: "output_video_tokens", Price: 8, Unit: "image"},
					{ChargeItem: "input", Price: 0, Unit: "token"},
					{ChargeItem: "cache_read_tokens", Price: 1.8, Unit: "token"},
					{ChargeItem: "input_text_tokens", Price: 2, Unit: "token"},
				},
			}},
		},
	}

	data, err := ExportQuoteXLSX([]Row{row})
	require.NoError(t, err)

	file, err := excelize.OpenReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer file.Close()

	assert.Equal(t, "文本输入：2\n缓存读取：1.8\n视频输出：8/张\n视频生成时长：0.25/秒", mustCell(t, file, "C3"))
	assert.Equal(t, "-", mustCell(t, file, "E3"))
}

func TestExportQuoteXLSXLocalUnitRow(t *testing.T) {
	row := Row{
		ModelName: "wan-video-z",
		Source:    "其他",
		LocalDetail: &LocalModel{
			ModelName:  "wan-video-z",
			UnitPrices: []UnitPriceItem{{Label: "按次", Price: 5, Unit: "次"}},
		},
		Discount: f64p(0.5),
	}

	data, err := ExportQuoteXLSX([]Row{row})
	require.NoError(t, err)

	file, err := excelize.OpenReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer file.Close()

	assert.Equal(t, "按次：5/次", mustCell(t, file, "C3"))
	assert.Equal(t, "按次：2.5/次", mustCell(t, file, "E3"))
}

func TestExportQuoteXLSXKeepsTinyPrices(t *testing.T) {
	row := Row{
		ModelName: "tiny-cache",
		Source:    "星图",
		SourceDetail: &SourceDetail{
			ModelName: "tiny-cache",
			Tiers: []SourceTier{{
				Condition: "base",
				Rates: []SourceRate{
					{ChargeItem: "cache_read_tokens", Price: 0.00006, Unit: "token"},
				},
			}},
		},
	}

	data, err := ExportQuoteXLSX([]Row{row})
	require.NoError(t, err)

	file, err := excelize.OpenReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer file.Close()

	assert.Equal(t, "缓存读取：0.00006", mustCell(t, file, "C3"))
}

func mustCell(t *testing.T, file *excelize.File, cell string) string {
	t.Helper()
	value, err := file.GetCellValue(file.GetSheetName(0), cell)
	require.NoError(t, err)
	return value
}

func TestExportQuoteXLSXKeepsSingleTierCondition(t *testing.T) {
	row := Row{
		ModelName: "wan-video",
		Source:    "星图",
		SourceDetail: &SourceDetail{
			ModelName: "wan-video",
			Tiers: []SourceTier{{
				Condition: "720P",
				Rates:     []SourceRate{{ChargeItem: "video_duration", Price: 0.25, Unit: "second"}},
			}},
		},
	}

	data, err := ExportQuoteXLSX([]Row{row})
	require.NoError(t, err)

	file, err := excelize.OpenReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer file.Close()

	assert.Equal(t, "视频生成时长 - 720P：0.25/秒", mustCell(t, file, "C3"))
}
