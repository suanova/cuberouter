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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestAttachBillingExact(t *testing.T) {
	other := map[string]interface{}{"model_ratio": 1.0}
	AttachBillingExact(other, decimal.RequireFromString("39364.383561643835616"))
	require.Equal(t, "39364.383561643836", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	require.Equal(t, 1.0, other["model_ratio"])
}
