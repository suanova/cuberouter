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
	"fmt"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

const (
	errorBucketSeconds = int64(60)
	// maxPendingErrorBuckets bounds retry memory during a prolonged database
	// outage (720 minutes = 12 hours); older buckets are dropped with a log.
	maxPendingErrorBuckets = 720

	// Column widths from model.ErrorMetric / ErrorMetricAttempts; caller
	// supplied labels must be bounded so one invalid value cannot abort the
	// whole minute bucket transaction.
	errorMetricNodeMaxRunes        = 64
	errorMetricChannelNameMaxRunes = 128
	errorMetricModelMaxRunes       = 255
	errorMetricSourceMaxRunes      = 16
	errorMetricCategoryMaxRunes    = 32
	errorMetricCodeMaxRunes        = 64
)

// ErrorOutcome is one finished relay request observed at the middleware exit.
// Attribution nil means the request succeeded; non-nil records one error.
type ErrorOutcome struct {
	ModelName   string
	ChannelId   int64
	Attribution *errattribution.Attribution
}

type errorBucketKey struct {
	node      string
	channelId int64
	modelName string
	source    string
	category  string
	code      string
}

type errorBucket struct {
	ts       int64
	counts   map[errorBucketKey]int64
	attempts map[string]int64
}

var (
	errorBucketMu        sync.Mutex
	errorFlushMu         sync.Mutex
	errorBucketFloorTs   int64
	currentErrorBucket   *errorBucket
	pendingErrorBuckets  []*errorBucket
	inflightErrorBuckets []*errorBucket

	errorMetricWriterId    = common.GetUUID()
	errorMetricsUpsert     = model.UpsertErrorMetricsBatch
	errorChannelNameLookup = func(id int64) string {
		if id <= 0 {
			return ""
		}
		channel, err := model.CacheGetChannel(int(id))
		if err != nil || channel == nil {
			return ""
		}
		return channel.Name
	}
)

func errorBucketStart(ts int64) int64 {
	return ts - ts%errorBucketSeconds
}

func truncateErrorMetricValue(value string, maxRunes int) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}

func appendPendingErrorBucketsLocked(buckets ...*errorBucket) {
	if len(buckets) == 0 {
		return
	}
	pendingErrorBuckets = append(pendingErrorBuckets, buckets...)
	// Failed buckets can be older than buckets that rolled over during the
	// flush; keep timestamp order so trimming drops the oldest buckets.
	sort.Slice(pendingErrorBuckets, func(i, j int) bool {
		return pendingErrorBuckets[i].ts < pendingErrorBuckets[j].ts
	})
	overflow := len(pendingErrorBuckets) - maxPendingErrorBuckets
	if overflow <= 0 {
		return
	}
	for i := 0; i < overflow; i++ {
		pendingErrorBuckets[i] = nil
	}
	pendingErrorBuckets = pendingErrorBuckets[overflow:]
	common.SysError(fmt.Sprintf("dropped %d pending error metric buckets exceeding limit %d", overflow, maxPendingErrorBuckets))
}

func rolloverErrorBucketLocked(now int64) *errorBucket {
	if currentErrorBucket == nil || currentErrorBucket.ts != now {
		if currentErrorBucket != nil {
			appendPendingErrorBucketsLocked(currentErrorBucket)
		}
		currentErrorBucket = &errorBucket{
			ts:       now,
			counts:   map[errorBucketKey]int64{},
			attempts: map[string]int64{},
		}
	}
	return currentErrorBucket
}

func recordRelayOutcomeAt(outcome ErrorOutcome, bucketTs int64) {
	if !perf_metrics_setting.GetSetting().Enabled {
		return
	}
	node := truncateErrorMetricValue(common.NodeName, errorMetricNodeMaxRunes)
	errorBucketMu.Lock()
	bucketTs = errorBucketStart(bucketTs)
	if bucketTs < errorBucketFloorTs {
		bucketTs = errorBucketFloorTs
	}
	if bucketTs > errorBucketFloorTs {
		errorBucketFloorTs = bucketTs
	}
	bucket := rolloverErrorBucketLocked(bucketTs)
	bucket.attempts[node]++
	if outcome.Attribution != nil {
		key := errorBucketKey{
			node:      node,
			channelId: outcome.ChannelId,
			modelName: truncateErrorMetricValue(outcome.ModelName, errorMetricModelMaxRunes),
			source:    truncateErrorMetricValue(string(outcome.Attribution.Source), errorMetricSourceMaxRunes),
			category:  truncateErrorMetricValue(outcome.Attribution.Category, errorMetricCategoryMaxRunes),
			code:      truncateErrorMetricValue(outcome.Attribution.Code, errorMetricCodeMaxRunes),
		}
		bucket.counts[key]++
	}
	errorBucketMu.Unlock()
}

