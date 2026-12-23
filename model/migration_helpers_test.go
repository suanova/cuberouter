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
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TestEnsureLogBillingEventKeyIndex 保护 logs.billing_event_key 的"同一笔账只落一条日志"
// 契约：唯一索引必须被幂等地建出来，NULL 可以重复（历史行没有该键），非 NULL 重复必须被拒。
func TestEnsureLogBillingEventKeyIndex(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, prepareLogBillingEventKeyMigration(db))

	for range 2 {
		require.NoError(t, ensureOrganizationBillingLogIndexes(db))
		assert.True(t, db.Migrator().HasIndex("logs", logBillingEventKeyIndex))
	}

	keys := []*string{nil, nil, stringPtr("billing-event-1")}
	for _, key := range keys {
		require.NoError(t, db.Create(&Log{UserId: 1, Type: 1, BillingEventKey: key}).Error,
			"NULL billing event keys must not collide")
	}

	duplicate := db.Create(&Log{UserId: 1, Type: 1, BillingEventKey: stringPtr("billing-event-1")})
	require.Error(t, duplicate.Error, "a duplicate billing event key must be rejected")

	var total int64
	require.NoError(t, db.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 3, total)
}

func stringPtr(value string) *string { return &value }

// randomSuffix 给一次性 schema / 数据库命名,避免并发或重复运行时互相踩踏。
func randomSuffix() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// mysqlScratchDatabase 在一个一次性数据库里返回连接，避免迁移测试破坏 TEST_MYSQL_DSN 指向的库。
func mysqlScratchDatabase(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	admin, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		sqlDB, dbErr := admin.DB()
		if dbErr == nil {
			_ = sqlDB.Close()
		}
	})

	config, err := mysqlDriver.ParseDSN(dsn)
	require.NoError(t, err)
	scratch := "org_scope_" + randomSuffix()
	require.NoError(t, admin.Exec("CREATE DATABASE ?", clause.Table{Name: scratch}).Error)
	t.Cleanup(func() { _ = admin.Exec("DROP DATABASE ?", clause.Table{Name: scratch}).Error })

	config.DBName = scratch
	db, err := gorm.Open(mysql.Open(config.FormatDSN()), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// postgresScratchSchema 在一次性 schema 内返回连接。SET LOCAL 要求处在事务中,因此连同
// 回滚一起交给 t.Cleanup,测试结束后 schema 与其中的表一起消失。
func postgresScratchSchema(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	scratch := "org_scope_" + randomSuffix()
	require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: scratch}).Error)
	t.Cleanup(func() { _ = db.Exec("DROP SCHEMA ? CASCADE", clause.Table{Name: scratch}).Error })
	require.NoError(t, db.Exec("SET search_path TO ?", clause.Table{Name: scratch}).Error)
	return db
}
