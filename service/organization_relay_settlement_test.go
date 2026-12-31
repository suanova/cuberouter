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
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newOrganizationRelayFixture(t *testing.T) (*relaycommon.RelayInfo, model.User) {
	t.Helper()
	_, member, org := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: "review", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	info := organizationBillingRelayInfo(token, org.Id)
	info.RequestId = "review-request"
	require.Nil(t, PreConsumeBilling(&gin.Context{}, 8, info))
	require.Nil(t, BeginOrganizationRelay(info))
	return info, member
}

func TestOrganizationRelayExcludesRealtime(t *testing.T) {
	_, member, org := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: "realtime", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	info := organizationBillingRelayInfo(token, org.Id)
	info.RequestId = "realtime-request"
	info.RelayFormat = types.RelayFormatOpenAIRealtime
	require.Nil(t, PreConsumeBilling(&gin.Context{}, 8, info))
	require.Nil(t, BeginOrganizationRelay(info))
	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, session.Status)
	assert.False(t, info.OrganizationSyncAttempt)
}

func TestOrganizationRelayRecovery(t *testing.T) {
	setupServiceTestDB(t)
	exerciseOrganizationRelayRecovery(t)
}

func TestOrganizationRelayRecoveryExternalDatabase(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Organization{}, &model.OrganizationMember{},
		&model.OrganizationDisableRecord{}, &model.OrganizationAuditLog{}, &model.Token{},
		&model.OrganizationBillingSession{}, &model.OrganizationBillingRecord{}, &model.OrganizationExchangeRate{}))
	// The worker can pick up other due requests. Only run on an isolated DB.
	var count int64
	require.NoError(t, db.Model(&model.OrganizationBillingSession{}).Where("status IN ?", []string{model.OrganizationBillingSessionStatusInFlight, model.OrganizationBillingSessionStatusPending}).Count(&count).Error)
	require.Zero(t, count)
	exerciseOrganizationRelayRecovery(t)
}

