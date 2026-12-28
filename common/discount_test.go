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
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeDiscountRatio(t *testing.T) {
	cases := []struct {
		name  string
		ratio float64
		want  float64
	}{
		{name: "keeps four-decimal discount", ratio: 0.8575, want: 0.8575},
		{name: "zero falls back to one", ratio: 0, want: 1},
		{name: "negative falls back to one", ratio: -0.1, want: 1},
		{name: "above one falls back to one", ratio: 1.2, want: 1},
		{name: "positive infinity falls back to one", ratio: math.Inf(1), want: 1},
		{name: "negative infinity falls back to one", ratio: math.Inf(-1), want: 1},
		{name: "NaN falls back to one", ratio: math.NaN(), want: 1},
		{name: "one stays one", ratio: 1, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeDiscountRatio(tc.ratio))
		})
	}
}
