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
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/clickhouse"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestSelfUsageLogRowsNetsRefundsAndExcludesTaskAndMJ(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	rows := []Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", PromptTokens: 100, CompletionTokens: 50, CacheTokens: 30, Quota: 1000},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Quota: 50},
		{UserId: 7, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Quota: 200},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTask, CreatedAt: ts, ModelName: "wan3.0-video", BillingAccountType: "personal", Quota: 9999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceMJ, CreatedAt: ts, ModelName: "mj_imagine", BillingAccountType: "personal", Quota: 9999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", Quota: 0},
		{UserId: 8, ActorUserId: 8, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", Quota: 8888},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 2, TokenName: "k2", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", Quota: 300},
	}
	require.NoError(t, db.Create(&rows).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 2)

	personal := got[0]
	if personal.BillingAccountType != "personal" {
		personal = got[1]
	}
	assert.Equal(t, 1, personal.SuccessCount)
	assert.Equal(t, 0, personal.FailureCount)
	assert.Equal(t, 1, personal.RequestCount) // fee consume is not a request
	assert.Equal(t, 100, personal.PromptTokens)
	assert.Equal(t, 50, personal.CompletionTokens)
	assert.Equal(t, 30, personal.CacheTokens)
	assert.Equal(t, 1000+50-200, personal.Quota) // consume + fee - refund
	assert.Equal(t, 1000, personal.DiscountableQuota)
	assert.InDelta(t, 1000.0, personal.OriginalQuota, 1e-9)

	organization := got[0]
	if organization.BillingAccountType != "organization" {
		organization = got[1]
	}
	assert.Equal(t, 1, organization.SuccessCount)
	assert.Equal(t, 0, organization.FailureCount)
	assert.Equal(t, 1, organization.RequestCount)
	assert.Equal(t, 300, organization.Quota)
	assert.Equal(t, 300, organization.DiscountableQuota)
	assert.InDelta(t, 300.0, organization.OriginalQuota, 1e-9)
}

func TestSelfUsageLogRowsAggregatesOutcomeOriginalCostAndChannelTests(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	rows := []Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ok-1", PromptTokens: 100, CompletionTokens: 50, CacheTokens: 30, Quota: 1000},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ok-2", PromptTokens: 10, CompletionTokens: 5, CacheTokens: 1, Quota: 800},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "partial-1", Other: `{"stream_status":{"partial_settled":true}}`, PromptTokens: 20, CompletionTokens: 10, Quota: 200},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "err-1", PromptTokens: 999, Quota: 0},
		{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fail-1", PromptTokens: 999, Quota: 0},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fee-1", Quota: 50},
		{UserId: 7, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "refund-1", Quota: 200},
		// Channel test rows have a dedicated usage_source now, but historical rows
		// are only recognisable by all three fields together; token_id=0 alone
		// also covers real playground calls (next row) and must not be excluded.
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", RequestId: "channel-test-1", PromptTokens: 999, Quota: 9999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "playground", Content: "playground", BillingAccountType: "personal", RequestId: "playground-1", PromptTokens: 7, CompletionTokens: 3, CacheTokens: 2, Quota: 70},
	}
	require.NoError(t, db.Create(&rows).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 2)
	byToken := map[string]SelfUsageLogRow{}
	for _, row := range got {
		byToken[row.TokenName] = row
	}
	require.Contains(t, byToken, "k1")
	require.Contains(t, byToken, "playground")
	assert.NotContains(t, byToken, "模型测试")

	main := byToken["k1"]
	assert.Equal(t, 2, main.SuccessCount)
	assert.Equal(t, 3, main.FailureCount)
	assert.Equal(t, 5, main.RequestCount)
	assert.Equal(t, 130, main.PromptTokens)
	assert.Equal(t, 65, main.CompletionTokens)
	assert.Equal(t, 31, main.CacheTokens)
	assert.Equal(t, 1000+800+200+50-200, main.Quota)
	assert.Equal(t, 1000+800+200, main.DiscountableQuota)
	assert.InDelta(t, 1000.0+800/0.8+200/0.8, main.OriginalQuota, 1e-6)

	playground := byToken["playground"]
	assert.Equal(t, 1, playground.SuccessCount)
	assert.Equal(t, 0, playground.FailureCount)
	assert.Equal(t, 1, playground.RequestCount)
	assert.Equal(t, 70, playground.Quota)
	assert.Equal(t, 70, playground.DiscountableQuota)
	assert.InDelta(t, 70.0, playground.OriginalQuota, 1e-6)
	assert.Equal(t, 7, playground.PromptTokens)

	site, err := GetSiteUsageLogRowsByBucket(SiteUsageFilter{ActorUserId: 7}, ts-60, ts+60, SelfUsageDaySeconds)
	require.NoError(t, err)
	require.Len(t, site, 2)
	siteByToken := map[string]SelfUsageLogRow{}
	for _, row := range site {
		siteByToken[row.TokenName] = row
	}
	assert.NotContains(t, siteByToken, "模型测试")
	assert.Equal(t, main.SuccessCount, siteByToken["k1"].SuccessCount)
	assert.Equal(t, main.FailureCount, siteByToken["k1"].FailureCount)
	assert.Equal(t, main.RequestCount, siteByToken["k1"].RequestCount)
	assert.Equal(t, main.Quota, siteByToken["k1"].Quota)
	assert.Equal(t, main.DiscountableQuota, siteByToken["k1"].DiscountableQuota)
	assert.InDelta(t, main.OriginalQuota, siteByToken["k1"].OriginalQuota, 1e-6)
}

