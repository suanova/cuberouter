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
			require.NoError(t, extra.Insert())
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
