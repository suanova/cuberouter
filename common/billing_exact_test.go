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

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestFormatExactQuota(t *testing.T) {
	cases := []struct{ in, want string }{
		{"39364.383561643835616", "39364.383561643836"},
		{"428082.191780821917808", "428082.191780821918"},
		{"0.1234567890124", "0.123456789012"},
		{"0.1234567890125", "0.123456789013"},
		{"0.300000", "0.3"},
		{"0", "0"},
	}
	for _, tc := range cases {
		d := decimal.RequireFromString(tc.in)
		require.Equal(t, tc.want, FormatExactQuota(d))
	}
}

func TestFormatExactQuotaStatePreservesFullPrecision(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0.4999999999996", "0.4999999999996"},
		{"39364.383561643835616", "39364.383561643835616"},
		{"0.500000", "0.5"},
		{"0", "0"},
	}
	for _, tc := range cases {
		d := decimal.RequireFromString(tc.in)
		require.Equal(t, tc.want, FormatExactQuotaState(d))
	}
	require.Equal(t, "0.5", FormatExactQuota(decimal.RequireFromString("0.4999999999996")))
}

func TestBillingExactConstants(t *testing.T) {
	require.Equal(t, "exact_quota", BillingExactQuotaKey)
	require.Equal(t, "billing_rule_version", BillingRuleVersionKey)
	require.Equal(t, "quota_floor_applied", BillingQuotaFloorAppliedKey)
	require.Equal(t, "quota_rule_version", BillingQuotaRuleVersionKey)
	require.Equal(t, "a1", BillingRuleVersionA1)
	require.Equal(t, "legacy", BillingRuleVersionLegacy)
}
