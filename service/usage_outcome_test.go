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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumeOutcome(t *testing.T) {
	cases := []struct {
		name             string
		settleFailed     bool
		abnormalSettled  bool
		hasBillableUsage bool
		want             string
	}{
		{name: "settle failed", settleFailed: true, abnormalSettled: false, hasBillableUsage: true, want: model.UsageOutcomeFailed},
		{name: "abnormal stream settled", settleFailed: false, abnormalSettled: true, hasBillableUsage: true, want: model.UsageOutcomeFailed},
		{name: "no billable usage", settleFailed: false, abnormalSettled: false, hasBillableUsage: false, want: model.UsageOutcomeFailed},
		{name: "success", settleFailed: false, abnormalSettled: false, hasBillableUsage: true, want: model.UsageOutcomeSuccess},
		{name: "all failure signals", settleFailed: true, abnormalSettled: true, hasBillableUsage: false, want: model.UsageOutcomeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ConsumeOutcome(tc.settleFailed, tc.abnormalSettled, tc.hasBillableUsage))
		})
	}
}

func TestPostTextConsumeQuotaOutcomeSuccessWithDiscount(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_discount", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.PriceData = hosttypes.PriceData{
		ModelRatio:      1,
		CompletionRatio: 1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			// Folded shape produced by ModelPriceHelper: base group ratio 2 ×
			// user-model discount 0.8575. Keeping the two distinct proves the log
			// records the raw discount rather than the folded group ratio.
			GroupRatio:           1.715,
			UserModelDiscount:    0.8575,
			HasUserModelDiscount: true,
		},
	}
	info.FinalPreConsumedQuota = 686

	PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 400, TotalTokens: 400}, nil)

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeSuccess, entry.Outcome)
	assert.Equal(t, 0.8575, entry.DiscountRatio)
	assert.Equal(t, 686, entry.Quota)
	assert.Equal(t, 0.8575, other["user_model_discount"])
}

func TestPostTextConsumeQuotaOutcomeAbnormalStream(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_abnormal", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, nil)
	info.IsStream = true
	info.AbnormalStreamSettled = true
	info.FinalPreConsumedQuota = 15

	PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 15, TotalTokens: 15}, nil)

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	streamStatus, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, true, streamStatus["partial_settled"])
}

func TestPostTextConsumeQuotaOutcomeNoBillableUsage(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_zero", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)

	PostTextConsumeQuota(ctx, info, &dto.Usage{}, nil)

	entry, _ := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Equal(t, 0, entry.Quota)
	assert.Equal(t, 1.0, entry.DiscountRatio)
	assert.Contains(t, entry.Content, "上游没有返回计费信息")
}

// usage == nil means the upstream never returned billing usage, so the request
// is failed even when the pre-request prompt estimate makes the summary billable.
func TestPostTextConsumeQuotaOutcomeNilUsage(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_nil_usage", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.SetEstimatePromptTokens(100)
	info.FinalPreConsumedQuota = 100

	PostTextConsumeQuota(ctx, info, nil, nil)

	entry, _ := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Contains(t, entry.Content, "上游无计费信息")
}

func TestPostTextConsumeQuotaOutcomeNilUsageWithToolSurchargeIsSuccess(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_nil_usage_surcharge", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	ctx.Set("claude_web_search_requests", 1)
	info.FinalPreConsumedQuota = 5000

	PostTextConsumeQuota(ctx, info, nil, nil)

	entry, _ := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeSuccess, entry.Outcome)
	assert.Greater(t, entry.Quota, 0)
}

func TestPostTextConsumeQuotaOutcomeSettleFailure(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_settle_failed", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.Billing = &BillingSession{relayInfo: info, funding: failingSettleFunding{}}

	PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, nil)

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Greater(t, entry.Quota, 0, "日志仍如实记录应扣额度")
	assert.Equal(t, true, other["settle_failed"])
	_, hasTopLevelSettleError := other["settle_error"]
	assert.False(t, hasTopLevelSettleError)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "simulated funding settle failure", adminInfo["settle_error"])
	assert.NotContains(t, model.StripUserHiddenLogFields(entry.Other), "simulated funding settle failure")
	assert.Contains(t, entry.Content, "结算失败")
}

func TestPostTextConsumeQuotaOutcomeRejectReasonIsSuccess(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "text_outcome_reject", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	common.SetContextKey(ctx, constant.ContextKeyAdminRejectReason, "openai_finish_reason=content_filter")
	info.FinalPreConsumedQuota = 10

	PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 10, TotalTokens: 10}, nil)

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeSuccess, entry.Outcome)
	assert.Equal(t, "openai_finish_reason=content_filter", other["reject_reason"])
}

func TestPostAudioConsumeQuotaOutcomeZeroTokens(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_outcome_zero", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-outcome-model"
	info.ChannelMeta.UpstreamModelName = "audio-outcome-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}

	PostAudioConsumeQuota(ctx, info, &dto.Usage{}, "")

	entry, _ := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Equal(t, 0, entry.Quota)
	assert.Equal(t, 1.0, entry.DiscountRatio)
	assert.Contains(t, entry.Content, "（可能是上游超时）")
}

