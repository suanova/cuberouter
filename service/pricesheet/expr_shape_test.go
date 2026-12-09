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

package pricesheet

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func affineTestSchema() map[string]usageSchemaField {
	return map[string]usageSchemaField{
		"seconds":    {Type: "number", Unit: "second"},
		"units":      {Type: "number", Unit: "count"},
		"tokens":     {Type: "number", Unit: "token"},
		"resolution": {Type: "string", Enum: []string{"720p", "1080p"}},
		"sound":      {Type: "string", Enum: []string{"on", "off"}},
	}
}

func TestIsAffineTaskExpr(t *testing.T) {
	cases := []struct {
		name string
		expr string
		want bool
	}{
		{
			name: "flat unit price",
			expr: `tier("base", u("seconds") * 0.4)`,
			want: true,
		},
		{
			name: "constant plus multiple numeric terms",
			expr: `tier("base", 0.1 + u("seconds") * 0.4 + u("units") * 0.05)`,
			want: true,
		},
		{
			name: "token lane with scale divisor",
			expr: `tier("base", u("tokens") * 9.8 / 1000000)`,
			want: true,
		},
		{
			name: "enum tier conditions",
			expr: `u("resolution") == "1080p" ? tier("pro", u("seconds") * 0.8) : ` +
				`tier("std", u("seconds") * 0.4)`,
			want: true,
		},
		{
			name: "chained enum tier conditions",
			expr: `u("resolution") == "1080p" && u("sound") == "on" ? tier("pro", u("seconds") * 0.8) : ` +
				`u("resolution") == "1080p" ? tier("hd", u("seconds") * 0.6) : tier("std", u("seconds") * 0.4)`,
			want: true,
		},
		{
			name: "enum conditional multiplier",
			expr: `tier("1080p", u("seconds") * (u("resolution") == "1080p" ? 0.4 : 0.2))`,
			want: true,
		},
		{
			name: "request property multiplier",
			expr: `tier("base", u("tokens") * 1.5 / 1000000) * ` +
				`(param("service_tier") == "fast" ? 2 : 1)`,
			want: true,
		},
		{
			name: "version prefix",
			expr: `v1:tier("base", u("seconds") * 0.4)`,
			want: true,
		},
		{
			// A rate that changes at a threshold is piecewise; samples at 0,
			// 1, and 2 see only the low branch.
			name: "piecewise numeric rate",
			expr: `tier("base", u("seconds") > 2 ? u("seconds") * 0.8 : u("seconds") * 0.4)`,
			want: false,
		},
		{
			name: "quadratic term",
			expr: `tier("base", u("seconds") * u("seconds") * 0.4)`,
			want: false,
		},
		{
			name: "numeric fact interaction",
			expr: `tier("base", u("seconds") * u("units") * 2)`,
			want: false,
		},
		{
			name: "division by numeric fact",
			expr: `tier("base", 60 / u("seconds") * 0.4)`,
			want: false,
		},
		{
			name: "function of numeric fact",
			expr: `tier("base", max(u("seconds"), 1) * 0.4)`,
			want: false,
		},
		{
			name: "dynamic usage key",
			expr: `tier("base", u(header("usage-key")) * 2)`,
			want: false,
		},
		{
			name: "syntax error",
			expr: `tier("base",`,
			want: false,
		},
	}

	schema := affineTestSchema()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isAffineTaskExpr(tc.expr, schema))
		})
	}
}
