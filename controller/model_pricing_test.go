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

package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestModelPricingValidation(t *testing.T) {
	for _, tc := range []struct {
		name, values string
		valid        bool
	}{
		{"free request", `{"ModelPrice":0}`, true},
		{"zero cache ratio", `{"ModelRatio":1,"CacheRatio":0}`, true},
		{"expression", `{"billing_setting.billing_expr":"p*2+c","billing_setting.billing_mode":"tiered_expr"}`, true},
		{"video", `{"VideoPrice":{"rows":[{"resolution":"720p","normal_price":1,"off_peak_price":0.5}]}}`, true},
		{"image", `{"ImagePrice":{"rows":[{"tier":"fast","price":1}]}}`, true},
		{"negative", `{"ModelPrice":-1}`, false},
		{"empty", `{}`, false},
		{"unknown option", `{"ModelRatio":1,"GroupRatio":0}`, false},
		{"mixed prices", `{"ModelRatio":1,"ModelPrice":0}`, false},
		{"null", `{"ModelRatio":null}`, false},
		{"missing expression", `{"billing_setting.billing_mode":"tiered_expr"}`, false},
		{"negative expression", `{"billing_setting.billing_expr":"-1","billing_setting.billing_mode":"tiered_expr"}`, false},
		{"empty video prices", `{"VideoPrice":{"rows":[]}}`, false},
		{"missing image price", `{"ImagePrice":{"rows":[{"tier":"fast"}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := model.ModelPricing{Name: "demo", Version: "current"}
			require.NoError(t, common.UnmarshalJsonStr(tc.values, &change.Values))
			err := validateModelPricing(change)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestModelPricingFixedCompletionRatio(t *testing.T) {
	change := model.ModelPricing{Name: "gpt-5", Version: "current"}
	require.NoError(t, common.UnmarshalJsonStr(`{"ModelRatio":1,"CompletionRatio":2}`, &change.Values))
	require.Error(t, validateModelPricing(change))
	require.NoError(t, common.UnmarshalJsonStr(`{"ModelRatio":1,"CompletionRatio":8}`, &change.Values))
	require.NoError(t, validateModelPricing(change))
	// Names containing a slash can explicitly override otherwise locked rates.
	change.Name = "provider/claude-3-demo"
	require.NoError(t, common.UnmarshalJsonStr(`{"ModelRatio":1,"CompletionRatio":2}`, &change.Values))
	require.NoError(t, validateModelPricing(change))
}
