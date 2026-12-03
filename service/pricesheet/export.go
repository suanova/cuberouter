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
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ExportQuoteXLSX renders quote rows in the sales workbook format: title row,
// 序号/模型名称/列表价/折扣/成交价/备注 columns, full multi-line pricing per
// model, discounted line by line. 备注列留空（销售在 Excel 里自行填写）.
func ExportQuoteXLSX(rows []Row) ([]byte, error) {
	file := excelize.NewFile()
	defer file.Close()

	sheet := "报价单"
	if err := file.SetSheetName(file.GetSheetName(0), sheet); err != nil {
		return nil, err
	}

	file.SetCellValue(sheet, "A1", "模型需求清单")
	if err := file.MergeCell(sheet, "A1", "F1"); err != nil {
		return nil, err
	}

	headers := []string{"序号", "模型名称", "列表价（元/百万Token）", "折扣", "成交价（元/百万Token）", "备注"}
	for i, header := range headers {
		cell, err := excelize.CoordinatesToCellName(i+1, 2)
		if err != nil {
			return nil, err
		}
		file.SetCellValue(sheet, cell, header)
	}
	file.SetRowHeight(sheet, 2, 20)

	for i, row := range rows {
		lines := formatRowPrices(row)
		listValues := make([]string, 0, len(lines))
		for _, line := range lines {
			listValues = append(listValues, line.listText())
		}
		dealValues := make([]string, 0, len(lines))
		if row.Discount == nil && len(lines) > 0 {
			// 无折扣：成交价整列一个 "-"，不按收费项逐个重复。
			dealValues = append(dealValues, "-")
		} else {
			for _, line := range lines {
				dealValues = append(dealValues, line.dealText())
			}
		}

		rowIndex := i + 3
		file.SetCellValue(sheet, cellAt(1, rowIndex), i+1)
		file.SetCellValue(sheet, cellAt(2, rowIndex), row.ModelName)
		file.SetCellStr(sheet, cellAt(3, rowIndex), strings.Join(listValues, "\n"))
		file.SetCellValue(sheet, cellAt(4, rowIndex), fmtDiscount(row.Discount))
		file.SetCellStr(sheet, cellAt(5, rowIndex), strings.Join(dealValues, "\n"))
		// 备注列留空，销售在 Excel 里自行填写
		file.SetRowHeight(sheet, rowIndex, float64(14*len(lines)+8))
	}

	style, err := file.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"},
	})
	if err != nil {
		return nil, err
	}
	for _, column := range []string{"C", "E"} {
		if len(rows) > 0 {
			file.SetCellStyle(sheet, column+"2", column+strconv.Itoa(len(rows)+2), style)
		}
	}

	widths := map[string]float64{"A": 6, "B": 40, "C": 38, "D": 8, "E": 38, "F": 30}
	for column, width := range widths {
		file.SetColWidth(sheet, column, column, width)
	}

	buffer, err := file.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func cellAt(column, row int) string {
	cell, _ := excelize.CoordinatesToCellName(column, row)
	return cell
}

func fmtDiscount(discount *float64) string {
	if discount == nil {
		return "-"
	}
	return fmt.Sprintf("%g", *discount)
}

// priceLine is one rendered pricing line: label, price, optional unit.
type priceLine struct {
	label    string
	price    float64
	unit     string // "" = omit (token prices; the column header carries the unit)
	discount *float64
	text     string // non-empty: fixed text for lines with no numeric price
}

func (line priceLine) listText() string {
	if line.text != "" {
		return line.text
	}
	return line.textFor(line.price)
}

func (line priceLine) dealText() string {
	if line.text != "" || line.discount == nil {
		return "-"
	}
	return line.textFor(line.price * *line.discount)
}

func (line priceLine) textFor(price float64) string {
	value := fmtPrice(price)
	if line.unit != "" {
		value += "/" + line.unit
	}
	return fmt.Sprintf("%s：%s", line.label, value)
}

