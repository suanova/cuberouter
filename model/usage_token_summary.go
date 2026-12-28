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
	"sort"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// TokenUsageScope 限定按 Key 聚合时哪些 token 计入。
//
// AllTokenIDs 是调用者可以查看整把 Key 花费的 token；SelfTokenIDs 是调用者
// 只能看到自己用量（actor_user_id = ActorUserID）的组织 Key。
type TokenUsageScope struct {
	AllTokenIDs  []int
	SelfTokenIDs []int
	ActorUserID  int
}

// TokenUsageQuotaSums 是一把 Key 的今日与近 30 天花费（raw quota）。
type TokenUsageQuotaSums struct {
	TokenID      int
	TodayQuota   int
	Last30dQuota int `gorm:"column:last_30d_quota"`
}

func (scope TokenUsageScope) apply(query *gorm.DB) *gorm.DB {
	switch {
	case len(scope.AllTokenIDs) == 0 && len(scope.SelfTokenIDs) == 0:
		return query.Where("1 = 0")
	case len(scope.SelfTokenIDs) == 0:
		return query.Where("token_id IN ?", scope.AllTokenIDs)
	case len(scope.AllTokenIDs) == 0:
		return query.Where("token_id IN ? AND actor_user_id = ?", scope.SelfTokenIDs, scope.ActorUserID)
	default:
		return query.Where("(token_id IN ? OR (token_id IN ? AND actor_user_id = ?))", scope.AllTokenIDs, scope.SelfTokenIDs, scope.ActorUserID)
	}
}

// TokenIDs 返回 scope 覆盖的全部 token id（两组去重后升序）。
func (scope TokenUsageScope) TokenIDs() []int {
	seen := make(map[int]struct{}, len(scope.AllTokenIDs)+len(scope.SelfTokenIDs))
	ids := make([]int, 0, len(scope.AllTokenIDs)+len(scope.SelfTokenIDs))
	for _, id := range scope.AllTokenIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, id := range scope.SelfTokenIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

// tokenUsageNetQuotaCase is the per-row actual spend used by the key cost
// column, matching the usage page's quota aggregate: a settle_failed consume
// row costs nothing, every other consume adds quota (including fee rows) and a
// refund subtracts it. Failure/error rows contribute zero.
const tokenUsageNetQuotaCase = "CASE WHEN type = ? AND usage_source = ? AND COALESCE(other, '') LIKE ? THEN 0 " +
	"WHEN type = ? THEN quota WHEN type = ? THEN -quota ELSE 0 END"

const tokenUsageSettleFailedLike = `%"settle_failed":true%`

// SumTokenLogUsageQuota 按 token_id 聚合文本/费用日志的净花费（consume 减
// refund），同时给出今日与近 30 天两列。口径与用量页实际费用一致：settle_failed
// 记 0、fee 计入、渠道测试与 task/mj 来源排除。
func SumTokenLogUsageQuota(scope TokenUsageScope, startTs, endTs, todayStartTs int64) ([]TokenUsageQuotaSums, error) {
	var rows []TokenUsageQuotaSums
	netQuotaArgs := []any{LogTypeConsume, LogUsageSourceText, tokenUsageSettleFailedLike, LogTypeConsume, LogTypeRefund}
	selectArgs := make([]any, 0, len(netQuotaArgs)*2+1)
	selectArgs = append(selectArgs, netQuotaArgs...)
	selectArgs = append(selectArgs, todayStartTs)
	selectArgs = append(selectArgs, netQuotaArgs...)
	query := scope.apply(LOG_DB.Table("logs")).
		Select("token_id, "+
			"COALESCE(SUM("+tokenUsageNetQuotaCase+"), 0) AS last_30d_quota, "+
			"COALESCE(SUM(CASE WHEN created_at >= ? THEN "+tokenUsageNetQuotaCase+" ELSE 0 END), 0) AS today_quota",
			selectArgs...)
	query = applyTokenUsageSummaryLogRowConditions(query, startTs, endTs)
	if err := query.Group("token_id").Scan(&rows).Error; err != nil {
		common.SysError("failed to query token usage logs: " + err.Error())
		return nil, errors.New("查询用量失败")
	}
	return rows, nil
}

// SumTokenTaskUsageQuota 按 token_id 聚合异步任务花费，只计终态 SUCCESS 的
// quota。旧行的 submit_time 可能为 0，按用量页口径回退到 created_at。
func SumTokenTaskUsageQuota(scope TokenUsageScope, startTs, endTs, todayStartTs int64) ([]TokenUsageQuotaSums, error) {
	var rows []TokenUsageQuotaSums
	success := string(TaskStatusSuccess)
	query := scope.apply(DB.Model(&Task{})).
		Select("token_id, COALESCE(SUM(CASE WHEN status = ? THEN quota ELSE 0 END), 0) AS last_30d_quota, "+
			"COALESCE(SUM(CASE WHEN COALESCE(NULLIF(submit_time, 0), created_at) >= ? AND status = ? THEN quota ELSE 0 END), 0) AS today_quota",
			success, todayStartTs, success).
		Where("status = ?", success).
		Where("(submit_time > 0 AND submit_time BETWEEN ? AND ?) OR (COALESCE(submit_time, 0) = 0 AND created_at BETWEEN ? AND ?)",
			startTs, endTs, startTs, endTs)
	if err := query.Group("token_id").Scan(&rows).Error; err != nil {
		common.SysError("failed to query token usage tasks: " + err.Error())
		return nil, errors.New("查询用量失败")
	}
	return rows, nil
}

// SumTokenMidjourneyUsageQuota 按 token_id 聚合 MJ 花费，只计 SUCCESS 终态。
// MJ 时间列是毫秒，窗口与用量页一致为 [start*1000, (end+1)*1000)。
func SumTokenMidjourneyUsageQuota(scope TokenUsageScope, startTs, endTs, todayStartTs int64) ([]TokenUsageQuotaSums, error) {
	const timeExpr = "COALESCE(NULLIF(submit_time, 0), NULLIF(start_time, 0), finish_time)"
	const successExpr = "UPPER(TRIM(status)) = ?"
	var rows []TokenUsageQuotaSums
	query := scope.apply(DB.Model(&Midjourney{})).
		Select("token_id, COALESCE(SUM(CASE WHEN "+successExpr+" THEN quota ELSE 0 END), 0) AS last_30d_quota, "+
			"COALESCE(SUM(CASE WHEN "+timeExpr+" >= ? AND "+successExpr+" THEN quota ELSE 0 END), 0) AS today_quota",
			"SUCCESS", todayStartTs*1000, "SUCCESS").
		Where(successExpr, "SUCCESS").
		Where(timeExpr+" >= ? AND "+timeExpr+" < ?", startTs*1000, (endTs+1)*1000)
	if err := query.Group("token_id").Scan(&rows).Error; err != nil {
		common.SysError("failed to query token usage midjourneys: " + err.Error())
		return nil, errors.New("查询用量失败")
	}
	return rows, nil
}
