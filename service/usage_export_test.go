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
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sumExportItemQuotas(items []dto.SelfUsageExportItem) (original, quota float64) {
	for _, item := range items {
		original += item.OriginalQuota
		quota += item.Quota
	}
	return original, quota
}

func exportItemsByType(t *testing.T, items []dto.SelfUsageExportItem) map[string]dto.SelfUsageExportItem {
	t.Helper()
	byType := make(map[string]dto.SelfUsageExportItem, len(items))
	for _, item := range items {
		_, exists := byType[item.Type]
		require.False(t, exists, "duplicate item type %s", item.Type)
		byType[item.Type] = item
	}
	return byType
}

func TestExportSelfUsageItemsSplitTokenRowsByTypeAndReconcileTotals(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
		RequestId: "r1", PromptTokens: 1000, CompletionTokens: 200, CacheTokens: 400,
		Quota: 770, DiscountRatio: 0.7,
		Other: `{"model_ratio":1,"completion_ratio":5,"cache_ratio":0.1}`,
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityDay, data.Granularity)
	assert.Equal(t, 1, data.Total)
	assert.Equal(t, 1, data.Exported)
	assert.False(t, data.Truncated)
	require.Len(t, data.Items, 3)
	byType := exportItemsByType(t, data.Items)
	assert.Equal(t, 600.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 400.0, byType[usageItemCacheRead].Quantity)
	assert.Equal(t, 200.0, byType[usageItemOutputToken].Quantity)
	for _, item := range data.Items {
		assert.NotEqual(t, usageItemRequest, item.Type)
		assert.Zero(t, item.RequestCount)
		assert.Zero(t, item.SuccessCount)
		assert.Zero(t, item.FailureCount)
		assert.Equal(t, "2026-11-03", item.Date)
		assert.InDelta(t, item.OriginalQuota*0.7, item.Quota, 1e-6)
	}
	original, quota := sumExportItemQuotas(data.Items)
	assert.InDelta(t, 1100.0, original, 1e-6)
	assert.InDelta(t, 770.0, quota, 1e-6)
}

func TestExportSelfUsageRequestRowForVideoTasksAndAllFailures(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&[]model.Model{
		{ModelName: "wan3.0-video", Tags: "视频生成"},
		{ModelName: "wan-fail", Tags: "视频生成"},
	}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{
			TaskID: "ok", UserId: 7, ActorUserId: 7, BillingAccountType: "personal",
			TokenId: 1, TokenName: "key", Status: model.TaskStatusSuccess, Quota: 50, DiscountRatio: 0.8,
			SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"},
		},
		{
			TaskID: "fail", UserId: 7, ActorUserId: 7, BillingAccountType: "personal",
			TokenId: 1, TokenName: "key", Status: model.TaskStatusFailure, Quota: 0, DiscountRatio: 0.8,
			SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"},
		},
		{
			TaskID: "fail-only", UserId: 7, ActorUserId: 7, BillingAccountType: "personal",
			TokenId: 1, TokenName: "key", Status: model.TaskStatusFailure, Quota: 0, DiscountRatio: 0.8,
			SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan-fail"},
		},
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeUsageFailure, UsageSource: model.LogUsageSourceText,
		Outcome: model.UsageOutcomeFailed, CreatedAt: ts, ModelName: "wan3.0-video",
		TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "submit-fail",
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, 2, data.Total)
	assert.Equal(t, 2, data.Exported)
	require.Len(t, data.Items, 2)
	byModel := map[string]dto.SelfUsageExportItem{}
	for _, item := range data.Items {
		assert.Equal(t, usageItemRequest, item.Type)
		byModel[item.ModelName] = item
	}
	video := byModel["wan3.0-video"]
	assert.Equal(t, 3, video.RequestCount)
	assert.Equal(t, 1, video.SuccessCount)
	assert.Equal(t, 2, video.FailureCount)
	assert.Equal(t, 1.0, video.Quantity)
	assert.InDelta(t, 62.5, video.OriginalQuota, 1e-9)
	assert.InDelta(t, 50.0, video.Quota, 1e-9)

	allFailed := byModel["wan-fail"]
	assert.Equal(t, 1, allFailed.RequestCount)
	assert.Equal(t, 0, allFailed.SuccessCount)
	assert.Equal(t, 1, allFailed.FailureCount)
	assert.Equal(t, 0.0, allFailed.Quantity)
	assert.Zero(t, allFailed.OriginalQuota)
	assert.Zero(t, allFailed.Quota)
}

