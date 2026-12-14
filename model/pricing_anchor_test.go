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
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// TestPricingExposesVendorPriceAnchor 锁定供应商定价锚定币种经价目表下发的契约：
// 模型按 vendor_id 继承锚定；无供应商的模型回落到 CNY（站点汇率），
// GetModelPriceAnchor 对未知模型同样返回 CNY，绝不返回空串。
func TestPricingExposesVendorPriceAnchor(t *testing.T) {
	resetPricingEndpointTestTables(t)

	require.NoError(t, DB.Create(&Vendor{
		Id: 1, Name: "usd-vendor", PriceAnchor: VendorPriceAnchorUSD, Status: 1,
	}).Error)
	require.NoError(t, DB.Create(&Vendor{
		Id: 2, Name: "cny-vendor", PriceAnchor: VendorPriceAnchorCNY, Status: 1,
	}).Error)
	insertPricingEndpointChannel(t, 801, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	for _, modelName := range []string{"usd-model", "cny-model", "no-vendor-model"} {
		insertPricingEndpointAbility(t, 801, modelName)
	}
	for _, meta := range []Model{
		{ModelName: "usd-model", VendorID: 1, Status: 1, NameRule: NameRuleExact},
		{ModelName: "cny-model", VendorID: 2, Status: 1, NameRule: NameRuleExact},
	} {
		require.NoError(t, DB.Create(&meta).Error)
	}

	InvalidatePricingCache()
	pricing := pricingByModel(GetPricing())
	require.Contains(t, pricing, "usd-model")
	require.Contains(t, pricing, "cny-model")
	require.Contains(t, pricing, "no-vendor-model")

	require.Equal(t, "USD", pricing["usd-model"].PriceAnchor)
	require.Equal(t, "CNY", pricing["cny-model"].PriceAnchor)
	require.Equal(t, "CNY", pricing["no-vendor-model"].PriceAnchor)

	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
	require.Equal(t, "CNY", GetModelPriceAnchor("unknown-model"))

	vendorAnchors := make(map[string]string)
	for _, vendor := range GetVendors() {
		vendorAnchors[vendor.Name] = vendor.PriceAnchor
	}
	require.Equal(t, "USD", vendorAnchors["usd-vendor"])
	require.Equal(t, "CNY", vendorAnchors["cny-vendor"])
}
