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

package model

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPricingEffectiveCompletionRatio(t *testing.T) {
	// PUT builds its response before publishing options to the live relay.
	previous := ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(previous)) })
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"custom":7,"gpt-4o":6,"vendor/claude-3-test":4}`))

	for _, tc := range []struct {
		name, entry, raw string
		want             float64
	}{
		{"custom", "", "", 1},
		{"gpt-4o", "", "", 4},
		{"gemini-2.5-pro", "", "", 8},
		{"free", "free", "0", 0},
		{"gpt-5", "gpt-5", "3", 8},
		{"vendor/claude-3-test", "", "", 5},
		{"vendor/claude-3-test", "vendor/claude-3-test", "2.5", 2.5},
		{"gemini-2.5-flash-thinking-4096", "gemini-2.5-flash-thinking-*", "5", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ratios := make(map[string]json.RawMessage)
			if tc.entry != "" {
				ratios[tc.entry] = json.RawMessage(tc.raw)
			}
			snapshot, err := pricingMaps{"CompletionRatio": ratios}.snapshot(tc.name)
			require.NoError(t, err)
			data, err := common.Marshal(snapshot)
			require.NoError(t, err)
			var response struct {
				Effective *float64           `json:"effectiveCompletionRatio"`
				Values    map[string]float64 `json:"values"`
			}
			require.NoError(t, common.Unmarshal(data, &response))
			require.NotNil(t, response.Effective)
			assert.Equal(t, tc.want, *response.Effective)
			if tc.entry == "" {
				assert.NotContains(t, response.Values, "CompletionRatio")
			}
		})
	}
}

func TestModelPricingInvalidCompletionRatioIsNotFree(t *testing.T) {
	for _, raw := range []string{"null", "-1", `"invalid"`} {
		tables := pricingMaps{"CompletionRatio": {"custom": json.RawMessage(raw)}}
		snapshot, err := tables.snapshot("custom")
		require.NoError(t, err)
		assert.Nil(t, snapshot.EffectiveCompletionRatio, raw)
	}
}

func TestModelPricingTransaction(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredModelTestDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Option{}))
			originalDB, originalType, originalOptions := DB, common.MainDatabaseType(), common.OptionMap
			originalRatio := ratio_setting.ModelRatio2JSONString()
			originalPrice := ratio_setting.ModelPrice2JSONString()
			originalCompletion := ratio_setting.CompletionRatio2JSONString()
			originalCache := ratio_setting.CacheRatio2JSONString()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			common.OptionMap = map[string]string{"ModelRatio": `{"default":3}`}
			t.Cleanup(func() {
				DB, common.OptionMap = originalDB, originalOptions
				common.SetMainDatabaseType(originalType)
				initCol()
				require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(originalRatio))
				require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(originalPrice))
				require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(originalCompletion))
				require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(originalCache))
			})

			originalModes, err := common.Marshal(billing_setting.GetBillingModeCopy())
			require.NoError(t, err)
			originalExprs, err := common.Marshal(billing_setting.GetBillingExprCopy())
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, updateOptionMap("billing_setting.billing_expr", string(originalExprs)))
				require.NoError(t, updateOptionMap("billing_setting.billing_mode", string(originalModes)))
			})

			// Older global settings may contain the JSON literal null. A corrupt
			// map must still fail closed, never erase other models on a write.
			require.NoError(t, db.Save(&Option{Key: "ModelPrice", Value: "[]"}).Error)
			_, err = GetModelPricing("alpha")
			require.Error(t, err)
			require.NoError(t, db.Save(&Option{Key: "ModelPrice", Value: " null "}).Error)
			a, err := GetModelPricing("alpha")
			require.NoError(t, err)
			b, err := GetModelPricing("beta")
			require.NoError(t, err)
			a.Values["ModelRatio"] = json.RawMessage("0")
			a.Values["CompletionRatio"] = json.RawMessage("2")
			b.Values["ModelRatio"] = json.RawMessage("1.5")
			// Concurrent edits to distinct model names share an option row.
			results := make(chan error, 2)
			for _, change := range []ModelPricing{a, b} {
				go func() {
					_, err := UpdateModelPricing(change)
					results <- err
				}()
			}
			require.NoError(t, <-results)
			require.NoError(t, <-results)
			assert.Equal(t, map[string]float64{"default": 3, "alpha": 0, "beta": 1.5}, ratio_setting.GetModelRatioCopy())
			var row Option
			require.NoError(t, db.First(&row, &Option{Key: "ModelRatio"}).Error)
			assert.JSONEq(t, `{"default":3,"alpha":0,"beta":1.5}`, row.Value)

			current, err := GetModelPricing("alpha")
			require.NoError(t, err)
			require.Equal(t, json.RawMessage("0"), current.Values["ModelRatio"])
			current.Values = map[string]json.RawMessage{"ModelPrice": json.RawMessage("0.5")}
			_, err = UpdateModelPricing(current)
			require.NoError(t, err)
			_, err = UpdateModelPricing(current)
			require.ErrorIs(t, err, ErrPricingConflict)
			reloaded, err := GetModelPricing("alpha")
			require.NoError(t, err)
			assert.Equal(t, current.Values, reloaded.Values)
			assert.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingModeCopy()["alpha"])
			assert.NotContains(t, ratio_setting.GetModelRatioCopy(), "alpha")
			assert.NotContains(t, ratio_setting.GetCompletionRatioCopy(), "alpha")
			assert.Equal(t, 1.5, ratio_setting.GetModelRatioCopy()["beta"])

			// A peer can re-enable inheritance without changing the price.
			// An old form must not silently undo that decision on save.
			require.NoError(t, db.Save(&Option{Key: "billing_setting.billing_mode", Value: `{"beta":"ratio"}`}).Error)
			_, err = UpdateModelPricing(reloaded)
			require.ErrorIs(t, err, ErrPricingConflict)
			reloaded, err = GetModelPricing("alpha")
			require.NoError(t, err)

			// Removing an expression must preserve an explicit ordinary mode
			// even after a periodic refresh, so aliases do not inherit again.
			reloaded.Values = map[string]json.RawMessage{
				"billing_setting.billing_mode": json.RawMessage(`"tiered_expr"`),
				"billing_setting.billing_expr": json.RawMessage(`"p*2+c"`),
			}
			tiered, err := UpdateModelPricing(reloaded)
			require.NoError(t, err)
			assert.Equal(t, "tiered_expr", billing_setting.GetBillingMode("alpha"))
			assert.Contains(t, tiered.Values, "ModelPrice")
			tiered.Values = map[string]json.RawMessage{"ModelRatio": json.RawMessage("2")}
			_, err = UpdateModelPricing(tiered)
			require.NoError(t, err)
			loadOptionsFromDatabase()
			assert.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingModeCopy()["alpha"])
			_, found := billing_setting.GetBillingExpr("alpha")
			assert.False(t, found)
			_, fixed := ratio_setting.GetModelPrice("alpha", false)
			assert.False(t, fixed)
			assert.Equal(t, 2.0, ratio_setting.GetModelRatioCopy()["alpha"])
			// A failed second map must roll back the first, including live config.
			require.NoError(t, db.Save(&Option{Key: "CompletionRatio", Value: `{"unrelated":"broken"}`}).Error)
			b, err = GetModelPricing("beta")
			require.NoError(t, err)
			b.Values["ModelRatio"] = json.RawMessage("9")
			b.Values["CompletionRatio"] = json.RawMessage("3")
			_, err = UpdateModelPricing(b)
			require.Error(t, err)
			b, err = GetModelPricing("beta")
			require.NoError(t, err)
			assert.Equal(t, json.RawMessage("1.5"), b.Values["ModelRatio"])
			assert.Equal(t, 1.5, ratio_setting.GetModelRatioCopy()["beta"])

			wildcard, err := GetModelPricing("gemini-2.5-flash-thinking-8192")
			require.NoError(t, err)
			require.Equal(t, "gemini-2.5-flash-thinking-*", wildcard.BillingKey)
			wildcard.Values["ModelRatio"] = json.RawMessage("3")
			wildcard.Values["CacheRatio"] = json.RawMessage("0")
			_, err = UpdateModelPricing(wildcard)
			require.NoError(t, err)
			assert.Contains(t, ratio_setting.GetCacheRatioCopy(), wildcard.Name)
			assert.NotContains(t, ratio_setting.GetCacheRatioCopy(), wildcard.BillingKey)
			assert.Equal(t, 3.0, ratio_setting.GetModelRatioCopy()[wildcard.BillingKey])
			// Resolution tables are local to the exact name. Switching to one
			// must not erase the rates shared by other thinking-budget variants.
			t.Cleanup(func() {
				for _, key := range []string{"ImagePrice", "VideoPrice"} {
					original := originalOptions[key]
					if original == "" {
						original = "{}"
					}
					require.NoError(t, updateOptionMap(key, original))
				}
			})
			require.NoError(t, UpdateOption("CompletionRatio", `{"gemini-2.5-flash-thinking-*":5}`))
			require.NoError(t, UpdateOption("ModelPrice", `{"gemini-2.5-flash-thinking-*":0.3}`))
			sibling, err := GetModelPricing("gemini-2.5-flash-thinking-4096")
			require.NoError(t, err)
			for _, table := range []struct{ key, rows string }{
				{"ImagePrice", `{"rows":[{"tier":"fast","price":0.5}]}`},
				{"VideoPrice", `{"rows":[{"resolution":"720p","normal_price":1,"off_peak_price":0.5}]}`},
			} {
				media, err := GetModelPricing(wildcard.Name)
				require.NoError(t, err)
				media.Values = map[string]json.RawMessage{table.key: json.RawMessage(table.rows)}
				saved, err := UpdateModelPricing(media)
				require.NoError(t, err)
				assert.Contains(t, saved.Values, table.key)
				assert.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingModeCopy()[wildcard.Name])
				live, err := GetModelPricing(sibling.Name)
				require.NoError(t, err)
				assert.Equal(t, sibling, live)
				_, image := ratio_setting.GetImagePrice(wildcard.Name)
				_, video := ratio_setting.GetVideoPrice(wildcard.Name)
				assert.Equal(t, table.key == "ImagePrice", image)
				assert.Equal(t, table.key == "VideoPrice", video)
			}
		})
	}
}
