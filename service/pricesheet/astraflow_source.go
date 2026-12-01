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

// astraflowSource adapts the AstraFlow (星图) UCloud modelverse price list to
// the purchase-source interface.
type astraflowSource struct{}

func (astraflowSource) Key() string   { return astraflowSourceKey }
func (astraflowSource) Label() string { return "星图" }
func (astraflowSource) Enabled() bool { return price_sheet_setting.Configured() }

func (astraflowSource) Fetch(ctx context.Context) ([]SourceModel, error) {
	setting := price_sheet_setting.Get()
	client := astraflow.NewClient(astraflow.Credential{
		PublicKey:  setting.AstraflowPublicApiKey,
		PrivateKey: setting.AstraflowPrivateApiKey,
	})
	groups, err := client.FetchAllModelPrices(ctx)
	if err != nil {
		return nil, fmt.Errorf("price sheet: fetch astraflow prices: %w", err)
	}

	models := make([]SourceModel, 0, len(groups))
	for _, group := range groups {
		models = append(models, convertAstraflowModel(group))
	}
	return models, nil
}

func convertAstraflowModel(group astraflow.ModelPriceGroup) SourceModel {
	converted := SourceModel{
		ModelName:    group.ModelName,
		Manufacturer: group.Manufacturer,
	}
	for _, tier := range group.Tiers {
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