func TestExportSelfUsagePerCallModelPriceEmitsRequestRow(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "image-call", Tags: "图像"}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: ts, ModelName: "image-call", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
		RequestId: "p1", PromptTokens: 120, Quota: 20000, DiscountRatio: 1,
		Other: `{"model_price":0.04}`,
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	require.Len(t, data.Items, 1)
	item := data.Items[0]
	assert.Equal(t, usageItemRequest, item.Type)
	assert.Equal(t, 1, item.RequestCount)
	assert.Equal(t, 1, item.SuccessCount)
	assert.Zero(t, item.FailureCount)
	assert.Equal(t, 1.0, item.Quantity)
	assert.InDelta(t, 20000.0, item.OriginalQuota, 1e-9)
	assert.InDelta(t, 20000.0, item.Quota, 1e-9)
}

func TestExportSelfUsageSettleFailedLogEmitsNoTokenRows(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
			RequestId: "billable", PromptTokens: 100, CompletionTokens: 10, Quota: 100, DiscountRatio: 1,
		},
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			Outcome: model.UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "key",
			BillingAccountType: "personal", RequestId: "settle", PromptTokens: 50, CompletionTokens: 5,
			Quota: 70, DiscountRatio: 1, Other: `{"settle_failed":true}`,
		},
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	byType := exportItemsByType(t, data.Items)
	require.Len(t, byType, 2)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 10.0, byType[usageItemOutputToken].Quantity)
	original, quota := sumExportItemQuotas(data.Items)
	assert.InDelta(t, 100.0, original, 1e-9)
	assert.InDelta(t, 100.0, quota, 1e-9)
}

func TestExportSiteUsageHourlyItemsUseHourBucketAndSiteUser(t *testing.T) {
	db := newSelfUsageTestDB(t)
	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local)
	require.NoError(t, db.Create(&[]model.User{
		{Id: 101, Username: "alice", DisplayName: "Alice Chen", AffCode: "alice-site"},
		{Id: 102, Username: "bob", AffCode: "bob-site"},
	}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId: 101, ActorUserId: 101, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			CreatedAt: base.Add(5 * time.Minute).Unix(), ModelName: "gpt-4o", TokenId: 1, TokenName: "alice-key",
			BillingAccountType: "personal", RequestId: "s1", PromptTokens: 100, CompletionTokens: 10, Quota: 10,
		},
		{
			UserId: 102, ActorUserId: 102, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			CreatedAt: base.Add(time.Hour + 10*time.Minute).Unix(), ModelName: "gpt-4o", TokenId: 2, TokenName: "bob-key",
			BillingAccountType: "personal", RequestId: "s2", PromptTokens: 200, CompletionTokens: 20, Quota: 20,
		},
	}).Error)

	data, err := ExportSiteUsage(SiteUsageQuery{
		StartTs: base.Unix() - 3600,
		EndTs:   base.Unix() + 12*3600,
	}, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, 2, data.Total)
	assert.Equal(t, 2, data.Exported)
	require.Len(t, data.Items, 4)
	byUserDate := map[string]dto.SelfUsageExportItem{}
	for _, item := range data.Items {
		byUserDate[item.UserName+"|"+item.Date+"|"+item.Type] = item
	}
	aliceInput := byUserDate["Alice Chen|2026-11-03 10:00|"+usageItemInputToken]
	assert.Equal(t, 101, aliceInput.UserId)
	assert.Equal(t, 100.0, aliceInput.Quantity)
	bobInput := byUserDate["bob|2026-11-03 11:00|"+usageItemInputToken]
	assert.Equal(t, 102, bobInput.UserId)
	assert.Equal(t, 200.0, bobInput.Quantity)

	filtered, err := ExportSiteUsage(SiteUsageQuery{
		UserId:  101,
		StartTs: base.Unix() - 3600,
		EndTs:   base.Unix() + 12*3600,
	}, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, 1, filtered.Total)
	assert.Equal(t, 1, filtered.Exported)
	require.Len(t, filtered.Items, 2)
	for _, item := range filtered.Items {
		assert.Equal(t, 101, item.UserId)
	}
}

