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
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOrganizationBillingInsufficientQuotaFails(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Updates(map[string]any{"quota": 10, "used_quota": 9}).Error)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)

	err = PreConsumeOrganizationQuota(relayInfo, 2)

	require.ErrorContains(t, err, "organization quota is not enough")
}

func TestOrganizationBillingSuccessIncreasesOrganizationUsedQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)

	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))

	var stored model.Organization
	require.NoError(t, model.DB.First(&stored, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+100, stored.UsedQuota)
	require.Equal(t, 1, stored.RequestCount)
}

func TestOrganizationBillingDoesNotIncreaseResponsibleUserUsage(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)

	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))

	var stored model.User
	require.NoError(t, model.DB.First(&stored, member.Id).Error)
	require.Zero(t, stored.UsedQuota)
	require.Zero(t, stored.RequestCount)
}

func TestOrganizationBillingRefundReducesUsedQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))

	require.NoError(t, PostConsumeQuota(relayInfo, -40, 0, false))

	var stored model.Organization
	require.NoError(t, model.DB.First(&stored, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+60, stored.UsedQuota)
}

func TestOrganizationBillingTokenRemainQuotaDeducted(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)

	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))

	stored, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 900, stored.RemainQuota)
	require.Equal(t, 100, stored.UsedQuota)
}

func TestOrganizationBillingTokenQuotaLookupRejectsMismatchedOrganization(t *testing.T) {
	owner, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "quota-scope-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	otherOrganization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Other Quota Scope Org"})
	require.NoError(t, err)

	relayInfo := organizationBillingRelayInfo(token, otherOrganization.Id)
	_, err = loadTokenForQuotaTx(model.DB, relayInfo)

	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestOrganizationBillingTokenFailureRollsBackOrganizationQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-failing-key", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Updates(map[string]any{"quota": 100, "used_quota": 0, "request_count": 0}).Error)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	callbackName := "test:organization-post-consume-token-failure"
	forcedErr := errors.New("forced token quota update failure")
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tokens" {
			tx.AddError(forcedErr)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })

	err = PostConsumeQuota(relayInfo, 10, 0, false)

	require.ErrorIs(t, err, forcedErr)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Zero(t, storedOrganization.UsedQuota)
	require.Zero(t, storedOrganization.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 100, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionTokenFailureRollsBackPreConsumeRecord(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "session-failing-key", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "session-token-failure"
	callbackName := "test:organization-session-pre-consume-token-failure"
	forcedErr := errors.New("forced session token quota update failure")
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tokens" {
			tx.AddError(forcedErr)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })

	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 50)

	require.NotNil(t, apiErr)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
	var sessions int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("request_id = ?", relayInfo.RequestId).Count(&sessions).Error)
	require.Zero(t, sessions)
	var records int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("request_id = ?", relayInfo.RequestId).Count(&records).Error)
	require.Zero(t, records)
}

func TestOrganizationBillingSessionRecordFailureRollsBackPreConsume(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "session-record-failing-key", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "session-record-failure"
	callbackName := "test:organization-session-pre-consume-record-failure"
	forcedErr := errors.New("forced pre-consume record failure")
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "organization_billing_records" {
			tx.AddError(forcedErr)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove(callbackName) })

	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 50)

	require.NotNil(t, apiErr)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 100, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	var sessions int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("request_id = ?", relayInfo.RequestId).Count(&sessions).Error)
	require.Zero(t, sessions)
	var records int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("request_id = ?", relayInfo.RequestId).Count(&records).Error)
	require.Zero(t, records)
}

func TestOrganizationBillingRecordConflictRollsBackTransaction(t *testing.T) {
	_, _, organization := createOrganizationTokenTestOrg(t)
	recordKey := "pre_consume:conflicting-record"
	existing := model.OrganizationBillingRecord{
		OrganizationId:  organization.Id,
		SessionId:       9001,
		RecordKey:       recordKey,
		RecordType:      model.OrganizationBillingRecordTypePreConsume,
		UsedQuotaDelta:  40,
		UsedQuotaBefore: organization.UsedQuota,
		UsedQuotaAfter:  organization.UsedQuota + 40,
		CreatedAt:       common.GetTimestamp(),
	}
	require.NoError(t, model.DB.Create(&existing).Error)

	desired := existing
	desired.Id = 0
	desired.UsedQuotaDelta = 50
	desired.UsedQuotaAfter = organization.UsedQuota + 50
	err := runOrganizationBillingTransaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Organization{}).
			Where("id = ?", organization.Id).
			Update("used_quota", gorm.Expr("used_quota + ?", 50)).Error; err != nil {
			return err
		}
		return createOrganizationBillingRecordTx(tx, &desired)
	})

	require.Error(t, err)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
	var storedRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", recordKey).First(&storedRecord).Error)
	require.Equal(t, 40, storedRecord.UsedQuotaDelta)
}

func TestOrganizationBillingIdenticalRecordConflictRollsBackTransaction(t *testing.T) {
	_, _, organization := createOrganizationTokenTestOrg(t)
	existing := model.OrganizationBillingRecord{
		OrganizationId:  organization.Id,
		SessionId:       9002,
		RecordKey:       "pre_consume:identical-record",
		RecordType:      model.OrganizationBillingRecordTypePreConsume,
		UsedQuotaDelta:  40,
		UsedQuotaBefore: organization.UsedQuota,
		UsedQuotaAfter:  organization.UsedQuota + 40,
		CreatedAt:       common.GetTimestamp(),
	}
	require.NoError(t, model.DB.Create(&existing).Error)

	desired := existing
	desired.Id = 0
	err := runOrganizationBillingTransaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Organization{}).
			Where("id = ?", organization.Id).
			Update("used_quota", gorm.Expr("used_quota + ?", 40)).Error; err != nil {
			return err
		}
		return createOrganizationBillingRecordTx(tx, &desired)
	})

	require.Error(t, err)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
}

func TestOrganizationBillingSessionUnlimitedTokenTracksSettledUsageAndRefund(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "unlimited-usage-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "unlimited-usage-session"
	funding := &OrganizationFunding{relayInfo: relayInfo}

	require.NoError(t, funding.PreConsumeWithToken(80))
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Zero(t, storedToken.RemainQuota)
	require.Equal(t, 80, storedToken.UsedQuota)

	require.NoError(t, funding.SettleWithTokenActual(100))
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Zero(t, storedToken.RemainQuota)
	require.Equal(t, 100, storedToken.UsedQuota)

	require.NoError(t, funding.RefundWithToken())
	require.NoError(t, funding.RefundWithToken())
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Zero(t, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
}

func TestOrganizationBillingSessionUsesUnlimitedSnapshotAfterTokenBecomesLimited(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "unlimited-snapshot-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "unlimited-snapshot-session"
	funding := &OrganizationFunding{relayInfo: relayInfo}

	require.NoError(t, funding.PreConsumeWithToken(80))
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).Updates(map[string]any{"unlimited_quota": false, "remain_quota": 10}).Error)
	require.NoError(t, funding.SettleWithTokenActual(100))
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 10, storedToken.RemainQuota)
	require.Equal(t, 100, storedToken.UsedQuota)

	require.NoError(t, funding.RefundWithToken())
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 10, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionUsesLimitedSnapshotAfterTokenBecomesUnlimited(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "limited-snapshot-key", ExpiredTime: -1, RemainQuota: 200})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "limited-snapshot-session"
	funding := &OrganizationFunding{relayInfo: relayInfo}

	require.NoError(t, funding.PreConsumeWithToken(80))
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).Update("unlimited_quota", true).Error)
	require.NoError(t, funding.SettleWithTokenActual(100))
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 100, storedToken.RemainQuota)
	require.Equal(t, 100, storedToken.UsedQuota)

	require.NoError(t, funding.RefundWithToken())
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 200, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionPreConsumePersistsSessionAndSkipsPersonalBilling(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Updates(map[string]any{"quota": 0, "used_quota": 0, "request_count": 0}).Error)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-preconsume"
	relayInfo.OriginModelName = "gpt-session"
	relayInfo.UsingGroup = "session-group"
	relayInfo.UserSetting.BillingPreference = "subscription_only"

	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)

	require.Nil(t, apiErr)
	require.NotNil(t, session)
	require.Equal(t, BillingSourceOrganization, relayInfo.BillingSource)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.Where("idempotency_key = ?", "request:org-session-preconsume").First(&storedSession).Error)
	require.Equal(t, organization.Id, storedSession.OrganizationId)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, storedSession.Status)
	require.Equal(t, 100, storedSession.PreConsumedQuota)
	require.Equal(t, 100, storedSession.TokenPreConsumedQuota)
	require.Equal(t, 100, storedSession.TokenRemainDeductedQuota)
	require.Equal(t, token.Id, storedSession.TokenId)
	require.Equal(t, token.Name, storedSession.TokenName)
	require.Equal(t, member.Id, storedSession.ResponsibleUserId)
	require.Equal(t, token.CreatorUserId, storedSession.CreatorUserId)
	require.Equal(t, "gpt-session", storedSession.ModelName)
	require.Equal(t, "session-group", storedSession.Group)

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+100, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount, storedOrg.RequestCount)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, member.Id).Error)
	require.Zero(t, storedUser.UsedQuota)
	require.Zero(t, storedUser.RequestCount)
	var preConsumeRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", "pre_consume:"+strconv.Itoa(storedSession.Id)).First(&preConsumeRecord).Error)
	require.Equal(t, "pre_consume", preConsumeRecord.RecordType)
	require.Equal(t, 100, preConsumeRecord.UsedQuotaDelta)
	require.Zero(t, preConsumeRecord.UsageQuota)
	require.Equal(t, organization.UsedQuota, preConsumeRecord.UsedQuotaBefore)
	require.Equal(t, organization.UsedQuota+100, preConsumeRecord.UsedQuotaAfter)
	require.Equal(t, relayInfo.RequestId, preConsumeRecord.RequestId)
	require.Equal(t, token.Id, preConsumeRecord.TokenId)
	require.Equal(t, member.Id, preConsumeRecord.ResponsibleUserId)
	require.Equal(t, "gpt-session", preConsumeRecord.ModelName)
	require.Equal(t, "session-group", preConsumeRecord.Group)
}

