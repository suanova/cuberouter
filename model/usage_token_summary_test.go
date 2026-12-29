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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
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
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 20},
		// A partial-settled failure keeps its settled cost; a settle_failed row
		// is a failure with no actual cost, and a final failure record is free.
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, Other: `{"stream_status":{"partial_settled":true}}`, CreatedAt: now, ModelName: "gpt-4o", Quota: 30},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, Other: `{"settle_failed":true}`, CreatedAt: now, ModelName: "gpt-4o", Quota: 300},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: now, ModelName: "gpt-4o", Quota: 70},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: tenDaysAgo, ModelName: "gpt-4o", Quota: 200},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: now, ModelName: "gpt-4o", Quota: 5},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTest, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: "task", CreatedAt: now, ModelName: "wan3.0-video", Quota: 999},
		{TokenId: 2, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
	}).Error)

	rows, err := SumTokenLogUsageQuota(TokenUsageScope{AllTokenIDs: []int{1}}, todayStart-29*86400, now, todayStart)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 115, Last30dQuota: 315}, rows[0])
}

func TestSumTokenLogUsageQuotaExcludesChannelTests(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local).Unix()
	now := todayStart + 3600
	require.NoError(t, db.Create(&[]Log{
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTest, Outcome: UsageOutcomeSuccess, TokenName: "模型测试", Content: "模型测试", CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
		// Historical channel tests are recognized by the exact triple, not by
		// token_id=0 alone: a playground call also uses token_id=0 and is real usage.
		{TokenId: 0, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, TokenName: "模型测试", Content: "模型测试", CreatedAt: now, ModelName: "gpt-4o", Quota: 9999},
		{TokenId: 0, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, TokenName: "playground", Content: "playground", CreatedAt: now, ModelName: "gpt-4o", Quota: 70},
	}).Error)

	rows, err := SumTokenLogUsageQuota(TokenUsageScope{AllTokenIDs: []int{0, 1}}, todayStart-29*86400, now, todayStart)
	require.NoError(t, err)
	sums := sumsByToken(rows)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 100, Last30dQuota: 100}, sums[1])
	require.Equal(t, TokenUsageQuotaSums{TokenID: 0, TodayQuota: 70, Last30dQuota: 70}, sums[0])
}

func TestSumTokenTaskUsageQuotaCountsOnlySuccessAndFallsBackToCreatedAt(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	now := todayStart + 3600
	tenDaysAgo := todayStart - 10*86400
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "today", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: now, Quota: 40},
		{TaskID: "older", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: tenDaysAgo, Quota: 70},
		{TaskID: "legacy", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: 0, CreatedAt: now, Quota: 25},
		// Failure rows may still hold quota, and non-terminal tasks hold
		// provisional quota; neither belongs to the key's actual cost.
		{TaskID: "failed", TokenId: 1, Status: TaskStatusFailure, SubmitTime: now, Quota: 500},
		{TaskID: "running", TokenId: 1, Status: TaskStatusInProgress, SubmitTime: now, Quota: 300},
		{TaskID: "queued", TokenId: 1, Status: TaskStatusQueued, SubmitTime: now, Quota: 200},
		{TaskID: "not-start", TokenId: 1, Status: TaskStatusNotStart, SubmitTime: now, Quota: 100},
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
		// Parity with the usage page bucket: SUCCESS is matched case-insensitively.
		{TokenId: 1, Status: "success", SubmitTime: nowMs, Quota: 15},
		// Failure and non-terminal rows never contribute actual cost.
		{TokenId: 1, Status: "FAILURE", SubmitTime: nowMs, Quota: 99},
		{TokenId: 1, Status: "CANCELED", SubmitTime: nowMs, Quota: 88},
		{TokenId: 1, Status: "IN_PROGRESS", SubmitTime: nowMs, Quota: 77},
		{TokenId: 1, Status: "", SubmitTime: nowMs, Quota: 66},
		{TokenId: 2, Status: "SUCCESS", SubmitTime: nowMs, Quota: 999},
	}).Error)

	rows, err := SumTokenMidjourneyUsageQuota(TokenUsageScope{AllTokenIDs: []int{1}}, todayStart-29*86400, todayStart+3600, todayStart)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, TokenUsageQuotaSums{TokenID: 1, TodayQuota: 45, Last30dQuota: 95}, rows[0])
}

