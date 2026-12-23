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
package perfmetrics

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupErrorMetricsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ErrorMetric{}, &model.ErrorMetricAttempts{}))

	previousDB := model.DB
	model.DB = db
	previousNode := common.NodeName
	previousUpsert := errorMetricsUpsert
	previousLookup := errorChannelNameLookup
	previousSnapshot := errorMetricsSnapshot
	previousWriterId := errorMetricWriterId
	resetErrorBucketsForTest()
	errorMetricsUpsert = model.UpsertErrorMetricsBatch
	errorMetricsSnapshot = model.GetErrorMetricsSnapshot
	errorMetricWriterId = "test-writer"
	errorChannelNameLookup = func(id int64) string {
		if id == 0 {
			return ""
		}
		return fmt.Sprintf("up-%d", id)
	}
	t.Cleanup(func() {
		resetErrorBucketsForTest()
		model.DB = previousDB
		common.NodeName = previousNode
		errorMetricsUpsert = previousUpsert
		errorChannelNameLookup = previousLookup
		errorMetricsSnapshot = previousSnapshot
		errorMetricWriterId = previousWriterId
	})
	return db
}

func TestRecordRelayOutcomeBucketsAndFlushes(t *testing.T) {
	db := setupErrorMetricsTestDB(t)
	common.NodeName = "node-1"
	attr := &errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"}

	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7}, 180) // rollover, success-only minute

	require.Len(t, pendingErrorBuckets, 1)

	// Failure keeps the bucket pending for a retry.
	errorMetricsUpsert = func([]*model.ErrorMetric, []*model.ErrorMetricAttempts) error {
		return errors.New("db down")
	}
	flushCompletedErrorBucketsUntil(240)
	require.Len(t, pendingErrorBuckets, 2)
	assert.Empty(t, inflightErrorBuckets)

	errorMetricsUpsert = model.UpsertErrorMetricsBatch
	flushCompletedErrorBucketsUntil(240)
	require.Empty(t, pendingErrorBuckets)
	assert.Empty(t, inflightErrorBuckets)

	var rows []model.ErrorMetric
	require.NoError(t, db.Order("bucket_ts").Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Equal(t, int64(120), rows[0].BucketTs)
	assert.Equal(t, "node-1", rows[0].NodeName)
	assert.Equal(t, int64(7), rows[0].ChannelId)
	assert.Equal(t, "up-7", rows[0].ChannelName)
	assert.Equal(t, "m1", rows[0].ModelName)
	assert.Equal(t, "gateway", rows[0].Source)
	assert.Equal(t, "transport", rows[0].Category)
	assert.Equal(t, "dns", rows[0].Code)
	assert.Equal(t, int64(1), rows[0].ErrorCount)

	var attempts []model.ErrorMetricAttempts
	require.NoError(t, db.Order("bucket_ts").Find(&attempts).Error)
	require.Len(t, attempts, 2)
	assert.Equal(t, int64(120), attempts[0].BucketTs)
	assert.Equal(t, int64(2), attempts[0].Attempts)
	assert.Equal(t, int64(180), attempts[1].BucketTs)
	assert.Equal(t, int64(1), attempts[1].Attempts)
}

func TestFlushAttemptsForAllActiveNodes(t *testing.T) {
	db := setupErrorMetricsTestDB(t)
	attr := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}

	common.NodeName = "node-1"
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, 300)
	common.NodeName = "node-2"
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7}, 300)

	flushCompletedErrorBucketsUntil(360)

	var attempts []model.ErrorMetricAttempts
	require.NoError(t, db.Order("node_name").Find(&attempts).Error)
	require.Len(t, attempts, 2)
	assert.Equal(t, "node-1", attempts[0].NodeName)
	assert.Equal(t, int64(1), attempts[0].Attempts)
	assert.Equal(t, "node-2", attempts[1].NodeName)
	assert.Equal(t, int64(1), attempts[1].Attempts)
}

