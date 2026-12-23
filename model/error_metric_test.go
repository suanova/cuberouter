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

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newErrorMetricTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ErrorMetric{}, &ErrorMetricAttempts{}))
	oldDB := DB
	DB = db
	t.Cleanup(func() { DB = oldDB })
	return db
}

func TestErrorMetricUpsertIsIdempotentAndFilters(t *testing.T) {
	newErrorMetricTestDB(t)
	firstBatch := []*ErrorMetric{
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "gateway", Category: "transport", Code: "dns", WriterId: "writer-a", ErrorCount: 2},
		{BucketTs: 60, NodeName: "node-2", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 1},
	}
	firstAttempts := []*ErrorMetricAttempts{{BucketTs: 60, NodeName: "node-1", WriterId: "writer-a", Attempts: 10}}
	require.NoError(t, UpsertErrorMetricsBatch(firstBatch, firstAttempts))
	// Replaying an already committed batch must not double counts.
	require.NoError(t, UpsertErrorMetricsBatch(firstBatch, firstAttempts))

	rows, err := GetErrorMetrics(0, 120, "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, int64(2), rows[0].ErrorCount)
	assert.Equal(t, int64(1), rows[1].ErrorCount)
	attempts, err := GetErrorMetricAttempts(0, 120, "node-1")
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, int64(10), attempts[0].Attempts)

	require.NoError(t, UpsertErrorMetricsBatch([]*ErrorMetric{
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "gateway", Category: "transport", Code: "dns", WriterId: "writer-a", ErrorCount: 3},
	}, []*ErrorMetricAttempts{
		{BucketTs: 60, NodeName: "node-1", WriterId: "writer-a", Attempts: 5},
	}))
	rows, err = GetErrorMetrics(0, 120, "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, int64(3), rows[0].ErrorCount)

	nodeRows, err := GetErrorMetrics(0, 120, "node-2", 0, "")
	require.NoError(t, err)
	require.Len(t, nodeRows, 1)
	assert.Equal(t, "upstream", nodeRows[0].Source)

	none, err := GetErrorMetrics(0, 120, "", 99, "")
	require.NoError(t, err)
	assert.Empty(t, none)

	attempts, err = GetErrorMetricAttempts(0, 120, "node-1")
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, int64(5), attempts[0].Attempts)

	require.NoError(t, DeleteErrorMetricsBefore(30))
	rows, err = GetErrorMetrics(0, 120, "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.NoError(t, DeleteErrorMetricsBefore(61))
	rows, err = GetErrorMetrics(0, 120, "", 0, "")
	require.NoError(t, err)
	assert.Empty(t, rows)
	attempts, err = GetErrorMetricAttempts(0, 120, "")
	require.NoError(t, err)
	assert.Empty(t, attempts)
}

func TestErrorMetricUpsertKeepsDistinctWriters(t *testing.T) {
	newErrorMetricTestDB(t)
	require.NoError(t, UpsertErrorMetricsBatch([]*ErrorMetric{
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 2},
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-b", ErrorCount: 3},
	}, []*ErrorMetricAttempts{
		{BucketTs: 60, NodeName: "node-1", WriterId: "writer-a", Attempts: 4},
		{BucketTs: 60, NodeName: "node-1", WriterId: "writer-b", Attempts: 6},
	}))

	rows, err := GetErrorMetrics(0, 120, "node-1", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, int64(2)+int64(3), rows[0].ErrorCount+rows[1].ErrorCount)
	attempts, err := GetErrorMetricAttempts(0, 120, "node-1")
	require.NoError(t, err)
	require.Len(t, attempts, 2)
	assert.Equal(t, int64(10), attempts[0].Attempts+attempts[1].Attempts)
}

func TestGetErrorMetricsSnapshotReturnsBothTables(t *testing.T) {
	newErrorMetricTestDB(t)
	require.NoError(t, UpsertErrorMetricsBatch([]*ErrorMetric{
		{BucketTs: 60, NodeName: "node-1", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "gateway", Category: "transport", Code: "dns", ErrorCount: 2},
	}, []*ErrorMetricAttempts{
		{BucketTs: 60, NodeName: "node-1", Attempts: 9},
	}))

	metrics, attempts, err := GetErrorMetricsSnapshot(0, 120, "", 0, "")
	require.NoError(t, err)
	require.Len(t, metrics, 1)
	require.Equal(t, int64(2), metrics[0].ErrorCount)
	require.Len(t, attempts, 1)
	require.Equal(t, int64(9), attempts[0].Attempts)
}

func TestErrorMetricKeepsCaseAndTrailingSpaceDimensionsDistinct(t *testing.T) {
	newErrorMetricTestDB(t)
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
