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
// sources. The AstraFlow key is the platform model API key (the same Bearer
// key the AstraFlow channel uses for inference); it reads the full model list
// and pricing from GET https://api.modelverse.cn/v1/models. The key name ends
// in api_key, so the generic option listing filters it from responses.
type PriceSheetSetting struct {
	AstraflowApiKey string `json:"astraflow_api_key"`
}

var priceSheetSetting = PriceSheetSetting{}

func init() {
	config.GlobalConfig.Register("price_sheet_setting", &priceSheetSetting)
}

// Get returns the live setting struct. Callers must not persist the pointer.
func Get() *PriceSheetSetting {
	return &priceSheetSetting
}

// Configured reports whether the AstraFlow API key is present.
func Configured() bool {
	return priceSheetSetting.AstraflowApiKey != ""
}