func TestFlushQueryHandoffKeepsBucketVisibleOnce(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "handoff-node"
	attr := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7}, 180)

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once
	var releaseOnce sync.Once
	releaseFlush := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFlush()
	errorMetricsUpsert = func(metrics []*model.ErrorMetric, attempts []*model.ErrorMetricAttempts) error {
		enteredOnce.Do(func() { close(entered) })
		<-release
		return model.UpsertErrorMetricsBatch(metrics, attempts)
	}

	flushDone := make(chan struct{})
	go func() {
		flushCompletedErrorBucketsUntil(240)
		close(flushDone)
	}()
	<-entered

	type queryResult struct {
		result ErrorQueryResult
		err    error
	}
	queryDone := make(chan queryResult, 1)
	go func() {
		result, err := queryErrors(ErrorQueryParams{Hours: 24}, 300)
		queryDone <- queryResult{result: result, err: err}
	}()

	releaseFlush()
	<-flushDone
	res := <-queryDone
	require.NoError(t, res.err)
	require.Len(t, res.result.Series, 2)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 1, Attempts: 2}, res.result.Series[0])
	assert.Equal(t, ErrorSeriesPoint{Ts: 180, Attempts: 1}, res.result.Series[1])
	require.Len(t, res.result.Breakdown.ByChannel, 1)
	assert.Equal(t, "up-7", res.result.Breakdown.ByChannel[0].ChannelName)
	assert.Empty(t, inflightErrorBuckets)
	assert.Empty(t, pendingErrorBuckets)
}

func TestQueryErrorsCoordinatesWithLocalFlush(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "version-node"
	errA := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}
	errB := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "429"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: errA}, 120)

	snapshotEntered := make(chan struct{})
	releaseSnapshot := make(chan struct{})
	var snapshotOnce sync.Once
	previousSnapshot := errorMetricsSnapshot
	errorMetricsSnapshot = func(startTs, endTs int64, node string, channelId int64, modelName string) ([]model.ErrorMetric, []model.ErrorMetricAttempts, error) {
		snapshotOnce.Do(func() {
			close(snapshotEntered)
			<-releaseSnapshot
		})
		return previousSnapshot(startTs, endTs, node, channelId, modelName)
	}
	t.Cleanup(func() { errorMetricsSnapshot = previousSnapshot })

	type queryResult struct {
		result ErrorQueryResult
		err    error
	}
	queryDone := make(chan queryResult, 1)
	go func() {
		result, err := queryErrors(ErrorQueryParams{Hours: 24}, 300)
		queryDone <- queryResult{result: result, err: err}
	}()
	<-snapshotEntered

	// A newer bucket version arrives while the query is between its hot snapshot
	// and DB read; the local flush must wait for the query to finish.
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: errB}, 120)
	flushDone := make(chan struct{})
	go func() {
		flushCompletedErrorBucketsUntil(180)
		close(flushDone)
	}()

	close(releaseSnapshot)
	first := <-queryDone
	require.NoError(t, first.err)
	require.Len(t, first.result.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 1, Attempts: 1}, first.result.Series[0])

	<-flushDone
	second, err := queryErrors(ErrorQueryParams{Hours: 24}, 300)
	require.NoError(t, err)
	require.Len(t, second.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 2, Attempts: 2}, second.Series[0])
}

func TestQueryErrorsIncludesSuccessOnlyAttempts(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "success-only-node"
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1"}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1"}, 180)
	flushCompletedErrorBucketsUntil(240)

	result, err := queryErrors(ErrorQueryParams{Hours: 24, Node: "success-only-node"}, 300)
	require.NoError(t, err)
	require.Len(t, result.Series, 2)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Attempts: 1}, result.Series[0])
	assert.Equal(t, ErrorSeriesPoint{Ts: 180, Attempts: 1}, result.Series[1])
	assert.Empty(t, result.Breakdown.ByCategory)
}