func TestOrganizationBillingSessionRequestReplayIsIdempotentAndConflictIsRejected(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "idempotent-session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	first := organizationBillingRelayInfo(token, organization.Id)
	first.RequestId = "org-session-replay"
	_, apiErr := NewBillingSession(&gin.Context{}, first, 100)
	require.Nil(t, apiErr)

	replay := organizationBillingRelayInfo(token, organization.Id)
	replay.RequestId = "org-session-replay"
	_, apiErr = NewBillingSession(&gin.Context{}, replay, 100)
	require.Nil(t, apiErr)

	var sessionCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("idempotency_key = ?", "request:org-session-replay").Count(&sessionCount).Error)
	require.Equal(t, int64(1), sessionCount)
	var preConsumeRecordCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("record_key = ?", "pre_consume:"+strconv.Itoa(first.OrganizationBillingSessionId)).Count(&preConsumeRecordCount).Error)
	require.EqualValues(t, 1, preConsumeRecordCount)
	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+100, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount, storedOrg.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 900, storedToken.RemainQuota)

	conflicting := organizationBillingRelayInfo(token, organization.Id)
	conflicting.RequestId = "org-session-replay"
	_, apiErr = NewBillingSession(&gin.Context{}, conflicting, 200)
	require.NotNil(t, apiErr)
	require.Contains(t, apiErr.Error(), "organization billing session conflict")
}

func TestOrganizationBillingSessionReplayPrecheckSkipsCreate(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "rows-affected-replay-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	first := organizationBillingRelayInfo(token, organization.Id)
	first.RequestId = "org-session-rows-affected-replay"
	_, apiErr := NewBillingSession(&gin.Context{}, first, 100)
	require.Nil(t, apiErr)

	sessionCreateCalls := 0
	callbackName := "test:organization-session-replay-skips-create"
	require.NoError(t, model.DB.Callback().Create().After("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "organization_billing_sessions" {
			sessionCreateCalls++
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove(callbackName) })

	replay := organizationBillingRelayInfo(token, organization.Id)
	replay.RequestId = first.RequestId
	_, apiErr = NewBillingSession(&gin.Context{}, replay, 100)
	require.Nil(t, apiErr)
	require.Zero(t, sessionCreateCalls)

	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+100, storedOrganization.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 900, storedToken.RemainQuota)
	var recordCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("organization_id = ?", organization.Id).Count(&recordCount).Error)
	require.EqualValues(t, 1, recordCount)
}

func TestOrganizationBillingSessionInsertConflictResolvesReplay(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "insert-conflict-replay-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	first := organizationBillingRelayInfo(token, organization.Id)
	first.RequestId = "org-session-insert-conflict-replay"
	_, apiErr := NewBillingSession(&gin.Context{}, first, 100)
	require.Nil(t, apiErr)

	failNextSessionLookup := true
	callbackName := "test:organization-session-replay-lookup-race"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if failNextSessionLookup && tx.Statement != nil && tx.Statement.Table == "organization_billing_sessions" {
			failNextSessionLookup = false
			tx.AddError(gorm.ErrRecordNotFound)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	replay := organizationBillingRelayInfo(token, organization.Id)
	replay.RequestId = first.RequestId
	_, apiErr = NewBillingSession(&gin.Context{}, replay, 100)
	require.Nil(t, apiErr)

	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+100, storedOrganization.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 900, storedToken.RemainQuota)
	var sessionCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("idempotency_key = ?", "request:"+first.RequestId).Count(&sessionCount).Error)
	require.EqualValues(t, 1, sessionCount)
}

func TestOrganizationBillingSessionConcurrentPreConsumeDoesNotLoseUpdates(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "concurrent-session-key", ExpiredTime: -1, RemainQuota: 100000})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Updates(map[string]any{"quota": 100000, "used_quota": 0, "request_count": 0}).Error)

	const workers = 10
	const quota = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			relayInfo := organizationBillingRelayInfo(token, organization.Id)
			relayInfo.RequestId = "org-session-concurrent-" + strconv.Itoa(i)
			_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, quota)
			if apiErr != nil {
				errs <- apiErr
				return
			}
			errs <- nil
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, workers*quota, storedOrg.UsedQuota)
	require.Zero(t, storedOrg.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 100000-workers*quota, storedToken.RemainQuota)
	require.Equal(t, workers*quota, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionUsesTaskIdAndSupportsZeroPreConsume(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.TaskRelayInfo = &relaycommon.TaskRelayInfo{OriginTaskID: "org-task-session"}

	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 0)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	require.NoError(t, session.Settle(25))

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.Where("idempotency_key = ?", "task:org-task-session").First(&storedSession).Error)
	require.Equal(t, "", storedSession.RequestId)
	require.Equal(t, "org-task-session", storedSession.TaskId)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, storedSession.Status)
	require.Zero(t, storedSession.PreConsumedQuota)
	require.Equal(t, 25, storedSession.SettledQuota)
	require.Equal(t, 25, storedSession.TokenRemainDeductedQuota)
	var preConsumeRecords int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("record_key = ?", "pre_consume:"+strconv.Itoa(storedSession.Id)).Count(&preConsumeRecords).Error)
	require.Zero(t, preConsumeRecords)
	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+25, storedOrg.UsedQuota)
}

func TestOrganizationBillingSessionUnlimitedTokenFailureRefundsOrganizationQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "unlimited-refund-session-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-unlimited-refund"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 80)
	require.Nil(t, apiErr)
	require.True(t, session.NeedsRefund())

	session.Refund(&gin.Context{})

	require.Eventually(t, func() bool {
		var storedOrg model.Organization
		if err := model.DB.First(&storedOrg, organization.Id).Error; err != nil {
			return false
		}
		if storedOrg.UsedQuota != organization.UsedQuota || storedOrg.RequestCount != organization.RequestCount {
			return false
		}
		var storedSession model.OrganizationBillingSession
		if err := model.DB.Where("idempotency_key = ?", "request:org-session-unlimited-refund").First(&storedSession).Error; err != nil {
			return false
		}
		return storedSession.Status == model.OrganizationBillingSessionStatusRefunded && storedSession.RefundedQuota == 80
	}, time.Second, 10*time.Millisecond)
}

func TestOrganizationBillingSessionRefundWorksAfterOrganizationDisabled(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "disabled-refund-session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-disabled-refund"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 90)
	require.Nil(t, apiErr)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Update("status", model.OrganizationStatusDisabled).Error)

	require.NoError(t, session.funding.(*OrganizationFunding).RefundWithToken())

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionNegativeSettleWorksAfterOrganizationDisabled(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "disabled-settle-session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-disabled-settle"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 90)
	require.Nil(t, apiErr)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Update("status", model.OrganizationStatusDisabled).Error)

	require.NoError(t, session.Settle(40))

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+40, storedOrg.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 960, storedToken.RemainQuota)
	require.Equal(t, 40, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionSettleWorksAfterTokenDeleted(t *testing.T) {
	testCases := []struct {
		name        string
		actualQuota int
	}{
		{name: "returns unused pre-consume", actualQuota: 40},
		{name: "charges above pre-consume", actualQuota: 140},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, member, organization := createOrganizationTokenTestOrg(t)
			token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
				Name:        "deleted-settle-key",
				ExpiredTime: -1,
				RemainQuota: 1000,
			})
			require.NoError(t, err)
			relayInfo := organizationBillingRelayInfo(token, organization.Id)
			relayInfo.RequestId = "deleted-settle-" + strconv.Itoa(testCase.actualQuota)
			session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
			require.Nil(t, apiErr)
			require.NoError(t, DeleteOrganizationToken(member.Id, organization.Id, OrganizationAccessModeWorkspace, token.Id))

			require.NoError(t, session.Settle(testCase.actualQuota))

			var storedSession model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
			require.Equal(t, model.OrganizationBillingSessionStatusSettled, storedSession.Status)
			require.Equal(t, testCase.actualQuota, storedSession.SettledQuota)
			require.Equal(t, testCase.actualQuota, storedSession.TokenRemainDeductedQuota)
			var storedOrganization model.Organization
			require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
			require.Equal(t, organization.UsedQuota+testCase.actualQuota, storedOrganization.UsedQuota)
			var deletedToken model.Token
			require.NoError(t, model.DB.Unscoped().First(&deletedToken, token.Id).Error)
			require.True(t, deletedToken.DeletedAt.Valid)
			require.Equal(t, 1000-testCase.actualQuota, deletedToken.RemainQuota)
			require.Equal(t, testCase.actualQuota, deletedToken.UsedQuota)
			var records []model.OrganizationBillingRecord
			require.NoError(t, model.DB.Where("session_id = ?", storedSession.Id).Find(&records).Error)
			require.Len(t, records, 2)
			ledgerTotal := 0
			for _, record := range records {
				ledgerTotal += record.UsedQuotaDelta
			}
			require.Equal(t, testCase.actualQuota, ledgerTotal)
		})
	}
}

func TestOrganizationBillingSessionRefundWorksAfterTokenDeleted(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "deleted-refund-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "deleted-refund"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 90)
	require.Nil(t, apiErr)
	require.NoError(t, DeleteOrganizationToken(member.Id, organization.Id, OrganizationAccessModeWorkspace, token.Id))
	_, authErr := model.ValidateUserToken(token.Key)
	require.Error(t, authErr, "deleted key must remain unusable for new requests")

	require.NoError(t, session.funding.(*OrganizationFunding).RefundWithToken())

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, storedSession.Status)
	require.Equal(t, 90, storedSession.RefundedQuota)
	require.Zero(t, storedSession.TokenRemainDeductedQuota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
	var deletedToken model.Token
	require.NoError(t, model.DB.Unscoped().First(&deletedToken, token.Id).Error)
	require.True(t, deletedToken.DeletedAt.Valid)
	require.Equal(t, 1000, deletedToken.RemainQuota)
	require.Zero(t, deletedToken.UsedQuota)
}

