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
	"errors"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// Self-usage exports can be grouped by local day or by local hour.
const (
	SelfUsageDaySeconds  int64 = 86400
	SelfUsageHourSeconds int64 = 3600
)

// SelfUsageLogRow is one aggregated text/fee usage row. Task and MJ billing
// logs are deliberately excluded; their spend and status come from the tasks
// and midjourneys tables.
type SelfUsageLogRow struct {
	BucketKey          int64
	BillingAccountType string
	BillingAccountID   int
	OrganizationID     int
	OrganizationName   string
	ResponsibleUserID  int
	ResponsibleName    string
	TokenID            int
	TokenName          string
	ModelName          string
	SuccessCount       int
	FailureCount       int
	RequestCount       int
	OriginalQuota      float64
	DiscountableQuota  int
	PromptTokens       int
	CompletionTokens   int
	CacheTokens        int
	Quota              int
}

// GetSelfUsageLogRows aggregates the caller's text/fee logs by local day,
// billing account, key, and model. Fee rows add spend but never requests;
// refunds net against consume.
func GetSelfUsageLogRows(actorUserId int, startTs, endTs int64) ([]SelfUsageLogRow, error) {
	return GetSelfUsageLogRowsByBucket(actorUserId, startTs, endTs, SelfUsageDaySeconds)
}

// GetSelfUsageLogRowsByBucket is GetSelfUsageLogRows with a caller-chosen
// bucket size, used by exports that group by hour instead of by day.
func GetSelfUsageLogRowsByBucket(actorUserId int, startTs, endTs, bucketSeconds int64) ([]SelfUsageLogRow, error) {
	if actorUserId <= 0 {
		return nil, errors.New("用户 ID 无效")
	}
	if bucketSeconds <= 0 {
		bucketSeconds = SelfUsageDaySeconds
	}
	offset := localUTCOffsetSeconds()
	aggregateSelect, aggregateArgs := usageLogRowAggregateSelect()
	selectSQL := "FLOOR((created_at + ?) / ?) AS bucket_key, " +
		"billing_account_type, billing_account_id, organization_id, organization_name, " +
		"token_id, token_name, model_name, " + aggregateSelect
	selectArgs := append([]any{offset, bucketSeconds}, aggregateArgs...)

	var rows []SelfUsageLogRow
	query := LOG_DB.Table("logs").
		Select(selectSQL, selectArgs...).
		Where("actor_user_id = ?", actorUserId)
	query = applySelfUsageLogRowConditions(query, startTs, endTs)
	err := query.
		Group("bucket_key, billing_account_type, billing_account_id, organization_id, organization_name, token_id, token_name, model_name").
		Order("bucket_key, model_name").
		Scan(&rows).Error
	if err != nil {
		common.SysError("failed to query self usage logs: " + err.Error())
		return nil, errors.New("查询用量失败")
	}
	if rows == nil {
		rows = []SelfUsageLogRow{}
	}
	return rows, nil
}

// usageLogRowAggregateSelect carries the aggregate SELECT columns shared by the
// personal, organization, and site usage queries, so the three read paths
// cannot drift on how outcomes, refunds, discounted cost, and fee rows count.
// It returns the SQL fragment and its bind args in placeholder order.
func usageLogRowAggregateSelect() (string, []any) {
	const (
		successExpr      = "CASE WHEN usage_source = ? AND type = ? AND (COALESCE(outcome, '') = '' OR COALESCE(outcome, '') = ?) THEN 1 ELSE 0 END"
		failureExpr      = "CASE WHEN usage_source = ? AND COALESCE(outcome, '') = ? AND type IN (?, ?, ?) THEN 1 ELSE 0 END"
		billableExpr     = "CASE WHEN usage_source = ? AND type = ? AND COALESCE(other, '') NOT LIKE ?"
		settleFailedLike = `%"settle_failed":true%`
	)
	successArgs := []any{LogUsageSourceText, LogTypeConsume, UsageOutcomeSuccess}
	failureArgs := []any{LogUsageSourceText, UsageOutcomeFailed, LogTypeConsume, LogTypeError, LogTypeUsageFailure}
	billableArgs := []any{LogUsageSourceText, LogTypeConsume, settleFailedLike}

	selectSQL := "SUM(" + successExpr + ") AS success_count, " +
		"SUM(" + failureExpr + ") AS failure_count, " +
		"SUM(" + successExpr + ") + SUM(" + failureExpr + ") AS request_count, " +
		"COALESCE(SUM(CASE WHEN type = ? THEN prompt_tokens ELSE 0 END), 0) AS prompt_tokens, " +
		"COALESCE(SUM(CASE WHEN type = ? THEN completion_tokens ELSE 0 END), 0) AS completion_tokens, " +
		"COALESCE(SUM(CASE WHEN type = ? THEN cache_tokens ELSE 0 END), 0) AS cache_tokens, " +
		"COALESCE(SUM(CASE WHEN type = ? AND usage_source = ? AND COALESCE(other, '') LIKE ? THEN 0 " +
		"WHEN type = ? THEN logs.quota WHEN type = ? THEN -logs.quota ELSE 0 END), 0) AS quota, " +
		"COALESCE(SUM(" + billableExpr + " THEN logs.quota ELSE 0 END), 0) AS discountable_quota, " +
		"COALESCE(SUM(" + billableExpr + " THEN logs.quota * 1.0 / (CASE WHEN discount_ratio > 0 THEN discount_ratio ELSE 1 END) ELSE 0 END), 0) AS original_quota"

	args := make([]any, 0, 30)
	args = append(args, successArgs...)
	args = append(args, failureArgs...)
	args = append(args, successArgs...)
	args = append(args, failureArgs...)
	args = append(args, LogTypeConsume, LogTypeConsume, LogTypeConsume)
	args = append(args, LogTypeConsume, LogUsageSourceText, settleFailedLike, LogTypeConsume, LogTypeRefund)
	args = append(args, billableArgs...)
	args = append(args, billableArgs...)
	return selectSQL, args
}