func TestQueryErrorsMergesDBAndHotBucketsAndAggregates(t *testing.T) {
	setupErrorMetricsTestDB(t)
	require.NoError(t, model.UpsertErrorMetricsBatch([]*model.ErrorMetric{
		{BucketTs: 960, NodeName: "node-1", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "gateway", Category: "transport", Code: "dns", ErrorCount: 2},
		{BucketTs: 960, NodeName: "node-2", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "upstream", Category: "http", Code: "500", ErrorCount: 1},
		{BucketTs: 1020, NodeName: "node-1", ChannelId: 8, ChannelName: "up-8", ModelName: "m2", Source: "client", Category: "request", Code: "400", ErrorCount: 3},
	}, []*model.ErrorMetricAttempts{
		{BucketTs: 960, NodeName: "node-1", Attempts: 10},
		{BucketTs: 960, NodeName: "node-2", Attempts: 4},
		{BucketTs: 1020, NodeName: "node-1", Attempts: 20},
	}))

	// Hot (unflushed) bucket at ts=1080.
	common.NodeName = "node-1"
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m3", ChannelId: 9, Attribution: &errattribution.Attribution{
		Source: errattribution.SourceUpstream, Category: "http", Code: "429",
	}}, 1080)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m3", ChannelId: 9}, 1080)

	result, err := queryErrors(ErrorQueryParams{Hours: 24}, 1200)
	require.NoError(t, err)
	require.Equal(t, int64(60), result.StepSeconds)
	require.Len(t, result.Series, 3)
	assert.Equal(t, ErrorSeriesPoint{Ts: 960, Upstream: 1, Gateway: 2, Attempts: 14}, result.Series[0])
	assert.Equal(t, ErrorSeriesPoint{Ts: 1020, Client: 3, Attempts: 20}, result.Series[1])
	assert.Equal(t, ErrorSeriesPoint{Ts: 1080, Upstream: 1, Attempts: 2}, result.Series[2])

	require.Len(t, result.Breakdown.ByCategory, 4)
	assert.Equal(t, "client", result.Breakdown.ByCategory[0].Source)
	assert.Equal(t, int64(3), result.Breakdown.ByCategory[0].Count)

	require.Len(t, result.Breakdown.ByNode, 2)
	node1 := result.Breakdown.ByNode[0]
	assert.Equal(t, "node-1", node1.NodeName)
	assert.Equal(t, int64(6), node1.Count)
	assert.Equal(t, int64(960), node1.FirstTs)
	assert.Equal(t, int64(1080), node1.LastTs)
	assert.Equal(t, "client", node1.TopSource)
	assert.Equal(t, "request", node1.TopCategory)
	assert.Equal(t, "400", node1.TopCode)

	require.Len(t, result.Breakdown.ByChannel, 3)
	assert.Equal(t, int64(7), result.Breakdown.ByChannel[0].ChannelId)
	assert.Equal(t, int64(3), result.Breakdown.ByChannel[0].Count)
	assert.Equal(t, int64(9), result.Breakdown.ByChannel[2].ChannelId)
	assert.Equal(t, "up-9", result.Breakdown.ByChannel[2].ChannelName)

	require.Len(t, result.Breakdown.ByModel, 3)

	// Channel/model filters slice errors/breakdown and omit node-wide attempts
	// so consumers cannot derive a misleading filtered error rate.
	filtered, err := queryErrors(ErrorQueryParams{Hours: 24, ChannelId: 7}, 1200)
	require.NoError(t, err)
	require.Len(t, filtered.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 960, Upstream: 1, Gateway: 2}, filtered.Series[0])
	require.Len(t, filtered.Breakdown.ByCategory, 2)
	require.Len(t, filtered.Breakdown.ByChannel, 1)

	modelFiltered, err := queryErrors(ErrorQueryParams{Hours: 24, Model: "m1"}, 1200)
	require.NoError(t, err)
	require.Len(t, modelFiltered.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 960, Upstream: 1, Gateway: 2}, modelFiltered.Series[0])
	require.Len(t, modelFiltered.Breakdown.ByModel, 1)

	// Node filter narrows both counts and attempts.
	node2, err := queryErrors(ErrorQueryParams{Hours: 24, Node: "node-2"}, 1200)
	require.NoError(t, err)
	require.Len(t, node2.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 960, Upstream: 1, Attempts: 4}, node2.Series[0])
	require.Len(t, node2.Breakdown.ByNode, 1)
}

