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

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// testTaskUpdateQuotaAndPrivateData 验证任务结算的 quota + private_data 联合回写
// 只更新这两列：BillingContext.ExactQuota 持久化/重载一致，并发写入的 status/
// progress 等列不被覆盖。SQLite 与外部 MySQL/PostgreSQL 共用同一断言。
func testTaskUpdateQuotaAndPrivateData(t *testing.T, db *gorm.DB) {
	t.Helper()
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	require.NoError(t, db.AutoMigrate(&Task{}))
	task := &Task{
		TaskID:    "task_update_quota_exact",
		UserId:    1,
		Quota:     100,
		Status:    TaskStatusInProgress,
		Progress:  "30%",
		Data:      []byte(`{"provider":"keep"}`),
		CreatedAt: 1000,
		UpdatedAt: 1000,
		PrivateData: TaskPrivateData{
			UpstreamTaskID: "upstream-exact-1",
			BillingContext: &TaskBillingContext{
				ModelPrice:         0.02,
				GroupRatio:         1,
				OriginModelName:    "test-model",
				ExactQuota:         "100.5",
				BillingRuleVersion: common.BillingRuleVersionA1,
			},
		},
	}
	require.NoError(t, db.Create(task).Error)

	// 模拟轮询期间并发完成的终态更新：后续 quota/private_data 回写不得覆盖它。
	require.NoError(t, db.Model(&Task{}).Where("id = ?", task.ID).Updates(map[string]any{
		"status":   TaskStatusSuccess,
		"progress": "100%",
	}).Error)
	// 模拟 Responses bridge 在结算快照之后写入 background 标志：结算回写不得
	// 用旧快照把它覆盖回 false。
	require.NoError(t, SetTaskResponsesBackground(task.ID))

	task.Quota = 250
	task.PrivateData.BillingContext.ExactQuota = "249.75"
	require.NoError(t, task.UpdateQuotaAndPrivateData())

	var stored Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, 250, stored.Quota)
	assert.Equal(t, TaskStatus(TaskStatusSuccess), stored.Status)
	assert.Equal(t, "100%", stored.Progress)
	assert.True(t, stored.PrivateData.ResponsesBackground)
	assert.Equal(t, "upstream-exact-1", stored.PrivateData.UpstreamTaskID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "249.75", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, common.BillingRuleVersionA1, stored.PrivateData.BillingContext.BillingRuleVersion)
	assert.Equal(t, 0.02, stored.PrivateData.BillingContext.ModelPrice)
	assert.Equal(t, 1.0, stored.PrivateData.BillingContext.GroupRatio)
	assert.Equal(t, "test-model", stored.PrivateData.BillingContext.OriginModelName)

	// 反向顺序：结算精确值已落库后，bridge 写 background 标志也不得覆盖它。
	require.NoError(t, SetTaskResponsesBackground(task.ID))
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.True(t, stored.PrivateData.ResponsesBackground)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "249.75", stored.PrivateData.BillingContext.ExactQuota)
}

func TestUpdateQuotaAndPrivateDataSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/task-update-quota.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	testTaskUpdateQuotaAndPrivateData(t, db)
}

func TestUpdateQuotaAndPrivateDataMySQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}
	testTaskUpdateQuotaAndPrivateData(t, mysqlScratchDatabase(t, dsn))
}

func TestUpdateQuotaAndPrivateDataPostgreSQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db := postgresScratchSchema(t, dsn)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	testTaskUpdateQuotaAndPrivateData(t, db)
}
