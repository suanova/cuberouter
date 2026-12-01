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

// Package pricesheet implements the model price sheet: purchase-source price
// snapshots (AstraFlow/星图 today; Ali/JD/Ant later), local sell-price
// derivation, quote aggregation, discount handling and Excel export.
package pricesheet

import "context"

// LocalSourceKey is the snapshot source key of the site's own price list.
const LocalSourceKey = "local"

// SourceRate is one charge item of a purchase-source pricing tier.
type SourceRate struct {
	ChargeItem string  `json:"charge_item"`
	Price      float64 `json:"price"`
	Unit       string  `json:"unit,omitempty"`
}

// SourceTier is one context-length or resolution pricing tier.
type SourceTier struct {
	Condition string       `json:"condition"`
	Rates     []SourceRate `json:"rates"`
}

// SourceModel is one purchase-source model with its pricing tiers.
type SourceModel struct {
	ModelName    string       `json:"model_name"`
	Manufacturer string       `json:"manufacturer,omitempty"`
	Tiers        []SourceTier `json:"tiers"`
}

// UnitPriceItem is one per-unit local price line (per request, per second,
// per image, or a task-usage item), priced in CNY per Unit.
type UnitPriceItem struct {
	Label string  `json:"label"`
	Price float64 `json:"price"`
	Unit  string  `json:"unit"`
}

// VideoPriceRow keeps a local video price table entry for the detail drawer.
type VideoPriceRow struct {
	Resolution string  `json:"resolution"`
	Normal     float64 `json:"normal"`
	OffPeak    float64 `json:"off_peak"`
}

// LocalModel is the site's own price for one model. Token prices are CNY per
// 1M tokens; per-unit prices live in UnitPrices.
type LocalModel struct {
	ModelName      string          `json:"model_name"`
	Provider       string          `json:"provider,omitempty"`
	Input          float64         `json:"input"`
	Output         float64         `json:"output"`
	CacheRead      float64         `json:"cache_read"`
	CacheWrite     float64         `json:"cache_write"`
	ImageInput     float64         `json:"image_input"`
	AudioInput     float64         `json:"audio_input"`
	AudioOutput    float64         `json:"audio_output"`
	UnitPrices     []UnitPriceItem `json:"unit_prices,omitempty"`
	VideoPrices    []VideoPriceRow `json:"video_prices,omitempty"`
	UnresolvedExpr bool            `json:"unresolved_expr,omitempty"`
}

// PurchaseSource is one external price list. Sources register themselves in
// init; the registration order is the matching priority.
type PurchaseSource interface {
	Key() string
	Label() string
	Enabled() bool
	Fetch(ctx context.Context) ([]SourceModel, error)
}

var sourceRegistry []PurchaseSource

// RegisterSource adds a purchase source, replacing an existing one with the
// same Key. It is meant for init-time registration.
func RegisterSource(source PurchaseSource) {
	if source == nil {
		return
	}
	for i, existing := range sourceRegistry {
		if existing.Key() == source.Key() {
			sourceRegistry[i] = source
			return
		}
	}
	sourceRegistry = append(sourceRegistry, source)
}

// EnabledSources returns the registered sources whose credentials are set.
func EnabledSources() []PurchaseSource {
	out := make([]PurchaseSource, 0, len(sourceRegistry))
	for _, source := range sourceRegistry {
		if source.Enabled() {
			out = append(out, source)
		}
	}
	return out
}

// SourceSnapshot is the decoded price list of one source for the quote.
type SourceSnapshot struct {
	Key    string
	Label  string
	Models []SourceModel
}

// Status is the row status driving the leading marker in the list.
type Status string

const (
	StatusOK            Status = "ok"
	StatusPriceMismatch Status = "price_mismatch"
	StatusNotInLocal    Status = "not_in_local"
)

// PriceItem is one line of the list-price column.
type PriceItem struct {
	Label string  `json:"label"`
	Price float64 `json:"price"`
	Unit  string  `json:"unit,omitempty"`
}

// SourceDetail is the full purchase-source pricing shown in the drawer.
type SourceDetail struct {
	ModelName    string       `json:"model_name"`
	Manufacturer string       `json:"manufacturer,omitempty"`
	Tiers        []SourceTier `json:"tiers"`
}

// Row is one quote-sheet row.
type Row struct {
	ModelName     string        `json:"model_name"`
	Source        string        `json:"source"`
	Status        Status        `json:"status"`
	PriceIn       *float64      `json:"price_in,omitempty"`
	PriceOut      *float64      `json:"price_out,omitempty"`
	Discount      *float64      `json:"discount,omitempty"`
	DiscountedIn  *float64      `json:"discounted_in,omitempty"`
	DiscountedOut *float64      `json:"discounted_out,omitempty"`
	PriceItems    []PriceItem   `json:"price_items,omitempty"`
	DealItems     []PriceItem   `json:"deal_items,omitempty"`
	MismatchMsg   string        `json:"mismatch_msg,omitempty"`
	SourceDetail  *SourceDetail `json:"source_detail,omitempty"`
	LocalDetail   *LocalModel   `json:"local_detail,omitempty"`
}