func TestQueryErrorsDeduplicatesHotAndPersistedByExactKey(t *testing.T) {
	setupErrorMetricsTestDB(t)
	require.NoError(t, model.UpsertErrorMetricsBatch([]*model.ErrorMetric{
		{BucketTs: 120, NodeName: "dedup-node", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "test-writer", ErrorCount: 2},
		{BucketTs: 120, NodeName: "dedup-node", ChannelId: 8, ChannelName: "up-8", ModelName: "m2", Source: "gateway", Category: "transport", Code: "dns", WriterId: "test-writer", ErrorCount: 3},
	}, nil))

	common.NodeName = "dedup-node"
	hotUpstream := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: hotUpstream}, 120)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: hotUpstream}, 120)
	hotClient := &errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: "400"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m3", ChannelId: 9, Attribution: hotClient}, 120)

	result, err := queryErrors(ErrorQueryParams{Hours: 24}, 300)
	require.NoError(t, err)
	require.Len(t, result.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Client: 1, Upstream: 2, Gateway: 3, Attempts: 3}, result.Series[0])
	require.Len(t, result.Breakdown.ByChannel, 3)
	channelCounts := map[int64]int64{}
	for _, row := range result.Breakdown.ByChannel {
		channelCounts[row.ChannelId] = row.Count
	}
	assert.Equal(t, map[int64]int64{7: 2, 8: 3, 9: 1}, channelCounts)

	// A hot bucket for other channels/models must not suppress persisted rows
	// that match a channel/model filter.
	byChannel, err := queryErrors(ErrorQueryParams{Hours: 24, ChannelId: 8}, 300)
	require.NoError(t, err)
	require.Len(t, byChannel.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Gateway: 3}, byChannel.Series[0])

	byModel, err := queryErrors(ErrorQueryParams{Hours: 24, Model: "m2"}, 300)
	require.NoError(t, err)
	require.Len(t, byModel.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Gateway: 3}, byModel.Series[0])

	// A hot row with the exact same metric key suppresses its persisted duplicate.
	sameKey, err := queryErrors(ErrorQueryParams{Hours: 24, ChannelId: 7}, 300)
	require.NoError(t, err)
	require.Len(t, sameKey.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 2}, sameKey.Series[0])
}

func TestPendingErrorBucketsBounded(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "bounded-node"
	attr := &errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"}
	total := maxPendingErrorBuckets + 2
	for i := 1; i <= total; i++ {
		recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, int64(i*60))
	}
	errorMetricsUpsert = func([]*model.ErrorMetric, []*model.ErrorMetricAttempts) error {
		return errors.New("db down")
	}

	flushCompletedErrorBucketsUntil(int64(total+2) * 60)

	require.Len(t, pendingErrorBuckets, maxPendingErrorBuckets)
	assert.Equal(t, int64(total-maxPendingErrorBuckets+1)*60, pendingErrorBuckets[0].ts)
	for i, bucket := range pendingErrorBuckets {
		require.NotNil(t, bucket, "bucket %d", i)
	}
}

func TestPendingErrorBucketsKeepsNewestWhenRequeueOutOfOrder(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "requeue-node"
	attr := &errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"}
	for i := 1; i <= maxPendingErrorBuckets; i++ {
		recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, int64(i*60))
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	errorMetricsUpsert = func([]*model.ErrorMetric, []*model.ErrorMetricAttempts) error {
		startedOnce.Do(func() {
			close(started)
			<-release
		})
		return errors.New("db down")
	}

	flushDone := make(chan struct{})
	go func() {
		flushCompletedErrorBucketsUntil(int64(maxPendingErrorBuckets+1) * 60)
		close(flushDone)
	}()
	<-started

	// Newer minute rolls into pending while the older batch is still in flight.
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, int64(maxPendingErrorBuckets+1)*60)
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, int64(maxPendingErrorBuckets+2)*60)
	close(release)
	<-flushDone

	require.Len(t, pendingErrorBuckets, maxPendingErrorBuckets)
	assert.Equal(t, int64(120), pendingErrorBuckets[0].ts)
	assert.Equal(t, int64(maxPendingErrorBuckets+1)*60, pendingErrorBuckets[len(pendingErrorBuckets)-1].ts)
}