func TestExportOrganizationUsageReconcilesRefundAndFee(t *testing.T) {
	setupServiceTestDB(t)
	ts := seedOrganizationUsage(t)

	table, err := GetOrganizationUsage(OrganizationUsageQuery{
		OperatorUserId: 101,
		OrganizationId: 9,
		AccessMode:     OrganizationAccessModeManagement,
		StartTs:        ts - 3600,
		EndTs:          ts + 3*3600,
		Page:           1,
		PageSize:       20,
	})
	require.NoError(t, err)
	tableOriginal := 0.0
	for _, row := range table.Rows.Items {
		tableOriginal += row.OriginalQuota
	}

	data, err := ExportOrganizationUsage(OrganizationUsageQuery{
		OperatorUserId: 101,
		OrganizationId: 9,
		AccessMode:     OrganizationAccessModeManagement,
		StartTs:        ts - 3600,
		EndTs:          ts + 3*3600,
	}, SelfUsageGranularityHour)
	require.NoError(t, err)
	assert.Equal(t, SelfUsageGranularityHour, data.Granularity)
	assert.Equal(t, 6, data.Total)
	assert.Equal(t, 6, data.Exported)
	original, quota := sumExportItemQuotas(data.Items)
	assert.InDelta(t, tableOriginal, original, 1e-6)
	assert.InDelta(t, float64(table.Totals.Quota), quota, 1e-6)
	for _, item := range data.Items {
		if item.Type == usageItemRequest {
			assert.Contains(t, []string{"wan3.0-video", "mj_imagine"}, item.ModelName)
			assert.Equal(t, item.RequestCount, item.SuccessCount+item.FailureCount)
		} else {
			assert.NotEqual(t, "wan3.0-video", item.ModelName)
		}
	}
	foundFee := false
	for _, item := range data.Items {
		if item.Type == usageItemFee && item.ModelName == "gpt-4o" && item.ResponsibleName == "Alice Chen" && item.Date == "2026-11-03 11:00" {
			foundFee = true
			assert.Equal(t, 20.0, item.Quota)
		}
	}
	assert.True(t, foundFee)
}

func TestUsageExportItemOrder(t *testing.T) {
	db := newSelfUsageTestDB(t)
	day1 := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local).Unix()
	day2 := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-4o", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day2, ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "d2", PromptTokens: 10, CompletionTokens: 2, Quota: 12},
		{UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: day1, ModelName: "gpt-4o", TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "d1", PromptTokens: 100, CompletionTokens: 20, CacheTokens: 5, Quota: 120, Other: `{"model_ratio":1,"completion_ratio":5,"cache_ratio":0.2}`},
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     day1 - 60,
		EndTs:       day2 + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	require.NotEmpty(t, data.Items)
	assert.LessOrEqual(t, data.Items[0].Date, data.Items[len(data.Items)-1].Date)
	assert.Equal(t, "2026-11-02", data.Items[0].Date)
	typeOrder := map[string]int{}
	for i, typ := range []string{
		usageItemRequest, usageItemInputToken, usageItemCacheRead,
		usageItemCacheCreation5m, usageItemCacheCreation1h, usageItemCacheCreation,
		usageItemOutputToken, usageItemImageInput, usageItemImageOutput,
		usageItemAudioInput, usageItemAudioOutput, usageItemFee, usageItemOther,
	} {
		typeOrder[typ] = i
	}
	for i := 1; i < len(data.Items); i++ {
		prev, cur := data.Items[i-1], data.Items[i]
		if prev.Date != cur.Date || prev.ModelName != cur.ModelName || prev.TokenId != cur.TokenId {
			continue
		}
		assert.LessOrEqual(t, typeOrder[prev.Type], typeOrder[cur.Type])
	}
}

