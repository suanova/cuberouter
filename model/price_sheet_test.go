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
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupPriceSheetTestDB swaps in a private SQLite database holding only the
// price sheet tables, and restores the package-level globals on cleanup.
func setupPriceSheetTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	originalDB, originalLogDB := DB, LOG_DB
	originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()
	originalRedisEnabled := common.RedisEnabled

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/price-sheet.db"), &gorm.Config{})
	require.NoError(t, err)
	DB = db
	LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	initCol()
	t.Cleanup(func() {
		if sqlDB, closeErr := db.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
		DB, LOG_DB = originalDB, originalLogDB
		common.SetDatabaseTypes(originalMainType, originalLogType)
		common.RedisEnabled = originalRedisEnabled
		initCol()
	})
	require.NoError(t, DB.AutoMigrate(&PriceSheetSnapshot{}, &PriceSheetDiscount{}))
	return db
}

func TestReplacePriceSheetSnapshotsReplacesDateSource(t *testing.T) {
	setupPriceSheetTestDB(t)

	require.NoError(t, ReplacePriceSheetSnapshots("2026-11-30", map[string]map[string]string{
		"astraflow": {"old": `{"m":0}`},
	}))
	require.NoError(t, ReplacePriceSheetSnapshots("2026-12-01", map[string]map[string]string{
		"astraflow": {"m1": `{"m":1}`, "m2": `{"m":2}`},
		"local":     {"m1": `{"l":1}`},
	}))
	require.NoError(t, ReplacePriceSheetSnapshots("2026-12-01", map[string]map[string]string{
		"astraflow": {"m1": `{"m":99}`},
	}))

	date, rows, err := LatestPriceSheetSnapshots("astraflow", "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01", date)
	require.Len(t, rows, 1)
	assert.Equal(t, "m1", rows[0].ModelName)
	assert.Equal(t, `{"m":99}`, rows[0].Payload)

	_, older, err := LatestPriceSheetSnapshots("astraflow", "2026-11-30")
	require.NoError(t, err)
	require.Len(t, older, 1)
	assert.Equal(t, "old", older[0].ModelName)

	_, localRows, err := LatestPriceSheetSnapshots("local", "2026-12-01")
	require.NoError(t, err)
	require.Len(t, localRows, 1)
	assert.Equal(t, "m1", localRows[0].ModelName)
}

func TestLatestPriceSheetSnapshotsFallsBackToEarlierDate(t *testing.T) {
	setupPriceSheetTestDB(t)

	require.NoError(t, ReplacePriceSheetSnapshots("2026-11-29", map[string]map[string]string{
		"astraflow": {"a": `{"p":"a"}`},
	}))
	require.NoError(t, ReplacePriceSheetSnapshots("2026-11-30", map[string]map[string]string{
		"astraflow": {"b": `{"p":"b"}`},
	}))

	date, rows, err := LatestPriceSheetSnapshots("astraflow", "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-30", date)
	require.Len(t, rows, 1)
	assert.Equal(t, "b", rows[0].ModelName)

	date, rows, err = LatestPriceSheetSnapshots("astraflow", "2026-11-29")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-29", date)
	require.Len(t, rows, 1)

	date, rows, err = LatestPriceSheetSnapshots("astraflow", "2026-11-28")
	require.NoError(t, err)
	assert.Empty(t, date)
	assert.Empty(t, rows)
}

func TestReplacePriceSheetDiscountsReplacesColumn(t *testing.T) {
	setupPriceSheetTestDB(t)

	require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"a": 0.9, "b": 0.8}, 1))
	require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0801", map[string]float64{"c": 0.5}, 3))
	require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"a": 0.7}, 2))
	require.NoError(t, ReplacePriceSheetDiscounts("ali", "0714", map[string]float64{"a": 0.5}, 4))

	discounts, err := PriceSheetDiscounts("astraflow", "0714")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"a": 0.7}, discounts)

	aliDiscounts, err := PriceSheetDiscounts("ali", "0714")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"a": 0.5}, aliDiscounts)

	var row PriceSheetDiscount
	require.NoError(t, DB.Where("source = ? AND date_col = ? AND model_name = ?", "astraflow", "0714", "a").First(&row).Error)
	assert.InDelta(t, 0.7, row.Value, 1e-9)
	assert.Equal(t, 2, row.UploadedBy)

	other, err := PriceSheetDiscounts("astraflow", "0801")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"c": 0.5}, other)

	cols, err := PriceSheetDiscountDateCols("astraflow")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"0714", "0801"}, cols)

	aliCols, err := PriceSheetDiscountDateCols("ali")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"0714"}, aliCols)
}