func TestQueryErrorsPreservesMultipleWritersForSameNode(t *testing.T) {
	setupErrorMetricsTestDB(t)
	require.NoError(t, model.UpsertErrorMetricsBatch([]*model.ErrorMetric{
		{BucketTs: 120, NodeName: "shared-node", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-a", ErrorCount: 2},
		{BucketTs: 120, NodeName: "shared-node", ChannelId: 7, ChannelName: "up-7", ModelName: "m1", Source: "upstream", Category: "http", Code: "500", WriterId: "writer-b", ErrorCount: 3},
	}, []*model.ErrorMetricAttempts{
		{BucketTs: 120, NodeName: "shared-node", WriterId: "writer-a", Attempts: 4},
		{BucketTs: 120, NodeName: "shared-node", WriterId: "writer-b", Attempts: 6},
	}))
	common.NodeName = "shared-node"
	hotAttr := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: hotAttr}, 120)

	result, err := queryErrors(ErrorQueryParams{Hours: 24}, 300)
	require.NoError(t, err)
	require.Len(t, result.Series, 1)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 6, Attempts: 11}, result.Series[0])
}

func TestLateRecordDoesNotReopenFlushedBucket(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = "floor-node"
	attr := &errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "500"}
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, 120)
	flushCompletedErrorBucketsUntil(180)

	// A request that sampled ts=120 before the boundary but records after the
	// flush must land in the current minute instead of reopening minute 120.
	recordRelayOutcomeAt(ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr}, 120)

	result, err := queryErrors(ErrorQueryParams{Hours: 24}, 240)
	require.NoError(t, err)
	require.Len(t, result.Series, 2)
	assert.Equal(t, ErrorSeriesPoint{Ts: 120, Upstream: 1, Attempts: 1}, result.Series[0])
	assert.Equal(t, ErrorSeriesPoint{Ts: 180, Upstream: 1, Attempts: 1}, result.Series[1])
}

func TestErrorMetricDimensionsTruncatedForStorage(t *testing.T) {
	setupErrorMetricsTestDB(t)
	common.NodeName = strings.Repeat("n", 80)
	errorChannelNameLookup = func(id int64) string {
		if id == 0 {
			return ""
		}
		return strings.Repeat("c", 200)
	}
	attr := &errattribution.Attribution{
		Source:   errattribution.SourceUpstream,
		Category: strings.Repeat("k", 40),
		Code:     strings.Repeat("x", 80),
	}
	recordRelayOutcomeAt(ErrorOutcome{
		ModelName:   strings.Repeat("模", 300),
		ChannelId:   7,
		Attribution: attr,
	}, 120)
	flushCompletedErrorBucketsUntil(180)

	rows, err := model.GetErrorMetrics(0, 200, "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 64, utf8.RuneCountInString(rows[0].NodeName))
	assert.Equal(t, 128, utf8.RuneCountInString(rows[0].ChannelName))
	assert.Equal(t, 255, utf8.RuneCountInString(rows[0].ModelName))
	assert.Equal(t, "upstream", rows[0].Source)
	assert.Equal(t, 32, utf8.RuneCountInString(rows[0].Category))
	assert.Equal(t, 64, utf8.RuneCountInString(rows[0].Code))

	attempts, err := model.GetErrorMetricAttempts(0, 200, "")
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, rows[0].NodeName, attempts[0].NodeName)

	filtered, err := queryErrors(ErrorQueryParams{Hours: 24, Node: strings.Repeat("n", 80), Model: strings.Repeat("模", 300)}, 200)
	require.NoError(t, err)
	require.Len(t, filtered.Series, 1)
	assert.Equal(t, int64(1), filtered.Series[0].Upstream)
}

func TestErrorStepSeconds(t *testing.T) {
	assert.Equal(t, int64(60), errorStepSeconds(1))
	assert.Equal(t, int64(60), errorStepSeconds(24))
	assert.Equal(t, int64(420), errorStepSeconds(168))
	assert.Equal(t, int64(1800), errorStepSeconds(720))
}

func TestErrorBucketStart(t *testing.T) {
	assert.Equal(t, int64(60), errorBucketStart(119))
	assert.Equal(t, int64(3600), errorBucketStart(3600))
	assert.Equal(t, int64(3600), errorBucketStart(3659))
}