func TestExportSelfUsageFailureOnlyVideoSubmissionEmitsRequestRow(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "wan3.0-video", Tags: "视频生成"}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeUsageFailure, UsageSource: model.LogUsageSourceText,
		Outcome: model.UsageOutcomeFailed, CreatedAt: ts, ModelName: "wan3.0-video",
		TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "submit-fail",
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, 1, data.Total)
	assert.Equal(t, 1, data.Exported)
	require.Len(t, data.Items, 1)
	item := data.Items[0]
	assert.Equal(t, usageItemRequest, item.Type)
	assert.Equal(t, "wan3.0-video", item.ModelName)
	assert.Equal(t, 1, item.RequestCount)
	assert.Equal(t, 0, item.SuccessCount)
	assert.Equal(t, 1, item.FailureCount)
	assert.Zero(t, item.Quantity)
	assert.Zero(t, item.OriginalQuota)
	assert.Zero(t, item.Quota)
}

func TestExportSelfUsageSeparatesTokenPricedAndPerCallGroups(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "hybrid", Tags: "工具"}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			CreatedAt: ts, ModelName: "hybrid", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
			RequestId: "token", PromptTokens: 100, CompletionTokens: 50, Quota: 200, DiscountRatio: 1,
			Other: `{"model_ratio":1,"completion_ratio":2}`,
		},
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			CreatedAt: ts, ModelName: "hybrid", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
			RequestId: "call", PromptTokens: 120, Quota: 300, DiscountRatio: 1,
			Other: `{"model_price":0.04}`,
		},
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	assert.Equal(t, 1, data.Total)
	assert.Equal(t, 1, data.Exported)
	byType := exportItemsByType(t, data.Items)
	require.Len(t, byType, 3)
	requestItem, hasRequest := byType[usageItemRequest]
	require.True(t, hasRequest)
	assert.Equal(t, 1, requestItem.RequestCount)
	assert.Equal(t, 1, requestItem.SuccessCount)
	assert.Zero(t, requestItem.FailureCount)
	assert.Equal(t, 1.0, requestItem.Quantity)
	assert.InDelta(t, 300.0, requestItem.OriginalQuota, 1e-6)
	assert.InDelta(t, 300.0, requestItem.Quota, 1e-6)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 50.0, byType[usageItemOutputToken].Quantity)
	assert.InDelta(t, 100.0, byType[usageItemInputToken].OriginalQuota, 1e-6)
	assert.InDelta(t, 100.0, byType[usageItemOutputToken].OriginalQuota, 1e-6)
	assert.InDelta(t, 100.0, byType[usageItemInputToken].Quota, 1e-6)
	assert.InDelta(t, 100.0, byType[usageItemOutputToken].Quota, 1e-6)
	original, quota := sumExportItemQuotas(data.Items)
	assert.InDelta(t, 500.0, original, 1e-6)
	assert.InDelta(t, 500.0, quota, 1e-6)
}

func TestExportSelfUsageFailureOnlyPerCallTextModelsEmitRequestRows(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Vendor{}))
	ratio_setting.InitRatioSettings()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "channel-key",
		Status: common.ChannelStatusEnabled, Name: "channel",
	}).Error)
	require.NoError(t, db.Create(&[]model.Model{
		{ModelName: "gpt-4-gizmo-text", Tags: "", Status: 1, NameRule: model.NameRuleExact},
		{ModelName: "gpt-4-gizmo-vector", Tags: "向量", Status: 1, NameRule: model.NameRuleExact},
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "gpt-4-gizmo-text", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "gpt-4-gizmo-vector", ChannelId: 1, Enabled: true},
	}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeUsageFailure, UsageSource: model.LogUsageSourceText,
			Outcome: model.UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4-gizmo-text",
			TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "fail-text",
		},
		{
			UserId: 7, ActorUserId: 7, Type: model.LogTypeUsageFailure, UsageSource: model.LogUsageSourceText,
			Outcome: model.UsageOutcomeFailed, CreatedAt: ts, ModelName: "gpt-4-gizmo-vector",
			TokenId: 1, TokenName: "key", BillingAccountType: "personal", RequestId: "fail-vector",
		},
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	require.Len(t, data.Items, 2)
	byModel := map[string]dto.SelfUsageExportItem{}
	for _, item := range data.Items {
		assert.Equal(t, usageItemRequest, item.Type)
		assert.Equal(t, 1, item.RequestCount)
		assert.Zero(t, item.SuccessCount)
		assert.Equal(t, 1, item.FailureCount)
		byModel[item.ModelName] = item
	}
	require.Contains(t, byModel, "gpt-4-gizmo-text")
	require.Contains(t, byModel, "gpt-4-gizmo-vector")
}

