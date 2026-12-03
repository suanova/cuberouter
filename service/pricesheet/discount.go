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
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// DiscountSheet is a parsed discount workbook: a `模型名字` column plus one
// `最低折扣MMDD` column per pricing date.
type DiscountSheet struct {
	// DateColumns lists the pricing-date columns in sheet order, as the
	// "MMDD" part of the header (e.g. "0714" for 最低折扣0714).
	DateColumns []string
	// Discounts maps date MMDD → model name → discount multiplier.
	Discounts map[string]map[string]float64
	// ModelCount is the number of data rows with a non-empty model name.
	ModelCount int
}

const discountModelNameHeader = "模型名字"

// ParseDiscountSheet reads a discount sheet from raw xlsx bytes. The header
// row is searched in the first 8 rows; empty cells mean "no discount".
func ParseDiscountSheet(data []byte) (*DiscountSheet, error) {
	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("price sheet: open discount workbook: %w", err)
	}
	defer file.Close()

	sheets := file.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("price sheet: discount workbook has no sheets")
	}
	rows, err := file.GetRows(sheets[0])
	if err != nil {
		return nil, fmt.Errorf("price sheet: read discount sheet %s: %w", sheets[0], err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("price sheet: discount sheet %s is empty", sheets[0])
	}

	headerIndex, nameColumn, dateColumns := findDiscountHeader(rows)
	if headerIndex < 0 {
		return nil, fmt.Errorf("price sheet: no %q column found in the first 8 rows", discountModelNameHeader)
	}
	if len(dateColumns) == 0 {
		// A sheet without any 最低折扣MMDD column carries no usable discount
		// data; accepting it would report success while storing nothing.
		return nil, fmt.Errorf("price sheet: no 最低折扣MMDD column found in the first 8 rows")
	}

	sheet := &DiscountSheet{Discounts: make(map[string]map[string]float64, len(dateColumns))}
	for _, column := range dateColumns {
		sheet.DateColumns = append(sheet.DateColumns, column.mmdd)
		sheet.Discounts[column.mmdd] = map[string]float64{}
	}

	for _, row := range rows[headerIndex+1:] {
		if len(row) <= nameColumn {
			continue
		}
		model := strings.TrimSpace(row[nameColumn])
		if model == "" {
			continue
		}
		sheet.ModelCount++
		for _, column := range dateColumns {
			if len(row) <= column.index {
				continue
			}
			value := strings.TrimSpace(row[column.index])
			if value == "" {
				continue
			}
			discount, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return nil, fmt.Errorf("price sheet: row %q column %q: %q is not a number", model, column.mmdd, value)
			}
			if discount < 0 || discount > 1 {
				return nil, fmt.Errorf("price sheet: row %q column %q: discount %q out of range [0, 1]", model, column.mmdd, value)
			}
			sheet.Discounts[column.mmdd][model] = discount
		}
	}
	if sheet.ModelCount == 0 {
		// A header-only template would replace every date column with an
		// empty set, silently wiping previously stored discounts.
		return nil, fmt.Errorf("price sheet: discount sheet has no model rows")
	}
	// Names that normalize to the same key would make the applied discount
	// depend on map iteration order; reject the sheet instead.
	for _, column := range dateColumns {
		names := make([]string, 0, len(sheet.Discounts[column.mmdd]))
		for model := range sheet.Discounts[column.mmdd] {
			names = append(names, model)
		}
		sort.Strings(names)
		seen := make(map[string]string, len(names))
		for _, model := range names {
			normalized := NormalizeModelName(model)
			if existing, ok := seen[normalized]; ok && existing != model {
				return nil, fmt.Errorf("price sheet: models %q and %q normalize to the same name in column %q",
					existing, model, column.mmdd)
			}
			seen[normalized] = model
		}
	}
	return sheet, nil
}

type discountDateColumn struct {
	index int
	mmdd  string
}

// findDiscountHeader scans the first 8 rows for the header row (模型名字 +
// 最低折扣MMDD columns) and returns its index, the model-name column and the
// date columns in sheet order.
func findDiscountHeader(rows [][]string) (headerIndex, nameColumn int, dateColumns []discountDateColumn) {
	nameColumn = -1
	limit := len(rows)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		// Only the row that carries 模型名字 defines the header; date-like
		// cells in earlier rows are notes, not columns of this sheet.
		rowDateColumns := make([]discountDateColumn, 0, 2)
		for columnIndex, cell := range rows[i] {
			cell = strings.TrimSpace(cell)
			switch {
			case cell == discountModelNameHeader && nameColumn < 0:
				nameColumn = columnIndex
			case strings.HasPrefix(cell, "最低折扣"):
				mmdd := strings.TrimPrefix(cell, "最低折扣")
				if len(mmdd) == 4 && isDigits(mmdd) {
					rowDateColumns = append(rowDateColumns, discountDateColumn{index: columnIndex, mmdd: mmdd})
				}
			}
		}
		if nameColumn >= 0 {
			return i, nameColumn, rowDateColumns
		}
	}
	return -1, -1, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