// The key cost column must match the usage page's «actual cost»: text logs
// net of refunds and including fees (settle_failed and channel tests zero),
// tasks SUCCESS only, Midjourney SUCCESS only. This pins both implementations
// to the same mixed fixture.
func TestTokenUsageSummaryMatchesUsagePageActualCost(t *testing.T) {
	db := newUsageAsyncTestDB(t)
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local).Unix()
	now := todayStart + 3600
	tenDaysAgo := todayStart - 10*86400
	start := todayStart - 29*86400

	require.NoError(t, db.Create(&[]Log{
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8, CreatedAt: now - 60, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 80},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, DiscountRatio: 0.8, Other: `{"stream_status":{"partial_settled":true}}`, CreatedAt: now - 30, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 20},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, Other: `{"settle_failed":true}`, CreatedAt: now - 20, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 999},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: now - 10, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 5},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: now - 5, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 5},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: now - 4, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal"},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: now - 3, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal"},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTest, Outcome: UsageOutcomeSuccess, CreatedAt: now - 2, ModelName: "gpt-4o", TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", Quota: 500},
		{TokenId: 0, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now - 2, ModelName: "gpt-4o", TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", Quota: 9999},
		{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: tenDaysAgo, ModelName: "gpt-4o", TokenName: "k1", BillingAccountType: "personal", Quota: 200},
		{TokenId: 2, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", TokenName: "k2", BillingAccountType: "personal", Quota: 500},
	}).Error)
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "ok", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 40, DiscountRatio: 0.5, SubmitTime: now - 50, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "ok-old", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 25, DiscountRatio: 0.5, SubmitTime: tenDaysAgo, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "failed", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusFailure, Quota: 30, DiscountRatio: 0.5, SubmitTime: now - 40, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "running", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusInProgress, Quota: 50, DiscountRatio: 0.5, SubmitTime: now - 35, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "not-start", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusNotStart, Quota: 10, DiscountRatio: 0.5, SubmitTime: now - 34, Properties: Properties{OriginModelName: "wan3.0-video"}},
	}).Error)
	require.NoError(t, db.Create(&[]Midjourney{
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "IMAGINE", Status: "SUCCESS", Quota: 30, DiscountRatio: 0.6, SubmitTime: (now - 25) * 1000},
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "UPSCALE", Status: "success", Quota: 15, DiscountRatio: 1, SubmitTime: (now - 24) * 1000},
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "IMAGINE", Status: "FAILURE", Quota: 25, SubmitTime: (now - 23) * 1000},
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "VIDEO", Status: "CANCELED", Quota: 20, SubmitTime: (now - 22) * 1000},
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "IMAGINE", Status: "IN_PROGRESS", Quota: 10, SubmitTime: (now - 21) * 1000},
		{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "DESCRIBE", Status: "SUCCESS", Quota: 50, DiscountRatio: 1, SubmitTime: tenDaysAgo * 1000},
	}).Error)

	todayBucket := localBucketKey(now, SelfUsageDaySeconds)
	logRows, err := GetSelfUsageLogRowsByBucket(7, start, now, SelfUsageDaySeconds)
	require.NoError(t, err)
	logQuota, logToday := 0, 0
	for _, row := range logRows {
		require.Equal(t, row.RequestCount, row.SuccessCount+row.FailureCount)
		if row.TokenID != 1 {
			continue
		}
		logQuota += row.Quota
		if row.BucketKey == todayBucket {
			logToday += row.Quota
		}
	}
	assert.Equal(t, 300, logQuota)
	assert.Equal(t, 100, logToday)

	taskRows, err := GetSelfUsageTaskRowsByBucket(7, start, now, SelfUsageDaySeconds)
	require.NoError(t, err)
	taskQuota, taskToday, taskRequests := 0, 0, 0
	for _, row := range taskRows {
		require.Equal(t, row.RequestCount, row.SuccessCount+row.FailureCount)
		if row.TokenID != 1 {
			continue
		}
		taskQuota += row.Quota
		taskRequests += row.RequestCount
		if row.BucketKey == todayBucket {
			taskToday += row.Quota
		}
	}
	assert.Equal(t, 65, taskQuota)
	assert.Equal(t, 40, taskToday)
	assert.Equal(t, 3, taskRequests)

	mjRows, err := GetSelfUsageMidjourneyRowsByBucket(7, start, now, SelfUsageDaySeconds)
	require.NoError(t, err)
	mjQuota, mjToday := 0, 0
	for _, row := range mjRows {
		require.Equal(t, row.RequestCount, row.SuccessCount+row.FailureCount)
		if row.TokenID != 1 {
			continue
		}
		mjQuota += row.Quota
		if row.BucketKey == todayBucket {
			mjToday += row.Quota
		}
	}
	assert.Equal(t, 95, mjQuota)
	assert.Equal(t, 45, mjToday)

	scope := TokenUsageScope{AllTokenIDs: []int{1}}
	logSums, err := SumTokenLogUsageQuota(scope, start, now, todayStart)
	require.NoError(t, err)
	require.Len(t, logSums, 1)
	taskSums, err := SumTokenTaskUsageQuota(scope, start, now, todayStart)
	require.NoError(t, err)
	require.Len(t, taskSums, 1)
	mjSums, err := SumTokenMidjourneyUsageQuota(scope, start, now, todayStart)
	require.NoError(t, err)
	require.Len(t, mjSums, 1)

	assert.Equal(t, logQuota, logSums[0].Last30dQuota)
	assert.Equal(t, logToday, logSums[0].TodayQuota)
	assert.Equal(t, taskQuota, taskSums[0].Last30dQuota)
	assert.Equal(t, taskToday, taskSums[0].TodayQuota)
	assert.Equal(t, mjQuota, mjSums[0].Last30dQuota)
	assert.Equal(t, mjToday, mjSums[0].TodayQuota)
	assert.Equal(t, 460, logSums[0].Last30dQuota+taskSums[0].Last30dQuota+mjSums[0].Last30dQuota)
	assert.Equal(t, 185, logSums[0].TodayQuota+taskSums[0].TodayQuota+mjSums[0].TodayQuota)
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

func TestTokenUsageSummaryConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)
			db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
			require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))

			prevDB, prevLog := DB, LOG_DB
			DB, LOG_DB = db, db
			t.Cleanup(func() { DB, LOG_DB = prevDB, prevLog })

			todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local).Unix()
			now := todayStart + 3600
			tenDaysAgo := todayStart - 10*86400
			require.NoError(t, db.Create(&[]Log{
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, Other: `{"stream_status":{"partial_settled":true}}`, CreatedAt: now, ModelName: "gpt-4o", Quota: 30},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, Other: `{"settle_failed":true}`, CreatedAt: now, ModelName: "gpt-4o", Quota: 300},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: now, ModelName: "gpt-4o", Quota: 5},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 20},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTest, Outcome: UsageOutcomeSuccess, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: now, ModelName: "gpt-4o"},
				{TokenId: 1, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, CreatedAt: tenDaysAgo, ModelName: "gpt-4o", Quota: 200},
			}).Error)
			require.NoError(t, db.Create(&[]Task{
				{TaskID: "ok", TokenId: 1, Status: TaskStatusSuccess, SubmitTime: now, Quota: 40},
				{TaskID: "failed", TokenId: 1, Status: TaskStatusFailure, SubmitTime: now, Quota: 30},
				{TaskID: "running", TokenId: 1, Status: TaskStatusInProgress, SubmitTime: now, Quota: 50},
			}).Error)
			require.NoError(t, db.Create(&[]Midjourney{
				{TokenId: 1, Status: "SUCCESS", SubmitTime: now * 1000, Quota: 30},
				{TokenId: 1, Status: "success", SubmitTime: now * 1000, Quota: 15},
				{TokenId: 1, Status: "FAILURE", SubmitTime: now * 1000, Quota: 25},
				{TokenId: 1, Status: "IN_PROGRESS", SubmitTime: now * 1000, Quota: 10},
			}).Error)

			scope := TokenUsageScope{AllTokenIDs: []int{1}}
			logRows, err := SumTokenLogUsageQuota(scope, todayStart-29*86400, now, todayStart)
			require.NoError(t, err)
			require.Equal(t, []TokenUsageQuotaSums{{TokenID: 1, TodayQuota: 115, Last30dQuota: 315}}, logRows)
			taskRows, err := SumTokenTaskUsageQuota(scope, todayStart-29*86400, now, todayStart)
			require.NoError(t, err)
			require.Equal(t, []TokenUsageQuotaSums{{TokenID: 1, TodayQuota: 40, Last30dQuota: 40}}, taskRows)
			mjRows, err := SumTokenMidjourneyUsageQuota(scope, todayStart-29*86400, now, todayStart)
			require.NoError(t, err)
			require.Equal(t, []TokenUsageQuotaSums{{TokenID: 1, TodayQuota: 45, Last30dQuota: 45}}, mjRows)
		})
	}
}

func TestEnsureTokenUsageLogIndexesCreatesIdempotently(t *testing.T) {
	db := newTokenUsageSummaryTestDB(t)
	require.False(t, db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex))
	require.NoError(t, ensureTokenUsageLogIndexes(db))
	require.True(t, db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex))
	require.NoError(t, ensureTokenUsageLogIndexes(db))
}
