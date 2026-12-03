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
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newTokenUsageSummaryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	if commonGroupCol == "" {
		commonGroupCol = "`group`"
		commonKeyCol = "`key`"
		commonTrueVal = "1"
		commonFalseVal = "0"
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })
	return db
}

func sumsByToken(rows []TokenUsageQuotaSums) map[int]TokenUsageQuotaSums {
	result := make(map[int]TokenUsageQuotaSums, len(rows))
	for _, row := range rows {
		result[row.TokenID] = row
	}
	return result
}

func TestSumTokenLogUsageQuotaNetsRefundsAndIncludesFee(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	now := todayStart + 3600
	tenDaysAgo := todayStart - 10*86400
	require.NoError(t, db.Create(&[]Log{
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 20},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: tenDaysAgo, ModelName: "gpt-4o", Quota: 200},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: now, ModelName: "gpt-4o", Quota: 5},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: "task", CreatedAt: now, ModelName: "wan3.0-video", Quota: 999},
		{TokenId: 2, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
	}).Error)

	rows, err := SumTokenLogUsageQuota(TokenUsageScope{AllTokenIDs: []int{1}}, todayStart-29*86400, now, todayStart)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 85, Last30dQuota: 285}, rows[0])
}

func TestSumTokenTaskUsageQuotaFallsBackToCreatedAtForLegacyRows(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	now := todayStart + 3600
	tenDaysAgo := todayStart - 10*86400
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "today", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: now, Quota: 40},
		{TaskID: "older", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: tenDaysAgo, Quota: 70},
		{TaskID: "legacy", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: 0, CreatedAt: now, Quota: 25},
		{TaskID: "other-token", TokenId: 2, Status: TaskStatusSuccess, SubmitTime: now, Quota: 999},
	}).Error)

	rows, err := SumTokenTaskUsageQuota(TokenUsageScope{AllTokenIDs: []int{1}}, todayStart-29*86400, now, todayStart)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 65, Last30dQuota: 135}, rows[0])
}

func TestSumTokenMidjourneyUsageQuotaUsesMilliseconds(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	nowMs := (todayStart + 3600) * 1000
	tenDaysAgoMs := (todayStart - 10*86400) * 1000
	require.NoError(t, db.Create(&[]Midjourney{
		{TokenId: 1, Status: "SUCCESS", SubmitTime: nowMs, Quota: 30},
		{TokenId: 1, Status: "SUCCESS", StartTime: tenDaysAgoMs, Quota: 50},
		{TokenId: 2, Status: "SUCCESS", SubmitTime: nowMs, Quota: 999},
	}).Error)

	rows, err := SumTokenMidjourneyUsageQuota(TokenUsageScope{AllTokenIDs: []int{1}}, todayStart-29*86400, todayStart+3600, todayStart)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 30, Last30dQuota: 80}, rows[0])
}

func TestSumTokenLogUsageQuotaAppliesActorFilterOnlyToSelfOnlyTokens(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	now := todayStart + 3600
	require.NoError(t, db.Create(&[]Log{
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 1, ActorUserId: 8, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
		{TokenId: 2, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 20},
		{TokenId: 2, ActorUserId: 8, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 700},
	}).Error)

	scope := TokenUsageScope{AllTokenIDs: []int{1}, SelfTokenIDs: []int{2}, ActorUserID: 7}
	rows, err := SumTokenLogUsageQuota(scope, todayStart-29*86400, now, todayStart)
	require.NoError(t, err)
	sums := sumsByToken(rows)
	require.Equal(t, 600, sums[1].TodayQuota)
	require.Equal(t, 20, sums[2].TodayQuota)
}

// Key 费用列只查近 30 天，跳过 other 里的 legacy task 标记过滤；用量页仍保留它们。
// 这个测试把两套条件的差异固定下来：带标记的 text 行在费用列计入、在用量页排除。
func TestTokenUsageSummaryLogConditionsSkipLegacyTaskMarkers(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	ts := int64(1796169600)
	require.NoError(t, db.Create(&[]Log{
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts + 60, ModelName: "gpt-4o"},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts + 120, ModelName: "wan3.0-video", Other: `{"task_id":"legacy"}`},
	}).Error)

	var usageCount, summaryCount int64
	require.NoError(t, applySelfUsageLogRowConditions(db.Model(&Log{}), ts, ts+3600).Count(&usageCount).Error)
	require.NoError(t, applyTokenUsageSummaryLogRowConditions(db.Model(&Log{}), ts, ts+3600).Count(&summaryCount).Error)
	require.Equal(t, int64(1), usageCount)
	require.Equal(t, int64(2), summaryCount)
}

func TestEnsureTokenUsageLogIndexesCreatesIdempotently(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	require.False(t, db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex))
	require.NoError(t, ensureTokenUsageLogIndexes(db))
	require.True(t, db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex))
	require.NoError(t, ensureTokenUsageLogIndexes(db))
}
