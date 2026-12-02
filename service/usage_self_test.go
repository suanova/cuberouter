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

package service

import (
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOrganizationRemainingQuota(t *testing.T) {
	org := &model.Organization{Quota: 1000, UsedQuota: 400, OwnerUserId: 7}
	assert.Equal(t, 600, organizationRemainingQuota(org, &model.OrganizationMember{QuotaLimit: 0, UsedQuota: 0}, true))
	assert.Equal(t, 600, organizationRemainingQuota(org, &model.OrganizationMember{QuotaLimit: 0, UsedQuota: 0}, false))
	assert.Equal(t, 300, organizationRemainingQuota(org, &model.OrganizationMember{QuotaLimit: 500, UsedQuota: 200}, false))
	assert.Equal(t, 50, organizationRemainingQuota(org, &model.OrganizationMember{QuotaLimit: 900, UsedQuota: 850}, false))
	assert.Equal(t, 0, organizationRemainingQuota(org, &model.OrganizationMember{QuotaLimit: 100, UsedQuota: 200}, false))
}

func TestMergeSelfUsageRowsKeepsCacheSeparateAndTotalsAllRows(t *testing.T) {
	rows := mergeSelfUsageRows(
		[]model.SelfUsageLogRow{{
			BucketKey: 0, BillingAccountType: "personal", TokenID: 1, TokenName: "k", ModelName: "gpt-4o",
			RequestCount: 2, PromptTokens: 100, CompletionTokens: 40, CacheTokens: 30, Quota: 10,
		}},
		[]model.SelfUsageAsyncRow{{
			BucketKey: 0, BillingAccountType: "personal", TokenID: 1, TokenName: "k", ModelName: "wan3.0-video",
			RequestCount: 1, SuccessCount: 1, Quota: 20,
		}},
		nil,
		&ModelTypeResolver{byName: map[string]ModelUsageType{"gpt-4o": ModelUsageTypeText, "wan3.0-video": ModelUsageTypeVideo}},
	)
	assert.Len(t, rows, 2)
	totalInput, totalCache, totalQuota, totalRequests := 0, 0, 0, 0
	for _, row := range rows {
		totalInput += row.PromptTokens
		totalCache += row.CacheTokens
		totalQuota += row.Quota
		totalRequests += row.RequestCount
	}
	assert.Equal(t, 100, totalInput)
	assert.Equal(t, 30, totalCache)
	assert.Equal(t, 30, totalQuota)
	assert.Equal(t, 3, totalRequests)
}

func TestMergeSelfUsageRowsGroupsByResponsibleUserIDNotName(t *testing.T) {
	rows := mergeSelfUsageRows(
		nil,
		[]model.SelfUsageAsyncRow{
			{BucketKey: 0, BillingAccountType: "organization", OrganizationID: 9, ResponsibleUserID: 101, ResponsibleName: "Alice", TokenID: 1, TokenName: "k", ModelName: "m", RequestCount: 1, SuccessCount: 1, Quota: 10},
			{BucketKey: 0, BillingAccountType: "organization", OrganizationID: 9, ResponsibleUserID: 101, ResponsibleName: "Alice Chen", TokenID: 1, TokenName: "k", ModelName: "m", RequestCount: 1, SuccessCount: 1, Quota: 20},
		},
		nil,
		&ModelTypeResolver{byName: map[string]ModelUsageType{"m": ModelUsageTypeText}},
	)
	require.Len(t, rows, 1)
	assert.Equal(t, 2, rows[0].RequestCount)
	assert.Equal(t, 30, rows[0].Quota)
	assert.Equal(t, "Alice", rows[0].ResponsibleName)
}

func newSelfUsageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// 与 setupServiceTestDB 共用一把锁：用例会切换 model.DB / LOG_DB 等全局，
	// 而前一个用例触发的异步额度缓存任务可能仍在读这些全局。
	serviceTestDBMu.Lock()
	t.Cleanup(serviceTestDBMu.Unlock)
	model.WaitForQuotaCacheWorkers()
	WaitForBackgroundWork()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	origDB, origLog := model.DB, model.LOG_DB
	origOptions := common.OptionMap
	origRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.OptionMap = map[string]string{model.LogUsageBackfillDoneOption: "true"}
	common.RedisEnabled = false
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Log{},
		&model.Task{},
		&model.Midjourney{},
		&model.Token{},
		&model.Ability{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.Model{},
	))
	t.Cleanup(func() {
		// 先等后台任务结束再还原全局，避免它们读到半切换的状态。
		model.WaitForQuotaCacheWorkers()
		WaitForBackgroundWork()
		model.DB, model.LOG_DB = origDB, origLog
		common.OptionMap = origOptions
		common.RedisEnabled = origRedis
	})
	return db
}

