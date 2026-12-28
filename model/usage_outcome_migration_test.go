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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// runUsageOutcomeColumnsMigration verifies the schema contract shared by all
// three dialects: a fresh database and a repeated startup both create the
// outcome/discount columns, a representative previous-release table gains them
// without touching legacy rows, and the columns default to the "unset" sentinel
// (empty / 0) so readers can distinguish old rows from normalized writes.
func runUsageOutcomeColumnsMigration(t *testing.T, db *gorm.DB) {
	t.Helper()

	t.Run("fresh schema and repeated migration", func(t *testing.T) {
		require.NoError(t, db.Migrator().DropTable(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))

		require.True(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.True(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))

		require.NoError(t, db.Exec("INSERT INTO logs (user_id, type, quota) VALUES (?, ?, ?)", 7, LogTypeConsume, 100).Error)
		var storedLog Log
		require.NoError(t, db.Where("user_id = ?", 7).First(&storedLog).Error)
		assert.Empty(t, storedLog.Outcome, "outcome default must be empty")
		assert.Zero(t, storedLog.DiscountRatio, "discount ratio default must be 0, not 1")

		writtenLog := &Log{UserId: 8, Type: LogTypeConsume, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8575}
		require.NoError(t, db.Create(writtenLog).Error)
		var reloadedLog Log
		require.NoError(t, db.First(&reloadedLog, writtenLog.Id).Error)
		assert.Equal(t, UsageOutcomeSuccess, reloadedLog.Outcome)
		assert.Equal(t, 0.8575, reloadedLog.DiscountRatio)

		legacyTask := &Task{UserId: 8, Quota: 100}
		require.NoError(t, db.Omit("DiscountRatio").Create(legacyTask).Error)
		var storedTask Task
		require.NoError(t, db.First(&storedTask, legacyTask.ID).Error)
		assert.Zero(t, storedTask.DiscountRatio)

		legacyMJ := &Midjourney{UserId: 8, Quota: 100}
		require.NoError(t, db.Omit("DiscountRatio").Create(legacyMJ).Error)
		var storedMJ Midjourney
		require.NoError(t, db.First(&storedMJ, legacyMJ.Id).Error)
		assert.Zero(t, storedMJ.DiscountRatio)
	})

	t.Run("upgrade from previous release keeps legacy rows unset", func(t *testing.T) {
		require.NoError(t, db.Migrator().DropTable(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		// Remove the columns introduced by this change so the tables represent
		// the latest released schema before the upgrade.
		require.NoError(t, db.Migrator().DropColumn(&Log{}, "Outcome"))
		require.NoError(t, db.Migrator().DropColumn(&Log{}, "DiscountRatio"))
		require.NoError(t, db.Migrator().DropColumn(&Task{}, "DiscountRatio"))
		require.NoError(t, db.Migrator().DropColumn(&Midjourney{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.False(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))

		legacyLog := &Log{UserId: 21, Type: LogTypeConsume, RequestId: "legacy-log", Quota: 123}
		require.NoError(t, db.Omit("Outcome", "DiscountRatio").Create(legacyLog).Error)
		legacyTask := &Task{UserId: 21, RequestId: "legacy-task", Quota: 456}
		require.NoError(t, db.Omit("DiscountRatio").Create(legacyTask).Error)
		legacyMJ := &Midjourney{UserId: 21, RequestId: "legacy-mj", Quota: 789}
		require.NoError(t, db.Omit("DiscountRatio").Create(legacyMJ).Error)

		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))

		require.True(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.True(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))
		assert.True(t, db.Migrator().HasIndex(&Log{}, "idx_logs_request_id"))
		assert.True(t, db.Migrator().HasIndex(&Task{}, "idx_tasks_request_id"))
		assert.True(t, db.Migrator().HasIndex(&Midjourney{}, "idx_midjourneys_request_id"))

		var storedLog Log
		require.NoError(t, db.Where("request_id = ?", legacyLog.RequestId).First(&storedLog).Error)
		assert.Equal(t, 123, storedLog.Quota)
		assert.Empty(t, storedLog.Outcome)
		assert.Zero(t, storedLog.DiscountRatio)

		var storedTask Task
		require.NoError(t, db.Where("request_id = ?", legacyTask.RequestId).First(&storedTask).Error)
		assert.Equal(t, 456, storedTask.Quota)
		assert.Zero(t, storedTask.DiscountRatio)

		var storedMJ Midjourney
		require.NoError(t, db.Where("request_id = ?", legacyMJ.RequestId).First(&storedMJ).Error)
		assert.Equal(t, 789, storedMJ.Quota)
		assert.Zero(t, storedMJ.DiscountRatio)
	})
}

func TestUsageOutcomeColumns(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			runUsageOutcomeColumnsMigration(t, openConfiguredBillingTestDB(t, dialect))
		})
	}
}

func TestUsageOutcomeColumnsInClickHouseLogDDL(t *testing.T) {
	// CREATE TABLE IF NOT EXISTS leaves deployed tables untouched, so the
	// startup ALTER path must also declare the usage outcome columns.
	ddl := make(map[string]string, len(clickHouseLogScopeColumns))
	for _, column := range clickHouseLogScopeColumns {
		ddl[column.name] = column.ddl
	}
	assert.Equal(t, "String DEFAULT ''", ddl["outcome"])
	assert.Equal(t, "Float64 DEFAULT 0", ddl["discount_ratio"])

	createSQL := clickHouseLogCreateTableSQL(0)
	assert.Contains(t, createSQL, "outcome String DEFAULT ''")
	assert.Contains(t, createSQL, "discount_ratio Float64 DEFAULT 0")
}