func TestSelfUsageLogRowsCountsLegacyOutcomeAsSuccess(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-1", PromptTokens: 12, CompletionTokens: 3, Quota: 50},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-fee", Quota: 5},
		{UserId: 7, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-refund", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-error", Quota: 999},
	}).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 1)
	row := got[0]
	assert.Equal(t, 1, row.SuccessCount)
	assert.Equal(t, 0, row.FailureCount)
	assert.Equal(t, 1, row.RequestCount)
	assert.Equal(t, 50+5-10, row.Quota)
	assert.Equal(t, 50, row.DiscountableQuota)
	assert.InDelta(t, 50.0, row.OriginalQuota, 1e-9)
	assert.Equal(t, 12, row.PromptTokens)
	assert.Equal(t, 3, row.CompletionTokens)
}

func TestSelfUsageLogRowsCountsOnlyFailedOutcomeErrorRows(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "req-fail", Quota: 777, PromptTokens: 11},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "req-fail", Quota: 123, PromptTokens: 11},
	}).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 1)
	row := got[0]
	assert.Equal(t, 0, row.SuccessCount)
	assert.Equal(t, 1, row.FailureCount)
	assert.Equal(t, 1, row.RequestCount)
	assert.Zero(t, row.Quota)
	assert.Zero(t, row.DiscountableQuota)
	assert.Zero(t, row.OriginalQuota)
	assert.Zero(t, row.PromptTokens)
	assert.Zero(t, row.CompletionTokens)
	assert.Zero(t, row.CacheTokens)
}

func TestSelfUsageLogRowsRestoresOriginalQuotaAndZeroesSettleFailed(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 0, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ratio-unset", Quota: 100},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8575, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ratio-discount", Quota: 8575},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "settle-failed", Other: `{"settle_failed":true}`, Quota: 500},
	}).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 1)
	row := got[0]
	assert.Equal(t, 2, row.SuccessCount)
	assert.Equal(t, 1, row.FailureCount)
	assert.Equal(t, 3, row.RequestCount)
	assert.Equal(t, 100+8575, row.Quota)
	assert.Equal(t, 100+8575, row.DiscountableQuota)
	assert.InDelta(t, 100.0+8575/0.8575, row.OriginalQuota, 1e-6)
}

func TestSelfUsageLogRowsSeparatesLocalDayBoundary(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	late := time.Date(2026, 11, 2, 23, 59, 59, 0, time.Local).Unix()
	early := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: late, ModelName: "gpt-4o", BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: early, ModelName: "gpt-4o", BillingAccountType: "personal"},
	}).Error)

	got, err := GetSelfUsageLogRows(7, late, early)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.NotEqual(t, got[0].BucketKey, got[1].BucketKey)
}