func TestGetSelfUsageRejectsForeignRows(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "wan3.0-video", Tags: "视频生成"}).Error)
	require.NoError(t, db.Create(&model.Organization{Id: 9, Name: "Acme", Slug: "acme", OwnerUserId: 99, Quota: 1000, UsedQuota: 400}).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{
		OrganizationId: 9, UserId: 7, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive,
		QuotaLimit: 500, UsedQuota: 200,
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "r1", Quota: 100},
		{UserId: 0, ActorUserId: 0, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "r2", Quota: 50},
		{UserId: 8, ActorUserId: 8, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "r3", Quota: 70},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", RequestId: "r4", Quota: 30},
	}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{TaskID: "t7", UserId: 7, ActorUserId: 7, BillingAccountType: "personal", Status: model.TaskStatusSuccess, Quota: 40, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "t8", UserId: 8, ActorUserId: 8, BillingAccountType: "personal", Status: model.TaskStatusSuccess, Quota: 99, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
	}).Error)

	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId:            7,
		StartTs:                ts - 3600,
		EndTs:                  ts + 3600,
		OverviewOrganizationID: 9,
		Page:                   1,
		PageSize:               20,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, got.Overview.Personal.RequestCount)
	assert.Equal(t, 140, got.Overview.Personal.Quota)
	require.NotNil(t, got.Overview.Organization)
	assert.Equal(t, 1, got.Overview.Organization.RequestCount)
	assert.Equal(t, 30, got.Overview.Organization.Quota)
	assert.Equal(t, 300, got.Overview.Organization.RemainingQuota)
	assert.Equal(t, 3, got.Rows.Total)
	assert.Equal(t, 3, got.Totals.RequestCount)
	assert.Equal(t, 170, got.Totals.Quota)
}

func TestGetSelfUsageTotalsCoverAllPages(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 0}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "model-a", BillingAccountType: "personal", RequestId: "p1", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "model-b", BillingAccountType: "personal", RequestId: "p2", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "model-c", BillingAccountType: "personal", RequestId: "p3", Quota: 10},
	}).Error)

	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 3600,
		EndTs:       ts + 3600,
		Page:        1,
		PageSize:    1,
	})
	require.NoError(t, err)
	assert.Len(t, got.Rows.Items, 1)
	assert.Equal(t, 3, got.Rows.Total)
	assert.Equal(t, 3, got.Totals.RequestCount)
	assert.Equal(t, 30, got.Totals.Quota)
}

func TestSortSelfUsageRowsComparesFullKey(t *testing.T) {
	rows := []usageRow{
		{BucketKey: 1, Type: ModelUsageTypeText, BillingAccountType: "organization", OrganizationID: 2, OrganizationName: "Beta", ModelName: "gpt", TokenID: 1},
		{BucketKey: 1, Type: ModelUsageTypeText, BillingAccountType: "organization", OrganizationID: 1, OrganizationName: "Alpha", ModelName: "gpt", TokenID: 1},
	}
	sortSelfUsageRows(rows)
	assert.Equal(t, 1, rows[0].OrganizationID)
	assert.Equal(t, "Alpha", rows[0].OrganizationName)
}