func TestPriceSheetStoreConfiguredDatabases(t *testing.T) {
	dialects := []string{"sqlite"}
	if strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN")) != "" {
		dialects = append(dialects, "mysql")
	}
	if strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")) != "" {
		dialects = append(dialects, "postgres")
	}

	for _, dialect := range dialects {
		t.Run(dialect, func(t *testing.T) {
			originalDB, originalLogDB := DB, LOG_DB
			originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()

			db := openConfiguredModelTestDB(t, dialect)
			DB = db
			LOG_DB = db
			dbType := common.DatabaseTypeSQLite
			switch dialect {
			case "mysql":
				dbType = common.DatabaseTypeMySQL
			case "postgres":
				dbType = common.DatabaseTypePostgreSQL
			}
			common.SetDatabaseTypes(dbType, dbType)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = originalDB, originalLogDB
				common.SetDatabaseTypes(originalMainType, originalLogType)
				initCol()
			})

			// Migration must be idempotent across repeated startups.
			require.NoError(t, DB.AutoMigrate(&PriceSheetSnapshot{}, &PriceSheetDiscount{}, &SystemTask{}, &SystemTaskLock{}))
			require.NoError(t, DB.AutoMigrate(&PriceSheetSnapshot{}, &PriceSheetDiscount{}, &SystemTask{}, &SystemTaskLock{}))

			require.NoError(t, ReplacePriceSheetSnapshots("2026-12-01", map[string]map[string]string{
				"astraflow": {"m1": `{"p":1}`},
			}))
			date, rows, err := LatestPriceSheetSnapshots("astraflow", "2026-12-02")
			require.NoError(t, err)
			assert.Equal(t, "2026-12-01", date)
			require.Len(t, rows, 1)
			assert.Equal(t, `{"p":1}`, rows[0].Payload)

			require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"m1": 0.9}, 5))
			require.NoError(t, ReplacePriceSheetDiscounts("ali", "0714", map[string]float64{"m1": 0.5}, 5))
			discounts, err := PriceSheetDiscounts("astraflow", "0714")
			require.NoError(t, err)
			assert.Equal(t, map[string]float64{"m1": 0.9}, discounts)

			aliDiscounts, err := PriceSheetDiscounts("ali", "0714")
			require.NoError(t, err)
			assert.Equal(t, map[string]float64{"m1": 0.5}, aliDiscounts)

			// Lease-fenced write: commit only while the task still holds its
			// lease; a lost lease must abort without touching the snapshot.
			task, err := CreateSystemTask(SystemTaskTypePriceSheetSync, nil, nil)
			require.NoError(t, err)
			now := common.GetTimestamp()
			require.NoError(t, DB.Model(task).Updates(map[string]any{
				"status":     SystemTaskStatusRunning,
				"locked_by":  "runner-a",
				"updated_at": now,
			}).Error)
			require.NoError(t, DB.Create(&SystemTaskLock{
				Type:        SystemTaskTypePriceSheetSync,
				TaskID:      task.TaskID,
				LockedBy:    "runner-a",
				LockedUntil: now + 60,
				UpdatedAt:   now,
			}).Error)

			require.NoError(t, ReplacePriceSheetSnapshotsLeased("2026-12-02", map[string]map[string]string{
				"astraflow": {"m2": `{"p":2}`},
			}, task.TaskID, "runner-a"))
			_, leasedRows, err := LatestPriceSheetSnapshots("astraflow", "2026-12-02")
			require.NoError(t, err)
			require.Len(t, leasedRows, 1)
			assert.Equal(t, "m2", leasedRows[0].ModelName)

			err = ReplacePriceSheetSnapshotsLeased("2026-12-03", map[string]map[string]string{
				"astraflow": {"m3": `{"p":3}`},
			}, task.TaskID, "runner-b")
			require.ErrorIs(t, err, ErrSystemTaskLockLost)
			var rejected int64
			require.NoError(t, DB.Model(&PriceSheetSnapshot{}).Where("date = ?", "2026-12-03").Count(&rejected).Error)
			assert.Zero(t, rejected)
		})
	}
}