func TestSelfUsageLogRowsExcludesStaleTaskAndMJRows(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "n1", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "wan3.0-video", BillingAccountType: "personal", RequestId: "s1", Other: `{"task_id":"t1"}`, Quota: 999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "wan3.0-video", BillingAccountType: "personal", RequestId: "s2", Other: `{"is_task":true}`, Quota: 998},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "mj_imagine", BillingAccountType: "personal", RequestId: "s3", Quota: 997},
		// `_` in LIKE is a wildcard; a model whose name merely starts with "mj"
		// plus one more character is a normal text model.
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "mjpeg-audio", BillingAccountType: "personal", RequestId: "n2", Quota: 11},
	}).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, 21, got[0].Quota+got[1].Quota)
	for _, row := range got {
		assert.NotEqual(t, "wan3.0-video", row.ModelName)
		assert.NotEqual(t, "mj_imagine", row.ModelName)
	}
}

func TestSelfUsageLogRowsConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)
			db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
			require.NoError(t, db.AutoMigrate(&Log{}))

			ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
			rows := []Log{
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ok-1", PromptTokens: 100, CompletionTokens: 50, CacheTokens: 30, Quota: 1000},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ok-2", PromptTokens: 10, CompletionTokens: 5, CacheTokens: 1, Quota: 800},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "partial-1", Other: `{"stream_status":{"partial_settled":true}}`, PromptTokens: 20, CompletionTokens: 10, Quota: 200},
				{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "err-1", PromptTokens: 999, Quota: 0},
				{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fail-1", PromptTokens: 999, Quota: 0},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fee-1", Quota: 50},
				{UserId: 7, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "refund-1", Quota: 200},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", RequestId: "channel-test-1", PromptTokens: 999, Quota: 9999},
				// `_` in LIKE is a wildcard: this text model must survive the
				// mj-prefix safety net on every SQL dialect.
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "mjpeg-audio", TokenId: 2, TokenName: "k2", BillingAccountType: "personal", RequestId: "mjpeg-1", PromptTokens: 4, CompletionTokens: 2, CacheTokens: 1, Quota: 11},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "playground", Content: "playground", BillingAccountType: "personal", RequestId: "playground-1", PromptTokens: 7, CompletionTokens: 3, CacheTokens: 2, Quota: 70},
			}
			require.NoError(t, db.Create(&rows).Error)

			orig := LOG_DB
			LOG_DB = db
			t.Cleanup(func() { LOG_DB = orig })

			assertRows := func(t *testing.T, got []SelfUsageLogRow) {
				t.Helper()
				require.Len(t, got, 3)
				byToken := map[string]SelfUsageLogRow{}
				for _, row := range got {
					byToken[row.TokenName] = row
				}
				assert.NotContains(t, byToken, "模型测试")

				main := byToken["k1"]
				assert.Equal(t, 2, main.SuccessCount)
				assert.Equal(t, 3, main.FailureCount)
				assert.Equal(t, 5, main.RequestCount)
				assert.Equal(t, 130, main.PromptTokens)
				assert.Equal(t, 65, main.CompletionTokens)
				assert.Equal(t, 31, main.CacheTokens)
				assert.Equal(t, 1850, main.Quota)
				assert.Equal(t, 2000, main.DiscountableQuota)
				assert.InDelta(t, 2250.0, main.OriginalQuota, 1e-6)

				mjpeg := byToken["k2"]
				assert.Equal(t, 1, mjpeg.SuccessCount)
				assert.Equal(t, 0, mjpeg.FailureCount)
				assert.Equal(t, 1, mjpeg.RequestCount)
				assert.Equal(t, 11, mjpeg.Quota)
				assert.Equal(t, 11, mjpeg.DiscountableQuota)
				assert.InDelta(t, 11.0, mjpeg.OriginalQuota, 1e-6)
				assert.Equal(t, 4, mjpeg.PromptTokens)

				playground := byToken["playground"]
				assert.Equal(t, 1, playground.SuccessCount)
				assert.Equal(t, 0, playground.FailureCount)
				assert.Equal(t, 1, playground.RequestCount)
				assert.Equal(t, 70, playground.Quota)
				assert.Equal(t, 70, playground.DiscountableQuota)
				assert.InDelta(t, 70.0, playground.OriginalQuota, 1e-6)
			}

			got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
			require.NoError(t, err)
			assertRows(t, got)

			site, err := GetSiteUsageLogRowsByBucket(SiteUsageFilter{}, ts-60, ts+60, SelfUsageDaySeconds)
			require.NoError(t, err)
			assertRows(t, site)
		})
	}
}