func TestGetSelfUsageReturnsVisibleModelsAndUsableTokens(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Ability{}))

	const actor = 707
	require.NoError(t, model.DB.Create(&model.User{Id: actor, Username: "u707", Group: "default"}).Error)
	require.NoError(t, model.DB.Create(&[]model.Ability{
		{Group: "default", Model: "gpt-4o", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "wan3.0-video", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "hidden-model", ChannelId: 1, Enabled: false},
		{Group: "acme-group", Model: "org-only-model", ChannelId: 1, Enabled: true},
	}).Error)
	require.NoError(t, model.DB.Create(&model.Organization{Id: 909, Name: "Acme", Slug: "acme", Group: "acme-group", OwnerUserId: 9099}).Error)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{
		OrganizationId: 909, UserId: actor, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive,
	}).Error)
	require.NoError(t, model.DB.Create(&[]model.Token{
		{Id: 1, UserId: actor, Name: "personal-key", Key: "sk-personal", ScopeType: model.TokenScopePersonal},
		{Id: 2, UserId: actor, Name: "org-public", Key: "sk-orgpub", ScopeType: model.TokenScopeOrganization, OrganizationId: 909, Visibility: model.TokenVisibilityPublic},
		{Id: 3, UserId: actor, Name: "org-mine", Key: "sk-orgmine", ScopeType: model.TokenScopeOrganization, OrganizationId: 909, Visibility: model.TokenVisibilityPrivate, ResponsibleUserId: actor},
		{Id: 4, UserId: 708, Name: "org-other", Key: "sk-orgother", ScopeType: model.TokenScopeOrganization, OrganizationId: 909, Visibility: model.TokenVisibilityPrivate, ResponsibleUserId: 708},
		{Id: 5, UserId: 709, Name: "foreign-org-key", Key: "sk-foreign", ScopeType: model.TokenScopeOrganization, OrganizationId: 910, Visibility: model.TokenVisibilityPublic},
		{Id: 6, UserId: 708, Name: "org-created-only", Key: "sk-orgcreated", ScopeType: model.TokenScopeOrganization, OrganizationId: 909, Visibility: model.TokenVisibilityPrivate, ResponsibleUserId: 708, CreatorUserId: actor},
	}).Error)
	require.NoError(t, model.DB.Create(&model.Log{
		UserId: actor, ActorUserId: actor, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: time.Now().Unix(), ModelName: "gpt-4o", TokenId: 55, TokenName: "retired-key",
		BillingAccountType: model.AccountContextTypeOrganization, OrganizationId: 909, OrganizationName: "Acme",
		RequestId: "retired-1", Quota: 1,
	}).Error)

	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: actor,
		StartTs:     time.Now().Add(-time.Hour).Unix(),
		EndTs:       time.Now().Add(time.Hour).Unix(),
		Page:        1,
		PageSize:    20,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"gpt-4o", "org-only-model", "wan3.0-video"}, got.FilterOptions.Models)
	assert.Equal(t, []dto.SelfUsageTokenOption{
		{Id: 3, Name: "org-mine", OrganizationId: 909, OrganizationName: "Acme"},
		{Id: 2, Name: "org-public", OrganizationId: 909, OrganizationName: "Acme"},
		{Id: 1, Name: "personal-key"},
		{Id: 55, Name: "retired-key", OrganizationId: 909, OrganizationName: "Acme"},
	}, got.FilterOptions.Tokens)
}

func TestGetSelfUsageFiltersByTokenId(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&[]model.Token{
		{Id: 11, UserId: 7, Name: "shared", Key: "sk-11", ScopeType: model.TokenScopePersonal},
		{Id: 12, UserId: 7, Name: "shared", Key: "sk-12", ScopeType: model.TokenScopePersonal},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 11, TokenName: "shared", BillingAccountType: "personal", RequestId: "t11", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 12, TokenName: "shared", BillingAccountType: "personal", RequestId: "t12", Quota: 20},
	}).Error)

	byId, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: ts - 3600, EndTs: ts + 3600, TokenId: 11, Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, byId.Rows.Total)
	assert.Equal(t, 10, byId.Totals.Quota)

	byName, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: ts - 3600, EndTs: ts + 3600, TokenName: "shared", Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, byName.Rows.Total)
	assert.Equal(t, 30, byName.Totals.Quota)
}

func TestGetSelfUsageClampsHugePage(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "p1", Quota: 10,
	}).Error)

	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 3600,
		EndTs:       ts + 3600,
		Page:        math.MaxInt,
		PageSize:    100,
	})
	require.NoError(t, err)
	assert.Empty(t, got.Rows.Items)
	assert.Equal(t, 1, got.Rows.Total)
}

