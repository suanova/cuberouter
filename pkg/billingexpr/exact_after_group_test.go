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

package billingexpr_test

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/stretchr/testify/require"
)

func TestComputeTieredQuotaExactAfterGroup(t *testing.T) {
	expr := `tier("base", p * 1)`
	snap := &billingexpr.BillingSnapshot{
		BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
		GroupRatio: 1.3, QuotaPerUnit: 500000, ExprVersion: 1,
	}
	res, err := billingexpr.ComputeTieredQuota(snap, billingexpr.TokenParams{P: 39365})
	require.NoError(t, err)
	require.Equal(t, 25587, res.ActualQuotaAfterGroup)
	require.Equal(t, "25587.25", res.ActualQuotaAfterGroupExact.String())
	require.Nil(t, res.Clamp)
}

func TestComputeTieredQuotaExactAfterGroupAvoidsFloatConversionError(t *testing.T) {
	expr := `tier("base", p * 1)`
	snap := &billingexpr.BillingSnapshot{
		BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
		GroupRatio: 1.3, QuotaPerUnit: 500000, ExprVersion: 1,
	}
	res, err := billingexpr.ComputeTieredQuota(snap, billingexpr.TokenParams{P: 3970})
	require.NoError(t, err)
	require.Equal(t, 2581, res.ActualQuotaAfterGroup)
	require.Equal(t, "2580.5", res.ActualQuotaAfterGroupExact.String())
	require.Nil(t, res.Clamp)
}

func TestComputeTieredQuotaExactAfterGroupNonFinite(t *testing.T) {
	finiteExpr := `tier("base", p * 1)`
	tests := []struct {
		name       string
		expr       string
		groupRatio float64
		params     billingexpr.TokenParams
		wantQuota  int
		wantKind   common.QuotaClampKind
	}{
		{
			name:       "expression yields NaN",
			expr:       `tier("base", (p * 1e308) - (p * 1e308))`,
			groupRatio: 1,
			params:     billingexpr.TokenParams{P: 1e6},
			wantQuota:  0,
			wantKind:   common.QuotaClampNaN,
		},
		{
			name:       "expression overflows to +Inf",
			expr:       `tier("base", p * 1e308)`,
			groupRatio: 1,
			params:     billingexpr.TokenParams{P: 1e6},
			wantQuota:  common.MaxQuota,
			wantKind:   common.QuotaClampOverflow,
		},
		{
			name:       "group ratio NaN",
			expr:       finiteExpr,
			groupRatio: math.NaN(),
			params:     billingexpr.TokenParams{P: 39365},
			wantQuota:  0,
			wantKind:   common.QuotaClampNaN,
		},
		{
			name:       "group ratio +Inf",
			expr:       finiteExpr,
			groupRatio: math.Inf(1),
			params:     billingexpr.TokenParams{P: 39365},
			wantQuota:  common.MaxQuota,
			wantKind:   common.QuotaClampOverflow,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snap := &billingexpr.BillingSnapshot{
				BillingMode: "tiered_expr", ExprString: tc.expr, ExprHash: billingexpr.ExprHashString(tc.expr),
				GroupRatio: tc.groupRatio, QuotaPerUnit: 500_000, ExprVersion: 1,
			}
			res, err := billingexpr.ComputeTieredQuota(snap, tc.params)
			require.NoError(t, err)
			require.NotNil(t, res.Clamp)
			require.Equal(t, tc.wantKind, res.Clamp.Kind)
			require.Equal(t, tc.wantQuota, res.ActualQuotaAfterGroup)
			require.Equal(t, "0", res.ActualQuotaAfterGroupExact.String())
		})
	}
}

func TestComputeTieredQuotaExactAfterGroupFiniteOverflow(t *testing.T) {
	expr := `tier("base", p * 1000000000000)`
	snap := &billingexpr.BillingSnapshot{
		BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
		GroupRatio: 1, QuotaPerUnit: 500_000, ExprVersion: 1,
	}
	res, err := billingexpr.ComputeTieredQuota(snap, billingexpr.TokenParams{P: 1_000_000_000})
	require.NoError(t, err)
	require.NotNil(t, res.Clamp)
	require.Equal(t, common.QuotaClampOverflow, res.Clamp.Kind)
	require.Equal(t, common.MaxQuota, res.ActualQuotaAfterGroup)
	require.Equal(t, "500000000000000000000", res.ActualQuotaAfterGroupExact.String())
}
