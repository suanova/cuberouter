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
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelRenameConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredModelTestDB(t, dialect)
			originalDB, originalType, originalOptions := DB, common.MainDatabaseType(), common.OptionMap
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			common.OptionMap = map[string]string{"ModelRatio": `{"built-in":1}`}
			t.Cleanup(func() {
				DB, common.OptionMap = originalDB, originalOptions
				common.SetMainDatabaseType(originalType)
				initCol()
			})
			require.NoError(t, db.AutoMigrate(&Model{}, &Ability{}, &Option{}))
			require.NoError(t, db.Create(&[]Ability{
				{Model: "bound", Group: "default", ChannelId: 1, Enabled: true},
				{Model: "disabled", Group: "default", ChannelId: 2, Enabled: false},
			}).Error)
			options := []Option{
				{Key: "ModelPrice", Value: `{"free":0,"target":9,"gemini-2.5-flash-thinking-*":3}`},
				{Key: "VideoPrice", Value: `{"movie":{"rows":[{"resolution":"720p","normal_price":1,"off_peak_price":0.5}]}}`},
			}
			require.NoError(t, db.Create(&options).Error)

			for _, tc := range []struct {
				name, from, to   string
				fromRule, toRule int
				blocked          bool
			}{
				{"active binding", "bound", "other", NameRuleExact, NameRuleExact, true},
				{"disabled binding", "disabled", "other", NameRuleExact, NameRuleExact, true},
				{"explicit zero price", "free", "other", NameRuleExact, NameRuleExact, true},
				{"default price", "built-in", "other", NameRuleExact, NameRuleExact, true},
				{"media table", "movie", "other", NameRuleExact, NameRuleExact, true},
				{"shared billing key", "gemini-2.5-flash-thinking-1024", "other", NameRuleExact, NameRuleExact, true},
				{"destination price", "unused", "target", NameRuleExact, NameRuleExact, true},
				{"destination binding", "unused", "bound", NameRuleExact, NameRuleExact, true},
				{"cannot detach by switching rule", "bound", "bound", NameRuleExact, NameRulePrefix, true},
				{"cannot detach by switching and renaming", "free", "other", NameRuleExact, NameRuleSuffix, true},
				{"cannot adopt priced name via rule", "pattern", "target", NameRuleContains, NameRuleExact, true},
				{"rule patterns are not billing keys", "free", "bound", NameRulePrefix, NameRuleSuffix, false},
				{"unbound and unpriced", "unused", "other", NameRuleExact, NameRuleExact, false},
				{"metadata-only changes still allowed", "bound", "bound", NameRuleExact, NameRuleExact, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					current := Model{ModelName: tc.from, NameRule: tc.fromRule, Description: "original", Status: 1}
					require.NoError(t, current.Insert())
					t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&current).Error) })
					require.NoError(t, db.First(&current, current.Id).Error)
					version, err := ModelMetaVersion(current.ModelName, current)
					require.NoError(t, err)
					change := current
					change.ModelName, change.NameRule, change.Description, change.Status = tc.to, tc.toRule, "edited", 0
					err = change.Update(version)
					expected := change
					if tc.blocked {
						require.ErrorIs(t, err, ErrModelNameInUse)
						expected = current
					} else {
						require.NoError(t, err)
					}
					var saved Model
					require.NoError(t, db.First(&saved, current.Id).Error)
					assert.Equal(t, expected.ModelName, saved.ModelName)
					assert.Equal(t, expected.NameRule, saved.NameRule)
					assert.Equal(t, expected.Description, saved.Description)
					assert.Equal(t, expected.Status, saved.Status)
				})
			}
			var after []Option
			require.NoError(t, db.Find(&after).Error)
			assert.ElementsMatch(t, options, after)
		})
	}
}