func TestGetSelfUsageChartsAggregateFilteredRowsByDayAndModel(t *testing.T) {
	db := newSelfUsageTestDB(t)
	day1 := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local)
	day2 := day1.AddDate(0, 0, 1)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "wan3.0-video", Tags: "视频生成"}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day1.Unix(), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "a", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day1.Unix(), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "b", Quota: 20},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day1.Unix(), ModelName: "gpt-4o", BillingAccountType: "organization", OrganizationId: 9, RequestId: "c", Quota: 7},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day2.Unix(), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "d", Quota: 5},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day1.Unix(), ModelName: "wan3.0-video", BillingAccountType: "organization", OrganizationId: 9, RequestId: "e", Quota: 50},
	}).Error)
	require.NoError(t, db.Create(&model.Task{
		TaskID: "t1", UserId: 7, ActorUserId: 7, BillingAccountType: "personal",
		Status: model.TaskStatusSuccess, Quota: 40, SubmitTime: day2.Unix(),
		Properties: model.Properties{OriginModelName: "wan3.0-video"},
	}).Error)

	query := SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     day1.Unix() - 3600,
		EndTs:       day2.Unix() + 3600,
		Page:        1,
		PageSize:    20,
	}
	got, err := GetSelfUsage(query)
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03", ModelName: "gpt-4o", RequestCount: 3, Quota: 37},
		{Date: "2026-11-03", ModelName: "wan3.0-video", RequestCount: 1, Quota: 50},
		{Date: "2026-11-04", ModelName: "gpt-4o", RequestCount: 1, Quota: 5},
		{Date: "2026-11-04", ModelName: "wan3.0-video", RequestCount: 1, Quota: 40},
	}, got.Charts)
	assert.Equal(t, 132, got.Totals.Quota)

	chartQuota, chartRequests := 0, 0
	for _, point := range got.Charts {
		chartQuota += point.Quota
		chartRequests += point.RequestCount
	}
	assert.Equal(t, got.Totals.Quota, chartQuota)
	assert.Equal(t, got.Totals.RequestCount, chartRequests)

	paged, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: query.StartTs, EndTs: query.EndTs,
		Page: 2, PageSize: 1,
	})
	require.NoError(t, err)
	assert.Len(t, paged.Rows.Items, 1)
	assert.Equal(t, got.Charts, paged.Charts)

	organization, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: query.StartTs, EndTs: query.EndTs,
		BillingAccountType: "organization", Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03", ModelName: "gpt-4o", RequestCount: 1, Quota: 7},
		{Date: "2026-11-03", ModelName: "wan3.0-video", RequestCount: 1, Quota: 50},
	}, organization.Charts)

	video, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: query.StartTs, EndTs: query.EndTs,
		ModelName: "wan3.0-video", Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03", ModelName: "wan3.0-video", RequestCount: 1, Quota: 50},
		{Date: "2026-11-04", ModelName: "wan3.0-video", RequestCount: 1, Quota: 40},
	}, video.Charts)
}

func TestGetSelfUsageChartsUseHourlyBucketsForSingleDay(t *testing.T) {
	db := newSelfUsageTestDB(t)
	day := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	at := func(hour, minute int) int64 {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute).Unix()
	}
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(10, 5), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "h1", Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(10, 55), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "h2", Quota: 20},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 10), ModelName: "gpt-4o", BillingAccountType: "personal", RequestId: "h3", Quota: 30},
	}).Error)

	start := day.Unix()
	end := day.Add(24*time.Hour - time.Second).Unix()
	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: start, EndTs: end,
		ChartGranularity: SelfUsageGranularityHour,
		Page:             1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03 10:00", ModelName: "gpt-4o", RequestCount: 2, Quota: 30},
		{Date: "2026-11-03 11:00", ModelName: "gpt-4o", RequestCount: 1, Quota: 30},
	}, got.Charts)

	// The table keeps its day bucket even when the chart is hourly.
	require.Len(t, got.Rows.Items, 1)
	assert.Equal(t, "2026-11-03", got.Rows.Items[0].Date)
	assert.Equal(t, 60, got.Totals.Quota)

	// A multi-day range ignores the hourly request and stays daily.
	multi, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: start, EndTs: day.Add(48 * time.Hour).Unix(),
		ChartGranularity: SelfUsageGranularityHour,
		Page:             1, PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03", ModelName: "gpt-4o", RequestCount: 3, Quota: 60},
	}, multi.Charts)
}

