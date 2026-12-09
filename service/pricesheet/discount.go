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
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// DiscountSheet is a parsed discount workbook. The file name carries the
// discount date (UC<MMDD>.xlsx); the first worksheet carries two columns:
// A = model id, B = discount.
type DiscountSheet struct {
	// DateCol is the MMDD part of the file name (e.g. "1201").
	DateCol string
	// Discounts maps model name → discount multiplier.
	Discounts map[string]float64
	// ModelCount is the number of data rows read.
	ModelCount int
}

const (
	discountFileNamePrefix = "UC"
	discountIDHeader       = "id"
	discountValueHeader    = "折扣"
)

// discountDateHeaderPattern accepts vendor date headers such as 12-01-26 or
// 2026/12/01. The discount date still comes from the file name.
var discountDateHeaderPattern = regexp.MustCompile(`^\d{1,4}[-/.]\d{1,2}[-/.]\d{1,4}$`)

func isDiscountValueHeader(value string) bool {
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, discountValueHeader) {
		return true
	}
	return discountDateHeaderPattern.MatchString(trimmed)
}

// ParseDiscountSheet reads a discount sheet from raw xlsx bytes. The file name
// must be UC<MMDD>.xlsx; row 1 must be the id / 折扣 header; data starts at row
// 2. Columns C+ and blank rows are ignored.
func ParseDiscountSheet(fileName string, data []byte) (*DiscountSheet, error) {
	dateCol, err := parseDiscountFileName(fileName)
	if err != nil {
		return nil, err
	}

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
	if len(rows) < 2 {
		return nil, fmt.Errorf("price sheet: discount sheet must contain a header row and at least one data row")
	}
	if len(rows[0]) < 2 ||
		!strings.EqualFold(strings.TrimSpace(rows[0][0]), discountIDHeader) ||
		!isDiscountValueHeader(rows[0][1]) {
		return nil, fmt.Errorf("price sheet: row 1 must be the header: A1=%q, B1=%q (a vendor date header is also accepted)", discountIDHeader, discountValueHeader)
	}

	sheet := &DiscountSheet{
		DateCol:   dateCol,
		Discounts: make(map[string]float64),
	}
	normalized := make(map[string]string)
	for index, row := range rows[1:] {
		rowNumber := index + 2
		id := ""
		if len(row) > 0 {
			id = strings.TrimSpace(row[0])
		}
		rawValue := ""
		if len(row) > 1 {
			rawValue = strings.TrimSpace(row[1])
		}
		if id == "" && rawValue == "" {
			continue
		}
		if id == "" {
			return nil, fmt.Errorf("price sheet: row %d: id (column A) is required", rowNumber)
		}
		if rawValue == "" {
			return nil, fmt.Errorf("price sheet: row %d (%s): discount (column B) is required", rowNumber, id)
		}
		discount, err := parseDiscountValue(rawValue)
		if err != nil {
			return nil, fmt.Errorf("price sheet: row %d (%s): %w", rowNumber, id, err)
		}
		key := NormalizeModelName(id)
		if existing, ok := normalized[key]; ok {
			existingDiscount := sheet.Discounts[existing]
			if math.Abs(existingDiscount-discount) > 1e-9 {
				return nil, fmt.Errorf("price sheet: rows %q and %q normalize to the same model name with different discounts", existing, id)
			}
			// Identical aliases (e.g. gemini-3-flash-preview and
			// publishers/google/models/gemini-3-flash-preview) are the same
			// model; keep the first spelling.
			continue
		}
		normalized[key] = id
		sheet.Discounts[id] = discount
		sheet.ModelCount++
	}
	if sheet.ModelCount == 0 {
		return nil, fmt.Errorf("price sheet: discount sheet has no model rows")
	}
	return sheet, nil
}

// parseDiscountValue accepts 0-1 decimals, percentages written as 85% / 85,
// and the vendor's free markers (暂时免费 / 免费 → 0).
func parseDiscountValue(raw string) (float64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, fmt.Errorf("discount (column B) is required")
	}
	if value == "暂时免费" || value == "免费" {
		return 0, nil
	}
	percent := false
	switch {
	case strings.HasSuffix(value, "%"):
		percent = true
		value = strings.TrimSpace(strings.TrimSuffix(value, "%"))
	case strings.HasSuffix(value, "％"):
		percent = true
		value = strings.TrimSpace(strings.TrimSuffix(value, "％"))
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("discount %q is not a number", raw)
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return 0, fmt.Errorf("discount %q must be 0-1 (decimal) or 0-100 (percentage)", raw)
	}
	if percent || number > 1 {
		if number > 100 {
			return 0, fmt.Errorf("discount %q must be 0-1 (decimal) or 0-100 (percentage)", raw)
		}
		if !percent && number != math.Trunc(number) {
			// A bare 1.5 is ambiguous: 1.5% or (invalid) 150%? Require the
			// percent sign for fractional percentages.
			return 0, fmt.Errorf("discount %q is ambiguous: write %g%% or %g (bare values above 1 must be whole percentages)", raw, number, number/100)
		}
		return number / 100, nil
	}
	return number, nil
}

// parseDiscountFileName extracts the MMDD part from UC<MMDD>.xlsx.
func parseDiscountFileName(fileName string) (string, error) {
	base := strings.TrimSpace(fileName)
	if index := strings.LastIndexAny(base, `/\`); index >= 0 {
		base = base[index+1:]
	}
	if !strings.HasSuffix(strings.ToLower(base), ".xlsx") {
		return "", fmt.Errorf("price sheet: file name must be UC<MMDD>.xlsx, e.g. UC1201.xlsx")
	}
	base = base[:len(base)-len(".xlsx")]
	if len(base) != len(discountFileNamePrefix)+4 ||
		!strings.EqualFold(base[:len(discountFileNamePrefix)], discountFileNamePrefix) ||
		!isDigits(base[len(discountFileNamePrefix):]) {
		return "", fmt.Errorf("price sheet: file name must be UC<MMDD>.xlsx, e.g. UC1201.xlsx")
	}
	mmdd := base[len(discountFileNamePrefix):]
	month, _ := strconv.Atoi(mmdd[:2])
	day, _ := strconv.Atoi(mmdd[2:])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return "", fmt.Errorf("price sheet: file name date %q is not a valid MMDD", mmdd)
	}
	// Use a leap reference year so 0229 is valid; impossible dates such as
	// 0231 or 0431 normalize to another day and are rejected.
	reference := time.Date(2024, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if reference.Month() != time.Month(month) || reference.Day() != day {
		return "", fmt.Errorf("price sheet: file name date %q is not a valid MMDD", mmdd)
	}
	return mmdd, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
