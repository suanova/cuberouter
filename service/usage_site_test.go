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
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSiteUsage(t *testing.T) int64 {
	t.Helper()
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]model.User{
		{Id: 101, Username: "alice", DisplayName: "Alice Chen", AffCode: "alice-site", Group: "default", Status: common.UserStatusEnabled, Role: common.RoleCommonUser},
		{Id: 102, Username: "bob", AffCode: "bob-site", Group: "default", Status: common.UserStatusEnabled, Role: common.RoleCommonUser},
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "gpt-4o", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "claude", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "wan3.0-video", ChannelId: 1, Enabled: true},
		{Group: "acme-group", Model: "org-only-model", ChannelId: 1, Enabled: true},
	}).Error)
	require.NoError(t, db.Create(&[]model.Model{
		{ModelName: "gpt-4o", Tags: "工具"},
		{ModelName: "claude", Tags: "工具"},
		{ModelName: "wan3.0-video", Tags: "视频生成"},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "alice-key", BillingAccountType: "personal", RequestId: "s1", PromptTokens: 100, CompletionTokens: 20, CacheTokens: 10, Quota: 100},
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "alice-key", BillingAccountType: "personal", RequestId: "s2", PromptTokens: 50, CompletionTokens: 10, CacheTokens: 5, Quota: 50},
		{UserId: 102, ActorUserId: 102, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "claude", TokenId: 2, TokenName: "bob-key", BillingAccountType: "personal", RequestId: "s3", PromptTokens: 70, CompletionTokens: 7, Quota: 70},
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 3, TokenName: "team-key", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", RequestId: "s4", PromptTokens: 30, CompletionTokens: 3, Quota: 30},
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "alice-key", BillingAccountType: "personal", RequestId: "s5", Quota: 5},
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeRefund, UsageSource: model.LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "alice-key", BillingAccountType: "personal", RequestId: "s6", Quota: 5},
	}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{TaskID: "t1", UserId: 101, ActorUserId: 101, BillingAccountType: "personal", TokenId: 1, TokenName: "alice-key", Status: model.TaskStatusSuccess, Quota: 40, DiscountRatio: 0.8, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "t2", UserId: 102, ActorUserId: 102, BillingAccountType: "personal", TokenId: 2, TokenName: "bob-key", Status: model.TaskStatusFailure, Quota: 20, DiscountRatio: 0.8, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
	}).Error)
	require.NoError(t, db.Create(&model.Midjourney{
		UserId: 102, ActorUserId: 102, BillingAccountType: "personal", Action: "IMAGINE", Status: "SUCCESS", Quota: 80, DiscountRatio: 0.5, SubmitTime: ts * 1000,
	}).Error)
	return ts
}

