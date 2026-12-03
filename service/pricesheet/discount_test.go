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

func TestParseDiscountSheetReadsColumns(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"说明", "", ""},
		{"模型名字", "最低折扣0714", "最低折扣0814"},
		{"qwen3-coder", 0.9, ""},
		{"deepseek-v4-pro", "", 0.8},
	})

	sheet, err := ParseDiscountSheet(data)
	require.NoError(t, err)
	assert.Equal(t, []string{"0714", "0814"}, sheet.DateColumns)
	assert.InDelta(t, 0.9, sheet.Discounts["0714"]["qwen3-coder"], 1e-9)
	_, hasQwen0814 := sheet.Discounts["0814"]["qwen3-coder"]
	assert.False(t, hasQwen0814)
	assert.InDelta(t, 0.8, sheet.Discounts["0814"]["deepseek-v4-pro"], 1e-9)
	assert.Equal(t, 2, sheet.ModelCount)
}

func TestParseDiscountSheetRejectsNonNumeric(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字", "最低折扣0714"},
		{"qwen3-coder", "abc"},
	})

	_, err := ParseDiscountSheet(data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "qwen3-coder")
	assert.Contains(t, err.Error(), "0714")
	assert.Contains(t, err.Error(), "abc")
}

func TestParseDiscountSheetRequiresModelNameColumn(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名", "最低折扣0714"},
		{"qwen3-coder", 0.9},
	})

	_, err := ParseDiscountSheet(data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "模型名字")
}

func TestParseDiscountSheetCountsNonEmptyModels(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字", "最低折扣0714"},
		{"qwen3-coder", 0.9},
		{"", 0.5},
		{"deepseek-v4-pro", 0.8},
	})

	sheet, err := ParseDiscountSheet(data)
	require.NoError(t, err)
	assert.Equal(t, 2, sheet.ModelCount)
}

func TestParseDiscountSheetRejectsMissingDateColumns(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字"},
		{"qwen3-coder"},
	})

	_, err := ParseDiscountSheet(data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "最低折扣")
}

func TestParseDiscountSheetRejectsHeaderOnlySheet(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字", "最低折扣0714"},
	})

	_, err := ParseDiscountSheet(data)
	require.Error(t, err)
}

func TestParseDiscountSheetRejectsOutOfRangeDiscount(t *testing.T) {
	for _, value := range []any{-0.1, 1.2} {
		data := buildDiscountXLSX(t, [][]any{
			{"模型名字", "最低折扣0714"},
			{"qwen3-coder", value},
		})

		_, err := ParseDiscountSheet(data)
		require.Error(t, err, value)
		assert.Contains(t, err.Error(), "out of range", value)
	}
}

func TestParseDiscountSheetRejectsConflictingNormalizedNames(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"模型名字", "最低折扣0714"},
		{"Qwen/X", 0.8},
		{"X", 0.9},
	})

	_, err := ParseDiscountSheet(data)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "normalize")
}

func TestParseDiscountSheetUsesOnlyHeaderRowDateColumns(t *testing.T) {
	data := buildDiscountXLSX(t, [][]any{
		{"说明", "最低折扣0714"},
		{"模型名字", "最低折扣0814"},
		{"qwen3-coder", 0.8},
	})

	sheet, err := ParseDiscountSheet(data)
	require.NoError(t, err)
	assert.Equal(t, []string{"0814"}, sheet.DateColumns)
	assert.NotContains(t, sheet.Discounts, "0714")
	assert.InDelta(t, 0.8, sheet.Discounts["0814"]["qwen3-coder"], 1e-9)
}