func TestOrganizationBillingSessionSettleUsesLockedSessionAfterCallerIdentityMutation(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "mutated-caller-settle-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "mutated-caller-settle"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	sessionId := relayInfo.OrganizationBillingSessionId
	tamperedId := organization.Id + 1_000_000
	relayInfo.TokenId = token.Id + 1_000_000
	relayInfo.TokenKey = "tampered-caller-token"
	relayInfo.ScopeType = model.AccountContextTypePersonal
	relayInfo.ScopeId = tamperedId
	relayInfo.BillingAccountId = tamperedId
	relayInfo.OrganizationId = tamperedId
	relayInfo.OrganizationQuota = -1

	require.NoError(t, session.Settle(140))

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, sessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, storedSession.Status)
	require.Equal(t, 140, storedSession.SettledQuota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrganization.UsedQuota)
	var storedToken model.Token
	require.NoError(t, model.DB.First(&storedToken, token.Id).Error)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
	require.Equal(t, organization.Id, relayInfo.OrganizationId)
	require.Equal(t, organization.Quota-(organization.UsedQuota+140), relayInfo.OrganizationQuota)
}

func TestOrganizationBillingSessionRefundUsesLockedSessionAfterCallerIdentityMutation(t *testing.T) {
	owner, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "mutated-caller-refund-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "mutated-caller-refund"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 90)
	require.Nil(t, apiErr)
	sessionId := relayInfo.OrganizationBillingSessionId
	otherOrganization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Mutated Caller Refund Org"})
	require.NoError(t, err)
	relayInfo.TokenId = token.Id + 1_000_000
	relayInfo.TokenKey = "tampered-caller-token"
	relayInfo.ScopeType = model.AccountContextTypePersonal
	relayInfo.ScopeId = otherOrganization.Id
	relayInfo.BillingAccountId = otherOrganization.Id
	relayInfo.OrganizationId = otherOrganization.Id
	relayInfo.OrganizationQuota = -1

	require.NoError(t, session.funding.(*OrganizationFunding).RefundWithToken())

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, sessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, storedSession.Status)
	require.Equal(t, 90, storedSession.RefundedQuota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrganization.UsedQuota)
	var storedOtherOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOtherOrganization, otherOrganization.Id).Error)
	require.Zero(t, storedOtherOrganization.UsedQuota)
	var storedToken model.Token
	require.NoError(t, model.DB.First(&storedToken, token.Id).Error)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Equal(t, organization.Id, relayInfo.OrganizationId)
	require.Equal(t, organization.Quota-organization.UsedQuota, relayInfo.OrganizationQuota)
}

func TestOrganizationBillingSessionRefundRejectsPhysicallyDeletedToken(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "hard-deleted-refund-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "hard-deleted-refund"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, model.DB.Unscoped().Delete(&model.Token{}, token.Id).Error)

	err = session.funding.(*OrganizationFunding).RefundWithToken()

	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, storedSession.Status)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, 100, storedOrganization.UsedQuota)
}

func TestOrganizationBillingSessionRejectsTokenFromDifferentOrganization(t *testing.T) {
	owner, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "mismatched-session-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "mismatched-session"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	otherOrganization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Mismatched Session Org"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ?", relayInfo.OrganizationBillingSessionId).
		UpdateColumn("organization_id", otherOrganization.Id).Error)

	err = session.Settle(40)

	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, storedSession.Status)
	var storedOriginal model.Organization
	require.NoError(t, model.DB.First(&storedOriginal, organization.Id).Error)
	require.Equal(t, 100, storedOriginal.UsedQuota)
	var storedOther model.Organization
	require.NoError(t, model.DB.First(&storedOther, otherOrganization.Id).Error)
	require.Zero(t, storedOther.UsedQuota)
	var storedToken model.Token
	require.NoError(t, model.DB.First(&storedToken, token.Id).Error)
	require.Equal(t, 900, storedToken.RemainQuota)
	require.Equal(t, 100, storedToken.UsedQuota)
}

func TestOrganizationBillingSessionSettleAndRefundWriteRecordsIdempotently(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "settle-session-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-settle"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)

	require.NoError(t, session.Settle(140))
	require.NoError(t, session.Settle(140))

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.Where("idempotency_key = ?", "request:org-session-settle").First(&storedSession).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, storedSession.Status)
	require.Equal(t, 140, storedSession.SettledQuota)
	require.Equal(t, 140, storedSession.TokenRemainDeductedQuota)
	var settleRecords []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", "settle:"+strconv.Itoa(storedSession.Id)).Find(&settleRecords).Error)
	require.Len(t, settleRecords, 1)
	require.Equal(t, model.OrganizationBillingRecordTypeSettle, settleRecords[0].RecordType)
	require.Equal(t, settleRecords[0].UsedQuotaAfter-settleRecords[0].UsedQuotaBefore, settleRecords[0].UsedQuotaDelta)
	require.Equal(t, 40, settleRecords[0].UsedQuotaDelta)
	require.Equal(t, 140, settleRecords[0].UsageQuota)

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrg.UsedQuota)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)

	refundRelayInfo := organizationBillingRelayInfo(token, organization.Id)
	refundRelayInfo.RequestId = "org-session-refund"
	refundSession, apiErr := NewBillingSession(&gin.Context{}, refundRelayInfo, 70)
	require.Nil(t, apiErr)
	require.NoError(t, refundSession.funding.(*OrganizationFunding).RefundWithToken())
	require.NoError(t, refundSession.funding.(*OrganizationFunding).RefundWithToken())

	var refundStored model.OrganizationBillingSession
	require.NoError(t, model.DB.Where("idempotency_key = ?", "request:org-session-refund").First(&refundStored).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, refundStored.Status)
	require.Equal(t, 70, refundStored.RefundedQuota)
	var refundRecords []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", "refund:"+strconv.Itoa(refundStored.Id)).Find(&refundRecords).Error)
	require.Len(t, refundRecords, 1)
	require.Equal(t, -70, refundRecords[0].UsedQuotaDelta)
	require.Zero(t, refundRecords[0].UsageQuota)
	var refundPreConsumeRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", "pre_consume:"+strconv.Itoa(refundStored.Id)).First(&refundPreConsumeRecord).Error)
	require.Equal(t, 70, refundPreConsumeRecord.UsedQuotaDelta)
	require.Equal(t, 0, refundPreConsumeRecord.UsedQuotaDelta+refundRecords[0].UsedQuotaDelta)

	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrg.UsedQuota)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
}

func TestOrganizationBillingFailedRequestKeepsZeroLogAndBalancedLedger(t *testing.T) {
	owner, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "failed-request-ledger-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "failed-request-balanced-ledger"
	relayInfo.OriginModelName = "gpt-failed-request"
	relayInfo.UsingGroup = "default"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 80)
	require.Nil(t, apiErr)
	ctx := &gin.Context{}
	ctx.Set("username", member.Username)
	ctx.Set(common.RequestIdKey, relayInfo.RequestId)
	session.Refund(ctx)
	// Refund 把退款的落库派发到 gopool 上，而退款路径会回写 relayInfo 上的会话字段。
	// 先等这批后台任务结束，之后对 relayInfo 的读才有 happens-before。
	WaitForBackgroundWork()
	sessionId := relayInfo.OrganizationBillingSessionId
	model.RecordErrorLog(ctx, member.Id, RelayConsumeLogParams(relayInfo, model.RecordConsumeLogParams{
		ModelName: relayInfo.OriginModelName,
		TokenName: token.Name,
		TokenId:   token.Id,
		Group:     relayInfo.UsingGroup,
		Content:   "upstream failed",
	}))
	require.Eventually(t, func() bool {
		var storedSession model.OrganizationBillingSession
		if err := model.DB.Where("id = ?", sessionId).First(&storedSession).Error; err != nil {
			return false
		}
		var recordCount int64
		if err := model.DB.Model(&model.OrganizationBillingRecord{}).
			Where("session_id = ?", sessionId).
			Count(&recordCount).Error; err != nil {
			return false
		}
		return storedSession.Status == model.OrganizationBillingSessionStatusRefunded && recordCount == 2
	}, time.Second, 10*time.Millisecond)

	var errorLog model.Log
	require.NoError(t, model.LOG_DB.Where("organization_billing_session_id = ? AND type = ?", sessionId, model.LogTypeError).First(&errorLog).Error)
	require.Zero(t, errorLog.Quota)
	records, total, err := ListOrganizationBillingDetails(owner.Id, organization.Id, OrganizationAccessModeWorkspace, OrganizationBillingDetailListRequest{Limit: 20, RequestId: relayInfo.RequestId})
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, records, 2)
	ledgerTotal := 0
	ledgerDeltas := make(map[string]int, len(records))
	for _, record := range records {
		ledgerTotal += record.LedgerQuotaDelta
		ledgerDeltas[record.RecordType] = record.LedgerQuotaDelta
	}
	require.Zero(t, ledgerTotal)
	require.Equal(t, 80, ledgerDeltas[model.OrganizationBillingRecordTypePreConsume])
	require.Equal(t, -80, ledgerDeltas[model.OrganizationBillingRecordTypeRefund])
}

func TestOrganizationBillingUnlimitedTokenSessionTracksUsedQuotaWithoutMutatingRemainQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "unlimited-session-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-unlimited"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)

	require.NoError(t, session.Settle(140))

	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Zero(t, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.Where("idempotency_key = ?", "request:org-session-unlimited").First(&storedSession).Error)
	require.True(t, storedSession.TokenUnlimitedQuota)
	require.Zero(t, storedSession.TokenPreConsumedQuota)
	require.Zero(t, storedSession.TokenRemainDeductedQuota)
}

func TestOrganizationBillingQuotaAdjustmentWritesAppendOnlyRecord(t *testing.T) {
	admin, _, organization := createOrganizationTokenTestOrg(t)
	platformAdmin := createServiceTestUser(t, "quota-adjust-platform", common.RoleRootUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", admin.Id).Update("quota", 0).Error)

	adjustment, err := AdjustOrganizationQuota(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, OrganizationQuotaAdjustmentRequest{QuotaDelta: 123, IdempotencyKey: "org-adjust-record", Reason: "record"})

	require.NoError(t, err)
	require.NotNil(t, adjustment)
	var record model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("record_key = ?", "adjust:org-adjust-record").First(&record).Error)
	require.Equal(t, model.OrganizationBillingRecordTypeAdjustment, record.RecordType)
	require.Equal(t, 123, record.QuotaDelta)
	require.Equal(t, organization.Quota, record.QuotaBefore)
	require.Equal(t, organization.Quota+123, record.QuotaAfter)
	require.Zero(t, record.UsedQuotaDelta)
}

