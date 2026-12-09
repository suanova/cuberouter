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
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/astraflow"
	"github.com/QuantumNous/new-api/setting/security_setting"
)

const astraflowSourceKey = "astraflow"

// astraflowSource adapts the AstraFlow (星图) model API price list to the
// purchase-source interface. Credentials come from the enabled AstraFlow
// channel itself: its key is the platform model API key (the same Bearer key
// used for inference), and GET /v1/models returns the full catalog with
// embedded pricing — no separate price-sheet credential is configured.
type astraflowSource struct{}

func (astraflowSource) Key() string   { return astraflowSourceKey }
func (astraflowSource) Label() string { return "星图" }
func (astraflowSource) Enabled() bool {
	_, _, ok := enabledAstraflowChannel()
	return ok
}

// MatchesChannelBaseURL reports whether a channel's effective base URL points
// at the AstraFlow model API. This is what makes all channels served by
// api.modelverse.cn — including plugin channels such as astraflow-h3 — count
// as the 星图 purchase source.
func (astraflowSource) MatchesChannelBaseURL(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Hostname(), "api.modelverse.cn")
}

func (astraflowSource) Fetch(ctx context.Context) ([]SourceModel, error) {
	channel, apiKey, ok := enabledAstraflowChannel()
	if !ok {
		return nil, fmt.Errorf("price sheet: no enabled AstraFlow channel")
	}
	baseURL := channel.GetBaseURL()
	if baseURL == "" {
		baseURL = astraflow.DefaultBaseURL
	}
	// The relay refuses to send the channel key to a public plaintext base URL;
	// the sync path must apply the same guard before sending the Bearer key.
	if err := common.ValidateHTTPSChannelBaseURL(baseURL, security_setting.GetSecuritySetting().RequireHTTPSChannelBaseURL); err != nil {
		return nil, fmt.Errorf("price sheet: astraflow base url: %w", err)
	}

	client := astraflow.NewClientWithBaseURL(baseURL, apiKey)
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

// enabledAstraflowChannel returns the lowest-id enabled AstraFlow channel that
// carries a usable key, plus that key. Sites with several AstraFlow channels
// therefore always read the same price list.
func enabledAstraflowChannel() (*model.Channel, string, bool) {
	channels, err := model.GetEnabledChannelsByType(constant.ChannelTypeAstraFlow)
	if err != nil {
		return nil, "", false
	}
	for _, channel := range channels {
		for _, key := range channel.GetKeys() {
			key = strings.TrimSpace(key)
			if key != "" {
				return channel, key, true
			}
		}
	}
	return nil, "", false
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
