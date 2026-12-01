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

package price_sheet_setting

import "github.com/QuantumNous/new-api/setting/config"

// PriceSheetSetting holds the credentials of the price sheet purchase
// sources. Field names ending in api_key are filtered from the generic
// option listing, so neither key ever reaches the browser.
type PriceSheetSetting struct {
	AstraflowPublicApiKey  string `json:"astraflow_public_api_key"`
	AstraflowPrivateApiKey string `json:"astraflow_private_api_key"`
}

var priceSheetSetting = PriceSheetSetting{}

func init() {
	config.GlobalConfig.Register("price_sheet_setting", &priceSheetSetting)
}

// Get returns the live setting struct. Callers must not persist the pointer.
func Get() *PriceSheetSetting {
	return &priceSheetSetting
}

// Configured reports whether both AstraFlow API keys are present.
func Configured() bool {
	return priceSheetSetting.AstraflowPublicApiKey != "" &&
		priceSheetSetting.AstraflowPrivateApiKey != ""
}