func TestOrganizationRelayBillingNonStreamSuccessSettlesSession(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "relay-success-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-relay-success"

	apiErr := PreConsumeBilling(&gin.Context{}, 100, relayInfo)
	require.Nil(t, apiErr)
	require.NotZero(t, relayInfo.OrganizationBillingSessionId)
	require.Equal(t, "request:org-relay-success", relayInfo.OrganizationBillingSessionKey)

	require.NoError(t, SettleBilling(&gin.Context{}, relayInfo, 135))

	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
	require.Equal(t, 135, session.SettledQuota)
	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+135, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
}

func TestOrganizationRelayBillingUpstreamFailureRefundsSession(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "relay-failure-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-relay-failure"

	apiErr := PreConsumeBilling(&gin.Context{}, 100, relayInfo)
	require.Nil(t, apiErr)
	relayInfo.Billing.Refund(&gin.Context{})
	// 同上：退款异步落库并回写 relayInfo，先冲刷再读会话 id。
	WaitForBackgroundWork()
	sessionId := relayInfo.OrganizationBillingSessionId

	require.Eventually(t, func() bool {
		var session model.OrganizationBillingSession
		if err := model.DB.First(&session, sessionId).Error; err != nil {
			return false
		}
		var storedOrg model.Organization
		if err := model.DB.First(&storedOrg, organization.Id).Error; err != nil {
			return false
		}
		return session.Status == model.OrganizationBillingSessionStatusRefunded &&
			session.RefundedQuota == 100 &&
			storedOrg.UsedQuota == organization.UsedQuota &&
			storedOrg.RequestCount == organization.RequestCount
	}, time.Second, 10*time.Millisecond)
}

func TestOrganizationBillingStreamHeartbeatUpdatesSessionExpiry(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "heartbeat-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-heartbeat"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	relayInfo.Billing = session
	before := common.GetTimestamp()

	require.NoError(t, TouchOrganizationBillingSession(relayInfo, 30))

	var stored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&stored, relayInfo.OrganizationBillingSessionId).Error)
	require.GreaterOrEqual(t, stored.LastHeartbeatAt, before)
	require.GreaterOrEqual(t, stored.ExpiresAt, stored.LastHeartbeatAt+30)

	require.NoError(t, session.Settle(100))
	settledHeartbeat := stored.LastHeartbeatAt
	require.NoError(t, TouchOrganizationBillingSession(relayInfo, 30))
	require.NoError(t, model.DB.First(&stored, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, stored.Status)
	require.Equal(t, settledHeartbeat, stored.LastHeartbeatAt)
}

func TestOrganizationBillingRepairClaimsExpiredSessionOnceAndRefunds(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "repair-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-repair"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	now := common.GetTimestamp()
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ?", session.funding.(*OrganizationFunding).session.Id).UpdateColumns(map[string]any{"expires_at": now - 1}).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	claimedAgain, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Empty(t, claimedAgain)

	repaired, err := RepairOrganizationBillingSessions(claimed, now)
	require.NoError(t, err)
	require.Equal(t, 1, repaired)
	repairedAgain, err := RepairOrganizationBillingSessions(claimed, now)
	require.NoError(t, err)
	require.Zero(t, repairedAgain)

	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, claimed[0].Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, storedSession.Status)
	var records []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ?", claimed[0].Id).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
	require.Equal(t, model.OrganizationBillingRecordTypePreConsume, records[0].RecordType)
	require.Equal(t, 100, records[0].UsedQuotaDelta)
	require.Zero(t, records[0].UsageQuota)
	require.Equal(t, model.OrganizationBillingRecordTypeRefund, records[1].RecordType)
	require.Equal(t, -100, records[1].UsedQuotaDelta)
	require.Zero(t, records[1].UsageQuota)
	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
}

func TestOrganizationBillingRepairRefundsDeletedTokenAndUnblocksDissolve(t *testing.T) {
	owner, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "deleted-repair-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "deleted-repair"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, DeleteOrganizationToken(member.Id, organization.Id, OrganizationAccessModeWorkspace, token.Id))
	now := common.GetTimestamp()
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ?", relayInfo.OrganizationBillingSessionId).
		UpdateColumns(map[string]any{
			"status":            model.OrganizationBillingSessionStatusFailed,
			"last_repair_error": "record not found",
			"expires_at":        now - 1,
		}).Error)

	err = DissolveOrganization(owner.Id, organization.Id, OrganizationAccessModeManagement, DissolveOrganizationRequest{
		ConfirmName:    organization.Name,
		Reason:         "blocked before billing repair",
		IdempotencyKey: "deleted-repair-dissolve-blocked",
	})
	var blocked *OrganizationOperationBlockedError
	require.ErrorAs(t, err, &blocked)
	require.Contains(t, blocked.Blockers, "active_billing_sessions")

	repaired, err := RepairExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Equal(t, 1, repaired)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, storedSession.Status)
	claimedAgain, err := ClaimExpiredOrganizationBillingSessions(10, now+OrganizationBillingRepairLeaseSeconds+1)
	require.NoError(t, err)
	require.Empty(t, claimedAgain)

	require.NoError(t, DissolveOrganization(owner.Id, organization.Id, OrganizationAccessModeManagement, DissolveOrganizationRequest{
		ConfirmName:    organization.Name,
		Reason:         "billing repaired",
		IdempotencyKey: "deleted-repair-dissolve-success",
	}))
}

func TestOrganizationBillingRepairContinuesAfterFirstFailure(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	organization := model.Organization{
		Name:      "Repair Batch Org",
		Slug:      "repair-batch-org",
		Status:    model.OrganizationStatusActive,
		Quota:     1000,
		UsedQuota: 100,
		CreatedBy: 1,
	}
	require.NoError(t, model.DB.Create(&organization).Error)
	failedSession := model.OrganizationBillingSession{
		OrganizationId:      organization.Id + 1,
		IdempotencyKey:      "repair-batch-failed",
		Status:              model.OrganizationBillingSessionStatusPreConsumed,
		PreConsumedQuota:    50,
		LastHeartbeatAt:     now - 100,
		ExpiresAt:           now - 2,
		TokenUnlimitedQuota: true,
	}
	require.NoError(t, model.DB.Create(&failedSession).Error)
	validSession := model.OrganizationBillingSession{
		OrganizationId:      organization.Id,
		IdempotencyKey:      "repair-batch-valid",
		Status:              model.OrganizationBillingSessionStatusPreConsumed,
		PreConsumedQuota:    100,
		TokenUnlimitedQuota: true,
		LastHeartbeatAt:     now - 100,
		ExpiresAt:           now - 1,
	}
	require.NoError(t, model.DB.Create(&validSession).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 2)
	require.Equal(t, []int{failedSession.Id, validSession.Id}, []int{claimed[0].Id, claimed[1].Id})

	repaired, err := RepairOrganizationBillingSessions(claimed, now)

	require.Error(t, err)
	require.Equal(t, 1, repaired)
	require.NoError(t, model.DB.First(&failedSession, failedSession.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusFailed, failedSession.Status)
	require.NotEmpty(t, failedSession.LastRepairError)
	require.Equal(t, now+60, failedSession.ExpiresAt)
	require.NoError(t, model.DB.First(&validSession, validSession.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, validSession.Status)
	var refundRecordCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("record_key = ?", "refund:"+strconv.Itoa(validSession.Id)).Count(&refundRecordCount).Error)
	require.EqualValues(t, 1, refundRecordCount)
}

func TestOrganizationBillingRepairReturnsOriginalRefundErrorWhenFailureMarkAlsoFails(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	organization := model.Organization{
		Name:      "Repair Error Priority Org",
		Slug:      "repair-error-priority-org",
		Status:    model.OrganizationStatusActive,
		Quota:     1000,
		UsedQuota: 100,
		CreatedBy: 1,
	}
	require.NoError(t, model.DB.Create(&organization).Error)
	failedSession := model.OrganizationBillingSession{
		OrganizationId:      organization.Id + 1,
		IdempotencyKey:      "repair-error-priority-failed",
		Status:              model.OrganizationBillingSessionStatusPreConsumed,
		PreConsumedQuota:    50,
		LastHeartbeatAt:     now - 100,
		ExpiresAt:           now - 2,
		TokenUnlimitedQuota: true,
	}
	require.NoError(t, model.DB.Create(&failedSession).Error)
	validSession := model.OrganizationBillingSession{
		OrganizationId:      organization.Id,
		IdempotencyKey:      "repair-error-priority-valid",
		Status:              model.OrganizationBillingSessionStatusPreConsumed,
		PreConsumedQuota:    100,
		TokenUnlimitedQuota: true,
		LastHeartbeatAt:     now - 100,
		ExpiresAt:           now - 1,
	}
	require.NoError(t, model.DB.Create(&validSession).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 2)

	markErr := errors.New("forced repair failure mark error")
	callbackName := "test:organization-billing-repair-mark-failure"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		updates, ok := tx.Statement.Dest.(map[string]any)
		if tx.Statement.Table != "organization_billing_sessions" || !ok || updates["status"] != model.OrganizationBillingSessionStatusFailed {
			return
		}
		tx.AddError(markErr)
	}))
	t.Cleanup(func() {
		_ = model.DB.Callback().Update().Remove(callbackName)
	})

	repaired, repairErr := RepairOrganizationBillingSessions(claimed, now)

	require.ErrorIs(t, repairErr, gorm.ErrRecordNotFound)
	require.NotErrorIs(t, repairErr, markErr)
	require.Equal(t, 1, repaired)
	require.NoError(t, model.DB.First(&failedSession, failedSession.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRepairing, failedSession.Status)
	require.NoError(t, model.DB.First(&validSession, validSession.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, validSession.Status)
	var refundRecordCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("record_key = ?", "refund:"+strconv.Itoa(validSession.Id)).Count(&refundRecordCount).Error)
	require.EqualValues(t, 1, refundRecordCount)
}

