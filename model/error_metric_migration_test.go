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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestErrorMetricMySQLBinaryCollationMigration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}
	db := mysqlScratchDatabase(t, dsn)
	require.NoError(t, db.AutoMigrate(&ErrorMetric{}, &ErrorMetricAttempts{}))
	require.NoError(t, ensureErrorMetricMySQLBinaryCollation(db))
	require.NoError(t, ensureErrorMetricMySQLBinaryCollation(db), "migration must be idempotent")

	for _, spec := range errorMetricMySQLBinaryColumns {
		var collation string
		require.NoError(t, db.Raw(
			"SELECT COLLATION_NAME FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
			spec.Table, spec.Column,
		).Scan(&collation).Error)
		assert.Equal(t, errorMetricMySQLNoPadCollation, collation, "%s.%s", spec.Table, spec.Column)
	}

	// AutoMigrate on the next startup must not revert the NO PAD collation.
	require.NoError(t, db.AutoMigrate(&ErrorMetric{}, &ErrorMetricAttempts{}))
	for _, spec := range errorMetricMySQLBinaryColumns {
		var collation string
		require.NoError(t, db.Raw(
			"SELECT COLLATION_NAME FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
			spec.Table, spec.Column,
		).Scan(&collation).Error)
		assert.Equal(t, errorMetricMySQLNoPadCollation, collation, "%s.%s after AutoMigrate", spec.Table, spec.Column)
	}

	oldDB := DB
	DB = db
	t.Cleanup(func() { DB = oldDB })

	require.NoError(t, UpsertErrorMetricsBatch([]*ErrorMetric{
		{BucketTs: 60, NodeName: "Node-1", ChannelId: 7, ModelName: "m", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 2},
		{BucketTs: 60, NodeName: "Node-1", ChannelId: 7, ModelName: "M", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 3},
		{BucketTs: 60, NodeName: "Node-1", ChannelId: 7, ModelName: "m ", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 5},
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ModelName: "m", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 4},
	}, []*ErrorMetricAttempts{
		{BucketTs: 60, NodeName: "Node-1", WriterId: "writer-a", Attempts: 5},
		{BucketTs: 60, NodeName: "node-1", WriterId: "writer-a", Attempts: 6},
	}))

	rows, err := GetErrorMetrics(0, 120, "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 4)
	upperModel, err := GetErrorMetrics(0, 120, "", 0, "M")
	require.NoError(t, err)
	require.Len(t, upperModel, 1)
	assert.Equal(t, int64(3), upperModel[0].ErrorCount)
	trailingSpace, err := GetErrorMetrics(0, 120, "", 0, "m ")
	require.NoError(t, err)
	require.Len(t, trailingSpace, 1)
	assert.Equal(t, int64(5), trailingSpace[0].ErrorCount)
	lowerNode, err := GetErrorMetrics(0, 120, "node-1", 0, "m")
	require.NoError(t, err)
	require.Len(t, lowerNode, 1)
	assert.Equal(t, int64(4), lowerNode[0].ErrorCount)
	attempts, err := GetErrorMetricAttempts(0, 120, "node-1")
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, int64(6), attempts[0].Attempts)
}

func TestGetErrorMetricsMySQLFiltersUseBinaryComparison(t *testing.T) {
	recorder := &migrationSQLRecorder{}
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8mb4&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DisableAutomaticPing: true,
		DryRun:               true,
		Logger:               recorder,
	})
	require.NoError(t, err)

	_, err = getErrorMetricsWithDB(db, 0, 120, "Node-1", 0, "Model-M")
	require.NoError(t, err)
	_, err = getErrorMetricAttemptsWithDB(db, 0, 120, "Node-1")
	require.NoError(t, err)
	joined := strings.Join(recorder.snapshot(), "\n")
	assert.Contains(t, joined, "CAST(node_name AS BINARY) = CAST(")
	assert.Contains(t, joined, "CAST(model_name AS BINARY) = CAST(")
}