func TestGetSiteUsageMatchesUnionOfSelfUsage(t *testing.T) {
	ts := seedSiteUsage(t)
	start, end := ts-3600, ts+3600

	site, err := GetSiteUsage(SiteUsageQuery{
		StartTs:  start,
		EndTs:    end,
		Page:     1,
		PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, 6, site.Rows.Total)
	assert.Equal(t, 7, site.Totals.RequestCount)
	assert.Equal(t, 6, site.Totals.SuccessCount)
	assert.Equal(t, 1, site.Totals.FailureCount)
	assert.Equal(t, site.Totals.RequestCount, site.Totals.SuccessCount+site.Totals.FailureCount)
	assert.Equal(t, 250, site.Totals.PromptTokens)
	assert.Equal(t, 40, site.Totals.CompletionTokens)
	assert.Equal(t, 15, site.Totals.CacheTokens)
	// The failed task retains quota 20 in its row, but actual cost counts
	// terminal SUCCESS tasks only.
	assert.Equal(t, 370, site.Totals.Quota)
	chartQuota, chartRequests := 0, 0
	for _, point := range site.Charts {
		chartQuota += point.Quota
		chartRequests += point.RequestCount
	}
	assert.Equal(t, site.Totals.Quota, chartQuota)
	assert.Equal(t, site.Totals.RequestCount, chartRequests)

	byRow := make(map[string]dto.SelfUsageRow, len(site.Rows.Items))
	for _, row := range site.Rows.Items {
		assert.Equal(t, row.RequestCount, row.SuccessCount+row.FailureCount, row.ModelName)
		byRow[row.ModelName+"|"+row.TokenName] = row
	}
	aliceVideo := byRow["wan3.0-video|alice-key"]
	assert.Equal(t, 1, aliceVideo.RequestCount)
	assert.Equal(t, 1, aliceVideo.SuccessCount)
	assert.Equal(t, 40, aliceVideo.Quota)
	assert.InDelta(t, 50.0, aliceVideo.OriginalQuota, 1e-9)
	assert.InDelta(t, 0.8, aliceVideo.DiscountRate, 1e-9)
	bobVideo := byRow["wan3.0-video|bob-key"]
	assert.Equal(t, 1, bobVideo.RequestCount)
	assert.Equal(t, 1, bobVideo.FailureCount)
	assert.Zero(t, bobVideo.Quota)
	assert.Zero(t, bobVideo.OriginalQuota)
	assert.Zero(t, bobVideo.DiscountRate)
	imagine := byRow["mj_imagine|"]
	assert.Equal(t, 1, imagine.RequestCount)
	assert.Equal(t, 1, imagine.SuccessCount)
	assert.Equal(t, 80, imagine.Quota)
	assert.InDelta(t, 160.0, imagine.OriginalQuota, 1e-9)
	assert.InDelta(t, 0.5, imagine.DiscountRate, 1e-9)
	aliceText := byRow["gpt-4o|alice-key"]
	assert.Equal(t, 2, aliceText.RequestCount)
	assert.Equal(t, 2, aliceText.SuccessCount)
	assert.Equal(t, 0, aliceText.FailureCount)
	assert.Equal(t, 150, aliceText.Quota)
	assert.InDelta(t, 150.0, aliceText.OriginalQuota, 1e-9)
	assert.InDelta(t, 1.0, aliceText.DiscountRate, 1e-9)

	userNames := map[int]string{}
	for _, row := range site.Rows.Items {
		if row.UserId > 0 {
			userNames[row.UserId] = row.UserName
		}
	}
	assert.Equal(t, "Alice Chen", userNames[101])
	assert.Equal(t, "bob", userNames[102])

	var union dtoSelfUsageTotalsView
	for _, actor := range []int{101, 102} {
		self, err := GetSelfUsage(SelfUsageQuery{
			ActorUserId: actor,
			StartTs:     start,
			EndTs:       end,
			Page:        1,
			PageSize:    20,
		})
		require.NoError(t, err)
		union.RequestCount += self.Totals.RequestCount
		union.SuccessCount += self.Totals.SuccessCount
		union.FailureCount += self.Totals.FailureCount
		union.PromptTokens += self.Totals.PromptTokens
		union.CompletionTokens += self.Totals.CompletionTokens
		union.CacheTokens += self.Totals.CacheTokens
		union.Quota += self.Totals.Quota
	}
	assert.Equal(t, dtoSelfUsageTotalsView{
		RequestCount:     site.Totals.RequestCount,
		SuccessCount:     site.Totals.SuccessCount,
		FailureCount:     site.Totals.FailureCount,
		PromptTokens:     site.Totals.PromptTokens,
		CompletionTokens: site.Totals.CompletionTokens,
		CacheTokens:      site.Totals.CacheTokens,
		Quota:            site.Totals.Quota,
	}, union)
}

type dtoSelfUsageTotalsView struct {
	RequestCount     int
	SuccessCount     int
	FailureCount     int
	PromptTokens     int
	CompletionTokens int
	CacheTokens      int
	Quota            int
}

func TestGetSiteUsageFilterOptionsUnionCatalogAndRows(t *testing.T) {
	ts := seedSiteUsage(t)

	data, err := GetSiteUsage(SiteUsageQuery{
		StartTs:  ts - 3600,
		EndTs:    ts + 3600,
		Page:     1,
		PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"claude", "gpt-4o", "mj_imagine", "org-only-model", "wan3.0-video"}, data.FilterOptions.Models)
	assert.Equal(t, []dto.SiteUsageUserOption{
		{Id: 101, Name: "Alice Chen"},
		{Id: 102, Name: "bob"},
	}, data.FilterOptions.Users)
	assert.Equal(t, []dto.SelfUsageTokenOption{
		{Id: 1, Name: "alice-key"},
		{Id: 2, Name: "bob-key"},
		{Id: 3, Name: "team-key", OrganizationId: 9, OrganizationName: "Acme"},
	}, data.FilterOptions.Tokens)
	assert.Equal(t, []dto.SiteUsageOrganizationOption{
		{Id: 9, Name: "Acme"},
	}, data.FilterOptions.Organizations)
}

func TestGetSiteUsageFiltersByActorModelBillingAndOrganization(t *testing.T) {
	ts := seedSiteUsage(t)
	base := SiteUsageQuery{StartTs: ts - 3600, EndTs: ts + 3600, Page: 1, PageSize: 20}

	byUser := base
	byUser.UserId = 102
	data, err := GetSiteUsage(byUser)
	require.NoError(t, err)
	assert.Equal(t, 3, data.Rows.Total)
	assert.Equal(t, 3, data.Totals.RequestCount)
	assert.Equal(t, 2, data.Totals.SuccessCount)
	assert.Equal(t, 1, data.Totals.FailureCount)
	assert.Equal(t, 150, data.Totals.Quota)
	// Filter options describe the whole date range, not the active selection:
	// an admin must be able to switch directly from one user/key/org to another.
	assert.Contains(t, data.FilterOptions.Users, dto.SiteUsageUserOption{Id: 101, Name: "Alice Chen"})
	assert.Contains(t, data.FilterOptions.Tokens, dto.SelfUsageTokenOption{Id: 1, Name: "alice-key"})
	assert.Contains(t, data.FilterOptions.Organizations, dto.SiteUsageOrganizationOption{Id: 9, Name: "Acme"})

	byBilling := base
	byBilling.BillingAccountType = "organization"
	data, err = GetSiteUsage(byBilling)
	require.NoError(t, err)
	assert.Equal(t, 1, data.Rows.Total)
	assert.Equal(t, 30, data.Totals.Quota)
	assert.Contains(t, data.FilterOptions.Users, dto.SiteUsageUserOption{Id: 102, Name: "bob"})

	byOrganization := base
	byOrganization.OrganizationID = 9
	data, err = GetSiteUsage(byOrganization)
	require.NoError(t, err)
	assert.Equal(t, 1, data.Rows.Total)
	assert.Equal(t, 30, data.Totals.Quota)
	assert.Contains(t, data.FilterOptions.Tokens, dto.SelfUsageTokenOption{Id: 2, Name: "bob-key"})

	byToken := base
	byToken.TokenId = 2
	data, err = GetSiteUsage(byToken)
	require.NoError(t, err)
	assert.Equal(t, 2, data.Rows.Total)
	assert.Equal(t, 70, data.Totals.Quota)
	assert.Contains(t, data.FilterOptions.Tokens, dto.SelfUsageTokenOption{Id: 1, Name: "alice-key"})

	for _, modelName := range []string{"gpt-4o", "GPT"} {
		byModel := base
		byModel.ModelName = modelName
		data, err = GetSiteUsage(byModel)
		require.NoError(t, err)
		assert.Equal(t, 2, data.Rows.Total, modelName)
		assert.Equal(t, 3, data.Totals.RequestCount, modelName)
		assert.Equal(t, 180, data.Totals.Quota, modelName)
	}
}

func TestGetSiteUsageChartsAggregateFilteredRows(t *testing.T) {
	ts := seedSiteUsage(t)

	data, err := GetSiteUsage(SiteUsageQuery{
		StartTs:  ts - 3600,
		EndTs:    ts + 3600,
		Page:     1,
		PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03", ModelName: "claude", RequestCount: 1, Quota: 70},
		{Date: "2026-11-03", ModelName: "gpt-4o", RequestCount: 3, Quota: 180},
		{Date: "2026-11-03", ModelName: "mj_imagine", RequestCount: 1, Quota: 80},
		{Date: "2026-11-03", ModelName: "wan3.0-video", RequestCount: 2, Quota: 40},
	}, data.Charts)
	chartQuota, chartRequests := 0, 0
	for _, point := range data.Charts {
		chartQuota += point.Quota
		chartRequests += point.RequestCount
	}
	assert.Equal(t, data.Totals.Quota, chartQuota)
	assert.Equal(t, data.Totals.RequestCount, chartRequests)
}

func TestGetSiteUsagePaginationCoversAllRows(t *testing.T) {
	ts := seedSiteUsage(t)

	data, err := GetSiteUsage(SiteUsageQuery{
		StartTs:  ts - 3600,
		EndTs:    ts + 3600,
		Page:     1,
		PageSize: 1,
	})
	require.NoError(t, err)
	assert.Len(t, data.Rows.Items, 1)
	assert.Equal(t, 6, data.Rows.Total)
	assert.Equal(t, 370, data.Totals.Quota)
}

func TestGetSiteUsageHourlyChartMatchesTotalsForSingleDay(t *testing.T) {
	seedSiteUsage(t)
	dayStart := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local).Unix()

	data, err := GetSiteUsage(SiteUsageQuery{
		StartTs:          dayStart,
		EndTs:            dayStart + 86400 - 1,
		ChartGranularity: SelfUsageGranularityHour,
		Page:             1,
		PageSize:         20,
	})
	require.NoError(t, err)
	assert.Equal(t, 6, data.Rows.Total)
	assert.Equal(t, 7, data.Totals.RequestCount)
	assert.Equal(t, 6, data.Totals.SuccessCount)
	assert.Equal(t, 1, data.Totals.FailureCount)
	assert.Equal(t, data.Totals.RequestCount, data.Totals.SuccessCount+data.Totals.FailureCount)
	assert.Equal(t, 370, data.Totals.Quota)
	assert.Equal(t, []dto.SelfUsageChartPoint{
		{Date: "2026-11-03 10:00", ModelName: "claude", RequestCount: 1, Quota: 70},
		{Date: "2026-11-03 10:00", ModelName: "gpt-4o", RequestCount: 3, Quota: 180},
		{Date: "2026-11-03 10:00", ModelName: "mj_imagine", RequestCount: 1, Quota: 80},
		{Date: "2026-11-03 10:00", ModelName: "wan3.0-video", RequestCount: 2, Quota: 40},
	}, data.Charts)
	chartQuota, chartRequests := 0, 0
	for _, point := range data.Charts {
		chartQuota += point.Quota
		chartRequests += point.RequestCount
	}
	assert.Equal(t, data.Totals.Quota, chartQuota)
	assert.Equal(t, data.Totals.RequestCount, chartRequests)
	for _, row := range data.Rows.Items {
		assert.Equal(t, "2026-11-03", row.Date)
	}
}