func TestOrganizationBillingRepairDoesNotReclaimFreshRepairingLease(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	session := model.OrganizationBillingSession{
		OrganizationId:  1,
		IdempotencyKey:  "repair-fresh-lease",
		Status:          model.OrganizationBillingSessionStatusRepairing,
		RepairAttempts:  1,
		LastHeartbeatAt: now,
		ExpiresAt:       now - 1,
	}
	require.NoError(t, model.DB.Create(&session).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now+59)

	require.NoError(t, err)
	require.Empty(t, claimed)
	require.NoError(t, model.DB.First(&session, session.Id).Error)
	require.Equal(t, 1, session.RepairAttempts)
	require.Equal(t, now, session.LastHeartbeatAt)
	require.Equal(t, now-1, session.ExpiresAt)
}

func TestOrganizationBillingRepairReclaimsStaleRepairingExactlyOnce(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	session := model.OrganizationBillingSession{
		OrganizationId:  1,
		IdempotencyKey:  "repair-stale-lease",
		Status:          model.OrganizationBillingSessionStatusRepairing,
		RepairAttempts:  1,
		LastHeartbeatAt: now - 60,
		ExpiresAt:       now + 999,
	}
	require.NoError(t, model.DB.Create(&session).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, 2, claimed[0].RepairAttempts)
	require.Equal(t, now, claimed[0].LastHeartbeatAt)
	require.Equal(t, now+60, claimed[0].ExpiresAt)

	claimedAgain, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Empty(t, claimedAgain)
}

func TestOrganizationBillingRepairCrashLeaseIsSixtySeconds(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	session := model.OrganizationBillingSession{
		OrganizationId:  1,
		IdempotencyKey:  "repair-crash-lease",
		Status:          model.OrganizationBillingSessionStatusPreConsumed,
		LastHeartbeatAt: now - 100,
		ExpiresAt:       now - 1,
	}
	require.NoError(t, model.DB.Create(&session).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, model.OrganizationBillingSessionStatusRepairing, claimed[0].Status)
	require.Equal(t, 1, claimed[0].RepairAttempts)
	require.Equal(t, now, claimed[0].LastHeartbeatAt)
	require.Equal(t, now+60, claimed[0].ExpiresAt)

	claimedBeforeLeaseExpiry, err := ClaimExpiredOrganizationBillingSessions(10, now+59)
	require.NoError(t, err)
	require.Empty(t, claimedBeforeLeaseExpiry)
	claimedAtLeaseExpiry, err := ClaimExpiredOrganizationBillingSessions(10, now+60)
	require.NoError(t, err)
	require.Len(t, claimedAtLeaseExpiry, 1)
	require.Equal(t, 2, claimedAtLeaseExpiry[0].RepairAttempts)
}

func TestOrganizationBillingRepairFailedSessionRetainsErrorAndRetriesAtNextExpiry(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	session := model.OrganizationBillingSession{
		OrganizationId:      999999,
		IdempotencyKey:      "repair-failed-retry",
		Status:              model.OrganizationBillingSessionStatusPreConsumed,
		PreConsumedQuota:    100,
		TokenUnlimitedQuota: true,
		LastHeartbeatAt:     now - 100,
		ExpiresAt:           now - 1,
	}
	require.NoError(t, model.DB.Create(&session).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	repaired, repairErr := RepairOrganizationBillingSessions(claimed, now)
	require.Error(t, repairErr)
	require.Zero(t, repaired)
	require.NoError(t, model.DB.First(&session, session.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusFailed, session.Status)
	require.NotEmpty(t, session.LastRepairError)
	require.Equal(t, session.ErrorMessage, session.LastRepairError)
	require.Equal(t, now+60, session.ExpiresAt)
	firstRepairError := session.LastRepairError

	claimedBeforeRetry, err := ClaimExpiredOrganizationBillingSessions(10, now+59)
	require.NoError(t, err)
	require.Empty(t, claimedBeforeRetry)
	claimedForRetry, err := ClaimExpiredOrganizationBillingSessions(10, now+60)
	require.NoError(t, err)
	require.Len(t, claimedForRetry, 1)
	require.Equal(t, firstRepairError, claimedForRetry[0].LastRepairError)
	repaired, repairErr = RepairOrganizationBillingSessions(claimedForRetry, now+60)
	require.Error(t, repairErr)
	require.Zero(t, repaired)
	require.NoError(t, model.DB.First(&session, session.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusFailed, session.Status)
	require.NotEmpty(t, session.LastRepairError)
	require.Equal(t, 2, session.RepairAttempts)
	require.Equal(t, now+120, session.ExpiresAt)
}

func TestOrganizationBillingRepairFailedAudit(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	organization := model.Organization{Name: "Repair Failed Audit Org", Slug: "repair-failed-audit-org", Status: model.OrganizationStatusActive, Quota: 1000, UsedQuota: 100, CreatedBy: 1}
	require.NoError(t, model.DB.Create(&organization).Error)
	session := model.OrganizationBillingSession{OrganizationId: organization.Id, IdempotencyKey: "repair-failed-audit", Status: model.OrganizationBillingSessionStatusPreConsumed, PreConsumedQuota: 50, TokenRemainDeductedQuota: 10, TokenId: 999999, LastHeartbeatAt: now - 100, ExpiresAt: now - 1}
	require.NoError(t, model.DB.Create(&session).Error)
	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	rawSecret := "sk-organization-repair-audit-secret"
	repairErr := errors.New("api_key=" + rawSecret)
	callbackName := "test:organization-billing-repair-audit-error"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table == "tokens" {
			tx.AddError(repairErr)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	repaired, err := RepairOrganizationBillingSessions(claimed, now)

	require.ErrorIs(t, err, repairErr)
	require.Zero(t, repaired)
	var audit model.OrganizationAuditLog
	require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionBillingRepairFailed).First(&audit).Error)
	require.Zero(t, audit.OperatorUserId)
	require.Equal(t, organizationAuditOperatorRoleSystem, audit.OperatorRole)
	require.Equal(t, "billing_session", audit.TargetType)
	require.Equal(t, session.Id, audit.TargetId)
	require.NotContains(t, audit.Reason, rawSecret)
	require.NotContains(t, audit.TargetMetadata, rawSecret)
	require.Contains(t, audit.TargetMetadata, "session_id")
}

func TestOrganizationBillingRepairFailedAuditFailurePreservesOriginalError(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	organization := model.Organization{Name: "Repair Audit Failure Org", Slug: "repair-audit-failure-org", Status: model.OrganizationStatusActive, Quota: 1000, UsedQuota: 100, CreatedBy: 1}
	require.NoError(t, model.DB.Create(&organization).Error)
	session := model.OrganizationBillingSession{OrganizationId: organization.Id, IdempotencyKey: "repair-audit-write-failure", Status: model.OrganizationBillingSessionStatusPreConsumed, PreConsumedQuota: 50, TokenRemainDeductedQuota: 10, TokenId: 999999, LastHeartbeatAt: now - 100, ExpiresAt: now - 1}
	require.NoError(t, model.DB.Create(&session).Error)
	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	repairErr := errors.New("forced token refund failure")
	auditErr := errors.New("forced repair audit failure")
	auditAttempted := false
	queryCallback := "test:organization-billing-repair-original-error"
	createCallback := "test:organization-billing-repair-audit-failure"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(queryCallback, func(tx *gorm.DB) {
		if tx.Statement.Table == "tokens" {
			tx.AddError(repairErr)
		}
	}))
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(createCallback, func(tx *gorm.DB) {
		if tx.Statement.Table == "organization_audit_logs" {
			auditAttempted = true
			tx.AddError(auditErr)
		}
	}))
	t.Cleanup(func() {
		_ = model.DB.Callback().Query().Remove(queryCallback)
		_ = model.DB.Callback().Create().Remove(createCallback)
	})

	_, err = RepairOrganizationBillingSessions(claimed, now)

	require.ErrorIs(t, err, repairErr)
	require.NotErrorIs(t, err, auditErr)
	require.True(t, auditAttempted)
}

func TestOrganizationBillingRepairFailedAuditSkipsWhenFailedTransitionIsLost(t *testing.T) {
	setupServiceTestDB(t)
	now := int64(1_000_000)
	organization := model.Organization{Name: "Repair Transition Lost Org", Slug: "repair-transition-lost-org", Status: model.OrganizationStatusActive, Quota: 1000, CreatedBy: 1}
	require.NoError(t, model.DB.Create(&organization).Error)
	session := model.OrganizationBillingSession{OrganizationId: organization.Id, IdempotencyKey: "repair-transition-lost", Status: model.OrganizationBillingSessionStatusRefunded, RefundedAt: now - 1}
	require.NoError(t, model.DB.Create(&session).Error)

	recordOrganizationBillingRepairFailure(session.Id, errors.New("stale repair error"), now)

	var stored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&stored, session.Id).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, stored.Status)
	var auditCount int64
	require.NoError(t, model.DB.Model(&model.OrganizationAuditLog{}).Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionBillingRepairFailed).Count(&auditCount).Error)
	require.Zero(t, auditCount)
}

func TestOrganizationBillingSessionStartsWithRepairExpiry(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "repair-expiry-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-repair-expiry"
	before := common.GetTimestamp()

	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)

	var stored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&stored, relayInfo.OrganizationBillingSessionId).Error)
	require.GreaterOrEqual(t, stored.LastHeartbeatAt, before)
	require.Greater(t, stored.ExpiresAt, stored.LastHeartbeatAt)
}

func TestOrganizationBillingClaimRechecksExpiryBeforeRepairing(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "repair-race-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-repair-race"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	now := common.GetTimestamp()
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ?", relayInfo.OrganizationBillingSessionId).UpdateColumns(map[string]any{"expires_at": now - 1}).Error)

	require.NoError(t, TouchOrganizationBillingSession(relayInfo, 30))
	claimed, err := claimExpiredOrganizationBillingSession(relayInfo.OrganizationBillingSessionId, now)
	require.NoError(t, err)
	require.Nil(t, claimed)

	var stored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&stored, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, stored.Status)
	require.Zero(t, stored.RepairAttempts)
	require.Greater(t, stored.ExpiresAt, now)
}