// applySelfUsageLogRowConditions holds the row filters shared by the personal
// and organization usage queries, so the two cannot drift on which log rows
// count as usage.
func applySelfUsageLogRowConditions(query *gorm.DB, startTs, endTs int64) *gorm.DB {
	return applyUsageLogRowConditions(query, startTs, endTs, true)
}

// applyTokenUsageSummaryLogRowConditions 是 Key 费用列（固定近 30 天窗口）使用的
// 过滤条件。与用量页不同，它跳过 other 里的 legacy task 标记过滤：
// 费用列只看最近 30 天，usage_source 已能区分 text/task/mj/fee（2026-12-02 线上
// 实测该窗口内带标记的 legacy text 行数为 0），保留标记过滤会让每一行解 TOAST，
// 大页聚合慢 2–3 倍。已知取舍：回滚到旧版本节点期间，它写出的 task/MJ 日志会
// 被短暂计入文本花费；用量页仍保留完整过滤，覆盖任意历史区间与滚动升级。
func applyTokenUsageSummaryLogRowConditions(query *gorm.DB, startTs, endTs int64) *gorm.DB {
	return applyUsageLogRowConditions(query, startTs, endTs, false)
}

func applyUsageLogRowConditions(query *gorm.DB, startTs, endTs int64, excludeLegacyTaskMarkers bool) *gorm.DB {
	query = query.
		Where("created_at >= ? AND created_at <= ?", startTs, endTs).
		Where("usage_source IN ?", []string{LogUsageSourceText, LogUsageSourceFee}).
		// 文本消费/退款照旧计入；错误和内部失败记录只在回填标了 outcome=failed
		// 后计入，outcome='' 的旧 error 行不计数。
		Where("(type IN (?, ?) OR (type IN (?, ?) AND COALESCE(outcome, '') = ?))",
			LogTypeConsume, LogTypeRefund,
			LogTypeError, LogTypeUsageFailure, UsageOutcomeFailed).
		// 渠道测试历史行没有专用 usage_source，按三字段组合识别；只排除 token_id=0
		// 会误伤 playground 等真实调用。新行已由 usage_source='test' 被上层排除。
		// COALESCE 防止历史 NULL 列把 NOT(...) 变成 NULL 而静默丢行。
		Where("NOT (COALESCE(logs.token_id, 0) = ? AND COALESCE(logs.token_name, '') = ? AND COALESCE(logs.content, '') = ?)",
			0, "模型测试", "模型测试")
	// 滚动升级安全网：旧节点写出的日志带 DB 默认 source=text。在回填追上之前，
	// 用模型前缀和 task 标记把任务/MJ 文本计费行排除，避免文本行与任务表重复计数。
	// 过滤只作用于计费行（type=2/6）：type=5/8 的最终失败记录可能正是
	// mj_*/swap_face 或任务提交失败，必须计入失败数。
	query = query.Where("(type NOT IN (?, ?) OR COALESCE(model_name, '') <> ?)",
		LogTypeConsume, LogTypeRefund, "swap_face")
	if excludeLegacyTaskMarkers {
		query = query.
			Where("(type NOT IN (?, ?) OR COALESCE(other, '') NOT LIKE ?)",
				LogTypeConsume, LogTypeRefund, `%"is_task":true%`).
			Where("(type NOT IN (?, ?) OR COALESCE(other, '') NOT LIKE ?)",
				LogTypeConsume, LogTypeRefund, `%"task_id"%`)
	}
	// LIKE 里的 `_` 是通配符，必须转义，否则 mjpeg-* 这类文本模型会被误伤；
	// ClickHouse 不支持 ESCAPE 子句，改用 startsWith。
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		query = query.Where("(type NOT IN (?, ?) OR NOT startsWith(COALESCE(model_name, ''), 'mj_'))",
			LogTypeConsume, LogTypeRefund)
	} else {
		query = query.Where("(type NOT IN (?, ?) OR COALESCE(model_name, '') NOT LIKE 'mj!_%' ESCAPE '!')",
			LogTypeConsume, LogTypeRefund)
	}
	return query
}
