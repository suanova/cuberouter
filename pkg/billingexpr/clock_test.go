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
	"time"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/stretchr/testify/require"
)

func TestRunExprWithRequestUsesRequestClockForTimeTiers(t *testing.T) {
	expr := `hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 21 ? tier("peak", p * 6 + c * 10) : tier("offpeak", p * 2 + c * 20)`
	params := billingexpr.TokenParams{P: 100, C: 100, Len: 100}
	shanghai := time.FixedZone("CST", 8*3600)

	dayCost, dayTrace, err := billingexpr.RunExprWithRequest(expr, params, billingexpr.RequestInput{
		Now: time.Date(2026, 11, 19, 10, 0, 0, 0, shanghai),
	})
	require.NoError(t, err)
	require.Equal(t, "peak", dayTrace.MatchedTier)
	require.InDelta(t, 1600.0, dayCost, 1e-9)

	nightCost, nightTrace, err := billingexpr.RunExprWithRequest(expr, params, billingexpr.RequestInput{
		Now: time.Date(2026, 11, 19, 22, 0, 0, 0, shanghai),
	})
	require.NoError(t, err)
	require.Equal(t, "offpeak", nightTrace.MatchedTier)
	require.InDelta(t, 2200.0, nightCost, 1e-9)
}

func TestRunExprWithRequestZeroNowFallsBackToWallClock(t *testing.T) {
	_, trace, err := billingexpr.RunExprWithRequest(`tier("always", p)`, billingexpr.TokenParams{P: 1}, billingexpr.RequestInput{})
	require.NoError(t, err)
	require.Equal(t, "always", trace.MatchedTier)
}