// RecordRelayOutcome records one relay request (attempts always; error when
// Attribution is non-nil) into the current 1-minute bucket.
func RecordRelayOutcome(outcome ErrorOutcome) {
	if !perf_metrics_setting.GetSetting().Enabled {
		return
	}
	recordRelayOutcomeAt(outcome, time.Now().Unix())
}

func errorFlushLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		if !perf_metrics_setting.GetSetting().Enabled {
			continue
		}
		flushCompletedErrorBucketsUntil(errorBucketStart(time.Now().Unix()))
	}
}

func flushCompletedErrorBucketsUntil(current int64) {
	errorFlushMu.Lock()
	defer errorFlushMu.Unlock()

	errorBucketMu.Lock()
	if current > errorBucketFloorTs {
		errorBucketFloorTs = current
	}
	var toFlush []*errorBucket
	keep := pendingErrorBuckets[:0]
	for _, bucket := range pendingErrorBuckets {
		if bucket.ts < current {
			toFlush = append(toFlush, bucket)
		} else {
			keep = append(keep, bucket)
		}
	}
	for i := len(keep); i < len(pendingErrorBuckets); i++ {
		pendingErrorBuckets[i] = nil
	}
	pendingErrorBuckets = keep
	if currentErrorBucket != nil && currentErrorBucket.ts < current {
		toFlush = append(toFlush, currentErrorBucket)
		currentErrorBucket = nil
	}
	if len(toFlush) == 0 {
		errorBucketMu.Unlock()
		return
	}
	// Keep flushed buckets visible to queries until persistence succeeds so a
	// query never observes a gap between hot buckets and DB rows.
	inflightErrorBuckets = append(inflightErrorBuckets, toFlush...)
	errorBucketMu.Unlock()

	var failed []*errorBucket
	for _, bucket := range toFlush {
		if !flushErrorBucket(bucket) {
			failed = append(failed, bucket)
		}
	}
	completedSet := make(map[*errorBucket]struct{}, len(toFlush))
	for _, bucket := range toFlush {
		completedSet[bucket] = struct{}{}
	}

	errorBucketMu.Lock()
	keepInflight := inflightErrorBuckets[:0]
	for _, bucket := range inflightErrorBuckets {
		if _, completed := completedSet[bucket]; completed {
			continue
		}
		keepInflight = append(keepInflight, bucket)
	}
	for i := len(keepInflight); i < len(inflightErrorBuckets); i++ {
		inflightErrorBuckets[i] = nil
	}
	inflightErrorBuckets = keepInflight
	if len(failed) > 0 {
		appendPendingErrorBucketsLocked(failed...)
	}
	errorBucketMu.Unlock()
}

func flushErrorBucket(bucket *errorBucket) bool {
	if bucket == nil {
		return true
	}
	channelNames := map[int64]string{}
	metrics := make([]*model.ErrorMetric, 0, len(bucket.counts))
	for key, count := range bucket.counts {
		name, ok := channelNames[key.channelId]
		if !ok {
			name = errorChannelNameLookup(key.channelId)
			channelNames[key.channelId] = name
		}
		metrics = append(metrics, &model.ErrorMetric{
			BucketTs:    bucket.ts,
			NodeName:    truncateErrorMetricValue(key.node, errorMetricNodeMaxRunes),
			ChannelId:   key.channelId,
			ChannelName: truncateErrorMetricValue(name, errorMetricChannelNameMaxRunes),
			ModelName:   truncateErrorMetricValue(key.modelName, errorMetricModelMaxRunes),
			Source:      truncateErrorMetricValue(key.source, errorMetricSourceMaxRunes),
			Category:    truncateErrorMetricValue(key.category, errorMetricCategoryMaxRunes),
			Code:        truncateErrorMetricValue(key.code, errorMetricCodeMaxRunes),
			WriterId:    errorMetricWriterId,
			ErrorCount:  count,
		})
	}
	attempts := make([]*model.ErrorMetricAttempts, 0, len(bucket.attempts))
	for node, count := range bucket.attempts {
		if count <= 0 {
			continue
		}
		attempts = append(attempts, &model.ErrorMetricAttempts{
			BucketTs: bucket.ts,
			NodeName: truncateErrorMetricValue(node, errorMetricNodeMaxRunes),
			WriterId: errorMetricWriterId,
			Attempts: count,
		})
	}
	if len(metrics) == 0 && len(attempts) == 0 {
		return true
	}
	if err := errorMetricsUpsert(metrics, attempts); err != nil {
		common.SysError("failed to flush error metric bucket: " + err.Error())
		return false
	}
	return true
}

func resetErrorBucketsForTest() {
	errorBucketMu.Lock()
	errorBucketFloorTs = 0
	currentErrorBucket = nil
	pendingErrorBuckets = nil
	inflightErrorBuckets = nil
	errorBucketMu.Unlock()
}
