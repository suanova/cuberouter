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

func TestOnboardingChannelIdentity(t *testing.T) {
	for _, tc := range []struct {
		dialect, dsn string
		kind         common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "TEST_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "TEST_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
	} {
		t.Run(tc.dialect, func(t *testing.T) {
			if tc.dsn != "" && os.Getenv(tc.dsn) == "" {
				t.Skip(tc.dsn + " not configured")
			}
			db := openConfiguredModelTestDB(t, tc.dialect)
			orig, main, logDB := DB, common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			common.SetDatabaseTypes(tc.kind, logDB)
			initCol()
			t.Cleanup(func() { DB = orig; common.SetDatabaseTypes(main, logDB); initCol() })
			if tc.dialect == "sqlite" {
				var version string
				require.NoError(t, db.Raw("SELECT sqlite_version()").Scan(&version).Error)
				t.Log("SQLite", version)
			}
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))
			channels := []Channel{
				{Name: "same", Models: "public", Group: "default", Key: "a", Status: common.ChannelStatusEnabled},
				{Name: "same", Models: "public", Group: "default", Key: "b", Status: common.ChannelStatusManuallyDisabled},
			}
			require.NoError(t, BatchInsertChannels(channels))
			require.Positive(t, channels[0].Id)
			require.Positive(t, channels[1].Id)
			require.NotEqual(t, channels[0].Id, channels[1].Id)
			for i, channel := range channels {
				var stored Channel
				require.NoError(t, db.First(&stored, channel.Id).Error)
				assert.Equal(t, channel.Key, stored.Key)
				var ability Ability
				require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&ability).Error)
				assert.Equal(t, "public", ability.Model)
				assert.Equal(t, i == 0, ability.Enabled)
			}
		})
	}
}