// TestSelfUsageLogRowsClickHouse pins the ClickHouse branch of the aggregation:
// FLOOR((created_at + offset) / 86400) produces a Float64 day key there, and
// the IN / NOT LIKE filters must survive ClickHouse's GROUP BY alias rules.
func TestSelfUsageLogRowsClickHouse(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_CLICKHOUSE_DSN"))
	if dsn == "" {
		t.Skip("TEST_CLICKHOUSE_DSN is not configured")
	}
	db, err := gorm.Open(clickhouse.Open(normalizeClickHouseDSN(dsn)), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	origType := common.LogDatabaseType()
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	t.Cleanup(func() { common.SetLogDatabaseType(origType) })
	require.NoError(t, db.Exec(clickHouseLogCreateTableSQL(0)).Error)

	const actor = 987654321
	deleteRows := func() {
		_ = db.Exec("ALTER TABLE logs DELETE WHERE actor_user_id = ? SETTINGS mutations_sync = 2", actor).Error
	}
	deleteRows()
	t.Cleanup(deleteRows)

	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	rows := []Log{
		// Main token k1: success consume, fee and refund net together.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "ok-1", PromptTokens: 100, CompletionTokens: 50, CacheTokens: 30, Quota: 1000},
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fee-1", Quota: 50},
		{UserId: actor, ActorUserId: actor, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "refund-1", Quota: 200},
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceTask, CreatedAt: ts, ModelName: "wan3.0-video", BillingAccountType: "personal", RequestId: "task-1", Quota: 9999},
		// k2: partial failed consume, failed error log and type=8 failure row.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, DiscountRatio: 0.8, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 2, TokenName: "k2", BillingAccountType: "personal", RequestId: "partial-1", Other: `{"stream_status":{"partial_settled":true}}`, PromptTokens: 20, CompletionTokens: 10, Quota: 200},
		{UserId: actor, ActorUserId: actor, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 2, TokenName: "k2", BillingAccountType: "personal", RequestId: "error-1", PromptTokens: 999, Quota: 0},
		{UserId: actor, ActorUserId: actor, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 2, TokenName: "k2", BillingAccountType: "personal", RequestId: "fail-1", PromptTokens: 999, Quota: 0},
		// Midjourney submit failures must count even though the model name
		// looks like a legacy MJ text log.
		{UserId: actor, ActorUserId: actor, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 3, TokenName: "mjfail", BillingAccountType: "personal", RequestId: "mj-fail", Quota: 0},
		{UserId: actor, ActorUserId: actor, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "swap_face", TokenId: 4, TokenName: "swapfail", BillingAccountType: "personal", RequestId: "swap-fail", Quota: 0},
		// Legacy type=2 mj_*/swap_face text rows stay excluded.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-mj", Quota: 999},
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-swap", Quota: 999},
		// Channel-test triple stays excluded.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", RequestId: "channel-test-1", PromptTokens: 999, Quota: 9999},
		// Playground (token_id=0 with distinct token/content) stays included.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "playground", Content: "playground", BillingAccountType: "personal", RequestId: "playground-1", PromptTokens: 7, CompletionTokens: 3, CacheTokens: 2, Quota: 70},
		// ClickHouse's logs columns are non-Nullable String, so the closest
		// NULL-sensitive analogue is an empty token_name/content/outcome with
		// token_id=0: it must still count as a normal success row.
		{UserId: actor, ActorUserId: actor, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "", Content: "", BillingAccountType: "personal", RequestId: "empty-fields-1", PromptTokens: 1, Quota: 5},
	}
	require.NoError(t, db.Create(&rows).Error)

	assertClickHouseRows := func(t *testing.T, got []SelfUsageLogRow) {
		t.Helper()
		require.Len(t, got, 6)
		byKey := map[string]SelfUsageLogRow{}
		for _, row := range got {
			byKey[row.TokenName+"|"+row.ModelName] = row
		}

		k1 := byKey["k1|gpt-4o"]
		assert.Equal(t, 1, k1.SuccessCount)
		assert.Equal(t, 0, k1.FailureCount)
		assert.Equal(t, 1, k1.RequestCount)
		assert.Equal(t, 100, k1.PromptTokens)
		assert.Equal(t, 50, k1.CompletionTokens)
		assert.Equal(t, 30, k1.CacheTokens)
		assert.Equal(t, 1000+50-200, k1.Quota)
		assert.Equal(t, 1000, k1.DiscountableQuota)
		assert.InDelta(t, 1000.0, k1.OriginalQuota, 1e-6)

		k2 := byKey["k2|gpt-4o"]
		assert.Equal(t, 0, k2.SuccessCount)
		assert.Equal(t, 3, k2.FailureCount)
		assert.Equal(t, 3, k2.RequestCount)
		assert.Equal(t, 20, k2.PromptTokens)
		assert.Equal(t, 10, k2.CompletionTokens)
		assert.Equal(t, 200, k2.Quota)
		assert.Equal(t, 200, k2.DiscountableQuota)
		assert.InDelta(t, 200/0.8, k2.OriginalQuota, 1e-6)

		mjFailure := byKey["mjfail|mj_imagine"]
		assert.Equal(t, 0, mjFailure.SuccessCount)
		assert.Equal(t, 1, mjFailure.FailureCount)
		assert.Equal(t, 1, mjFailure.RequestCount)
		assert.Zero(t, mjFailure.Quota)

		swapFailure := byKey["swapfail|swap_face"]
		assert.Equal(t, 0, swapFailure.SuccessCount)
		assert.Equal(t, 1, swapFailure.FailureCount)
		assert.Equal(t, 1, swapFailure.RequestCount)

		playground := byKey["playground|gpt-4o"]
		assert.Equal(t, 1, playground.SuccessCount)
		assert.Equal(t, 1, playground.RequestCount)
		assert.Equal(t, 70, playground.Quota)

		emptyFields := byKey["|gpt-4o"]
		assert.Equal(t, 1, emptyFields.SuccessCount)
		assert.Equal(t, 1, emptyFields.RequestCount)
		assert.Equal(t, 5, emptyFields.Quota)
	}

	got, err := GetSelfUsageLogRows(actor, ts-60, ts+60)
	require.NoError(t, err)
	assertClickHouseRows(t, got)

	site, err := GetSiteUsageLogRowsByBucket(SiteUsageFilter{}, ts-60, ts+60, SelfUsageDaySeconds)
	require.NoError(t, err)
	assertClickHouseRows(t, site)
}