func TestReplacePriceSheetDiscountColumnsSkipsEmptyColumns(t *testing.T) {
	setupPriceSheetTestDB(t)

	require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"a": 0.9}, 1))
	require.NoError(t, ReplacePriceSheetDiscounts("astraflow", "0715", map[string]float64{"b": 0.8}, 1))

	require.NoError(t, ReplacePriceSheetDiscountColumns("astraflow", map[string]map[string]float64{
		"0714": {"a": 0.7},
		"0715": {},
	}, 2))

	updated, err := PriceSheetDiscounts("astraflow", "0714")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"a": 0.7}, updated)

	kept, err := PriceSheetDiscounts("astraflow", "0715")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"b": 0.8}, kept)
}

// TestPriceSheetLeaseFenceWaitsForRowLock covers the case CodeRabbit raised:
// the lease check must use the time sampled after the task row lock is
// acquired, so a lease that expires while waiting for another transaction
// cannot commit. The holder transaction keeps the task row locked past the
// lease expiry; the fenced writer has to wait, then must see the expiry.
func TestPriceSheetLeaseFenceWaitsForRowLock(t *testing.T) {
	dialects := []string{}
	if strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN")) != "" {
		dialects = append(dialects, "mysql")
	}
	if strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")) != "" {
		dialects = append(dialects, "postgres")
	}
	if len(dialects) == 0 {
		t.Skip("TEST_MYSQL_DSN / TEST_POSTGRES_DSN are not configured")
	}

	for _, dialect := range dialects {
		t.Run(dialect, func(t *testing.T) {
			originalDB, originalLogDB := DB, LOG_DB
			originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()
			db := openConfiguredModelTestDB(t, dialect)
			DB = db
			LOG_DB = db
			dbType := common.DatabaseTypeMySQL
			if dialect == "postgres" {
				dbType = common.DatabaseTypePostgreSQL
			}
			common.SetDatabaseTypes(dbType, dbType)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = originalDB, originalLogDB
				common.SetDatabaseTypes(originalMainType, originalLogType)
				initCol()
			})

			require.NoError(t, DB.AutoMigrate(&PriceSheetSnapshot{}, &PriceSheetDiscount{}, &SystemTask{}, &SystemTaskLock{}))

			task, err := CreateSystemTask(SystemTaskTypePriceSheetSync, nil, nil)
			require.NoError(t, err)
			now := common.GetTimestamp()
			require.NoError(t, DB.Model(task).Updates(map[string]any{
				"status":     SystemTaskStatusRunning,
				"locked_by":  "runner-a",
				"updated_at": now,
			}).Error)
			require.NoError(t, DB.Create(&SystemTaskLock{
				Type:        SystemTaskTypePriceSheetSync,
				TaskID:      task.TaskID,
				LockedBy:    "runner-a",
				LockedUntil: now + 1,
				UpdatedAt:   now,
			}).Error)

			// Hold the task row in a competing transaction until after the
			// lease expires, so the fenced writer waits inside the lock and
			// samples the clock afterwards.
			holderReady := make(chan struct{})
			releaseHolder := make(chan struct{})
			holderErr := make(chan error, 1)
			go func() {
				holderErr <- DB.Transaction(func(tx *gorm.DB) error {
					var rows []SystemTask
					if err := lockForUpdate(tx).
						Where("task_id = ?", task.TaskID).
						Find(&rows).Error; err != nil {
						return err
					}
					close(holderReady)
					<-releaseHolder
					return nil
				})
			}()
			select {
			case <-holderReady:
			case err := <-holderErr:
				require.NoError(t, err, "holder failed before acquiring the row lock")
				t.Fatal("holder exited before acquiring the row lock")
			case <-time.After(10 * time.Second):
				t.Fatal("holder did not acquire the row lock in time")
			}

			writeDone := make(chan error, 1)
			go func() {
				writeDone <- ReplacePriceSheetSnapshotsLeased("2026-12-03", map[string]map[string]string{
					"astraflow": {"m3": `{"p":3}`},
				}, task.TaskID, "runner-a")
			}()

			// Let the lease expire well before the writer may proceed, so the
			// assertion holds even if the sampled clock ticks differently.
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if common.GetTimestamp() > now+2 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			close(releaseHolder)
			require.NoError(t, <-holderErr)

			require.ErrorIs(t, <-writeDone, ErrSystemTaskLockLost)
			var rejected int64
			require.NoError(t, DB.Model(&PriceSheetSnapshot{}).Where("date = ?", "2026-12-03").Count(&rejected).Error)
			assert.Zero(t, rejected)
		})
	}
}