func exerciseOrganizationRelayRecovery(t *testing.T) {
	t.Helper()
	db := model.DB
	suffix := common.GetUUID()[:8]
	owner := createServiceTestUser(t, "ow"+suffix, common.RoleCommonUser)
	member := createServiceTestUser(t, "mb"+suffix, common.RoleCommonUser)
	org, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Relay " + suffix})
	require.NoError(t, err)
	require.NoError(t, db.Model(org).Update("quota", 10).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{OrganizationId: org.Id, UserId: member.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)
	token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: "settle", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, row := range []any{&model.OrganizationBillingRecord{}, &model.OrganizationBillingSession{}, &model.OrganizationAuditLog{}, &model.OrganizationMember{}, &model.Token{}} {
			require.NoError(t, db.Unscoped().Where("organization_id = ?", org.Id).Delete(row).Error)
		}
		require.NoError(t, db.Delete(&model.Organization{}, org.Id).Error)
		require.NoError(t, db.Unscoped().Delete(&model.User{}, []int{owner.Id, member.Id}).Error)
	})
	ctx := &gin.Context{}
	// A live request can outlast its lease. Only a proven refusal may
	// return the unconfirmed review to the ordinary refund path.
	late := organizationBillingRelayInfo(token, org.Id)
	late.RequestId = "refused-" + suffix
	require.Nil(t, PreConsumeBilling(ctx, 8, late))
	require.Nil(t, BeginOrganizationRelay(late))
	var outstanding model.OrganizationBillingSession
	require.NoError(t, db.First(&outstanding, late.OrganizationBillingSessionId).Error)
	require.NoError(t, recoverOrganizationRelays(100, outstanding.ExpiresAt))
	var reviewing model.OrganizationBillingSession
	require.NoError(t, db.First(&reviewing, outstanding.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusReview, reviewing.Status)
	refused := types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429)
	require.False(t, FinishOrganizationRelayFailure(ctx, late, refused))
	var reset model.OrganizationBillingSession
	require.NoError(t, db.First(&reset, outstanding.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, reset.Status)
	assert.Nil(t, reset.SyncActualQuota)
	assert.Empty(t, reset.ErrorMessage)
	require.ErrorIs(t, recordOrganizationSettlementIntent(late, 9), errOrganizationSettlementConflict)
	late.Billing.Refund(ctx)
	WaitForBackgroundWork()
	var refunded model.OrganizationBillingSession
	require.NoError(t, db.First(&refunded, outstanding.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, refunded.Status)
	assert.Equal(t, 8, refunded.RefundedQuota)
	info := organizationBillingRelayInfo(token, org.Id)
	info.RequestId = "settle-" + suffix
	require.Nil(t, PreConsumeBilling(ctx, 8, info))
	require.Nil(t, BeginOrganizationRelay(info))
	require.ErrorContains(t, SettleBilling(ctx, info, 15), "organization quota is not enough")
	require.True(t, FinishOrganizationRelayFailure(ctx, info, refused), "recorded intent must win over a late refusal")
	require.ErrorIs(t, SettleBilling(ctx, info, 13), errOrganizationSettlementConflict)
	info.Billing.Refund(ctx)
	WaitForBackgroundWork()
	var held model.OrganizationBillingSession
	require.NoError(t, db.First(&held, info.OrganizationBillingSessionId).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusPending, held.Status)
	assert.Equal(t, 8, held.PreConsumedQuota)
	require.NotNil(t, held.SyncActualQuota)
	assert.Equal(t, 15, *held.SyncActualQuota)
	assert.Zero(t, held.SettledQuota)
	claimed, err := claimExpiredOrganizationBillingSession(held.Id, held.ExpiresAt+organizationReviewSeconds)
	require.NoError(t, err)
	assert.Nil(t, claimed)
	// Start with a fresh worker. No request object, cache or logs needed.
	require.NoError(t, recoverOrganizationRelays(100, held.ExpiresAt))
	require.NoError(t, db.Model(&model.Organization{}).Where("id = ?", org.Id).Update("quota", 20).Error)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", token.Id).Update("remain_quota", 2).Error)
	require.NoError(t, recoverOrganizationRelays(100, held.ExpiresAt+60))
	var afterFailure model.Organization
	require.NoError(t, db.First(&afterFailure, org.Id).Error)
	assert.Equal(t, 8, afterFailure.UsedQuota, "the failed Key debit must roll back the organization debit")
	assert.Zero(t, afterFailure.RequestCount)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", token.Id).Update("remain_quota", 92).Error)
	require.NoError(t, recoverOrganizationRelays(100, held.ExpiresAt+180))
	var settled model.OrganizationBillingSession
	require.NoError(t, db.First(&settled, held.Id).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusSettled, settled.Status)
	assert.Equal(t, 15, settled.SettledQuota)
	assert.Zero(t, settled.RefundedQuota)
	require.NoError(t, SettleBilling(ctx, info, 15))
	require.True(t, FinishOrganizationRelayFailure(ctx, info, refused), "a settled charge must never become refundable")
	require.NoError(t, recoverOrganizationRelays(100, held.ExpiresAt+organizationReviewSeconds))
	var finalOrg model.Organization
	require.NoError(t, db.First(&finalOrg, org.Id).Error)
	assert.Equal(t, 15, finalOrg.UsedQuota)
	assert.Equal(t, 1, finalOrg.RequestCount)
	var finalToken model.Token
	require.NoError(t, db.First(&finalToken, token.Id).Error)
	assert.Equal(t, 85, finalToken.RemainQuota)
	assert.Equal(t, 15, finalToken.UsedQuota)
	var records []model.OrganizationBillingRecord
	require.NoError(t, db.Where("session_id = ?", held.Id).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
	assert.Equal(t, model.OrganizationBillingRecordTypeSettle, records[1].RecordType)
	assert.Equal(t, 7, records[1].UsedQuotaDelta)
	assert.Equal(t, 15, records[1].UsageQuota)
}

func TestOrganizationRelayReviewExpiry(t *testing.T) {
	info, _ := newOrganizationRelayFixture(t)
	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusInFlight, session.Status)
	// Simulate an outage longer than the entire review window.
	discovered := session.ExpiresAt + 2*organizationReviewSeconds
	require.NoError(t, recoverOrganizationRelays(10, discovered))
	repaired, err := RepairExpiredOrganizationBillingSessions(10, discovered)
	require.NoError(t, err)
	require.Zero(t, repaired)
	var review model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&review, session.Id).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusReview, review.Status)
	assert.Equal(t, discovered+organizationReviewSeconds, review.ExpiresAt)
	require.NoError(t, TouchOrganizationBillingSession(info, 10))
	n, err := RepairExpiredOrganizationBillingSessions(10, review.ExpiresAt-1)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = RepairExpiredOrganizationBillingSessions(10, review.ExpiresAt)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = RepairExpiredOrganizationBillingSessions(10, review.ExpiresAt+300)
	require.NoError(t, err)
	assert.Zero(t, n)
	require.Error(t, SettleBilling(&gin.Context{}, info, 15))
	var released model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&released, session.Id).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusRefunded, released.Status)
	assert.Nil(t, released.SyncActualQuota, "releasing an expired hold cannot establish zero upstream usage")
	assert.Equal(t, errOrganizationUsageUnknown.Error(), released.ErrorMessage)
	var org model.Organization
	require.NoError(t, model.DB.First(&org, info.OrganizationId).Error)
	assert.Zero(t, org.UsedQuota)
	var token model.Token
	require.NoError(t, model.DB.First(&token, info.TokenId).Error)
	assert.Equal(t, 100, token.RemainQuota)
}