func TestSelfUsageLogRowsCountsMidjourneyFailuresAndExcludesLegacyTextModels(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "mj-fail-1"},
		{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "swap-fail-1"},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "swap-fail-2"},
		// Task markers only exclude legacy billing rows, not final failure rows.
		{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fail-task-marker", Other: `{"task_id":"legacy"}`},
		// Legacy type=2 text rows that look like MJ/swap-face stay excluded.
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-mj", Quota: 999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-swap", Quota: 999},
		// LIKE underscore escaping still keeps mjpeg-* text models.
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "mjpeg-audio", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "mjpeg-1", Quota: 11},
	}).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 4)
	byModel := map[string]SelfUsageLogRow{}
	for _, row := range got {
		byModel[row.ModelName] = row
	}

	mjImagine := byModel["mj_imagine"]
	assert.Equal(t, 0, mjImagine.SuccessCount)
	assert.Equal(t, 1, mjImagine.FailureCount)
	assert.Equal(t, 1, mjImagine.RequestCount)
	assert.Zero(t, mjImagine.Quota)

	swapFace := byModel["swap_face"]
	assert.Equal(t, 0, swapFace.SuccessCount)
	assert.Equal(t, 2, swapFace.FailureCount)
	assert.Equal(t, 2, swapFace.RequestCount)
	assert.Zero(t, swapFace.Quota)

	gpt := byModel["gpt-4o"]
	assert.Equal(t, 0, gpt.SuccessCount)
	assert.Equal(t, 1, gpt.FailureCount)
	assert.Equal(t, 1, gpt.RequestCount)

	mjpeg := byModel["mjpeg-audio"]
	assert.Equal(t, 1, mjpeg.SuccessCount)
	assert.Equal(t, 0, mjpeg.FailureCount)
	assert.Equal(t, 1, mjpeg.RequestCount)
	assert.Equal(t, 11, mjpeg.Quota)
}

