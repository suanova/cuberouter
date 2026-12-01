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
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/pkg/astraflow"
	"github.com/QuantumNous/new-api/setting/price_sheet_setting"
)

const astraflowSourceKey = "astraflow"

// astraflowSource adapts the AstraFlow (星图) model API price list to the
// purchase-source interface. It authenticates with the platform model API key
// (the same Bearer key the channel uses), which returns the full catalog with
// embedded pricing — no UCloud console key pair involved.
type astraflowSource struct{}

func (astraflowSource) Key() string   { return astraflowSourceKey }
func (astraflowSource) Label() string { return "星图" }
func (astraflowSource) Enabled() bool { return price_sheet_setting.Configured() }

func (astraflowSource) Fetch(ctx context.Context) ([]SourceModel, error) {
	client := astraflow.NewClient(price_sheet_setting.Get().AstraflowApiKey)
	models, err := client.FetchModelPricings(ctx)
	if err != nil {
		return nil, fmt.Errorf("price sheet: fetch astraflow prices: %w", err)
	}

	converted := make([]SourceModel, 0, len(models))
	for _, model := range models {
		converted = append(converted, convertAstraflowModel(model))
	}
	return converted, nil
}

// ValidateAstraflowKey checks a candidate API key against the upstream model
// list so the settings save path can reject invalid keys immediately.
func ValidateAstraflowKey(ctx context.Context, apiKey string) error {
	return astraflow.NewClient(apiKey).Validate(ctx)
}

func convertAstraflowModel(model astraflow.ModelPricing) SourceModel {
	converted := SourceModel{ModelName: model.ID}
	for _, tier := range model.Pricing {
		convertedTier := SourceTier{Condition: tier.Condition}
		for _, rate := range tier.Rates {
			unit := rate.UnitEn
			if unit == "" {
				unit = rate.Unit
			}
			convertedTier.Rates = append(convertedTier.Rates, SourceRate{
				ChargeItem: rate.ChargeItem,
				Price:      float64(rate.Price),
				Unit:       unit,
			})
		}
		converted.Tiers = append(converted.Tiers, convertedTier)
	}
	return converted
}

func init() {
	RegisterSource(astraflowSource{})
}
