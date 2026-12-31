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
package billingexpr

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepaidUpperBound(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want float64
	}{
		{`tier("simple", p*2 + c*5)`, 300},
		{`c > 10 ? tier("cheap",0) : tier("short",p*3+c*2)`, 340},
		{`(p+c)*(hour("UTC")<8 ? 6 : 1)`, 720},
		{`(p+c)*(param("mode")=="fast" ? 0.2 : 1)`, 120},
		{`len > 300 ? p * 5 : c * 2`, 500},
		{`(cr+cc+cc1h+img+ai+ao+img_o)/10`, 54},
		{`ceil(max(p*0.2, c*2.03))`, 41},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			cost, err := PrepaidUpperBound(tc.expr, 100, 20)
			require.NoError(t, err)
			assert.InDelta(t, tc.want, cost, 1e-8)
		})
	}
	for _, expr := range []string{`p / c`, `1000 - c`, `p * hour("UTC")`, `c > 10 ? 0 : (p - c)`, `c * -1`} {
		_, err := PrepaidUpperBound(expr, 100, 20)
		require.Error(t, err, expr)
	}
}
