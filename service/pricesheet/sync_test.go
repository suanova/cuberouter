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
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupPriceSheetServiceDB swaps in a private SQLite database holding the
// price sheet tables and restores the package-level globals on cleanup.
func setupPriceSheetServiceDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMemoryCache := common.MemoryCacheEnabled

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/price-sheet-service.db"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	common.MemoryCacheEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		if sqlDB, closeErr := db.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.MemoryCacheEnabled = previousMemoryCache
		common.SetDatabaseTypes(previousMainType, previousLogType)
	})
	require.NoError(t, db.AutoMigrate(
		&model.PriceSheetSnapshot{},
		&model.PriceSheetDiscount{},
		&model.Channel{},
		&model.Ability{},
	))
	return db
}

type fakeSource struct {
	key    string
	label  string
	models []SourceModel
	err    error
}

func (f fakeSource) Key() string   { return f.key }
func (f fakeSource) Label() string { return f.label }
func (f fakeSource) Enabled() bool { return true }
func (f fakeSource) MatchesChannelBaseURL(string) bool {
	return false
}
func (f fakeSource) Fetch(context.Context) ([]SourceModel, error) {
	return f.models, f.err
}

func TestRunSyncWritesAllSourcesInOnePass(t *testing.T) {
	setupPriceSheetServiceDB(t)

	source := fakeSource{
		key:    "fake",
		label:  "Fake",
		models: []SourceModel{{ModelName: "star-model"}},
	}
	result, err := RunSync(context.Background(), SyncDeps{
		Sources: []PurchaseSource{source},
		LoadLocal: func() ([]LocalModel, error) {
			return []LocalModel{{ModelName: "local-model", Input: 1, Output: 2}}, nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, BusinessDate(time.Now()), result.Date)
	assert.Equal(t, 1, result.SourceCounts["fake"])
	assert.Equal(t, 1, result.SourceCounts[LocalSourceKey])

	date, rows, err := model.LatestPriceSheetSnapshots("fake", result.Date)
	require.NoError(t, err)
	assert.Equal(t, result.Date, date)
	require.Len(t, rows, 1)
	assert.Equal(t, "star-model", rows[0].ModelName)

	_, localRows, err := model.LatestPriceSheetSnapshots(LocalSourceKey, result.Date)
	require.NoError(t, err)
	require.Len(t, localRows, 1)
	assert.Equal(t, "local-model", localRows[0].ModelName)
}

func TestRunSyncAbortsWithoutPartialWrites(t *testing.T) {
	setupPriceSheetServiceDB(t)

	_, err := RunSync(context.Background(), SyncDeps{
		Sources: []PurchaseSource{fakeSource{key: "fake", label: "Fake", err: errors.New("upstream down")}},
		LoadLocal: func() ([]LocalModel, error) {
			return []LocalModel{{ModelName: "local-model", Input: 1, Output: 2}}, nil
		},
	})
	require.Error(t, err)

	today := BusinessDate(time.Now())
	for _, source := range []string{"fake", LocalSourceKey} {
		date, rows, readErr := model.LatestPriceSheetSnapshots(source, today)
		require.NoError(t, readErr)
		assert.Empty(t, date, source)
		assert.Empty(t, rows, source)
	}
}

func TestRunSyncFailsWithoutEnabledSources(t *testing.T) {
	setupPriceSheetServiceDB(t)

	_, err := RunSync(context.Background(), SyncDeps{
		Sources: nil,
		LoadLocal: func() ([]LocalModel, error) {
			return []LocalModel{{ModelName: "local-model", Input: 1, Output: 2}}, nil
		},
	})
	require.Error(t, err)

	_, localRows, readErr := model.LatestPriceSheetSnapshots(LocalSourceKey, BusinessDate(time.Now()))
	require.NoError(t, readErr)
	assert.Empty(t, localRows)
}

func TestRunSyncRejectsEmptySourceCatalog(t *testing.T) {
	setupPriceSheetServiceDB(t)

	_, err := RunSync(context.Background(), SyncDeps{
		Sources: []PurchaseSource{fakeSource{key: "fake", label: "Fake"}},
		LoadLocal: func() ([]LocalModel, error) {
			return []LocalModel{{ModelName: "local-model", Input: 1, Output: 2}}, nil
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no models")

	today := BusinessDate(time.Now())
	for _, source := range []string{"fake", LocalSourceKey} {
		date, rows, readErr := model.LatestPriceSheetSnapshots(source, today)
		require.NoError(t, readErr)
		assert.Empty(t, date, source)
		assert.Empty(t, rows, source)
	}
}