func TestExportSelfUsageSplitsAsyncTaskAndTextTokenUsageInSameGroup(t *testing.T) {
	db := newSelfUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "hybrid-video", Tags: "视频生成"}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{
			TaskID: "ok", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "key",
			BillingAccountType: "personal", Status: model.TaskStatusSuccess, Quota: 50, DiscountRatio: 0.8,
			SubmitTime: ts, Properties: model.Properties{OriginModelName: "hybrid-video"},
		},
		{
			TaskID: "fail", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "key",
			BillingAccountType: "personal", Status: model.TaskStatusFailure, Quota: 0, DiscountRatio: 0.8,
			SubmitTime: ts, Properties: model.Properties{OriginModelName: "hybrid-video"},
		},
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 7, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: ts, ModelName: "hybrid-video", TokenId: 1, TokenName: "key", BillingAccountType: "personal",
		RequestId: "text", PromptTokens: 100, CompletionTokens: 50, Quota: 200, DiscountRatio: 0.5,
		Other: `{"model_ratio":1,"completion_ratio":1}`,
	}).Error)

	data, err := ExportSelfUsage(SelfUsageQuery{
		ActorUserId: 7,
		StartTs:     ts - 60,
		EndTs:       ts + 60,
	}, SelfUsageGranularityDay)
	require.NoError(t, err)
	byType := exportItemsByType(t, data.Items)
	require.Len(t, byType, 3)
	requestItem := byType[usageItemRequest]
	assert.Equal(t, 2, requestItem.RequestCount)
	assert.Equal(t, 1, requestItem.SuccessCount)
	assert.Equal(t, 1, requestItem.FailureCount)
	assert.Equal(t, 1.0, requestItem.Quantity)
	assert.InDelta(t, 62.5, requestItem.OriginalQuota, 1e-6)
	assert.InDelta(t, 50.0, requestItem.Quota, 1e-6)
	assert.Equal(t, 100.0, byType[usageItemInputToken].Quantity)
	assert.Equal(t, 50.0, byType[usageItemOutputToken].Quantity)
	original, quota := sumExportItemQuotas(data.Items)
	assert.InDelta(t, 462.5, original, 1e-6)
	assert.InDelta(t, 250.0, quota, 1e-6)
}

func TestCollectUsageExportTokenGroupsSkipsKeysOutsideExportSelection(t *testing.T) {
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	resolver := &ModelTypeResolver{byName: map[string]ModelUsageType{"gpt-4o": ModelUsageTypeText}}
	logs := []model.UsageExportLogRow{
		{
			CreatedAt: ts, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			ModelName: "gpt-4o", TokenID: 1, TokenName: "k1", BillingAccountType: "personal",
			PromptTokens: 100, CompletionTokens: 20, Quota: 100, DiscountRatio: 1,
			Other: `{"model_ratio":1,"completion_ratio":1}`,
		},
		{
			CreatedAt: ts, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
			ModelName: "gpt-4o", TokenID: 2, TokenName: "k2", BillingAccountType: "personal",
			PromptTokens: 50, CompletionTokens: 10, Quota: 50, DiscountRatio: 1,
			Other: `{"model_ratio":1,"completion_ratio":1}`,
		},
	}
	allowedKey := usageRowKey{
		BucketKey:          model.UsageBucketKey(ts, model.SelfUsageDaySeconds),
		Type:               ModelUsageTypeText,
		BillingAccountType: "personal",
		TokenID:            1,
		TokenName:          "k1",
		ModelName:          "gpt-4o",
	}
	groups, err := collectUsageExportTokenGroups(func(fn func(model.UsageExportLogRow) error) error {
		for _, log := range logs {
			if err := fn(log); err != nil {
				return err
			}
		}
		return nil
	}, resolver, model.SelfUsageDaySeconds, map[usageRowKey]struct{}{allowedKey: {}})
	require.NoError(t, err)
	require.Len(t, groups, 1)
	group := groups[allowedKey]
	require.NotNil(t, group)
	assert.NotEmpty(t, group.Lines)
}
