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
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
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
	require.True(t, res.ActualQuotaAfterGroupExact.Equal(decimal.RequireFromString("25587.25")))
}