func TestResolvedModelMetaConfiguredDatabases(t *testing.T) {
	dialects := []string{"sqlite"}
	if os.Getenv("TEST_MYSQL_DSN") != "" {
		dialects = append(dialects, "mysql")
	}
	if os.Getenv("TEST_POSTGRES_DSN") != "" {
		dialects = append(dialects, "postgres")
	}

	for _, dialect := range dialects {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredModelTestDB(t, dialect)
			originalDB := DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			dbType := common.DatabaseTypeSQLite
			switch dialect {
			case "mysql":
				dbType = common.DatabaseTypeMySQL
			case "postgres":
				dbType = common.DatabaseTypePostgreSQL
			}
			common.SetDatabaseTypes(dbType, oldLog)
			initCol()
			t.Cleanup(func() {
				DB = originalDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			require.NoError(t, db.AutoMigrate(&Model{}, &Ability{}, &Vendor{}))

			t.Run("legacy and onboarding creates cannot both commit", func(t *testing.T) {
				const target = "create-race"
				empty, err := ResolveModelMeta(target, 0)
				require.NoError(t, err)
				start := make(chan struct{})
				results := make(chan error, 2)
				go func() {
					<-start
					row := Model{ModelName: target, Description: "legacy"}
					results <- row.Insert()
				}()
				go func() {
					<-start
					description := "workspace"
					_, err := SaveResolvedModelMeta(target, 0, empty.Version, ModelMetaChanges{Description: &description})
					results <- err
				}()
				close(start)
				first, second := <-results, <-results
				require.NotEqual(t, first == nil, second == nil, "exactly one writer must win: %v / %v", first, second)
				stored, err := ResolveModelMeta(target, 0)
				require.NoError(t, err)
				assert.NotZero(t, stored.Model.Id)
				assert.Contains(t, []string{"legacy", "workspace"}, stored.Model.Description)
			})

			const name = "gpt-demo-mini"
			vendor := Vendor{Name: "OpenAI", PriceAnchor: VendorPriceAnchorUSD}
			require.NoError(t, vendor.Insert())
			require.NoError(t, db.Create(&[]Ability{
				{Model: name, Group: "a", ChannelId: 1, Enabled: true},
				{Model: name, Group: "a", ChannelId: 2, Enabled: true},
				{Model: name, Group: "b", ChannelId: 2, Enabled: true},
				{Model: name, Group: "b", ChannelId: 3, Enabled: false},
				{Model: "elsewhere", Group: "b", ChannelId: 4, Enabled: true},
			}).Error)
			defaults, err := ResolveModelMeta(name, 1)
			require.NoError(t, err)
			assert.EqualValues(t, 2, defaults.SharedCount)
			assert.Zero(t, defaults.Model.Id)
			assert.Equal(t, vendor.Id, defaults.Model.VendorID)
			assert.Equal(t, "OpenAI", defaults.InferredVendor)
			assert.Empty(t, defaults.Model.Endpoints)
			assert.Equal(t, 1, defaults.Model.Status)
			assert.Equal(t, 1, defaults.Model.SyncOfficial)

			rules := []Model{
				{ModelName: "demo", NameRule: NameRuleContains, Status: 1},
				{ModelName: "mini", NameRule: NameRuleSuffix, Status: 1},
				{ModelName: "gpt-", NameRule: NameRulePrefix, Status: 0, Tags: "text", Description: "shared", VendorID: vendor.Id},
				{ModelName: "gpt-demo", NameRule: NameRulePrefix, Status: 1},
			}
			for i := range rules {
				require.NoError(t, rules[i].Insert())
			}
			inherited, err := ResolveModelMeta(name, 1)
			require.NoError(t, err)
			assert.Equal(t, rules[2].Id, inherited.Model.Id)
			other, err := ResolveModelMeta("demo-mini", 1)
			require.NoError(t, err)
			assert.Equal(t, rules[1].Id, other.Model.Id)
			reserved, err := ResolveModelMeta("gpt-", 1)
			require.NoError(t, err)
			assert.True(t, reserved.NameInUse)
			_, err = SaveResolvedModelMeta("gpt-", 1, reserved.Version, ModelMetaChanges{})
			require.ErrorIs(t, err, ErrModelMetaConflict)

			description := "custom"
			changes := ModelMetaChanges{Description: &description}
			_, err = SaveResolvedModelMeta(name, 1, defaults.Version, changes)
			require.ErrorIs(t, err, ErrModelMetaConflict)
			exact, err := SaveResolvedModelMeta(name, 1, inherited.Version, changes)
			require.NoError(t, err)
			assert.Equal(t, NameRuleExact, exact.Model.NameRule)
			assert.Equal(t, name, exact.Model.ModelName)
			assert.NotEqual(t, rules[2].Id, exact.Model.Id)
			assert.Equal(t, "text", exact.Model.Tags)
			assert.Equal(t, vendor.Id, exact.Model.VendorID)
			assert.Equal(t, "custom", exact.Model.Description)
			assert.Zero(t, exact.Model.Status)
			assert.Zero(t, exact.Model.SyncOfficial)
			shared, err := GetModelByName("gpt-")
			require.NoError(t, err)
			assert.Equal(t, "shared", shared.Description)
			assert.Equal(t, NameRulePrefix, shared.NameRule)

			// Changing status elsewhere does not update the timestamp.
			require.NoError(t, db.Model(&Model{}).Where("id = ?", exact.Model.Id).Update("status", 1).Error)
			_, err = SaveResolvedModelMeta(name, 1, exact.Version, changes)
			require.ErrorIs(t, err, ErrModelMetaConflict)
			fresh, err := ResolveModelMeta(name, 1)
			require.NoError(t, err)
			clear := ""
			updated, err := SaveResolvedModelMeta(name, 1, fresh.Version, ModelMetaChanges{Tags: &clear})
			require.NoError(t, err)
			assert.Equal(t, exact.Model.Id, updated.Model.Id)
			assert.Equal(t, 1, updated.Model.Status)
			assert.Equal(t, "custom", updated.Model.Description)
			assert.Empty(t, updated.Model.Tags)
			assert.Empty(t, updated.Model.Endpoints)

			// Nullable deleted_at permits duplicate legacy rows in all three engines.
			extra := Model{ModelName: name, Description: "other", Status: 1}
			require.Error(t, extra.Insert(), "the legacy creator must recheck the name at write time")
			// Seed an already-duplicated database without using the protected writer.
			require.NoError(t, db.Create(&extra).Error)
			_, err = ResolveModelMeta(name, 1)
			require.ErrorContains(t, err, "Multiple exact metadata entries")
			_, err = SaveResolvedModelMeta(name, 1, updated.Version, changes)
			require.ErrorContains(t, err, "Multiple exact metadata entries")
			var rows []Model
			require.NoError(t, db.Where("model_name = ?", name).Order("id ASC").Find(&rows).Error)
			require.Len(t, rows, 2)
			assert.Equal(t, "custom", rows[0].Description)
			assert.Equal(t, "other", rows[1].Description)
		})
	}
}

func TestModelMetadataRevisionConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredModelTestDB(t, dialect)
			originalDB, originalType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB = originalDB
				common.SetMainDatabaseType(originalType)
				initCol()
			})
			require.NoError(t, db.AutoMigrate(&Model{}))
			seed := Model{ModelName: "shared-metadata", Status: 1, SyncOfficial: 1, Endpoints: `{"openai":"/chat"}`}
			require.NoError(t, seed.Insert())
			var stale Model
			require.NoError(t, db.First(&stale, seed.Id).Error)
			version, err := ModelMetaVersion(stale.ModelName, stale)
			require.NoError(t, err)
			// Both editors read the same version. The second request must not erase
			// the endpoint that the first one saved while it was in transit.
			first := stale
			first.Endpoints = `{"openai":"/chat","gemini":"/generate"}`
			require.NoError(t, first.Update(version))
			stale.Description = "stale"
			require.ErrorIs(t, stale.Update(version), ErrModelMetaConflict)
			var fresh Model
			require.NoError(t, db.First(&fresh, seed.Id).Error)
			assert.Empty(t, fresh.Description)
			assert.Equal(t, first.Endpoints, fresh.Endpoints)
			version, err = ModelMetaVersion(fresh.ModelName, fresh)
			require.NoError(t, err)
			// The status-only route changes no timestamps.
			require.NoError(t, db.Model(&Model{}).Where("id = ?", seed.Id).Update("status", 0).Error)
			fresh.Description = "another edit"
			require.ErrorIs(t, fresh.Update(version), ErrModelMetaConflict)
			var saved Model
			require.NoError(t, db.First(&saved, seed.Id).Error)
			assert.Zero(t, saved.Status)
			assert.Empty(t, saved.Description)
			assert.Equal(t, first.Endpoints, saved.Endpoints)
		})
	}
}
