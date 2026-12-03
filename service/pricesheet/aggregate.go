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
	"strconv"
	"strings"
)

// NormalizeModelName strips the vendor prefix ("Qwen/Qwen3-Coder" →
// "Qwen3-Coder") and lowercases so discount sheets, purchase sources and
// local models compare in the same space. Fuzzy matching (date suffixes,
// aliases) is intentionally NOT done: version differences can hide real
// price differences.
func NormalizeModelName(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.ToLower(name)
}

// ClassifyLocalSource labels a model that only exists locally by its
// purchase-channel suffix (-a 阿里 / -j 京东 / -m 蚂蚁 / else 其他).
func ClassifyLocalSource(modelName string) string {
	switch {
	case strings.HasSuffix(modelName, "-a"):
		return "阿里"
	case strings.HasSuffix(modelName, "-j"):
		return "京东"
	case strings.HasSuffix(modelName, "-m"):
		return "蚂蚁"
	default:
		return "其他"
	}
}

// BuildQuote aggregates purchase-source price lists and the local price list.
// discounts keys are discount-sheet model names; matching uses the same
// normalization as model names.
func BuildQuote(sources []SourceSnapshot, local []LocalModel, discounts map[string]float64) []Row {
	type sourceEntry struct {
		snapshot SourceSnapshot
		model    SourceModel
	}
	index := make(map[string]sourceEntry, len(local))
	for _, snapshot := range sources {
		for _, sourceModel := range snapshot.Models {
			key := NormalizeModelName(sourceModel.ModelName)
			if _, exists := index[key]; !exists {
				index[key] = sourceEntry{snapshot: snapshot, model: sourceModel}
			}
		}
	}

	discountsByKey := make(map[string]*float64, len(discounts))
	for name, value := range discounts {
		v := value
		discountsByKey[NormalizeModelName(name)] = &v
	}

	seen := make(map[string]bool, len(index))
	rows := make([]Row, 0, len(local)+len(index))
	for _, localModel := range local {
		key := NormalizeModelName(localModel.ModelName)
		discount := discountsByKey[key]
		if entry, ok := index[key]; ok {
			seen[key] = true
			rows = append(rows, buildMatchedRow(entry.snapshot.Label, entry.model, localModel, discount))
			continue
		}
		rows = append(rows, buildLocalOnlyRow(localModel, discount))
	}

	// Purchase-source models absent locally, preserving source order.
	for _, snapshot := range sources {
		for _, sourceModel := range snapshot.Models {
			key := NormalizeModelName(sourceModel.ModelName)
			entry, ok := index[key]
			if !ok || entry.snapshot.Key != snapshot.Key || entry.model.ModelName != sourceModel.ModelName {
				continue
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, buildSourceOnlyRow(snapshot.Label, sourceModel, discountsByKey[key]))
		}
	}
	return rows
}

// buildMatchedRow: the local model exists in the purchase source → source
// label, compare the source default-tier input/output against the local
// token prices.
func buildMatchedRow(label string, sourceModel SourceModel, localModel LocalModel, discount *float64) Row {
	in, out := defaultTierPrices(sourceModel.Tiers)

	status := StatusOK
	msg := ""
	localHasTokenPrices := localModel.Input != 0 || localModel.Output != 0
	if in != nil && out != nil && localHasTokenPrices {
		if !pricesEqual(*in, localModel.Input) || !pricesEqual(*out, localModel.Output) {
			status = StatusPriceMismatch
			msg = fmt.Sprintf("价格与 CubeRouter 不一致：%s %s vs CubeRouter %s",
				label, pricePair(in, out), pricePair(&localModel.Input, &localModel.Output))
		}
	}

	row := Row{
		ModelName:    localModel.ModelName,
		Source:       label,
		Status:       status,
		PriceIn:      in,
		PriceOut:     out,
		MismatchMsg:  msg,
		SourceDetail: buildSourceDetail(sourceModel),
		LocalDetail:  &localModel,
	}
	if in == nil || out == nil {
		row.PriceItems = defaultTierItems(sourceModel.Tiers)
	}
	row.ApplyDiscount(discount)
	return row
}

// buildLocalOnlyRow: model only on the site → channel source by suffix, price
// from the local price list, never compared.
func buildLocalOnlyRow(localModel LocalModel, discount *float64) Row {
	row := Row{
		ModelName:   localModel.ModelName,
		Source:      ClassifyLocalSource(localModel.ModelName),
		Status:      StatusOK,
		LocalDetail: &localModel,
	}
	if localModel.Input != 0 || localModel.Output != 0 {
		row.PriceIn = &localModel.Input
		row.PriceOut = &localModel.Output
	} else {
		row.PriceItems = unitPriceItems(localModel.UnitPrices)
	}
	row.ApplyDiscount(discount)
	return row
}

// buildSourceOnlyRow: source model missing locally → source label, marked
// not_in_local, price from the source default tier.
func buildSourceOnlyRow(label string, sourceModel SourceModel, discount *float64) Row {
	in, out := defaultTierPrices(sourceModel.Tiers)
	row := Row{
		ModelName:    sourceModel.ModelName,
		Source:       label,
		Status:       StatusNotInLocal,
		PriceIn:      in,
		PriceOut:     out,
		SourceDetail: buildSourceDetail(sourceModel),
	}
	if in == nil || out == nil {
		row.PriceItems = defaultTierItems(sourceModel.Tiers)
	}
	row.ApplyDiscount(discount)
	return row
}