func TestExportSelfUsageGroupsByDayAndHour(t *testing.T) {
	db := newSelfUsageTestDB(t)
	base := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "wan3.0-video", Tags: "视频生成"}).Error)
	at := func(hour, minute int) int64 {
		return base.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute).Unix()
	}
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(10, 5), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "h1", PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 10},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(10, 55), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "h2", PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 20},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 10), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "h3", PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 30},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 20), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", RequestId: "h4", PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 40},
		{UserId: 8, ActorUserId: 8, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 30), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "h5", Quota: 999},
	}).Error)
	require.NoError(t, db.Create(&model.Task{
		TaskID: "t1", UserId: 7, ActorUserId: 7, BillingAccountType: "personal",
		Status: model.TaskStatusSuccess, Quota: 50, SubmitTime: at(11, 20),
		Properties: model.Properties{OriginModelName: "wan3.0-video"},
	}).Error)

	query := SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     base.Unix(),
		EndTs:       base.Add(24*time.Hour - time.Second).Unix(),
	}
	day, err := ExportSelfUsage(query, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityDay, day.Granularity)
	assert.Equal(t, 3, day.Total)
	assert.False(t, day.Truncated)
	assert.Equal(t, []dto.SelfUsageRow{
		{Date: "2026-11-03", Type: "text", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "key", ModelName: "gpt-4o", RequestCount: 1, SuccessCount: 1, PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 40},
		{Date: "2026-11-03", Type: "text", BillingAccountType: "personal", TokenId: 1, TokenName: "key", ModelName: "gpt-4o", RequestCount: 3, SuccessCount: 3, PromptTokens: 300, CompletionTokens: 30, CacheTokens: 15, Quota: 60},
		{Date: "2026-11-03", Type: "video", BillingAccountType: "personal", ModelName: "wan3.0-video", RequestCount: 1, SuccessCount: 1, Quota: 50},
	}, day.Rows)

	hour, err := ExportSelfUsage(query, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityHour, hour.Granularity)
	assert.Equal(t, 4, hour.Total)
	assert.Equal(t, []dto.SelfUsageRow{
		{Date: "2026-11-03 11:00", Type: "text", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "key", ModelName: "gpt-4o", RequestCount: 1, SuccessCount: 1, PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 40},
		{Date: "2026-11-03 11:00", Type: "text", BillingAccountType: "personal", TokenId: 1, TokenName: "key", ModelName: "gpt-4o", RequestCount: 1, SuccessCount: 1, PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 30},
		{Date: "2026-11-03 11:00", Type: "video", BillingAccountType: "personal", ModelName: "wan3.0-video", RequestCount: 1, SuccessCount: 1, Quota: 50},
		{Date: "2026-11-03 10:00", Type: "text", BillingAccountType: "personal", TokenId: 1, TokenName: "key", ModelName: "gpt-4o", RequestCount: 2, SuccessCount: 2, PromptTokens: 200, CompletionTokens: 20, CacheTokens: 10, Quota: 30},
	}, hour.Rows)

	filtered, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7, StartTs: query.StartTs, EndTs: query.EndTs, ModelName: "gpt-4o",
	}, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, 3, filtered.Total)
	assert.Len(t, filtered.Rows, 3)
}

func TestGetSelfUsageFilterOptionsIncludeRetiredModelsFromRows(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Ability{}))
	const actor = 717
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, model.DB.Create(&model.User{
		Id: actor, Username: "u717", AffCode: "u717retired", Group: "default",
	}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group: "default", Model: "gpt-4o", ChannelId: 1, Enabled: true,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Log{
		UserId: actor, ActorUserId: actor, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: ts, ModelName: "retired-model", BillingAccountType: "personal", RequestId: "retired-1", Quota: 10,
	}).Error)

	got, err := GetSelfUsage(SelfUsageQuery{
		ActorUserId: actor,
		StartTs:     ts - 3600,
		EndTs:       ts + 3600,
		Page:        1,
		PageSize:    20,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"gpt-4o", "retired-model"}, got.FilterOptions.Models)
}