func TestOrganizationBillingLoadSessionRequiresMatchingSessionKey(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "session-key-match-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-session-key-match"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)

	mismatchedInfo := organizationBillingRelayInfo(token, organization.Id)
	mismatchedInfo.RequestId = "org-session-key-match"
	mismatchedInfo.OrganizationBillingSessionId = relayInfo.OrganizationBillingSessionId
	mismatchedInfo.OrganizationBillingSessionKey = "request:other-session"
	funding := &OrganizationFunding{relayInfo: mismatchedInfo}

	require.Error(t, funding.SettleWithToken(0))
	var stored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&stored, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, stored.Status)
}

func TestOrganizationBillingRepairDoesNotClaimTerminalSessions(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "repair-terminal-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	now := common.GetTimestamp()

	settledInfo := organizationBillingRelayInfo(token, organization.Id)
	settledInfo.RequestId = "org-repair-terminal-settled"
	settledSession, apiErr := NewBillingSession(&gin.Context{}, settledInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, settledSession.Settle(100))
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ?", settledInfo.OrganizationBillingSessionId).UpdateColumns(map[string]any{"expires_at": now - 1}).Error)

	refundedInfo := organizationBillingRelayInfo(token, organization.Id)
	refundedInfo.RequestId = "org-repair-terminal-refunded"
	refundedSession, apiErr := NewBillingSession(&gin.Context{}, refundedInfo, 50)
	require.Nil(t, apiErr)
	require.NoError(t, refundedSession.funding.(*OrganizationFunding).RefundWithToken())
	require.NoError(t, model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ?", refundedInfo.OrganizationBillingSessionId).UpdateColumns(map[string]any{"expires_at": now - 1}).Error)

	claimed, err := ClaimExpiredOrganizationBillingSessions(10, now)
	require.NoError(t, err)
	require.Empty(t, claimed)

	var settledStored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&settledStored, settledInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, settledStored.Status)
	require.Zero(t, settledStored.RepairAttempts)

	var refundedStored model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&refundedStored, refundedInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusRefunded, refundedStored.Status)
	require.Zero(t, refundedStored.RepairAttempts)
}

func TestOrganizationBillingSessionReferencePersistsToTask(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-session-reference-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-task-session-reference"
	relayInfo.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: 7}
	apiErr := PreConsumeBilling(&gin.Context{}, 100, relayInfo)
	require.Nil(t, apiErr)
	require.NotNil(t, relayInfo)

	task := model.InitTask(constant.TaskPlatformSuno, relayInfo)

	require.Equal(t, relayInfo.OrganizationBillingSessionId, task.OrganizationBillingSessionId)
	require.Equal(t, relayInfo.OrganizationBillingSessionKey, task.OrganizationBillingSessionKey)
}

func TestOrganizationBillingRefundDoesNotMakeUsedQuotaNegative(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	require.NoError(t, PostConsumeQuota(relayInfo, 30, 0, false))

	require.NoError(t, PostConsumeQuota(relayInfo, -100, 0, false))

	var stored model.Organization
	require.NoError(t, model.DB.First(&stored, organization.Id).Error)
	require.Zero(t, stored.UsedQuota)
}

func TestOrganizationBillingConcurrentConsumeDoesNotLoseUpdates(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 100000})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Updates(map[string]any{"quota": 100000, "used_quota": 0, "request_count": 0}).Error)

	const workers = 20
	const quota = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- ConsumeOrganizationQuotaWithRequestCount(organizationBillingRelayInfo(token, organization.Id), quota, true)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var stored model.Organization
	require.NoError(t, model.DB.First(&stored, organization.Id).Error)
	require.Equal(t, workers*quota, stored.UsedQuota)
	require.Equal(t, workers, stored.RequestCount)
}

func TestOrganizationBillingConcurrentConsumeStopsAtQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "billing-key", ExpiredTime: -1, RemainQuota: 100000})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Updates(map[string]any{"quota": 25, "used_quota": 0, "request_count": 0}).Error)

	const workers = 10
	const quota = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- ConsumeOrganizationQuotaWithRequestCount(organizationBillingRelayInfo(token, organization.Id), quota, true)
		}()
	}
	wg.Wait()
	close(errs)
	var successCount int
	for err := range errs {
		if err == nil {
			successCount++
		} else {
			require.ErrorContains(t, err, "organization quota is not enough")
		}
	}

	var stored model.Organization
	require.NoError(t, model.DB.First(&stored, organization.Id).Error)
	require.Equal(t, 5, successCount)
	require.Equal(t, 25, stored.UsedQuota)
	require.Equal(t, successCount, stored.RequestCount)
}

// TestOrganizationBillingRecordSnapshotsAnchorAndRateAt 锁定账本记录的结算快照：
// 锚定币种按会话模型快照，汇率解析时间取会话结算时间（SettledAt），
// 退款记录继承同一会话的 SettledAt——否则退款会按「退款时刻」解析汇率，
// 跨越汇率变更时冲销金额对不上。
func TestOrganizationBillingRecordSnapshotsAnchorAndRateAt(t *testing.T) {
	_, _, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "snapshot-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 902, Type: constant.ChannelTypeOpenAI, Key: "snapshot-channel-key", Status: common.ChannelStatusEnabled, Name: "snapshot-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "usd-model", ChannelId: 902, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	require.Equal(t, model.VendorPriceAnchorUSD, model.GetModelPriceAnchor("usd-model"))

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		ModelName:      "usd-model",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      12345,
	}
	before, after := *organization, *organization
	anchor := resolveOrganizationBillingPriceAnchor(session.ModelName)
	require.Equal(t, model.VendorPriceAnchorUSD, anchor)
	builder := buildOrganizationBillingRecordFromSession(session, "settle:1", model.OrganizationBillingRecordTypeSettle, 10, 20, before, after, 99999, anchor)
	require.Equal(t, model.VendorPriceAnchorUSD, builder.PriceAnchor)
	require.Equal(t, int64(12345), builder.RateAt)

	refund := buildOrganizationBillingRecordFromSession(session, "refund:1", model.OrganizationBillingRecordTypeRefund, -10, -20, before, after, 99999, anchor)
	require.Equal(t, model.VendorPriceAnchorUSD, refund.PriceAnchor)
	require.Equal(t, int64(12345), refund.RateAt)
}

// TestOrganizationBillingRecordRateAtFallsBackToNow 锁定历史会话（SettledAt=0）的回落：
// 没有结算时间时用记录创建时间，rate_at 不能停在 0 以外的地方。
func TestOrganizationBillingRecordRateAtFallsBackToNow(t *testing.T) {
	_, _, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		ModelName:      "unknown-model",
		Status:         model.OrganizationBillingSessionStatusSettled,
	}
	before, after := *organization, *organization
	anchor := resolveOrganizationBillingPriceAnchor(session.ModelName)
	record := buildOrganizationBillingRecordFromSession(session, "settle:1", model.OrganizationBillingRecordTypeSettle, 0, 0, before, after, 777, anchor)
	require.Equal(t, model.VendorPriceAnchorCNY, record.PriceAnchor)
	require.Equal(t, int64(777), record.RateAt)
}

// TestOrganizationBillingRecordEmptyModelNameLeavesAnchorEmpty 锁定缺失模型名的场景：
// 会话没带模型名时无法判断锚定，留空让消费日志回填；不能猜测成 CNY，
// 否则回填的 CASE 永远不会改写这行（它只补空串）。
func TestOrganizationBillingRecordEmptyModelNameLeavesAnchorEmpty(t *testing.T) {
	_, _, organization := createOrganizationTokenTestOrg(t)
	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      321,
	}
	before, after := *organization, *organization
	anchor := resolveOrganizationBillingPriceAnchor(session.ModelName)
	record := buildOrganizationBillingRecordFromSession(session, "settle:1", model.OrganizationBillingRecordTypeSettle, 0, 0, before, after, 999, anchor)
	require.Empty(t, record.PriceAnchor)
	require.Equal(t, int64(321), record.RateAt)
}

// TestOrganizationBillingRefundInheritsSettleAnchorAfterVendorFlip 锁定跨供应商锚定变更的冲销：
// 结算后供应商从 USD 切回 CNY，退款仍必须按 settle 记录的锚定与汇率时间冲销，
// 否则 settlement(settle)+settlement(refund) 不为零。
func TestOrganizationBillingRefundCreatedAtCoversInheritedRateAt(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "refund-rate-month-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-refund-rate-month"
	relayInfo.OriginModelName = "unknown-model"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, session.Settle(100))

	funding := session.funding.(*OrganizationFunding)
	require.NotNil(t, funding.session)
	future := common.GetTimestamp() + 3600
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, funding.session.Id).Error)
	require.NoError(t, model.DB.Model(&storedSession).Update("settled_at", future).Error)
	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", funding.session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.NoError(t, model.DB.Model(&settleRecord).Updates(map[string]any{"price_anchor": model.VendorPriceAnchorUSD, "rate_at": future}).Error)

	require.NoError(t, funding.RefundWithToken())

	var refundRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", funding.session.Id, model.OrganizationBillingRecordTypeRefund).First(&refundRecord).Error)
	require.Equal(t, future, refundRecord.RateAt)
	require.GreaterOrEqual(t, refundRecord.CreatedAt, refundRecord.RateAt, "refund 必须落在其继承的 rate_at 所在窗口")
}

