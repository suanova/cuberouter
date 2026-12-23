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
	"database/sql"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrorMetric stores 1-minute aggregated relay error counts by node, channel,
// model and attribution (source/category/code).
type ErrorMetric struct {
	Id          int    `json:"id" gorm:"primaryKey"`
	BucketTs    int64  `json:"bucket_ts" gorm:"uniqueIndex:idx_error_metric_key,priority:1;index:idx_error_bucket_ts"`
	NodeName    string `json:"node_name" gorm:"size:64;default:'';uniqueIndex:idx_error_metric_key,priority:2"`
	ChannelId   int64  `json:"channel_id" gorm:"not null;default:0;uniqueIndex:idx_error_metric_key,priority:3"`
	ChannelName string `json:"channel_name" gorm:"size:128"`
	ModelName   string `json:"model_name" gorm:"size:255;default:'';uniqueIndex:idx_error_metric_key,priority:4"`
	Source      string `json:"source" gorm:"size:16;uniqueIndex:idx_error_metric_key,priority:5"`
	Category    string `json:"category" gorm:"size:32;uniqueIndex:idx_error_metric_key,priority:6"`
	Code        string `json:"code" gorm:"size:64;uniqueIndex:idx_error_metric_key,priority:7"`
	WriterId    string `json:"-" gorm:"size:64;default:'';uniqueIndex:idx_error_metric_key,priority:8"`
	ErrorCount  int64  `json:"error_count" gorm:"default:0"`
}

func (ErrorMetric) TableName() string { return "error_metrics" }

// ErrorMetricAttempts stores the denominator (attempts) for every active
// node-minute, including minutes with no errors, so error rate series can be
// computed correctly.
type ErrorMetricAttempts struct {
	Id       int    `json:"id" gorm:"primaryKey"`
	BucketTs int64  `json:"bucket_ts" gorm:"uniqueIndex:idx_error_attempts_key,priority:1;index:idx_error_attempts_bucket_ts"`
	NodeName string `json:"node_name" gorm:"size:64;default:'';uniqueIndex:idx_error_attempts_key,priority:2"`
	WriterId string `json:"-" gorm:"size:64;default:'';uniqueIndex:idx_error_attempts_key,priority:3"`
	Attempts int64  `json:"attempts" gorm:"default:0"`
}

func (ErrorMetricAttempts) TableName() string { return "error_metric_attempts" }

// UpsertErrorMetricsBatch writes error rows and attempt rows in one
// transaction with replacement semantics for each bucket key. Replaying the
// same drained bucket after an unacknowledged commit is idempotent instead of
// doubling counts; writer_id identifies each process so same-node processes or
// truncated node-name collisions keep distinct rows instead of overwriting.
func UpsertErrorMetricsBatch(metrics []*ErrorMetric, attempts []*ErrorMetricAttempts) error {
	if len(metrics) == 0 && len(attempts) == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		for _, metric := range metrics {
			if metric == nil || metric.ErrorCount == 0 {
				continue
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "bucket_ts"},
					{Name: "node_name"},
					{Name: "channel_id"},
					{Name: "model_name"},
					{Name: "source"},
					{Name: "category"},
					{Name: "code"},
					{Name: "writer_id"},
				},
				DoUpdates: clause.Assignments(map[string]interface{}{
					"error_count": metric.ErrorCount,
				}),
			}).Create(metric).Error; err != nil {
				return err
			}
		}
		for _, attempt := range attempts {
			if attempt == nil || attempt.Attempts == 0 {
				continue
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "bucket_ts"}, {Name: "node_name"}, {Name: "writer_id"}},
				DoUpdates: clause.Assignments(map[string]interface{}{
					"attempts": attempt.Attempts,
				}),
			}).Create(attempt).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// exactErrorMetricFilter applies case-sensitive equality so persisted filters
// match the hot buckets' Go string comparison on every database. MySQL columns
// are also migrated to a binary collation; the explicit cast keeps behavior
// independent of schema state.
func exactErrorMetricFilter(query *gorm.DB, column, value string) *gorm.DB {
	if query.Dialector.Name() == "mysql" {
		return query.Where("CAST("+column+" AS BINARY) = CAST(? AS BINARY)", value)
	}
	return query.Where(column+" = ?", value)
}

func getErrorMetricsWithDB(db *gorm.DB, startTs, endTs int64, node string, channelId int64, modelName string) ([]ErrorMetric, error) {
	query := db.Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if node != "" {
		query = exactErrorMetricFilter(query, "node_name", node)
	}
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	if modelName != "" {
		query = exactErrorMetricFilter(query, "model_name", modelName)
	}
	var rows []ErrorMetric
	err := query.Order("bucket_ts ASC, node_name ASC, channel_id ASC, model_name ASC, source ASC, category ASC, code ASC").
		Find(&rows).Error
	return rows, err
}

func getErrorMetricAttemptsWithDB(db *gorm.DB, startTs, endTs int64, node string) ([]ErrorMetricAttempts, error) {
	query := db.Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if node != "" {
		query = exactErrorMetricFilter(query, "node_name", node)
	}
	var rows []ErrorMetricAttempts
	err := query.Order("bucket_ts ASC, node_name ASC").Find(&rows).Error
	return rows, err
}

func GetErrorMetrics(startTs, endTs int64, node string, channelId int64, modelName string) ([]ErrorMetric, error) {
	return getErrorMetricsWithDB(DB, startTs, endTs, node, channelId, modelName)
}

func GetErrorMetricAttempts(startTs, endTs int64, node string) ([]ErrorMetricAttempts, error) {
	return getErrorMetricAttemptsWithDB(DB, startTs, endTs, node)
}

// GetErrorMetricsSnapshot reads error rows and attempts rows from one
// consistent database snapshot so a concurrent multi-node flush cannot expose
// attempts from one committed bucket without its matching error rows.
func GetErrorMetricsSnapshot(startTs, endTs int64, node string, channelId int64, modelName string) ([]ErrorMetric, []ErrorMetricAttempts, error) {
	var metrics []ErrorMetric
	var attempts []ErrorMetricAttempts
	// SQLite transactions are serializable and its driver ignores
	// TxOptions.Isolation, so the same option is safe for all three dialects.
	txOptions := &sql.TxOptions{Isolation: sql.LevelRepeatableRead}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		metrics, err = getErrorMetricsWithDB(tx, startTs, endTs, node, channelId, modelName)
		if err != nil {
			return err
		}
		attempts, err = getErrorMetricAttemptsWithDB(tx, startTs, endTs, node)
		return err
	}, txOptions)
	return metrics, attempts, err
}

func DeleteErrorMetricsBefore(cutoffTs int64) error {
	if cutoffTs <= 0 {
		return nil
	}
	if err := DB.Where("bucket_ts < ?", cutoffTs).Delete(&ErrorMetric{}).Error; err != nil {
		return err
	}
	return DB.Where("bucket_ts < ?", cutoffTs).Delete(&ErrorMetricAttempts{}).Error
}
