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

package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

// AttachBillingExact writes the exact pre-round quota and rule version into
// log other fields. Callers must only invoke it when the exact amount is
// finite and no saturation clamp occurred.
func AttachBillingExact(other map[string]interface{}, exact decimal.Decimal) {
	if other == nil {
		return
	}
	other[common.BillingExactQuotaKey] = common.FormatExactQuota(exact)
	other[common.BillingRuleVersionKey] = common.BillingRuleVersionA1
}