func TestOrganizationRelayReviewAuthorization(t *testing.T) {
	info, member := newOrganizationRelayFixture(t)
	ctx := &gin.Context{}
	require.ErrorIs(t, settleRelayUsage(ctx, info, 9, false), errOrganizationUsageUnknown)
	admin := createServiceTestUser(t, "billing-admin", common.RoleAdminUser)
	_, _, err := ListOrganizationRelayReviews(member.Id, info.OrganizationId, "", 0, 10)
	require.Error(t, err)
	list, total, err := ListOrganizationRelayReviews(admin.Id, info.OrganizationId, "", 0, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, list, 1)
	assert.Nil(t, list[0].SyncActualQuota)
	assert.Equal(t, model.OrganizationBillingSessionStatusReview, list[0].Status)
	assert.Equal(t, 8, list[0].PreConsumedQuota)
	metadata := OrganizationAuditRequestMetadata{}
	sessionId := info.OrganizationBillingSessionId
	review := OrganizationReviewDecision{Evidence: "vendor statement 42"}
	require.Error(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId, sessionId, review, metadata))
	review.ActualQuota = common.GetPointer(12)
	require.Error(t, ConfirmOrganizationRelay(member.Id, info.OrganizationId, sessionId, review, metadata))
	require.Error(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId+1, sessionId, review, metadata))
	require.Error(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId, sessionId, OrganizationReviewDecision{ActualQuota: review.ActualQuota}, metadata))
	require.NoError(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId, sessionId, review, metadata))
	refused := types.WithOpenAIError(types.OpenAIError{Type: "permission_error"}, 403)
	require.True(t, FinishOrganizationRelayFailure(ctx, info, refused), "admin confirmation must survive a late refusal")
	info.Billing.Refund(ctx)
	WaitForBackgroundWork()
	require.NoError(t, recoverOrganizationRelays(10, common.GetTimestamp()))
	require.NoError(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId, sessionId, review, metadata))
	review.ActualQuota = common.GetPointer(8)
	require.ErrorIs(t, ConfirmOrganizationRelay(admin.Id, info.OrganizationId, sessionId, review, metadata), errOrganizationSettlementConflict)
	var auditCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationAuditLog{}).Where("organization_id = ? AND action_type = ?", info.OrganizationId, "billing_review_confirm").Count(&auditCount).Error)
	assert.EqualValues(t, 1, auditCount)
	list, _, err = ListOrganizationRelayReviews(admin.Id, info.OrganizationId, info.RequestId, 0, 10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 12, list[0].SettledQuota)
}

func TestOrganizationRelayReplayCannotReverseDelivery(t *testing.T) {
	info, _ := newOrganizationRelayFixture(t)
	ctx := &gin.Context{}
	require.NoError(t, SettleBilling(ctx, info, 12))
	var token model.Token
	require.NoError(t, model.DB.First(&token, info.TokenId).Error)
	replay := organizationBillingRelayInfo(&token, info.OrganizationId)
	replay.RequestId = info.RequestId
	require.Nil(t, PreConsumeBilling(ctx, 8, replay))
	require.NotNil(t, BeginOrganizationRelay(replay))
	replay.Billing.Refund(ctx)
	WaitForBackgroundWork()
	var held model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&held, info.OrganizationBillingSessionId).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusSettled, held.Status)
	assert.Equal(t, 12, held.SettledQuota)
	assert.Zero(t, held.RefundedQuota)

	// An explicit reversal remains possible and refunds the final charge once.
	funding := &OrganizationFunding{relayInfo: info}
	require.NoError(t, funding.RefundWithToken())
	require.NoError(t, funding.RefundWithToken())
	var reversed model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&reversed, held.Id).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusRefunded, reversed.Status)
	assert.Equal(t, 12, reversed.RefundedQuota)
	var restored model.Token
	require.NoError(t, model.DB.First(&restored, info.TokenId).Error)
	assert.Equal(t, 100, restored.RemainQuota)
}

func TestOrganizationRelayUsageEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		usage    *dto.Usage
		abnormal bool
		expected *int
	}{
		{"missing usage", nil, false, nil},
		{"empty usage without upstream fields", &dto.Usage{}, false, nil},
		{"interrupted without usage", &dto.Usage{}, true, nil},
		{"interrupted with usage", &dto.Usage{PromptTokens: 6, TotalTokens: 6}, true, common.GetPointer(6)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, member := newOrganizationRelayFixture(t)
			ctx, base := newSettleLogTestContext(t, member)
			info.ChannelMeta, info.PriceData, info.StartTime = base.ChannelMeta, base.PriceData, base.StartTime
			info.IsStream = tc.abnormal
			info.SetEstimatePromptTokens(100)
			if tc.abnormal {
				SettleAbnormalStreamEnd(ctx, info, tc.usage)
				assert.True(t, FinishOrganizationRelayFailure(ctx, info, types.NewError(errors.New("disconnected"), types.ErrorCodeStreamClientClosed)))
				info.Billing.Refund(ctx)
			} else {
				PostTextConsumeQuota(ctx, info, tc.usage, nil)
			}
			WaitForBackgroundWork()
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.expected, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayUsageProvenance(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channel  int
		mode     int
		billing  *dto.BillingUsage
		expected *int
	}{
		{"shared local fallback", constant.ChannelCloudflare, relayconstant.RelayModeChatCompletions, nil, nil},
		{"unverified text counters", constant.ChannelTypeGemini, relayconstant.RelayModeChatCompletions, nil, nil},
		{"unverified message counters", constant.ChannelTypeAnthropic, relayconstant.RelayModeChatCompletions, nil, nil},
		{"estimated canonical usage", constant.ChannelTypeGemini, relayconstant.RelayModeChatCompletions, dto.NewEstimatedGeminiChatBillingUsage(&dto.Usage{PromptTokens: 6, TotalTokens: 6}), nil},
		{"embedding report", constant.ChannelTypeGemini, relayconstant.RelayModeEmbeddings, nil, common.GetPointer(6)},
		{"transcript report", constant.ChannelTypeGemini, relayconstant.RelayModeAudioTranscription, nil, common.GetPointer(6)},
		{"provider metadata", constant.ChannelTypeGemini, relayconstant.RelayModeChatCompletions, dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{PromptTokenCount: 4, TotalTokenCount: 4}), common.GetPointer(4)},
		{"provider message", constant.ChannelTypeAnthropic, relayconstant.RelayModeChatCompletions, dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{InputTokens: 5}), common.GetPointer(5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, member := newOrganizationRelayFixture(t)
			ctx, base := newSettleLogTestContext(t, member)
			info.ChannelMeta, info.PriceData, info.StartTime = base.ChannelMeta, base.PriceData, base.StartTime
			info.ChannelType, info.RelayMode = tc.channel, tc.mode
			usage := &dto.Usage{PromptTokens: 6, TotalTokens: 6, BillingUsage: tc.billing}
			if tc.channel == constant.ChannelCloudflare {
				usage = ResponseText2Usage(ctx, "delivered", "gpt-4o", 6)
			}
			PostTextConsumeQuota(ctx, info, usage, nil)
			WaitForBackgroundWork()
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
			}
		})
	}
}

func TestOrganizationRelayRetryAfterEstimate(t *testing.T) {
	info, member := newOrganizationRelayFixture(t)
	ctx, base := newSettleLogTestContext(t, member)
	info.ChannelMeta, info.PriceData, info.StartTime = base.ChannelMeta, base.PriceData, base.StartTime
	ResponseText2Usage(ctx, "", "gpt-4o", 100)
	refused := types.NewError(errors.New("blocked"), types.ErrorCodePromptBlocked)
	require.False(t, FinishOrganizationRelayFailure(ctx, info, refused))
	require.Nil(t, BeginOrganizationRelay(info))
	MarkUpstreamUsageMissing(ctx, false)
	PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 6, TotalTokens: 6}, nil)
	WaitForBackgroundWork()
	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
	assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
	assert.Equal(t, 6, session.SettledQuota)
}

func TestOrganizationRelaySpeechEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		channel, prompt, total int
		missing                *bool
		charge                 *int
	}{
		{"estimated speech", constant.ChannelTypeVolcEngine, 17, 17, nil, nil},
		{"missing billed characters", constant.ChannelTypeMiniMax, 17, 0, nil, nil},
		{"reported characters replace estimate", constant.ChannelTypeMiniMax, 17, 4, nil, common.GetPointer(4)},
		{"fallback characters", constant.ChannelTypeAstraFlow, 17, 17, common.GetPointer(true), nil},
		{"reported characters", constant.ChannelTypeAstraFlow, 4, 4, common.GetPointer(false), common.GetPointer(4)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, member := newOrganizationRelayFixture(t)
			ctx, base := newSettleLogTestContext(t, member)
			info.ChannelMeta, info.PriceData, info.StartTime = base.ChannelMeta, base.PriceData, base.StartTime
			info.RelayMode, info.ChannelType = relayconstant.RelayModeAudioSpeech, tc.channel
			info.SetEstimatePromptTokens(17)
			if tc.missing != nil {
				MarkUpstreamUsageMissing(ctx, *tc.missing)
			}
			PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: tc.prompt, TotalTokens: tc.total}, nil)
			WaitForBackgroundWork()
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.charge, session.SyncActualQuota)
			if tc.charge == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.charge, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayAudioZeroEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		usage    *dto.Usage
		missing  *bool
		verified bool
	}{
		{"no payload", nil, nil, false},
		{"empty placeholder", &dto.Usage{}, nil, false},
		{"missing report", &dto.Usage{}, common.GetPointer(true), false},
		{"reported zero", &dto.Usage{}, common.GetPointer(false), true},
		{"estimated audio", &dto.Usage{PromptTokens: 5, TotalTokens: 5, BillingUsage: &dto.BillingUsage{Estimated: true}}, nil, false},
		{"inconsistent audio detail", &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{AudioTokens: 5}}, common.GetPointer(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, member := newOrganizationRelayFixture(t)
			ctx, base := newSettleLogTestContext(t, member)
			info.ChannelMeta, info.PriceData, info.StartTime = base.ChannelMeta, base.PriceData, base.StartTime
			if tc.missing != nil {
				MarkUpstreamUsageMissing(ctx, *tc.missing)
			}
			PostAudioConsumeQuota(ctx, info, tc.usage, "")
			WaitForBackgroundWork()
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			if tc.verified {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, common.GetPointer(0), session.SyncActualQuota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Nil(t, session.SyncActualQuota)
				assert.Zero(t, session.RefundedQuota)
			}
		})
	}
}

func TestOrganizationRelayConcurrentSettlementReplay(t *testing.T) {
	info, _ := newOrganizationRelayFixture(t)
	require.NoError(t, recordOrganizationSettlementIntent(info, 11))
	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
	results := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			snapshot := session
			worker := &OrganizationFunding{relayInfo: organizationBillingRelayInfoFromSession(&snapshot), session: &snapshot}
			<-start
			results <- worker.SettleWithTokenActual(11)
		}()
	}
	close(start)
	for range 2 {
		assert.NoError(t, <-results)
	}
	var org model.Organization
	require.NoError(t, model.DB.First(&org, info.OrganizationId).Error)
	assert.Equal(t, 11, org.UsedQuota)
	assert.Equal(t, 1, org.RequestCount)
	var key model.Token
	require.NoError(t, model.DB.First(&key, info.TokenId).Error)
	assert.Equal(t, 89, key.RemainQuota)
}