// ApplyDiscount replaces the discount state and recomputes discounted prices.
// nil clears a previously applied discount. Token rows discount input/output;
// per-unit rows discount each charge line.
func (row *Row) ApplyDiscount(discount *float64) {
	row.Discount = nil
	row.DiscountedIn = nil
	row.DiscountedOut = nil
	row.DealItems = nil
	if discount == nil {
		return
	}
	row.Discount = discount

	if row.PriceIn != nil && row.PriceOut != nil {
		discountedIn := *row.PriceIn * *discount
		discountedOut := *row.PriceOut * *discount
		row.DiscountedIn = &discountedIn
		row.DiscountedOut = &discountedOut
		return
	}
	row.DealItems = discountPriceItems(row.PriceItems, *discount)
}

func unitPriceItems(items []UnitPriceItem) []PriceItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]PriceItem, 0, len(items))
	for _, item := range items {
		out = append(out, PriceItem{Label: item.Label, Price: item.Price, Unit: item.Unit})
	}
	return out
}

func discountPriceItems(items []PriceItem, discount float64) []PriceItem {
	out := make([]PriceItem, len(items))
	for i, item := range items {
		out[i] = item
		out[i].Price = item.Price * discount
	}
	return out
}

// defaultTierPrices returns the input/output price of the default (first)
// tier. nil means the tier does not price that lane.
func defaultTierPrices(tiers []SourceTier) (in, out *float64) {
	if len(tiers) == 0 {
		return nil, nil
	}
	for _, rate := range tiers[0].Rates {
		price := rate.Price
		if !isTokenUnit(rate.Unit) {
			continue
		}
		switch rate.ChargeItem {
		case "input", "input_text_tokens":
			in = &price
		case "output", "output_text_tokens":
			out = &price
		}
	}
	return in, out
}

// defaultTierItems returns the non-zero charge lines of the default tier, for
// models without token input/output prices (video/image/audio per-unit
// models).
func defaultTierItems(tiers []SourceTier) []PriceItem {
	if len(tiers) == 0 {
		return nil
	}
	var items []PriceItem
	for _, rate := range tiers[0].Rates {
		if rate.Price == 0 {
			continue
		}
		items = append(items, PriceItem{
			Label: ChargeItemLabel(rate.ChargeItem),
			Price: rate.Price,
			Unit:  UnitText(rate.Unit),
		})
	}
	return items
}

func buildSourceDetail(sourceModel SourceModel) *SourceDetail {
	detail := &SourceDetail{
		ModelName:    sourceModel.ModelName,
		Manufacturer: sourceModel.Manufacturer,
		Tiers:        make([]SourceTier, 0, len(sourceModel.Tiers)),
	}
	for _, tier := range sourceModel.Tiers {
		copied := SourceTier{Condition: tier.Condition}
		copied.Rates = append([]SourceRate(nil), tier.Rates...)
		detail.Tiers = append(detail.Tiers, copied)
	}
	return detail
}

// isTokenUnit reports whether a purchase-source rate is priced per token.
// Per-character/per-second/per-image rates never feed the token comparison,
// even when their charge item is named "input". Missing units count as token
// pricing for older payloads that did not carry one.
func isTokenUnit(unit string) bool {
	trimmed := strings.TrimSpace(unit)
	if trimmed == "" {
		return true
	}
	return strings.Contains(strings.ToLower(trimmed), "token") || strings.Contains(trimmed, "百万")
}

// pricesEqual compares display prices: equal after rounding to 4 decimals, or
// within a small relative tolerance so rounded coefficients on large prices
// (200 vs 200.00029) do not flag a mismatch while real differences still do.
func pricesEqual(a, b float64) bool {
	if math.Round(a*1e4) == math.Round(b*1e4) {
		return true
	}
	scale := math.Max(math.Abs(a), math.Abs(b))
	return scale > 0 && math.Abs(a-b)/scale <= 1e-5
}

func pricePair(in, out *float64) string {
	format := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	return format(in) + "/" + format(out)
}

// ChargeItemLabel maps purchase-source charge items to their display labels;
// unknown items pass through unchanged.
func ChargeItemLabel(item string) string {
	if label, ok := chargeItemLabels[item]; ok {
		return label
	}
	return item
}

var chargeItemLabels = map[string]string{
	"input":                   "输入",
	"output":                  "输出",
	"output_text_tokens":      "输出",
	"output_video_tokens":     "视频输出",
	"input_video_tokens":      "视频输入",
	"cache":                   "缓存读取",
	"cache_read_tokens":       "缓存读取",
	"cache_write_tokens":      "缓存写入",
	"cache_write_5m_tokens":   "缓存写入（5m）",
	"cache_write_1h_tokens":   "缓存写入（1h）",
	"cache_write_12h_tokens":  "缓存写入（12h）",
	"cache_storage_1h_tokens": "缓存存储（1h）",
	"input_text_tokens":       "文本输入",
	"input_image_tokens":      "图像输入",
	"output_image_tokens":     "图像输出",
	"cache_read_image_tokens": "图像缓存读取",
	"input_image_count":       "图片输入数量",
	"image_count":             "图片数量",
	"input_video_duration":    "视频输入时长",
	"video_duration":          "视频生成时长",
	"audio_count":             "音频数量",
	"request_count":           "请求次数",
	"web_search_count":        "联网搜索",
	"web_fetch_count":         "网页抓取",
}

// UnitText translates purchase-source units to display units; "" means the
// column header already carries the unit (token pricing) or the unit is
// unknown.
func UnitText(unit string) string {
	switch strings.ToLower(unit) {
	case "million tokens", "token", "tokens":
		return ""
	case "second", "seconds":
		return "秒"
	case "minute", "minutes":
		return "分钟"
	case "hour", "hours":
		return "小时"
	case "time", "count", "times":
		return "次"
	case "image", "images":
		return "张"
	case "character", "characters":
		return "字符"
	case "page", "pages":
		return "页"
	case "million pixels", "megapixel", "megapixels":
		return "百万像素"
	default:
		return ""
	}
}