func TestSelfUsageLogRowsCountsNullLegacyFields(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	row := Log{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "null-model", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", RequestId: "null-fields", PromptTokens: 4, CompletionTokens: 2, Quota: 42}
	require.NoError(t, db.Create(&row).Error)
	require.NoError(t, db.Exec("UPDATE logs SET token_name = NULL, content = NULL, outcome = NULL WHERE id = ?", row.Id).Error)

	got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "null-model", got[0].ModelName)
	assert.Equal(t, 1, got[0].SuccessCount)
	assert.Equal(t, 0, got[0].FailureCount)
	assert.Equal(t, 1, got[0].RequestCount)
	assert.Equal(t, 42, got[0].Quota)
	assert.Equal(t, 6, got[0].PromptTokens+got[0].CompletionTokens)
}

func TestSelfUsageLogRowsFailureAndNullSemanticsConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)
			db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
			require.NoError(t, db.AutoMigrate(&Log{}))

			ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
			rows := []Log{
				{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "mj-fail-1"},
				{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "swap-fail-1"},
				{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "swap-fail-2"},
				{UserId: 7, ActorUserId: 7, Type: LogTypeUsageFailure, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "fail-task-marker", Other: `{"task_id":"legacy"}`},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "mj_imagine", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-mj", Quota: 999},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "swap_face", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "legacy-swap", Quota: 999},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "mjpeg-audio", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", RequestId: "mjpeg-1", Quota: 11},
				{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, Outcome: UsageOutcomeSuccess, DiscountRatio: 1, CreatedAt: ts, ModelName: "null-model", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", RequestId: "null-fields", PromptTokens: 4, CompletionTokens: 2, Quota: 42},
			}
			require.NoError(t, db.Create(&rows).Error)
			require.NoError(t, db.Exec("UPDATE logs SET token_name = NULL, content = NULL, outcome = NULL WHERE request_id = ?", "null-fields").Error)

			orig := LOG_DB
			LOG_DB = db
			t.Cleanup(func() { LOG_DB = orig })

			assertRows := func(t *testing.T, got []SelfUsageLogRow) {
				t.Helper()
				require.Len(t, got, 5)
				byModel := map[string]SelfUsageLogRow{}
				for _, row := range got {
					byModel[row.ModelName] = row
				}

				mjImagine := byModel["mj_imagine"]
				assert.Equal(t, 0, mjImagine.SuccessCount)
				assert.Equal(t, 1, mjImagine.FailureCount)
				assert.Equal(t, 1, mjImagine.RequestCount)

				swapFace := byModel["swap_face"]
				assert.Equal(t, 0, swapFace.SuccessCount)
				assert.Equal(t, 2, swapFace.FailureCount)
				assert.Equal(t, 2, swapFace.RequestCount)

				gpt := byModel["gpt-4o"]
				assert.Equal(t, 0, gpt.SuccessCount)
				assert.Equal(t, 1, gpt.FailureCount)
				assert.Equal(t, 1, gpt.RequestCount)

				mjpeg := byModel["mjpeg-audio"]
				assert.Equal(t, 1, mjpeg.SuccessCount)
				assert.Equal(t, 1, mjpeg.RequestCount)
				assert.Equal(t, 11, mjpeg.Quota)

				nullRow := byModel["null-model"]
				assert.Equal(t, 1, nullRow.SuccessCount)
				assert.Equal(t, 0, nullRow.FailureCount)
				assert.Equal(t, 1, nullRow.RequestCount)
				assert.Equal(t, 42, nullRow.Quota)
				assert.Equal(t, 6, nullRow.PromptTokens+nullRow.CompletionTokens)
			}

			got, err := GetSelfUsageLogRows(7, ts-60, ts+60)
			require.NoError(t, err)
			assertRows(t, got)

			site, err := GetSiteUsageLogRowsByBucket(SiteUsageFilter{}, ts-60, ts+60, SelfUsageDaySeconds)
			require.NoError(t, err)
			assertRows(t, site)
		})
	}
}