func TestPostAudioConsumeQuotaOutcomeSettleFailure(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_outcome_settle_failed", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-settle-model"
	info.ChannelMeta.UpstreamModelName = "audio-settle-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.Billing = &BillingSession{relayInfo: info, funding: failingSettleFunding{}}

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens:        10,
		TotalTokens:         10,
		PromptTokensDetails: dto.InputTokenDetails{TextTokens: 10},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Greater(t, entry.Quota, 0, "日志仍如实记录应扣额度")
	assert.Equal(t, true, other["settle_failed"])
	_, hasTopLevelSettleError := other["settle_error"]
	assert.False(t, hasTopLevelSettleError)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "simulated funding settle failure", adminInfo["settle_error"])
	assert.NotContains(t, model.StripUserHiddenLogFields(entry.Other), "simulated funding settle failure")
	assert.Contains(t, entry.Content, "结算失败")
}

func TestPostWssConsumeQuotaOutcomeZeroTokens(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_outcome_zero", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "wss-outcome-model"
	info.ChannelMeta.UpstreamModelName = "wss-outcome-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}

	PostWssConsumeQuota(ctx, info, "wss-outcome-model", &dto.RealtimeUsage{}, "")

	entry, _ := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Equal(t, 0, entry.Quota)
	assert.Equal(t, 1.0, entry.DiscountRatio)
	assert.Contains(t, entry.Content, "（可能是上游超时）")
}

func TestPostWssConsumeQuotaOutcomeSettleFailure(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_outcome_settle_failed", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "wss-settle-model"
	info.ChannelMeta.UpstreamModelName = "wss-settle-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.Billing = &BillingSession{relayInfo: info, funding: failingSettleFunding{}}

	PostWssConsumeQuota(ctx, info, "wss-settle-model", &dto.RealtimeUsage{
		TotalTokens:  10,
		InputTokens:  10,
		OutputTokens: 0,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens: 10,
		},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	assert.Equal(t, model.UsageOutcomeFailed, entry.Outcome)
	assert.Greater(t, entry.Quota, 0, "日志仍如实记录应扣额度")
	assert.Equal(t, true, other["settle_failed"])
	_, hasTopLevelSettleError := other["settle_error"]
	assert.False(t, hasTopLevelSettleError)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "simulated funding settle failure", adminInfo["settle_error"])
	assert.NotContains(t, model.StripUserHiddenLogFields(entry.Other), "simulated funding settle failure")
	assert.Contains(t, entry.Content, "结算失败")
}

func TestPostConsumeLogWritesOutcomeAndNormalizesDiscountRatio(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "consume_log_normalize", common.RoleCommonUser)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	cases := []struct {
		name      string
		outcome   string
		ratio     float64
		wantRatio float64
	}{
		{name: "unset ratio normalizes to one", outcome: model.UsageOutcomeFailed, ratio: 0, wantRatio: 1},
		{name: "out of range ratio normalizes to one", outcome: model.UsageOutcomeSuccess, ratio: 1.2, wantRatio: 1},
		{name: "four decimal ratio is preserved", outcome: model.UsageOutcomeSuccess, ratio: 0.8575, wantRatio: 0.8575},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model.RecordConsumeLog(ctx, user.Id, model.RecordConsumeLogParams{
				ModelName:     "normalize-model",
				Quota:         i,
				Outcome:       tc.outcome,
				DiscountRatio: tc.ratio,
			})
			var entry model.Log
			require.NoError(t, model.LOG_DB.Where("model_name = ? AND quota = ?", "normalize-model", i).First(&entry).Error)
			assert.Equal(t, tc.outcome, entry.Outcome)
			assert.Equal(t, tc.wantRatio, entry.DiscountRatio)
		})
	}
}

func TestListOrganizationLogsExcludesUsageFailureRows(t *testing.T) {
	admin, _, organization, memberToken, _ := createOrganizationLogFixture(t)
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).
		Where("token_id = ? AND request_id = ?", memberToken.Id, "req-default").
		Update("other", `{"settle_failed":true,"admin_info":{"settle_error":"internal db error"}}`).Error)
	insertOrganizationLog(t, organization.Id, memberToken, model.LogTypeUsageFailure, 0, "upstream failed", model.Log{RequestId: "org-usage-failure"})

	logs, total, err := ListOrganizationLogs(admin.Id, organization.Id, OrganizationAccessModeWorkspace, OrganizationLogListRequest{Limit: 20})
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, logs, 2)
	visibleMemberLog := false
	for _, log := range logs {
		require.NotEqual(t, model.LogTypeUsageFailure, log.Type)
		if log.TokenId == memberToken.Id {
			visibleMemberLog = true
			assert.NotContains(t, log.Other, "admin_info")
			assert.NotContains(t, log.Other, "internal db error")
			assert.Contains(t, log.Other, `"settle_failed":true`)
		}
	}
	require.True(t, visibleMemberLog)

	logs, total, err = ListOrganizationLogs(admin.Id, organization.Id, OrganizationAccessModeWorkspace, OrganizationLogListRequest{Limit: 20, Type: model.LogTypeUsageFailure})
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, logs)
}
