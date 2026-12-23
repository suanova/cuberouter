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
	"sort"
	"time"

	"github.com/QuantumNous/new-api/model"
)

var errorMetricsSnapshot = model.GetErrorMetricsSnapshot

type ErrorQueryParams struct {
	Hours     int
	Node      string
	ChannelId int64
	Model     string
}

type ErrorSeriesPoint struct {
	Ts       int64 `json:"ts"`
	Client   int64 `json:"client"`
	Upstream int64 `json:"upstream"`
	Gateway  int64 `json:"gateway"`
	Attempts int64 `json:"attempts"`
}

type ErrorCategoryBreakdown struct {
	Source   string `json:"source"`
	Category string `json:"category"`
	Code     string `json:"code"`
	Count    int64  `json:"count"`
	FirstTs  int64  `json:"first_ts"`
	LastTs   int64  `json:"last_ts"`
}

type ErrorNodeBreakdown struct {
	NodeName    string `json:"node_name"`
	Count       int64  `json:"count"`
	FirstTs     int64  `json:"first_ts"`
	LastTs      int64  `json:"last_ts"`
	TopSource   string `json:"top_source"`
	TopCategory string `json:"top_category"`
	TopCode     string `json:"top_code"`
}

type ErrorChannelBreakdown struct {
	ChannelId   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Count       int64  `json:"count"`
	FirstTs     int64  `json:"first_ts"`
	LastTs      int64  `json:"last_ts"`
	TopSource   string `json:"top_source"`
	TopCategory string `json:"top_category"`
	TopCode     string `json:"top_code"`
}

type ErrorModelBreakdown struct {
	ModelName   string `json:"model_name"`
	Count       int64  `json:"count"`
	FirstTs     int64  `json:"first_ts"`
	LastTs      int64  `json:"last_ts"`
	TopSource   string `json:"top_source"`
	TopCategory string `json:"top_category"`
	TopCode     string `json:"top_code"`
}

type ErrorBreakdown struct {
	ByCategory []ErrorCategoryBreakdown `json:"by_category"`
	ByNode     []ErrorNodeBreakdown     `json:"by_node"`
	ByChannel  []ErrorChannelBreakdown  `json:"by_channel"`
	ByModel    []ErrorModelBreakdown    `json:"by_model"`
}

type ErrorQueryResult struct {
	Hours       int                `json:"hours"`
	StepSeconds int64              `json:"step_seconds"`
	Series      []ErrorSeriesPoint `json:"series"`
	Breakdown   ErrorBreakdown     `json:"breakdown"`
}

type errorAggRow struct {
	BucketTs    int64
	NodeName    string
	ChannelId   int64
	ChannelName string
	ModelName   string
	Source      string
	Category    string
	Code        string
	Count       int64
}

type errorAttemptRow struct {
	BucketTs int64
	Attempts int64
}

type errorTypeKey struct {
	source   string
	category string
	code     string
}

type errorTypeTally struct {
	counts map[errorTypeKey]int64
}

func (t errorTypeTally) add(source, category, code string, count int64) {
	if t.counts == nil {
		return
	}
	t.counts[errorTypeKey{source: source, category: category, code: code}] += count
}

func (t errorTypeTally) top() (string, string, string) {
	var best errorTypeKey
	var bestCount int64 = -1
	for key, count := range t.counts {
		if count > bestCount || (count == bestCount && errorTypeKeyLess(key, best)) {
			best = key
			bestCount = count
		}
	}
	return best.source, best.category, best.code
}

func errorTypeKeyLess(a, b errorTypeKey) bool {
	if a.source != b.source {
		return a.source < b.source
	}
	if a.category != b.category {
		return a.category < b.category
	}
	return a.code < b.code
}

func errorStepSeconds(hours int) int64 {
	if hours <= 24 {
		return 60
	}
	raw := (int64(hours)*3600 + 1439) / 1440
	step := ((raw + 59) / 60) * 60
	if step < 60 {
		return 60
	}
	return step
}

