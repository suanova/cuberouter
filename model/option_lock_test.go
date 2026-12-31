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
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOptionRowLockHelpers(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var db *gorm.DB
			if dialect == "sqlite" {
				opened, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "option-lock.db")), &gorm.Config{})
				require.NoError(t, err)
				db = opened
				sqlDB, err := db.DB()
				require.NoError(t, err)
				t.Cleanup(func() { _ = sqlDB.Close() })
			} else {
				db = openOrganizationNameMigrationConfiguredDB(t, dialect)
			}
			require.NoError(t, db.Migrator().DropTable(&Option{}))
			require.NoError(t, db.AutoMigrate(&Option{}))

			previousDB := DB
			DB = db
			common.OptionMapRWMutex.Lock()
			previousOptions := common.OptionMap
			common.OptionMap = map[string]string{}
			common.OptionMapRWMutex.Unlock()
			t.Cleanup(func() {
				DB = previousDB
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
			})

			var current string
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				var err error
				current, err = LockOptionValue(tx, setting.AssetProviderChannelsKey)
				return err
			}))
			assert.Equal(t, setting.AssetProviderChannels2JsonString(), current)

			raw := `{"yiguang":{"channel_id":54}}`
			var checked string
			require.NoError(t, UpdateOptionWithRowLock(setting.AssetProviderChannelsKey, raw, func(tx *gorm.DB, existing string) error {
				checked = existing
				var count int64
				return tx.Model(&Option{}).Count(&count).Error
			}))
			assert.Equal(t, setting.AssetProviderChannels2JsonString(), checked)

			var stored Option
			require.NoError(t, db.Where(&Option{Key: setting.AssetProviderChannelsKey}).First(&stored).Error)
			assert.Equal(t, raw, stored.Value)
			common.OptionMapRWMutex.RLock()
			assert.Equal(t, raw, common.OptionMap[setting.AssetProviderChannelsKey])
			common.OptionMapRWMutex.RUnlock()

			err := UpdateOptionWithRowLock(setting.AssetProviderChannelsKey, `{"other":{"channel_id":54}}`, func(tx *gorm.DB, existing string) error {
				assert.Equal(t, raw, existing)
				return errors.New("conflict")
			})
			require.ErrorContains(t, err, "conflict")
			require.NoError(t, db.Where(&Option{Key: setting.AssetProviderChannelsKey}).First(&stored).Error)
			assert.Equal(t, raw, stored.Value)
			common.OptionMapRWMutex.RLock()
			assert.Equal(t, raw, common.OptionMap[setting.AssetProviderChannelsKey])
			common.OptionMapRWMutex.RUnlock()
		})
	}
}

func TestOptionRowLockSerializesConcurrentWriters(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openOrganizationNameMigrationConfiguredDB(t, dialect)
			require.NoError(t, db.Migrator().DropTable(&Option{}))
			require.NoError(t, db.AutoMigrate(&Option{}))

			previousDB := DB
			DB = db
			common.OptionMapRWMutex.Lock()
			previousOptions := common.OptionMap
			common.OptionMap = map[string]string{}
			common.OptionMapRWMutex.Unlock()
			t.Cleanup(func() {
				DB = previousDB
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
			})

			firstRaw := `{"first":{"channel_id":54}}`
			secondRaw := `{"second":{"channel_id":54}}`
			locked := make(chan struct{})
			release := make(chan struct{})
			firstErr := make(chan error, 1)
			go func() {
				firstErr <- db.Transaction(func(tx *gorm.DB) error {
					if _, err := LockOptionValue(tx, setting.AssetProviderChannelsKey); err != nil {
						return err
					}
					if err := tx.Model(&Option{}).Where(&Option{Key: setting.AssetProviderChannelsKey}).Update("value", firstRaw).Error; err != nil {
						return err
					}
					close(locked)
					<-release
					return nil
				})
			}()
			<-locked

			started := make(chan struct{})
			checked := make(chan struct{})
			observed := make(chan string, 1)
			secondErr := make(chan error, 1)
			go func() {
				close(started)
				secondErr <- UpdateOptionWithRowLock(setting.AssetProviderChannelsKey, secondRaw, func(tx *gorm.DB, existing string) error {
					observed <- existing
					close(checked)
					return nil
				})
			}()
			<-started
			select {
			case <-checked:
				t.Fatal("second writer entered the check before the first transaction committed")
			case <-time.After(150 * time.Millisecond):
			}
			close(release)
			require.NoError(t, <-firstErr)
			require.NoError(t, <-secondErr)
			assert.Equal(t, firstRaw, <-observed)
		})
	}
}