// TestOrganizationBillingReplaySettledSessionRepairsMissingSnapshot 锁定已结算会话
// 重放时的补写：之前因瞬时故障写成空锚定的 settle 记录，重放相同金额的结算不能
// 在幂等早退分支直接返回，必须用当前元数据补齐快照。
func TestOrganizationBillingReplaySettledSessionRepairsMissingSnapshot(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "replay-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 906, Type: constant.ChannelTypeOpenAI, Key: "replay-channel-key", Status: common.ChannelStatusEnabled, Name: "replay-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "replay-usd-model", ChannelId: 906, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "replay-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "replay-anchor-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "replay-anchor-session"
	relayInfo.OriginModelName = "replay-usd-model"
	funding := &OrganizationFunding{relayInfo: relayInfo}
	require.NoError(t, funding.PreConsumeWithToken(100))
	require.NoError(t, funding.SettleWithTokenActual(100))

	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", funding.session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor)
	require.NoError(t, model.DB.Model(&settleRecord).Update("price_anchor", "").Error)

	require.NoError(t, funding.SettleWithTokenActual(100), "同金额重放应保持幂等")
	require.NoError(t, model.DB.First(&settleRecord, settleRecord.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor, "重放必须补齐缺失的结算快照")
}

// TestOrganizationBillingSettleFallsBackToPreConsumeAnchorWhenMetadataLookupFails
// 锁定 settle 元数据查询瞬时失败时的锚定保底：使用预扣时已落库的锚定快照，
// 避免之后供应商改锚定后补偿任务把新锚定写到原结算时间。
func TestOrganizationBillingSettleFallsBackToPreConsumeAnchorWhenMetadataLookupFails(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "settle-fallback-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 910, Type: constant.ChannelTypeOpenAI, Key: "settle-fallback-channel-key", Status: common.ChannelStatusEnabled, Name: "settle-fallback-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "settle-fallback-usd-model", ChannelId: 910, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "settle-fallback-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "settle-fallback-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "settle-fallback-session"
	relayInfo.OriginModelName = "settle-fallback-usd-model"
	funding := &OrganizationFunding{relayInfo: relayInfo}
	require.NoError(t, funding.PreConsumeWithToken(100))

	// 预扣后 vendor 改成 CNY，并让 settle 的 Vendor 元数据查询瞬时失败。
	require.NoError(t, model.DB.Model(&model.Vendor{}).Where("id = ?", usdVendor.Id).Update("price_anchor", model.VendorPriceAnchorCNY).Error)
	failVendor := true
	callbackName := "test:fail_settle_anchor_lookup"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failVendor || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		_ = tx.AddError(errors.New("transient settle vendor lookup failure"))
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	require.NoError(t, funding.SettleWithTokenActual(100))
	failVendor = false

	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", funding.session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor, "settle 元数据失败时使用预扣快照")
}

// TestOrganizationBillingSettleKeepsDefaultVendorAnchorAfterAbilityDisabled 锁定
// 没有 models 元数据、只靠默认供应商规则解析的模型：请求开始后 Ability 被停用，
// 结算仍必须按默认供应商的 USD 锚定写入，而不是回落 CNY。
func TestOrganizationBillingSettleKeepsDefaultVendorAnchorAfterAbilityDisabled(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "OpenAI", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 911, Type: constant.ChannelTypeOpenAI, Key: "default-vendor-disabled-channel-key", Status: common.ChannelStatusEnabled, Name: "default-vendor-disabled-channel"}).Error)
	modelName := "gpt-4o-unlisted-disabled-ability"
	ability := model.Ability{Group: "default", Model: modelName, ChannelId: 911, Enabled: true}
	require.NoError(t, model.DB.Create(&ability).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "default-vendor-disabled-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "default-vendor-disabled-session"
	relayInfo.OriginModelName = modelName
	funding := &OrganizationFunding{relayInfo: relayInfo}
	require.NoError(t, funding.PreConsumeWithToken(0))

	require.NoError(t, model.DB.Model(&model.Ability{}).
		Where("model = ? AND channel_id = ?", ability.Model, ability.ChannelId).
		Update("enabled", false).Error)
	model.InvalidatePricingCache()

	require.NoError(t, funding.SettleWithTokenActual(100))
	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", funding.session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor, "停用 Ability 后默认供应商 USD 锚定仍须保留")
}

func TestOrganizationBillingRefundInheritsSettleAnchorAfterVendorFlip(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "flip-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 904, Type: constant.ChannelTypeOpenAI, Key: "flip-channel-key", Status: common.ChannelStatusEnabled, Name: "flip-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "flip-usd-model", ChannelId: 904, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "flip-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	require.Equal(t, model.VendorPriceAnchorUSD, model.GetModelPriceAnchor("flip-usd-model"))

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "flip-anchor-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "flip-anchor-session"
	relayInfo.OriginModelName = "flip-usd-model"
	funding := &OrganizationFunding{relayInfo: relayInfo}

	require.NoError(t, funding.PreConsumeWithToken(80))
	require.NoError(t, funding.SettleWithTokenActual(100))

	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, funding.session.Id).Error)
	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor)
	require.Equal(t, session.SettledAt, settleRecord.RateAt)
	require.Equal(t, 100, settleRecord.UsageQuota)

	// 供应商改锚：退款不能再按退款时刻重新解析供应商锚定。
	require.NoError(t, model.DB.Model(&model.Vendor{}).Where("id = ?", usdVendor.Id).Update("price_anchor", model.VendorPriceAnchorCNY).Error)
	model.InvalidatePricingCache()
	require.Equal(t, model.VendorPriceAnchorCNY, model.GetModelPriceAnchor("flip-usd-model"))

	require.NoError(t, funding.RefundWithToken())

	var refundRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", session.Id, model.OrganizationBillingRecordTypeRefund).First(&refundRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, refundRecord.PriceAnchor)
	require.Equal(t, settleRecord.RateAt, refundRecord.RateAt)
	require.Equal(t, -100, refundRecord.UsageQuota)

	// 同一锚定 + 同一 rate_at：settle 与 refund 的结算金额互相抵消。
	var records []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ?", session.Id).Find(&records).Error)
	var usdQuota, cnyQuota int64
	for _, record := range records {
		if record.PriceAnchor == model.VendorPriceAnchorUSD {
			usdQuota += int64(record.UsageQuota)
		} else {
			cnyQuota += int64(record.UsageQuota)
		}
	}
	quotaPerUnit, err := organizationSettlementQuotaPerUnit()
	require.NoError(t, err)
	_, settlement := organizationSettlementAmounts(usdQuota, cnyQuota, 7.2, 7.1, quotaPerUnit)
	require.True(t, settlement.IsZero(), "settlement(settle)+settlement(refund) must be zero, got %s", settlement)
}

// TestOrganizationBillingRecordBackfillsPriceAnchorFromConsumeLog 锁定日志回填：
// 上线前的历史账本行没有锚定（空串，等同 CNY），消费日志带回模型名后补一次快照；
// 已有锚定的记录保持不动，避免改写历史口径。
func TestOrganizationBillingRecordBackfillsPriceAnchorFromConsumeLog(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "backfill-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 903, Type: constant.ChannelTypeOpenAI, Key: "backfill-channel-key", Status: common.ChannelStatusEnabled, Name: "backfill-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "backfill-usd-model", ChannelId: 903, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "backfill-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "backfill-anchor-session",
		ModelName:      "unknown-at-settle",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      555,
	}
	require.NoError(t, model.DB.Create(&session).Error)
	// 直接落一条锚定为空的记录，模拟 settle 时模型名缺失（rate_at 已有值）的新行。
	legacyRecord := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "settle:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeSettle,
		ModelName:      session.ModelName,
		RateAt:         session.SettledAt,
		CreatedAt:      600,
	}
	require.NoError(t, model.DB.Create(&legacyRecord).Error)
	// 同一会话的历史退款行同样可能锚定为空；回填要与 settle 口径一致。
	legacyRefund := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "refund:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeRefund,
		ModelName:      session.ModelName,
		UsageQuota:     -100,
		RateAt:         session.SettledAt,
		CreatedAt:      601,
	}
	require.NoError(t, model.DB.Create(&legacyRefund).Error)

	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		ModelName:                    "backfill-usd-model",
		TokenName:                    "backfill-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})

	var stored model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&stored, legacyRecord.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)
	require.Equal(t, "backfill-usd-model", stored.ModelName)
	require.Equal(t, int64(555), stored.RateAt)
	var storedRefund model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedRefund, legacyRefund.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedRefund.PriceAnchor)
	require.Equal(t, -100, storedRefund.UsageQuota)

	// 已快照过的记录不再被回填改写：换个模型名再写日志，锚定保持首次快照的值。
	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		ModelName:                    "unknown-at-settle",
		TokenName:                    "backfill-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})
	require.NoError(t, model.DB.First(&stored, legacyRecord.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)
}

// TestOrganizationBillingRecordDoesNotBackfillHistoricalAnchor 锁定历史行边界：
// price_anchor=” 且 rate_at=0 的历史行必须保持空锚定（站点汇率），
// 即使消费日志后来带回了 USD 锚定模型的模型名也不能被追溯改成 USD。
func TestOrganizationBillingRecordDoesNotBackfillHistoricalAnchor(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "historical-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 906, Type: constant.ChannelTypeOpenAI, Key: "historical-channel-key", Status: common.ChannelStatusEnabled, Name: "historical-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "historical-usd-model", ChannelId: 906, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "historical-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "historical-anchor-session",
		ModelName:      "unknown-at-settle",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      700,
	}
	require.NoError(t, model.DB.Create(&session).Error)
	historicalSettle := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "settle:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeSettle,
		ModelName:      session.ModelName,
		CreatedAt:      701,
	}
	require.NoError(t, model.DB.Create(&historicalSettle).Error)
	historicalRefund := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "refund:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeRefund,
		ModelName:      session.ModelName,
		UsageQuota:     -100,
		CreatedAt:      702,
	}
	require.NoError(t, model.DB.Create(&historicalRefund).Error)

	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		ModelName:                    "historical-usd-model",
		TokenName:                    "historical-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})

	var storedSettle, storedRefund model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedSettle, historicalSettle.Id).Error)
	require.Empty(t, storedSettle.PriceAnchor, "历史 settle 行不能被回填成 USD")
	require.Equal(t, "historical-usd-model", storedSettle.ModelName)
	require.Zero(t, storedSettle.RateAt)
	require.NoError(t, model.DB.First(&storedRefund, historicalRefund.Id).Error)
	require.Empty(t, storedRefund.PriceAnchor, "历史 refund 行不能被回填成 USD")
	require.Zero(t, storedRefund.RateAt)
}