// QueryErrors aggregates persisted error metrics with in-process hot buckets.
func QueryErrors(params ErrorQueryParams) (ErrorQueryResult, error) {
	return queryErrors(params, time.Now().Unix())
}

func queryErrors(params ErrorQueryParams, nowTs int64) (ErrorQueryResult, error) {
	hours := params.Hours
	if hours <= 0 {
		hours = 24
	}
	if hours > 720 {
		hours = 720
	}
	endTs := nowTs
	startTs := endTs - int64(hours)*3600
	step := errorStepSeconds(hours)
	// Attempts are only stored per node-minute. When filtering by channel or
	// model, omit them instead of exposing a node-wide denominator as if it
	// matched the filtered error counts.
	collectAttempts := params.ChannelId == 0 && params.Model == ""
	nodeFilter := truncateErrorMetricValue(params.Node, errorMetricNodeMaxRunes)
	modelFilter := truncateErrorMetricValue(params.Model, errorMetricModelMaxRunes)

	// Serialize with local flush commits so the hot snapshot and DB snapshot
	// describe the same bucket versions: a query never combines an older hot
	// snapshot with newer persisted errors or attempts. Matching hot
	// contributions (exact metric keys for errors, bucket_ts+node for attempts)
	// suppress their persisted duplicates without hiding other rows in the same
	// node-minute.
	type bucketNodeKey struct {
		ts       int64
		node     string
		writerId string
	}
	type hotErrorKey struct {
		ts        int64
		node      string
		channelId int64
		modelName string
		source    string
		category  string
		code      string
		writerId  string
	}
	hotErrorKeys := map[hotErrorKey]struct{}{}
	hotAttemptKeys := map[bucketNodeKey]struct{}{}
	rawCounts := make([]errorAggRow, 0)
	rawAttempts := make([]errorAttemptRow, 0)
	errorFlushMu.Lock()
	defer errorFlushMu.Unlock()
	errorBucketMu.Lock()
	hotBuckets := make([]*errorBucket, 0, len(pendingErrorBuckets)+len(inflightErrorBuckets)+1)
	if currentErrorBucket != nil {
		hotBuckets = append(hotBuckets, currentErrorBucket)
	}
	hotBuckets = append(hotBuckets, pendingErrorBuckets...)
	hotBuckets = append(hotBuckets, inflightErrorBuckets...)
	for _, bucket := range hotBuckets {
		if bucket == nil || bucket.ts < startTs || bucket.ts > endTs {
			continue
		}
		for key, count := range bucket.counts {
			if nodeFilter != "" && key.node != nodeFilter {
				continue
			}
			if params.ChannelId > 0 && key.channelId != params.ChannelId {
				continue
			}
			if modelFilter != "" && key.modelName != modelFilter {
				continue
			}
			hotErrorKeys[hotErrorKey{
				ts: bucket.ts, node: key.node, channelId: key.channelId,
				modelName: key.modelName, source: key.source,
				category: key.category, code: key.code, writerId: errorMetricWriterId,
			}] = struct{}{}
			rawCounts = append(rawCounts, errorAggRow{
				BucketTs: bucket.ts, NodeName: key.node, ChannelId: key.channelId,
				ModelName: key.modelName, Source: key.source, Category: key.category,
				Code: key.code, Count: count,
			})
		}
		if collectAttempts {
			for node, attempts := range bucket.attempts {
				if nodeFilter != "" && node != nodeFilter {
					continue
				}
				if attempts <= 0 {
					continue
				}
				hotAttemptKeys[bucketNodeKey{ts: bucket.ts, node: node, writerId: errorMetricWriterId}] = struct{}{}
				rawAttempts = append(rawAttempts, errorAttemptRow{BucketTs: bucket.ts, Attempts: attempts})
			}
		}
	}
	errorBucketMu.Unlock()

	// Hot rows have not gone through flush yet; resolve their channel names so
	// the response matches the persisted path before and after flush.
	channelNameCache := map[int64]string{}
	for i := range rawCounts {
		row := &rawCounts[i]
		if row.ChannelName != "" || row.ChannelId <= 0 {
			continue
		}
		name, ok := channelNameCache[row.ChannelId]
		if !ok {
			name = errorChannelNameLookup(row.ChannelId)
			channelNameCache[row.ChannelId] = name
		}
		row.ChannelName = name
	}

	dbErrors, dbAttempts, err := errorMetricsSnapshot(startTs, endTs, nodeFilter, params.ChannelId, modelFilter)
	if err != nil {
		return ErrorQueryResult{}, err
	}
	for _, row := range dbErrors {
		key := hotErrorKey{
			ts: row.BucketTs, node: row.NodeName, channelId: row.ChannelId,
			modelName: row.ModelName, source: row.Source,
			category: row.Category, code: row.Code, writerId: row.WriterId,
		}
		if _, ok := hotErrorKeys[key]; ok {
			continue
		}
		rawCounts = append(rawCounts, errorAggRow{
			BucketTs: row.BucketTs, NodeName: row.NodeName, ChannelId: row.ChannelId,
			ChannelName: row.ChannelName, ModelName: row.ModelName,
			Source: row.Source, Category: row.Category, Code: row.Code, Count: row.ErrorCount,
		})
	}
	if collectAttempts {
		for _, row := range dbAttempts {
			if _, ok := hotAttemptKeys[bucketNodeKey{ts: row.BucketTs, node: row.NodeName, writerId: row.WriterId}]; ok {
				continue
			}
			rawAttempts = append(rawAttempts, errorAttemptRow{BucketTs: row.BucketTs, Attempts: row.Attempts})
		}
	}

	seriesByTs := map[int64]*ErrorSeriesPoint{}
	getSeries := func(ts int64) *ErrorSeriesPoint {
		key := ts - ts%step
		point := seriesByTs[key]
		if point == nil {
			point = &ErrorSeriesPoint{Ts: key}
			seriesByTs[key] = point
		}
		return point
	}
	categoryMap := map[errorTypeKey]*ErrorCategoryBreakdown{}
	type dimensionEntry struct {
		count   int64
		firstTs int64
		lastTs  int64
		tally   *errorTypeTally
	}
	nodeMap := map[string]*dimensionEntry{}
	channelMap := map[int64]*dimensionEntry{}
	modelMap := map[string]*dimensionEntry{}
	channelNames := map[int64]string{}

	addDimension := func(entry *dimensionEntry, ts, count int64) *dimensionEntry {
		if entry == nil {
			entry = &dimensionEntry{firstTs: ts, lastTs: ts, tally: &errorTypeTally{counts: map[errorTypeKey]int64{}}}
		}
		entry.count += count
		if ts < entry.firstTs {
			entry.firstTs = ts
		}
		if ts > entry.lastTs {
			entry.lastTs = ts
		}
		return entry
	}

	for _, row := range rawCounts {
		point := getSeries(row.BucketTs)
		switch row.Source {
		case "client":
			point.Client += row.Count
		case "upstream":
			point.Upstream += row.Count
		case "gateway":
			point.Gateway += row.Count
		}

		catKey := errorTypeKey{source: row.Source, category: row.Category, code: row.Code}
		cat := categoryMap[catKey]
		if cat == nil {
			cat = &ErrorCategoryBreakdown{Source: row.Source, Category: row.Category, Code: row.Code, FirstTs: row.BucketTs, LastTs: row.BucketTs}
			categoryMap[catKey] = cat
		}
		cat.Count += row.Count
		if row.BucketTs < cat.FirstTs {
			cat.FirstTs = row.BucketTs
		}
		if row.BucketTs > cat.LastTs {
			cat.LastTs = row.BucketTs
		}

		entry := addDimension(nodeMap[row.NodeName], row.BucketTs, row.Count)
		entry.tally.add(row.Source, row.Category, row.Code, row.Count)
		nodeMap[row.NodeName] = entry

		entry = addDimension(channelMap[row.ChannelId], row.BucketTs, row.Count)
		entry.tally.add(row.Source, row.Category, row.Code, row.Count)
		channelMap[row.ChannelId] = entry
		if row.ChannelName != "" {
			channelNames[row.ChannelId] = row.ChannelName
		}

		entry = addDimension(modelMap[row.ModelName], row.BucketTs, row.Count)
		entry.tally.add(row.Source, row.Category, row.Code, row.Count)
		modelMap[row.ModelName] = entry
	}

	for _, row := range rawAttempts {
		getSeries(row.BucketTs).Attempts += row.Attempts
	}

	series := make([]ErrorSeriesPoint, 0, len(seriesByTs))
	for _, point := range seriesByTs {
		if point.Client == 0 && point.Upstream == 0 && point.Gateway == 0 && point.Attempts == 0 {
			continue
		}
		series = append(series, *point)
	}
	sort.Slice(series, func(i, j int) bool { return series[i].Ts < series[j].Ts })

	byCategory := make([]ErrorCategoryBreakdown, 0, len(categoryMap))
	for _, item := range categoryMap {
		byCategory = append(byCategory, *item)
	}
	sort.Slice(byCategory, func(i, j int) bool {
		if byCategory[i].Count != byCategory[j].Count {
			return byCategory[i].Count > byCategory[j].Count
		}
		a := errorTypeKey{source: byCategory[i].Source, category: byCategory[i].Category, code: byCategory[i].Code}
		b := errorTypeKey{source: byCategory[j].Source, category: byCategory[j].Category, code: byCategory[j].Code}
		return errorTypeKeyLess(a, b)
	})

	byNode := make([]ErrorNodeBreakdown, 0, len(nodeMap))
	for node, entry := range nodeMap {
		topSource, topCategory, topCode := entry.tally.top()
		byNode = append(byNode, ErrorNodeBreakdown{
			NodeName: node, Count: entry.count, FirstTs: entry.firstTs, LastTs: entry.lastTs,
			TopSource: topSource, TopCategory: topCategory, TopCode: topCode,
		})
	}
	sort.Slice(byNode, func(i, j int) bool {
		if byNode[i].Count != byNode[j].Count {
			return byNode[i].Count > byNode[j].Count
		}
		return byNode[i].NodeName < byNode[j].NodeName
	})

	byChannel := make([]ErrorChannelBreakdown, 0, len(channelMap))
	for channelId, entry := range channelMap {
		topSource, topCategory, topCode := entry.tally.top()
		byChannel = append(byChannel, ErrorChannelBreakdown{
			ChannelId: channelId, ChannelName: channelNames[channelId], Count: entry.count,
			FirstTs: entry.firstTs, LastTs: entry.lastTs,
			TopSource: topSource, TopCategory: topCategory, TopCode: topCode,
		})
	}
	sort.Slice(byChannel, func(i, j int) bool {
		if byChannel[i].Count != byChannel[j].Count {
			return byChannel[i].Count > byChannel[j].Count
		}
		return byChannel[i].ChannelId < byChannel[j].ChannelId
	})

	byModel := make([]ErrorModelBreakdown, 0, len(modelMap))
	for modelName, entry := range modelMap {
		topSource, topCategory, topCode := entry.tally.top()
		byModel = append(byModel, ErrorModelBreakdown{
			ModelName: modelName, Count: entry.count, FirstTs: entry.firstTs, LastTs: entry.lastTs,
			TopSource: topSource, TopCategory: topCategory, TopCode: topCode,
		})
	}
	sort.Slice(byModel, func(i, j int) bool {
		if byModel[i].Count != byModel[j].Count {
			return byModel[i].Count > byModel[j].Count
		}
		return byModel[i].ModelName < byModel[j].ModelName
	})

	return ErrorQueryResult{
		Hours:       hours,
		StepSeconds: step,
		Series:      series,
		Breakdown: ErrorBreakdown{
			ByCategory: byCategory,
			ByNode:     byNode,
			ByChannel:  byChannel,
			ByModel:    byModel,
		},
	}, nil
}
