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
	"github.com/xuri/excelize/v2"
)

// buildDiscountXLSX renders rows into a single-sheet workbook so tests can
// feed ParseDiscountSheet realistic bytes.
func buildDiscountXLSX(t *testing.T, rows [][]any) []byte {
	t.Helper()
	file := excelize.NewFile()
	defer file.Close()

	sheet := file.GetSheetName(0)
	for rowIndex, row := range rows {
		for columnIndex, value := range row {
			cell, err := excelize.CoordinatesToCellName(columnIndex+1, rowIndex+1)
			require.NoError(t, err)
			require.NoError(t, file.SetCellValue(sheet, cell, value))
		}
	}

	buffer, err := file.WriteToBuffer()
	require.NoError(t, err)
	return buffer.Bytes()
}

func TestParseDiscountSheetReadsTwoColumns(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣", "备注"},
		{"Qwen/Qwen3-Coder", 0.85, "ignored"},
		{"", "", ""},
		{"gpt-5", 85, "ignored too"},
		{"claude-opus-5", "1.5%"},
		{"deepseek-v4-pro", 100},
	})

	sheet, err := ParseDiscountSheet("UC1201.xlsx", data)
	require.NoError(t, err)
	assert.Equal(t, "1201", sheet.DateCol)
	assert.Equal(t, 4, sheet.ModelCount)
	assert.InDelta(t, 0.85, sheet.Discounts["Qwen/Qwen3-Coder"], 1e-9)
	assert.InDelta(t, 0.85, sheet.Discounts["gpt-5"], 1e-9)
	assert.InDelta(t, 0.015, sheet.Discounts["claude-opus-5"], 1e-9)
	assert.InDelta(t, 1, sheet.Discounts["deepseek-v4-pro"], 1e-9)
}

func TestParseDiscountSheetAcceptsVendorHeadersAndValueStyles(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"ID", "12-01-26"},
		{"ai-mediakit-video-enhancement-std", "100%"},
		{"bge-reranker-v2-m3", "35%"},
		{"BAAI/bge-large-zh-v1.5", "暂时免费"},
		{"free-model", "免费"},
		{"plain-percent", 85},
		{"plain-decimal", 0.9},
		{"fractional-percent", "1.5%"},
	})

	sheet, err := ParseDiscountSheet("UC1201.xlsx", data)
	require.NoError(t, err)
	assert.Equal(t, "1201", sheet.DateCol)
	assert.Equal(t, 7, sheet.ModelCount)
	assert.InDelta(t, 1, sheet.Discounts["ai-mediakit-video-enhancement-std"], 1e-9)
	assert.InDelta(t, 0.35, sheet.Discounts["bge-reranker-v2-m3"], 1e-9)
	assert.InDelta(t, 0, sheet.Discounts["BAAI/bge-large-zh-v1.5"], 1e-9)
	assert.InDelta(t, 0, sheet.Discounts["free-model"], 1e-9)
	assert.InDelta(t, 0.85, sheet.Discounts["plain-percent"], 1e-9)
	assert.InDelta(t, 0.9, sheet.Discounts["plain-decimal"], 1e-9)
	assert.InDelta(t, 0.015, sheet.Discounts["fractional-percent"], 1e-9)
}

func TestParseDiscountSheetRejectsAmbiguousBareFractions(t *testing.T) {
	for _, value := range []any{1.5, 2.5} {
		data := buildDiscountXLSX(t, [][]any{
			{"id", "折扣"},
			{"qwen3-coder", value},
		})

		_, err := ParseDiscountSheet("UC0714.xlsx", data)
		require.Error(t, err, value)
		assert.Contains(t, err.Error(), "ambiguous", value)
	}
}

func TestParseDiscountSheetAcceptsLowercaseFileName(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"m", 0.9},
	})

	sheet, err := ParseDiscountSheet("uc1201.XLSX", data)
	require.NoError(t, err)
	assert.Equal(t, "1201", sheet.DateCol)
}

func TestParseDiscountSheetRejectsInvalidFileNames(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"m", 0.9},
	})

	for _, name := range []string{"discounts.xlsx", "UC120.xlsx", "UC12011.xlsx", "ALI1201.xlsx", "UC1201.xls"} {
		_, err := ParseDiscountSheet(name, data)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "UC<MMDD>.xlsx", name)
	}

	_, err := ParseDiscountSheet("UC1301.xlsx", data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a valid MMDD")
}

func TestParseDiscountSheetRejectsImpossibleDates(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"m", 0.9},
	})

	for _, name := range []string{"UC0231.xlsx", "UC0431.xlsx"} {
		_, err := ParseDiscountSheet(name, data)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "not a valid MMDD", name)
	}

	sheet, err := ParseDiscountSheet("UC0229.xlsx", data)
	require.NoError(t, err)
	assert.Equal(t, "0229", sheet.DateCol)
}

func TestParseDiscountSheetRequiresHeader(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字", "最低折扣0714"},
		{"qwen3-coder", 0.9},
	})

	_, err := ParseDiscountSheet("UC0714.xlsx", data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "row 1 must be the header")
}

func TestParseDiscountSheetRequiresIDAndDiscount(t *testing.T) {
	cases := []struct {
		name string
		row  []any
		want string
	}{
		{name: "missing id", row: []any{"", 0.8}, want: "id (column A) is required"},
		{name: "missing discount", row: []any{"qwen3-coder", ""}, want: "discount (column B) is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := buildDiscountXLSX(t, [][]any{
				{"id", "折扣"},
				tc.row,
			})

			_, err := ParseDiscountSheet("UC0714.xlsx", data)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestParseDiscountSheetRejectsNonNumeric(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"qwen3-coder", "abc"},
	})

	_, err := ParseDiscountSheet("UC0714.xlsx", data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "qwen3-coder")
	assert.Contains(t, err.Error(), "abc")
	assert.Contains(t, err.Error(), "not a number")
}

func TestParseDiscountSheetRejectsHeaderOnlySheet(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
	})

	_, err := ParseDiscountSheet("UC0714.xlsx", data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least one data row")
}

func TestParseDiscountSheetRejectsOutOfRangeDiscount(t *testing.T) {
	for _, value := range []any{-0.1, 101} {
		data := buildDiscountXLSX(t, [][]any{
			{"id", "折扣"},
			{"qwen3-coder", value},
		})

		_, err := ParseDiscountSheet("UC0714.xlsx", data)
		require.Error(t, err, value)
		assert.Contains(t, err.Error(), "0-1", value)
	}
}

func TestParseDiscountSheetMergesIdenticalAliases(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"gemini-3-flash-preview", "75%"},
		{"publishers/google/models/gemini-3-flash-preview", "75%"},
	})

	sheet, err := ParseDiscountSheet("UC1201.xlsx", data)
	require.NoError(t, err)
	assert.Equal(t, 1, sheet.ModelCount)
	assert.InDelta(t, 0.75, sheet.Discounts["gemini-3-flash-preview"], 1e-9)
}

func TestParseDiscountSheetRejectsConflictingNormalizedNames(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"id", "折扣"},
		{"Qwen/X", 0.8},
		{"X", 0.9},
	})

	_, err := ParseDiscountSheet("UC0714.xlsx", data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "normalize")
}