func TestExportSiteUsageGroupsByDayAndHourWithUserNames(t *testing.T) {
	db := newSelfUsageTestDB(t)
	base := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local)
	at := func(hour, minute int) int64 {
		return base.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute).Unix()
	}
	require.NoError(t, db.Create(&[]model.User{
		{Id: 101, Username: "alice", DisplayName: "Alice Chen", AffCode: "alice-site-export", Group: "default"},
		{Id: 102, Username: "bob", AffCode: "bob-site-export", Group: "default"},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(10, 5), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "e1", Quota: 10},
		{UserId: 102, ActorUserId: 102, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 10), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "e2", Quota: 20},
		{UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: at(11, 20), ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "organization", OrganizationId: 9, OrganizationName: "Acme", RequestId: "e3", Quota: 30},
	}).Error)
	require.NoError(t, db.Create(&model.Task{
		TaskID: "e-task", UserId: 102, ActorUserId: 102, BillingAccountType: "personal", TokenId: 1, TokenName: "key",
		Status: model.TaskStatusSuccess, Quota: 40, DiscountRatio: 0.8, SubmitTime: at(11, 20), Properties: model.Properties{OriginModelName: "wan3.0-video"},
	}).Error)

	query := SiteUsageQuery{
		StartTs: base.Unix(),
		EndTs:   base.Add(24*time.Hour - time.Second).Unix(),
	}
	day, err := ExportSiteUsage(query, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityDay, day.Granularity)
	assert.Equal(t, 4, day.Total)
	assert.Equal(t, 4, day.Exported)
	assert.False(t, day.Truncated)
	dayQuota := map[string]float64{}
	dayOriginal := map[string]float64{}
	dayRequests := map[string]dto.SelfUsageExportItem{}
	for _, item := range day.Items {
		assert.Equal(t, "2026-11-03", item.Date)
		key := item.UserName + "|" + item.ModelName + "|" + item.BillingAccountType
		dayQuota[key] += item.Quota
		dayOriginal[key] += item.OriginalQuota
		if item.Type == usageItemRequest {
			dayRequests[key] = item
		}
	}
	assert.InDelta(t, 10.0, dayQuota["Alice Chen|gpt-4o|personal"], 1e-6)
	assert.InDelta(t, 10.0, dayOriginal["Alice Chen|gpt-4o|personal"], 1e-6)
	assert.InDelta(t, 20.0, dayQuota["bob|gpt-4o|personal"], 1e-6)
	assert.InDelta(t, 30.0, dayQuota["Alice Chen|gpt-4o|organization"], 1e-6)
	videoItem := dayRequests["bob|wan3.0-video|personal"]
	assert.Equal(t, 1, videoItem.RequestCount)
	assert.Equal(t, 1, videoItem.SuccessCount)
	assert.InDelta(t, 40.0, videoItem.Quota, 1e-6)
	assert.InDelta(t, 50.0, videoItem.OriginalQuota, 1e-6)
	_, textHasRequestRow := dayRequests["Alice Chen|gpt-4o|personal"]
	assert.False(t, textHasRequestRow)
	for _, item := range day.Items {
		if item.ModelName == "gpt-4o" && item.BillingAccountType == "organization" {
			assert.Equal(t, "Acme", item.OrganizationName)
		}
	}

	hour, err := ExportSiteUsage(query, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityHour, hour.Granularity)
	assert.Equal(t, 4, hour.Total)
	assert.Equal(t, 4, hour.Exported)
	hourDates := make(map[string]string, len(hour.Items))
	for _, item := range hour.Items {
		hourDates[item.UserName+"|"+item.ModelName+"|"+item.BillingAccountType] = item.Date
	}
	assert.Equal(t, "2026-11-03 10:00", hourDates["Alice Chen|gpt-4o|personal"])
	assert.Equal(t, "2026-11-03 11:00", hourDates["bob|gpt-4o|personal"])
	assert.Equal(t, "2026-11-03 11:00", hourDates["Alice Chen|gpt-4o|organization"])
	assert.Equal(t, "2026-11-03 11:00", hourDates["bob|wan3.0-video|personal"])
}
