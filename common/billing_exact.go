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

package common

import "github.com/shopspring/decimal"

// Billing exact-quota log contract. Exact quota is the pre-round decimal
// amount recorded alongside the integer quota so reconciliation can recover
// the true upstream cost.
const (
	BillingExactQuotaKey        = "exact_quota"
	BillingRuleVersionKey       = "billing_rule_version"
	BillingQuotaFloorAppliedKey = "quota_floor_applied"
	BillingQuotaRuleVersionKey  = "quota_rule_version"
	BillingRuleVersionA1        = "a1"
	BillingRuleVersionLegacy    = "legacy"
)

// FormatExactQuota renders a pre-round quota amount as the canonical decimal
// string stored in other["exact_quota"]: at most 12 fractional digits,
// trailing zeros trimmed, no scientific notation, and "0" for zero.
func FormatExactQuota(d decimal.Decimal) string {
	return d.Round(12).String()
}

// FormatExactQuotaState renders a pre-round quota amount for persisted billing
// arithmetic state (TaskBillingContext.ExactQuota) without rounding, so later
// settlements and refunds start from the same decimal value. Log output must
// keep using FormatExactQuota.
func FormatExactQuotaState(d decimal.Decimal) string {
	return d.String()
}