func TestOrganizationRelayDispatchEvidencePerAttempt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channel  int
		dispatch bool
	}{
		{"new channel setup failed", 12, false},
		{"same channel setup failed", 11, false},
		{"second attempt dispatched", 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, _ := newOrganizationRelayFixture(t)
			ctx := &gin.Context{}
			ctx.Set("channel_id", 11)
			MarkUpstreamAttempted(ctx)
			refused := types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429)
			require.False(t, FinishOrganizationRelayFailure(ctx, info, refused))
			ctx.Set("channel_id", tc.channel)
			require.Nil(t, BeginOrganizationRelay(info))
			if tc.dispatch {
				MarkUpstreamAttempted(ctx)
			}
			failure := types.NewError(errors.New("mapping error"), types.ErrorCodeChannelModelMappedError)
			assert.Equal(t, tc.dispatch, FinishOrganizationRelayFailure(ctx, info, failure))
			info.Billing.Refund(ctx)
			WaitForBackgroundWork()
			assert.True(t, common.GetContextKeyBool(ctx, constant.ContextKeyUpstreamAttempted))
			var stored model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&stored, info.OrganizationBillingSessionId).Error)
			if tc.dispatch {
				assert.Equal(t, tc.channel, common.GetContextKeyInt(ctx, constant.ContextKeyUpstreamAttemptedChannelId))
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, stored.Status)
				assert.Zero(t, stored.RefundedQuota)
			} else {
				assert.Equal(t, 11, common.GetContextKeyInt(ctx, constant.ContextKeyUpstreamAttemptedChannelId))
				assert.Equal(t, model.OrganizationBillingSessionStatusRefunded, stored.Status)
				assert.Equal(t, 8, stored.RefundedQuota)
			}
		})
	}
}

func TestOrganizationRelayFailureEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure *types.NewAPIError
		unknown bool
	}{
		{"before send", types.NewError(errors.New("conversion"), types.ErrorCodeConvertRequestFailed), false},
		{"bare forbidden", types.NewError(errors.New("rejected"), types.ErrorCodeBadResponseStatusCode, types.ErrOptionWithUpstreamStatus(403)), true},
		{"ambiguous 4xx", types.WithOpenAIError(types.OpenAIError{Type: "upstream_error", Message: "rate_limit_error"}, 429), true},
		{"ambiguous 200", types.WithOpenAIError(types.OpenAIError{Type: "server_error", Message: "unknown"}, 200), true},
		{"upstream refused", types.WithOpenAIError(types.OpenAIError{Type: "permission_error", Message: "rejected"}, 403), false},
		{"rate limited", types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded", Message: "rejected"}, 429), false},
		{"provider authentication", types.WithClaudeError(types.ClaudeError{Type: "authentication_error", Message: "invalid key"}, 401), false},
		{"uncommitted Studio output", types.NewError(errors.New("not committed"), "studio_result_not_committed"), false},
		{"embedded refusal", types.WithOpenAIError(types.OpenAIError{Type: "invalid_request_error", Message: "rejected", Code: types.ErrorCodeInvalidRequest}, 200), false},
		{"server failure", types.NewError(errors.New("unknown"), types.ErrorCodeBadResponseStatusCode, types.ErrOptionWithUpstreamStatus(500)), true},
		{"bad gateway", types.WithOpenAIError(types.OpenAIError{Type: "upstream_error", Message: "gateway"}, 502), true},
		{"service unavailable with ambiguous code", types.WithOpenAIError(types.OpenAIError{Code: types.ErrorCodeInvalidRequest, Message: "busy"}, 503), true},
		{"malformed response", types.NewOpenAIError(errors.New("invalid JSON"), types.ErrorCodeBadResponseBody, 500), true},
		{"empty HTTP 200", types.NewOpenAIError(errors.New("no body"), types.ErrorCodeEmptyResponse, 502, types.ErrOptionWithUpstreamStatus(200)), true},
		{"invalid response", types.NewError(errors.New("unexpected response"), types.ErrorCodeBadResponse), true},
		{"gateway timeout", types.NewError(errors.New("gateway timeout"), types.ErrorCodeBadResponseStatusCode, types.ErrOptionWithUpstreamStatus(504)), true},
		{"upstream timeout", types.NewError(errors.New("timeout"), types.ErrorCodeDoRequestFailed), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, _ := newOrganizationRelayFixture(t)
			ctx := &gin.Context{}
			assert.Equal(t, tc.unknown, FinishOrganizationRelayFailure(ctx, info, tc.failure))
			info.Billing.Refund(ctx)
			WaitForBackgroundWork()
			var stored model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&stored, info.OrganizationBillingSessionId).Error)
			if tc.unknown {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, stored.Status)
				assert.Zero(t, stored.RefundedQuota)
				return
			}
			assert.Equal(t, model.OrganizationBillingSessionStatusRefunded, stored.Status)
			assert.Equal(t, 8, stored.RefundedQuota)
		})
	}
}
