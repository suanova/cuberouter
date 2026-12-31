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
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type optionLockSQLLogger struct {
	mu   sync.Mutex
	sqls []string
}

func (l *optionLockSQLLogger) LogMode(logger.LogLevel) logger.Interface { return l }

func (l *optionLockSQLLogger) Info(context.Context, string, ...interface{}) {}

func (l *optionLockSQLLogger) Warn(context.Context, string, ...interface{}) {}

func (l *optionLockSQLLogger) Error(context.Context, string, ...interface{}) {}

func (l *optionLockSQLLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	l.mu.Lock()
	l.sqls = append(l.sqls, sql)
	l.mu.Unlock()
}

func (l *optionLockSQLLogger) contains(substr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, sql := range l.sqls {
		if strings.Contains(strings.ToUpper(sql), strings.ToUpper(substr)) {
			return true
		}
	}
	return false
}

func setOptionLockTestDatabaseType(t *testing.T, dialect string) {
	t.Helper()
	previousMainType := common.MainDatabaseType()
	previousLogType := common.LogDatabaseType()
	switch dialect {
	case "mysql":
		common.SetDatabaseTypes(common.DatabaseTypeMySQL, common.DatabaseTypeMySQL)
	case "postgres":
		common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	default:
		common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	}
	t.Cleanup(func() {
		common.SetDatabaseTypes(previousMainType, previousLogType)
	})
}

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
			setOptionLockTestDatabaseType(t, dialect)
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

			capture := &optionLockSQLLogger{}
			captureDB := db.Session(&gorm.Session{Logger: capture})
			var current string
			require.NoError(t, captureDB.Transaction(func(tx *gorm.DB) error {
				var err error
				current, err = LockOptionValue(tx, setting.AssetProviderChannelsKey)
				return err
			}))
			assert.Equal(t, setting.AssetProviderChannels2JsonString(), current)
			if dialect == "sqlite" {
				assert.False(t, capture.contains("FOR UPDATE"), "sqlite must not emit FOR UPDATE")
			} else {
				assert.True(t, capture.contains("FOR UPDATE"), "expected SELECT ... FOR UPDATE on %s", dialect)
			}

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
			setOptionLockTestDatabaseType(t, dialect)
			require.NoError(t, db.Migrator().DropTable(&Option{}))
			require.NoError(t, db.AutoMigrate(&Option{}))
			require.NoError(t, db.Create(&Option{
				Key:   setting.AssetProviderChannelsKey,
				Value: setting.AssetProviderChannels2JsonString(),
			}).Error)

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
			var releaseOnce sync.Once
			releaseFirst := func() {
				releaseOnce.Do(func() { close(release) })
			}
			var wg sync.WaitGroup
			firstErr := make(chan error, 1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				firstErr <- db.Transaction(func(tx *gorm.DB) error {
					if _, err := LockOptionValue(tx, setting.AssetProviderChannelsKey); err != nil {
						return err
					}
					close(locked)
					<-release
					return tx.Model(&Option{}).
						Where(&Option{Key: setting.AssetProviderChannelsKey}).
						Update("value", firstRaw).Error
				})
			}()
			t.Cleanup(func() {
				releaseFirst()
				wg.Wait()
			})
			select {
			case <-locked:
			case err := <-firstErr:
				t.Fatalf("first transaction failed before locking the option row: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the first transaction to lock the option row")
			}

			started := make(chan struct{})
			checked := make(chan struct{})
			observed := make(chan string, 1)
			secondErr := make(chan error, 1)
			wg.Add(1)
			go func() {
				defer wg.Done()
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
			case err := <-secondErr:
				t.Fatalf("second writer returned before the first transaction committed: %v", err)
			case <-time.After(150 * time.Millisecond):
			}
			releaseFirst()
			require.NoError(t, <-firstErr)
			require.NoError(t, <-secondErr)
			assert.Equal(t, firstRaw, <-observed)
			var stored Option
			require.NoError(t, db.Where(&Option{Key: setting.AssetProviderChannelsKey}).First(&stored).Error)
			assert.Equal(t, secondRaw, stored.Value)
			common.OptionMapRWMutex.RLock()
			assert.Equal(t, secondRaw, common.OptionMap[setting.AssetProviderChannelsKey])
			common.OptionMapRWMutex.RUnlock()
		})
	}
}