// fmtPrice renders a price with at most 4 decimals (trailing zeros trimmed);
// prices below 0.0001 keep their full precision so tiny cache prices are not
// rounded away (kept in sync with the web display formatter).
func fmtPrice(price float64) string {
	if price != 0 && math.Abs(price) < 1e-4 {
		return strconv.FormatFloat(price, 'f', -1, 64)
	}
	rounded := math.Round(price*10000) / 10000
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// itemSortKey orders charge items 输入 → 缓存 → 输出 → 视频生成时长/其他
// within a tier.
func itemSortKey(item string) int {
	switch {
	case strings.Contains(item, "input"):
		return 1
	case strings.Contains(item, "cache"):
		return 2
	case strings.Contains(item, "output"):
		return 3
	default:
		return 4
	}
}

// tierCond trims the tier condition to its parenthesized part for token
// models ("输入长度(0, 200K]" → "(0, 200K]"); video/image resolutions ("2K")
// pass through unchanged.
func tierCond(condition string) string {
	if i := strings.Index(condition, "("); i >= 0 {
		return condition[i:]
	}
	return condition
}

// formatRowPrices renders the full multi-line pricing of a row: source rows
// show every purchase-source tier; local-only rows show the local price
// fields and per-unit items.
func formatRowPrices(row Row) []priceLine {
	if row.SourceDetail != nil {
		return formatSourcePrices(row.SourceDetail.Tiers, row.Discount)
	}
	if row.LocalDetail != nil {
		return formatLocalPrices(row.LocalDetail, row.Discount)
	}
	return nil
}

// isMeaningfulTierCondition reports whether a tier condition distinguishes a
// price line (e.g. a resolution) rather than naming the default tier.
func isMeaningfulTierCondition(condition string) bool {
	trimmed := strings.TrimSpace(condition)
	if trimmed == "" || trimmed == "默认" {
		return false
	}
	return !strings.EqualFold(trimmed, "base") && !strings.EqualFold(trimmed, "default")
}

func formatSourcePrices(tiers []SourceTier, discount *float64) []priceLine {
	var lines []priceLine
	multiTier := len(tiers) > 1
	for _, tier := range tiers {
		rates := append([]SourceRate(nil), tier.Rates...)
		sort.SliceStable(rates, func(i, j int) bool {
			return itemSortKey(rates[i].ChargeItem) < itemSortKey(rates[j].ChargeItem)
		})
		condition := tierCond(tier.Condition)
		for _, rate := range rates {
			if rate.Price == 0 {
				continue
			}
			label := ChargeItemLabel(rate.ChargeItem)
			unit := UnitText(rate.Unit)
			if multiTier || isMeaningfulTierCondition(condition) {
				if unit != "" {
					label = fmt.Sprintf("%s - %s", label, condition)
				} else {
					label = fmt.Sprintf("%s %s", label, condition)
				}
			}
			lines = append(lines, priceLine{label: label, price: rate.Price, unit: unit, discount: discount})
		}
	}
	return lines
}

func formatLocalPrices(local *LocalModel, discount *float64) []priceLine {
	if local.UnresolvedExpr {
		return []priceLine{{text: "按表达式计费"}}
	}
	fields := []struct {
		label string
		price float64
	}{
		{"输入", local.Input},
		{"输出", local.Output},
		{"缓存写入", local.CacheWrite},
		{"缓存读取", local.CacheRead},
		{"图片输入", local.ImageInput},
		{"音频输入", local.AudioInput},
		{"音频输出", local.AudioOutput},
	}
	var lines []priceLine
	for _, field := range fields {
		if field.price == 0 {
			continue
		}
		lines = append(lines, priceLine{label: field.label, price: field.price, discount: discount})
	}
	for _, item := range local.UnitPrices {
		if item.Price == 0 {
			continue
		}
		lines = append(lines, priceLine{label: item.Label, price: item.Price, unit: item.Unit, discount: discount})
	}
	return lines
}