func TestResolveOrganizationBillingPriceAnchorLeavesBlankOnPricingFailure(t *testing.T) {
	createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	vendor := model.Vendor{Name: "anchor-resolve-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&vendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 905, Type: constant.ChannelTypeOpenAI, Key: "anchor-resolve-channel-key", Status: common.ChannelStatusEnabled, Name: "anchor-resolve-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "anchor-resolve-usd-model", ChannelId: 905, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "anchor-resolve-usd-model", VendorID: vendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	require.Equal(t, model.VendorPriceAnchorUSD, resolveOrganizationBillingPriceAnchor("anchor-resolve-usd-model"))

	model.InvalidatePricingCache()
	failPreload := true
	callbackName := "test:fail_resolve_anchor_refresh"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failPreload || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		_ = tx.AddError(errors.New("transient pricing preload failure"))
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	require.Empty(t, resolveOrganizationBillingPriceAnchor("anchor-resolve-usd-model"), "刷新失败不能把旧锚定写入快照")
	failPreload = false
	require.Equal(t, model.VendorPriceAnchorUSD, resolveOrganizationBillingPriceAnchor("anchor-resolve-usd-model"))
}

func TestOrganizationBillingBackfillRefundInheritsSettleAnchor(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "backfill-inherit-anchor-session",
		ModelName:      "settled-usd-model",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      555,
	}
	require.NoError(t, model.DB.Create(&session).Error)
	settle := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "settle:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeSettle,
		ModelName:      session.ModelName,
		PriceAnchor:    model.VendorPriceAnchorUSD,
		RateAt:         session.SettledAt,
		CreatedAt:      600,
	}
	require.NoError(t, model.DB.Create(&settle).Error)
	refund := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "refund:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeRefund,
		ModelName:      session.ModelName,
		UsageQuota:     -100,
		RateAt:         session.SettledAt,
		CreatedAt:      100,
	}
	require.NoError(t, model.DB.Create(&refund).Error)

	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		ModelName:                    "unknown-current-model",
		TokenName:                    "backfill-inherit-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})

	var storedSettle, storedRefund model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedSettle, settle.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedSettle.PriceAnchor)
	require.NoError(t, model.DB.First(&storedRefund, refund.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedRefund.PriceAnchor, "refund 必须继承 settle 的锚定，不能按当前模型锚定改写")
	require.Equal(t, storedSettle.RateAt, storedRefund.RateAt)
	require.Equal(t, storedSettle.RateAt, storedRefund.CreatedAt, "refund 的 created_at 必须覆盖继承的 rate_at 所在窗口")
}

func TestOrganizationBillingBackfillSkipsAnchorWhenPricingRefreshFails(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	vendor := model.Vendor{Name: "backfill-failure-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&vendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 907, Type: constant.ChannelTypeOpenAI, Key: "backfill-failure-channel-key", Status: common.ChannelStatusEnabled, Name: "backfill-failure-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "backfill-failure-usd-model", ChannelId: 907, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "backfill-failure-usd-model", VendorID: vendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "backfill-failure-anchor-session",
		ModelName:      "missing-at-settle",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      555,
	}
	require.NoError(t, model.DB.Create(&session).Error)
	settle := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "settle:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeSettle,
		ModelName:      session.ModelName,
		RateAt:         session.SettledAt,
		CreatedAt:      600,
	}
	require.NoError(t, model.DB.Create(&settle).Error)
	refund := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "refund:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeRefund,
		ModelName:      session.ModelName,
		UsageQuota:     -100,
		RateAt:         session.SettledAt,
		CreatedAt:      601,
	}
	require.NoError(t, model.DB.Create(&refund).Error)

	failPreload := true
	callbackName := "test:fail_backfill_anchor_refresh"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failPreload || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		_ = tx.AddError(errors.New("transient pricing preload failure"))
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		PromptTokens:                 7,
		CompletionTokens:             11,
		ModelName:                    "backfill-failure-usd-model",
		TokenName:                    "backfill-failure-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})

	var storedSettle, storedRefund model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedSettle, settle.Id).Error)
	require.Empty(t, storedSettle.PriceAnchor, "刷新失败时不能写入错误/过期锚定")
	require.Equal(t, 7, storedSettle.PromptTokens)
	require.Equal(t, "backfill-failure-usd-model", storedSettle.ModelName)
	require.NoError(t, model.DB.First(&storedRefund, refund.Id).Error)
	require.Empty(t, storedRefund.PriceAnchor)

	failPreload = false
	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		PromptTokens:                 7,
		CompletionTokens:             11,
		ModelName:                    "backfill-failure-usd-model",
		TokenName:                    "backfill-failure-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})
	require.NoError(t, model.DB.First(&storedSettle, settle.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedSettle.PriceAnchor)
	require.NoError(t, model.DB.First(&storedRefund, refund.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedRefund.PriceAnchor)
}

// TestOrganizationBillingBackfillPreservesUsageWhenSnapshotRollsBack 锁定消费日志
// 回填的两段提交：refund 快照更新失败时 settle/refund 快照事务回滚，但已提交的
// token 用量不能被一起回滚。
func TestOrganizationBillingBackfillPreservesUsageWhenSnapshotRollsBack(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	vendor := model.Vendor{Name: "backfill-rollback-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&vendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 908, Type: constant.ChannelTypeOpenAI, Key: "backfill-rollback-channel-key", Status: common.ChannelStatusEnabled, Name: "backfill-rollback-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "backfill-rollback-usd-model", ChannelId: 908, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "backfill-rollback-usd-model", VendorID: vendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	session := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "backfill-rollback-anchor-session",
		ModelName:      "missing-at-settle",
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      555,
	}
	require.NoError(t, model.DB.Create(&session).Error)
	settle := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "settle:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeSettle,
		ModelName:      session.ModelName,
		RateAt:         session.SettledAt,
		CreatedAt:      600,
	}
	require.NoError(t, model.DB.Create(&settle).Error)
	refund := model.OrganizationBillingRecord{
		OrganizationId: organization.Id,
		SessionId:      session.Id,
		RecordKey:      "refund:" + strconv.Itoa(session.Id),
		RecordType:     model.OrganizationBillingRecordTypeRefund,
		ModelName:      session.ModelName,
		UsageQuota:     -100,
		RateAt:         session.SettledAt,
		CreatedAt:      601,
	}
	require.NoError(t, model.DB.Create(&refund).Error)

	require.NoError(t, model.DB.Exec(`CREATE TRIGGER test_fail_refund_backfill BEFORE UPDATE ON organization_billing_records WHEN OLD.record_type = 'refund' BEGIN SELECT RAISE(ABORT, 'refund update failed'); END`).Error)
	t.Cleanup(func() { _ = model.DB.Exec("DROP TRIGGER IF EXISTS test_fail_refund_backfill").Error })

	model.RecordConsumeLog(&gin.Context{}, member.Id, model.RecordConsumeLogParams{
		PromptTokens:                 7,
		CompletionTokens:             11,
		ModelName:                    "backfill-rollback-usd-model",
		TokenName:                    "backfill-rollback-token",
		Group:                        "default",
		BillingAccountType:           model.AccountContextTypeOrganization,
		OrganizationId:               organization.Id,
		OrganizationBillingSessionId: session.Id,
	})

	var storedSettle, storedRefund model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedSettle, settle.Id).Error)
	require.Empty(t, storedSettle.PriceAnchor, "refund 更新失败时快照事务必须回滚")
	require.Equal(t, 7, storedSettle.PromptTokens, "快照失败不能回滚已提交的 token 用量")
	require.Equal(t, 11, storedSettle.CompletionTokens)
	require.Equal(t, 18, storedSettle.TokenCount)
	require.Equal(t, "backfill-rollback-usd-model", storedSettle.ModelName)
	require.Equal(t, "backfill-rollback-token", storedSettle.TokenName)
	require.NoError(t, model.DB.First(&storedRefund, refund.Id).Error)
	require.Empty(t, storedRefund.PriceAnchor)
}

func TestOrganizationRelayLogFieldsComplete(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "log-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	common.LogConsumeEnabled = true
	relayInfo.OrganizationBillingSessionId = 7
	relayInfo.OrganizationBillingSessionKey = "request:log-key"

	model.RecordConsumeLog(&gin.Context{}, relayInfo.UserId, RelayConsumeLogParams(relayInfo, model.RecordConsumeLogParams{TokenId: token.Id, TokenName: token.Name, Quota: 3}))

	var log model.Log
	require.NoError(t, model.LOG_DB.Where("token_id = ?", token.Id).First(&log).Error)
	require.Equal(t, model.AccountContextTypeOrganization, log.ScopeType)
	require.Equal(t, organization.Id, log.ScopeId)
	require.Equal(t, model.AccountContextTypeOrganization, log.BillingAccountType)
	require.Equal(t, organization.Id, log.BillingAccountId)
	require.Equal(t, organization.Id, log.OrganizationId)
	require.Equal(t, token.CreatorUserId, log.CreatorUserId)
	require.Equal(t, token.ResponsibleUserId, log.ResponsibleUserId)
	require.Equal(t, organization.Name, log.OrganizationName)
	require.Equal(t, "org-token-member", log.CreatorName)
	require.Equal(t, "org-token-member", log.ResponsibleName)
	require.Equal(t, relayInfo.OrganizationBillingSessionId, log.OrganizationBillingSessionId)
	require.Equal(t, relayInfo.OrganizationBillingSessionKey, log.OrganizationBillingSessionKey)
}

func organizationBillingRelayInfo(token *model.Token, organizationId int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:             token.ResponsibleUserId,
		TokenId:            token.Id,
		TokenKey:           token.Key,
		TokenUnlimited:     token.UnlimitedQuota,
		ScopeType:          model.AccountContextTypeOrganization,
		ScopeId:            organizationId,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organizationId,
		OrganizationId:     organizationId,
		ActorUserId:        token.ResponsibleUserId,
		CreatorUserId:      token.CreatorUserId,
		ResponsibleUserId:  token.ResponsibleUserId,
	}
}
