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
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaykittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 源分支把这组断言挂在 EnsureRelayQuotaAvailable 上；cuberouter 的调用点统一走
// PreConsumeBilling -> NewBillingSession -> FundingSource.PreConsume，所以这里
// 直接对着真实入口断言同一组契约：额度检查必须看对账本。
func TestOrganizationTaskQuotaCheckIgnoresResponsiblePersonalQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Update("quota", 0).Error)
	relayInfo := &relaycommon.RelayInfo{
		UserId:             member.Id,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organization.Id,
		OrganizationId:     organization.Id,
		RequestId:          "org-task-quota-personal",
	}

	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)

	require.Nil(t, apiErr)
	require.NotNil(t, session)
}

func TestPersonalTaskQuotaCheckStillUsesUserQuota(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "personal-task-quota", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
	relayInfo := &relaycommon.RelayInfo{UserId: user.Id, BillingAccountType: model.AccountContextTypePersonal, BillingAccountId: user.Id}

	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)

	require.NotNil(t, apiErr)
	require.Equal(t, relaykittypes.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
}

func TestOrganizationTaskQuotaCheckRejectsInsufficientTokenQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "limited-task-key", ExpiredTime: -1, RemainQuota: 50})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "limited-task-key"

	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)

	require.NotNil(t, apiErr)
	require.Contains(t, apiErr.Error(), "token quota")
}

func TestOrganizationTaskQuotaCheckAllowsUnlimitedTokenQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "unlimited-task-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "unlimited-task-key"

	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)

	require.Nil(t, apiErr)
	require.NotNil(t, session)
}

func TestOrganizationTaskRefundReturnsQuotaToOrganizationAndToken(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	const personalQuota = 500
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Update("quota", personalQuota).Error)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-task-refund-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	task := &model.Task{
		UserId:             member.Id,
		Quota:              100,
		TaskID:             "org-task-refund",
		TokenId:            token.Id,
		TokenKey:           token.Key,
		TokenUnlimited:     token.UnlimitedQuota,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organization.Id,
		OrganizationId:     organization.Id,
		ScopeType:          model.AccountContextTypeOrganization,
		ScopeId:            organization.Id,
		ResponsibleUserId:  member.Id,
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{
			ExactQuota:         "100.5",
			BillingRuleVersion: common.BillingRuleVersionA1,
		}},
	}
	require.NoError(t, model.DB.Create(task).Error)
	relayInfo := TaskBillingRelayInfo(task)
	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))
	staleTask := *task

	require.True(t, RefundTaskQuota(context.Background(), task, "test"))

	require.Zero(t, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	require.Empty(t, task.PrivateData.BillingContext.ExactQuota)

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, member.Id).Error)
	require.Equal(t, personalQuota, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
	require.Zero(t, storedUser.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Zero(t, storedTask.Quota)
	require.NotNil(t, storedTask.PrivateData.BillingContext)
	require.Empty(t, storedTask.PrivateData.BillingContext.ExactQuota)
	require.Equal(t, common.BillingRuleVersionA1, storedTask.PrivateData.BillingContext.BillingRuleVersion)
	require.Zero(t, countLogs(t))

	// A reloaded/stale copy carrying the old nonzero quota must not refund twice.
	require.True(t, RefundTaskQuota(context.Background(), &staleTask, "stale retry"))
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))

	var recordsBefore int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("organization_id = ?", organization.Id).Count(&recordsBefore).Error)

	require.True(t, RefundTaskQuota(context.Background(), &storedTask, "retry"))

	var recordsAfter int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("organization_id = ?", organization.Id).Count(&recordsAfter).Error)
	require.Equal(t, recordsBefore, recordsAfter)
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))
}

func TestOrganizationTaskSessionFailureWritesPreConsumeAndRefundLedger(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-task-session-refund-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-task-session-refund"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "org-task-session-refund",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{
			ExactQuota:         "100.5",
			BillingRuleVersion: common.BillingRuleVersionA1,
		}},
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, RefundTaskQuota(context.Background(), task, "test"))

	require.Zero(t, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	require.Empty(t, task.PrivateData.BillingContext.ExactQuota)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Zero(t, storedTask.Quota)
	require.NotNil(t, storedTask.PrivateData.BillingContext)
	require.Empty(t, storedTask.PrivateData.BillingContext.ExactQuota)
	require.Equal(t, common.BillingRuleVersionA1, storedTask.PrivateData.BillingContext.BillingRuleVersion)

	var records []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ?", relayInfo.OrganizationBillingSessionId).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
	require.Equal(t, model.OrganizationBillingRecordTypePreConsume, records[0].RecordType)
	require.Equal(t, 100, records[0].UsedQuotaDelta)
	require.Zero(t, records[0].UsageQuota)
	require.Equal(t, model.OrganizationBillingRecordTypeRefund, records[1].RecordType)
	require.Equal(t, -100, records[1].UsedQuotaDelta)
	require.Zero(t, records[1].UsageQuota)
	require.Zero(t, countLogs(t))

	require.True(t, RefundTaskQuota(context.Background(), &storedTask, "retry"))
	require.NoError(t, model.DB.Where("session_id = ?", relayInfo.OrganizationBillingSessionId).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
}

func TestOrganizationTaskAdjustQuotaChargesOrganizationAndTokenOnly(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-task-adjust-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	task := &model.Task{
		UserId:             member.Id,
		Quota:              100,
		TaskID:             "org-task-adjust",
		ChannelId:          0,
		TokenId:            token.Id,
		TokenKey:           token.Key,
		TokenUnlimited:     token.UnlimitedQuota,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organization.Id,
		OrganizationId:     organization.Id,
		ScopeType:          model.AccountContextTypeOrganization,
		ScopeId:            organization.Id,
		ResponsibleUserId:  member.Id,
	}
	require.NoError(t, model.DB.Create(task).Error)
	relayInfo := TaskBillingRelayInfo(task)
	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))

	RecalculateTaskQuota(context.Background(), task, TaskQuotaCharge{Quota: 150, Exact: decimal.NewFromInt(150)}, "test")

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+150, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, member.Id).Error)
	require.Zero(t, storedUser.UsedQuota)
	require.Zero(t, storedUser.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 850, storedToken.RemainQuota)
	require.Equal(t, 150, storedToken.UsedQuota)
}

func TestOrganizationTaskRecalculateUpdatesExactQuotaState(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-task-recalc-exact", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-task-recalc-exact"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "org-task-recalc-exact",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{
			ExactQuota:         "100.5",
			BillingRuleVersion: common.BillingRuleVersionA1,
		}},
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(context.Background(), task, TaskQuotaCharge{
		Quota: 140,
		Exact: decimal.RequireFromString("140.25"),
	}, "org exact update")

	var stored model.Task
	require.NoError(t, model.DB.First(&stored, task.ID).Error)
	require.Equal(t, 140, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	require.Equal(t, "140.25", stored.PrivateData.BillingContext.ExactQuota)
	require.False(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
}

func TestOrganizationTaskRecalculateClearsExactWhenUnavailable(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-task-recalc-exact-unavailable", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-task-recalc-exact-unavailable"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "org-task-recalc-exact-unavailable",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{
			ExactQuota:         "100.5",
			BillingRuleVersion: common.BillingRuleVersionA1,
		}},
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(context.Background(), task, TaskQuotaCharge{
		Quota:            140,
		ExactUnavailable: true,
	}, "org exact unavailable")

	var stored model.Task
	require.NoError(t, model.DB.First(&stored, task.ID).Error)
	require.Equal(t, 140, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	require.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	require.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
}

func TestOrganizationMidjourneyRefundReturnsQuotaToOrganizationAndToken(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	const personalQuota = 500
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Update("quota", personalQuota).Error)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-mj-refund-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	task := &model.Midjourney{
		UserId:             member.Id,
		Quota:              100,
		MjId:               "org-mj-refund",
		TokenId:            token.Id,
		TokenKey:           token.Key,
		TokenUnlimited:     token.UnlimitedQuota,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organization.Id,
		OrganizationId:     organization.Id,
		ScopeType:          model.AccountContextTypeOrganization,
		ScopeId:            organization.Id,
		ResponsibleUserId:  member.Id,
	}
	require.NoError(t, model.DB.Create(task).Error)
	relayInfo := MidjourneyBillingRelayInfo(task)
	require.NoError(t, PostConsumeQuota(relayInfo, 100, 0, false))
	staleTask := *task

	require.True(t, RefundMidjourneyQuota(context.Background(), task, "test"))

	require.Zero(t, task.Quota)

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, member.Id).Error)
	require.Equal(t, personalQuota, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
	require.Zero(t, storedUser.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)

	var storedTask model.Midjourney
	require.NoError(t, model.DB.First(&storedTask, task.Id).Error)
	require.Zero(t, storedTask.Quota)
	require.Equal(t, token.Id, storedTask.TokenId)
	require.Zero(t, countLogs(t))

	require.True(t, RefundMidjourneyQuota(context.Background(), &staleTask, "stale retry"))
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))

	var recordsBefore int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("organization_id = ?", organization.Id).Count(&recordsBefore).Error)

	require.True(t, RefundMidjourneyQuota(context.Background(), &storedTask, "retry"))

	var recordsAfter int64
	require.NoError(t, model.DB.Model(&model.OrganizationBillingRecord{}).Where("organization_id = ?", organization.Id).Count(&recordsAfter).Error)
	require.Equal(t, recordsBefore, recordsAfter)
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrg.RequestCount)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))
}

func TestRefundMidjourneyQuotaOrganizationSessionClearsPersistedQuota(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	const personalQuota = 500
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Update("quota", personalQuota).Error)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-mj-session-refund-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-mj-session-refund"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Midjourney{
		UserId:                        member.Id,
		Quota:                         100,
		MjId:                          "org-mj-session-refund",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, RefundMidjourneyQuota(context.Background(), task, "test"))

	require.Zero(t, task.Quota)

	var storedTask model.Midjourney
	require.NoError(t, model.DB.First(&storedTask, task.Id).Error)
	require.Zero(t, storedTask.Quota)

	var records []model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ?", relayInfo.OrganizationBillingSessionId).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
	require.Equal(t, model.OrganizationBillingRecordTypePreConsume, records[0].RecordType)
	require.Equal(t, 100, records[0].UsedQuotaDelta)
	require.Equal(t, model.OrganizationBillingRecordTypeRefund, records[1].RecordType)
	require.Equal(t, -100, records[1].UsedQuotaDelta)

	var storedOrg model.Organization
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, member.Id).Error)
	require.Equal(t, personalQuota, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
	require.Zero(t, storedUser.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))

	require.True(t, RefundMidjourneyQuota(context.Background(), &storedTask, "retry"))
	require.NoError(t, model.DB.Where("session_id = ?", relayInfo.OrganizationBillingSessionId).Order("id asc").Find(&records).Error)
	require.Len(t, records, 2)
	require.NoError(t, model.DB.First(&storedOrg, organization.Id).Error)
	require.Equal(t, organization.UsedQuota, storedOrg.UsedQuota)
	storedToken, err = model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 1000, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
	require.Zero(t, countLogs(t))
}

func TestOrganizationTaskSettleDifferentActualReplayConflictsWithoutMutation(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-settle-conflict-replay", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "task-settle-conflict-replay"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "task-settle-conflict-replay",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)
	require.NoError(t, session.Settle(140))

	_, err = SettleAsyncTaskOrganizationQuota(task, 160)

	require.EqualError(t, err, "organization idempotency conflict")
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrganization.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrganization.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
	var storedSession model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&storedSession, relayInfo.OrganizationBillingSessionId).Error)
	require.Equal(t, model.OrganizationBillingSessionStatusSettled, storedSession.Status)
	require.Equal(t, 140, storedSession.SettledQuota)
	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 100, storedTask.Quota)
}

func TestOrganizationTaskSettleCrashReplayFillsTaskQuotaOnly(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-settle-crash-replay", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "task-settle-crash-replay"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "task-settle-crash-replay",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)
	require.NoError(t, session.Settle(140))

	handled, err := SettleAsyncTaskOrganizationQuota(task, 140)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, task.UpdateQuota())
	handled, err = SettleAsyncTaskOrganizationQuota(task, 140)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, task.UpdateQuota())

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 140, storedTask.Quota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrganization.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrganization.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
}

func TestOrganizationTaskSettlePersistsPriceAnchorWithoutConsumeLog(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "task-anchor-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 908, Type: constant.ChannelTypeOpenAI, Key: "task-anchor-channel-key", Status: common.ChannelStatusEnabled, Name: "task-anchor-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "task-anchor-usd-model", ChannelId: 908, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "task-anchor-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-anchor-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "task-anchor-session"
	relayInfo.OriginModelName = "task-anchor-usd-model"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "task-anchor-session",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		Group:                         "default",
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)

	handled, err := SettleAsyncTaskOrganizationQuota(task, 120)
	require.NoError(t, err)
	require.True(t, handled)

	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", relayInfo.OrganizationBillingSessionId, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor)
	require.Positive(t, settleRecord.RateAt)
}

func TestOrganizationTaskSettleReplayIgnoresSnapshotRepairFailure(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}))
	usdVendor := model.Vendor{Name: "task-replay-fail-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, model.DB.Create(&usdVendor).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 909, Type: constant.ChannelTypeOpenAI, Key: "task-replay-fail-channel-key", Status: common.ChannelStatusEnabled, Name: "task-replay-fail-channel"}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "task-replay-fail-usd-model", ChannelId: 909, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "task-replay-fail-usd-model", VendorID: usdVendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "task-replay-fail-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "task-replay-fail-session"
	relayInfo.OriginModelName = "task-replay-fail-usd-model"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "task-replay-fail-session",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		Group:                         "default",
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)

	handled, err := SettleAsyncTaskOrganizationQuota(task, 120)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, 120, task.Quota)

	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, model.DB.Where("session_id = ? AND record_type = ?", relayInfo.OrganizationBillingSessionId, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.NoError(t, model.DB.Model(&settleRecord).Update("price_anchor", "").Error)
	require.NoError(t, model.DB.Exec(`CREATE TRIGGER test_fail_settle_snapshot BEFORE UPDATE OF price_anchor ON organization_billing_records WHEN OLD.record_type = 'settle' BEGIN SELECT RAISE(ABORT, 'snapshot update failed'); END`).Error)
	t.Cleanup(func() { _ = model.DB.Exec("DROP TRIGGER IF EXISTS test_fail_settle_snapshot").Error })

	task.Quota = 100
	handled, err = SettleAsyncTaskOrganizationQuota(task, 120)
	require.NoError(t, err, "快照修复失败不能影响已结算会话的重放结果")
	require.True(t, handled)
	require.Equal(t, 120, task.Quota, "重放仍必须回写任务 quota")
	var storedSettle model.OrganizationBillingRecord
	require.NoError(t, model.DB.First(&storedSettle, settleRecord.Id).Error)
	require.Empty(t, storedSettle.PriceAnchor, "快照修复失败时事务已回滚")

	require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS test_fail_settle_snapshot").Error)
	handled, err = SettleAsyncTaskOrganizationQuota(task, 120)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, model.DB.First(&storedSettle, settleRecord.Id).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, storedSettle.PriceAnchor)
}

func TestOrganizationMidjourneySettleCrashReplayFillsTaskQuotaOnly(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "midjourney-settle-crash-replay", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "midjourney-settle-crash-replay"
	session, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)
	task := &model.Midjourney{
		UserId:                        member.Id,
		Quota:                         100,
		MjId:                          "midjourney-settle-crash-replay",
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		CreatorUserId:                 token.CreatorUserId,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)
	require.NoError(t, session.Settle(140))

	handled, err := SettleMidjourneyOrganizationQuota(task, 140)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, task.UpdateBillingState())
	handled, err = SettleMidjourneyOrganizationQuota(task, 140)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, task.UpdateBillingState())

	var storedTask model.Midjourney
	require.NoError(t, model.DB.First(&storedTask, task.Id).Error)
	require.Equal(t, 140, storedTask.Quota)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrganization.UsedQuota)
	require.Equal(t, organization.RequestCount+1, storedOrganization.RequestCount)
	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 860, storedToken.RemainQuota)
	require.Equal(t, 140, storedToken.UsedQuota)
}

func TestInitTaskPersistsOrganizationBillingAndTokenScope(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "org-init-task-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.UsingGroup = "default"
	relayInfo.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: 3}

	task := model.InitTask(constant.TaskPlatformSuno, relayInfo)

	require.Equal(t, model.AccountContextTypeOrganization, task.ScopeType)
	require.Equal(t, organization.Id, task.ScopeId)
	require.Equal(t, model.AccountContextTypeOrganization, task.BillingAccountType)
	require.Equal(t, organization.Id, task.BillingAccountId)
	require.Equal(t, organization.Id, task.OrganizationId)
	require.Equal(t, member.Id, task.ResponsibleUserId)
	require.Equal(t, token.Id, task.TokenId)
	require.Equal(t, token.Key, task.TokenKey)
	require.True(t, task.TokenUnlimited)
}

func TestPersonalLegacyTaskRefundStillReturnsQuotaToUser(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "legacy-personal-task", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
	task := &model.Task{UserId: user.Id, Quota: 100, TaskID: "legacy-personal-task"}
	require.NoError(t, model.DB.Create(task).Error)
	require.NoError(t, PostConsumeQuota(TaskBillingRelayInfo(task), 100, 0, false))
	staleTask := *task

	require.True(t, RefundTaskQuota(context.Background(), task, "test"))

	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	require.Equal(t, 1000, stored.Quota)
	logsAfterRefund := countLogs(t)

	require.True(t, RefundTaskQuota(context.Background(), &staleTask, "stale retry"))
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	require.Equal(t, 1000, stored.Quota)
	require.Equal(t, logsAfterRefund, countLogs(t))
}

// TestPersonalBillingUntouchedByPrecedingOrganizationRequest 是组织计费上线前
// 必须锁死的那条底线：一次组织密钥的完整计费（预扣 -> 结算）之后，同一个人
// 再用个人密钥计费，个人的钱包余额、订阅用量和个人看板必须与组织那次请求
// 之前逐字段一致。组织那笔钱只能从组织账户出。
func TestPersonalBillingUntouchedByPrecedingOrganizationRequest(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	const personalQuota = 5000
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", member.Id).Update("quota", personalQuota).Error)
	subscriptionId := member.Id + 500000
	seedSubscription(t, subscriptionId, member.Id, 1000, 0)

	orgToken, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "personal-isolation-org-key", ExpiredTime: -1, RemainQuota: 1000})
	require.NoError(t, err)
	orgRelayInfo := organizationBillingRelayInfo(orgToken, organization.Id)
	orgRelayInfo.RequestId = "personal-isolation-org-request"
	orgSession, apiErr := NewBillingSession(&gin.Context{}, orgRelayInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, orgSession.Settle(140))

	// 组织那笔账走完了；此刻个人侧必须一动不动。
	var afterOrg model.User
	require.NoError(t, model.DB.First(&afterOrg, member.Id).Error)
	require.Equal(t, personalQuota, afterOrg.Quota)
	require.Zero(t, afterOrg.UsedQuota)
	require.Zero(t, afterOrg.RequestCount)
	var afterOrgSubscription model.UserSubscription
	require.NoError(t, model.DB.First(&afterOrgSubscription, subscriptionId).Error)
	require.Zero(t, afterOrgSubscription.AmountUsed)
	var storedOrganization model.Organization
	require.NoError(t, model.DB.First(&storedOrganization, organization.Id).Error)
	require.Equal(t, organization.UsedQuota+140, storedOrganization.UsedQuota)

	// 同一个人的个人密钥照常计费，且只动它自己那份。
	personalToken := model.Token{UserId: member.Id, Key: common.GetRandomString(48), Name: "personal-after-org-key", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000, Visibility: model.TokenVisibilityPrivate}
	require.NoError(t, model.DB.Create(&personalToken).Error)
	personalRelayInfo := &relaycommon.RelayInfo{
		UserId:             member.Id,
		TokenId:            personalToken.Id,
		TokenKey:           personalToken.Key,
		ScopeType:          model.AccountContextTypePersonal,
		ScopeId:            member.Id,
		BillingAccountType: model.AccountContextTypePersonal,
		BillingAccountId:   member.Id,
		RequestId:          "personal-isolation-personal-request",
	}
	personalRelayInfo.UserSetting.BillingPreference = "wallet_only"
	personalSession, apiErr := NewBillingSession(&gin.Context{}, personalRelayInfo, 100)
	require.Nil(t, apiErr)
	require.NoError(t, personalSession.Settle(80))

	var afterPersonal model.User
	require.NoError(t, model.DB.First(&afterPersonal, member.Id).Error)
	require.Equal(t, personalQuota-80, afterPersonal.Quota)
	var afterPersonalSubscription model.UserSubscription
	require.NoError(t, model.DB.First(&afterPersonalSubscription, subscriptionId).Error)
	require.Zero(t, afterPersonalSubscription.AmountUsed)
	// 个人密钥自己的额度照扣，说明上面少的 80 确实是这一笔。
	storedPersonalToken, err := model.GetTokenById(personalToken.Id)
	require.NoError(t, err)
	require.Equal(t, 920, storedPersonalToken.RemainQuota)
	require.Equal(t, 80, storedPersonalToken.UsedQuota)
}

func TestPersonalTaskRefundUsesPersistedTokenUnlimitedSnapshot(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "task-token-snapshot", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Updates(map[string]any{"quota": 1000, "used_quota": 100}).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-task-token-snapshot", Name: "snapshot", Status: common.TokenStatusEnabled, RemainQuota: 500}
	require.NoError(t, model.DB.Create(token).Error)
	task := &model.Task{
		UserId:         user.Id,
		TaskID:         "task-token-snapshot",
		Quota:          100,
		TokenUnlimited: false,
		PrivateData:    model.TaskPrivateData{BillingSource: BillingSourceWallet, TokenId: token.Id},
	}
	require.NoError(t, model.DB.Create(task).Error)

	// The token switches to unlimited after the task was charged; the refund
	// must still use the snapshot stored on the task and restore remain_quota.
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).Updates(map[string]any{"unlimited_quota": true, "used_quota": 100}).Error)

	require.True(t, RefundTaskQuota(context.Background(), task, "snapshot"))

	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 600, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestPersonalMidjourneyRefundUsesPersistedTokenUnlimitedSnapshot(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "mj-token-snapshot", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Updates(map[string]any{"quota": 1000, "used_quota": 100}).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-mj-token-snapshot", Name: "snapshot", Status: common.TokenStatusEnabled, RemainQuota: 500}
	require.NoError(t, model.DB.Create(token).Error)
	task := &model.Midjourney{
		UserId:         user.Id,
		MjId:           "mj-token-snapshot",
		Action:         "IMAGINE",
		Quota:          100,
		TokenId:        token.Id,
		TokenUnlimited: false,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).Updates(map[string]any{"unlimited_quota": true, "used_quota": 100}).Error)

	require.True(t, RefundMidjourneyQuota(context.Background(), task, "snapshot"))

	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 600, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestPersonalTaskRefundPersistsOwnPendingBatchDeltasAtomically(t *testing.T) {
	setupServiceTestDB(t)
	previousBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatchEnabled })

	user := createServiceTestUser(t, "task-batch-refund", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-task-batch-refund", Name: "batch", Status: common.TokenStatusEnabled, RemainQuota: 600}
	require.NoError(t, model.DB.Create(token).Error)

	// Simulate the submit-side batch queue still holding this task's debits
	// when a poller on another goroutine handles the failure refund locally.
	require.NoError(t, model.DecreaseUserQuota(user.Id, 100, false))
	model.UpdateUserUsedQuotaAndRequestCount(user.Id, 100)
	require.NoError(t, model.DecreaseTokenQuota(token.Id, token.Key, 100))

	task := &model.Task{
		UserId:         user.Id,
		TaskID:         "task-batch-refund",
		Quota:          100,
		TokenUnlimited: false,
		PrivateData:    model.TaskPrivateData{BillingSource: BillingSourceWallet, TokenId: token.Id},
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, RefundTaskQuota(context.Background(), task, "batch refund"))

	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, user.Id).Error)
	require.Equal(t, 1000, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
	require.Equal(t, 1, storedUser.RequestCount)

	storedToken, err := model.GetTokenById(token.Id)
	require.NoError(t, err)
	require.Equal(t, 600, storedToken.RemainQuota)
	require.Zero(t, storedToken.UsedQuota)
}

func TestRetryPendingAsyncRefundsRecoversFromTransientFailure(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "async-refund-retry", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": common.MaxWalletQuota, "used_quota": 200}).Error)
	task := &model.Task{
		UserId:        user.Id,
		TaskID:        "task-retry-refund",
		Status:        model.TaskStatusFailure,
		Quota:         100,
		DiscountRatio: 0.8575,
		RefundPending: true,
		PrivateData:   model.TaskPrivateData{BillingSource: BillingSourceWallet},
	}
	require.NoError(t, model.DB.Create(task).Error)
	mj := &model.Midjourney{
		UserId:        user.Id,
		MjId:          "mj-retry-refund",
		Action:        "IMAGINE",
		Status:        "FAILURE",
		Progress:      "100%",
		Quota:         100,
		DiscountRatio: 0.8575,
		RefundPending: true,
	}
	require.NoError(t, model.DB.Create(mj).Error)

	require.True(t, model.HasPendingAsyncRefundRetries())
	// Wallet at capacity makes both refunds fail before clearing persisted quota.
	require.False(t, RefundTaskQuota(context.Background(), task, "forced failure"))
	require.False(t, RefundMidjourneyQuota(context.Background(), mj, "forced failure"))
	require.True(t, model.HasPendingAsyncRefundRetries())

	// Once the transient failure clears, the durable retry worker picks up both
	// failed rows from the database without needing the original pollers.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.TasksRefunded)
	require.Equal(t, 1, summary.MidjourneysRefunded)
	require.Zero(t, summary.Failed)
	require.False(t, model.HasPendingAsyncRefundRetries())

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Zero(t, storedTask.Quota)
	var storedMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedMJ, mj.Id).Error)
	require.Zero(t, storedMJ.Quota)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, user.Id).Error)
	require.Equal(t, 1200, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
}

func TestAsyncRefundTokenUsedQuotaIsOrderIndependent(t *testing.T) {
	setupServiceTestDB(t)
	runAsyncRefundOrderCases(t, "")
}

func TestAsyncRefundTokenUsedQuotaIsOrderIndependentExternalDatabases(t *testing.T) {
	if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN to run the external-database refund ordering tests")
	}
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Task{}, &model.Midjourney{}, &model.Log{}))
	runAsyncRefundOrderCases(t, common.GetRandomString(6))
}

func runAsyncRefundOrderCases(t *testing.T, suffix string) {
	t.Helper()
	cases := []struct {
		name       string
		key        string
		midjourney bool
		debitFirst bool
	}{
		{name: "task-refund-before-debit", key: "trbd"},
		{name: "task-debit-before-refund", key: "tdbr", debitFirst: true},
		{name: "mj-refund-before-debit", key: "mrbd", midjourney: true},
		{name: "mj-debit-before-refund", key: "mdbr", midjourney: true, debitFirst: true},
	}
	for _, tc := range cases {
		caseName := tc.key + suffix
		user := createServiceTestUser(t, "refund-order-"+caseName, common.RoleCommonUser)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
			Updates(map[string]any{"quota": 1000, "used_quota": 100}).Error)
		token := &model.Token{
			UserId:      user.Id,
			Key:         "sk-refund-order-" + caseName,
			Name:        "order",
			Status:      common.TokenStatusEnabled,
			RemainQuota: 600,
		}
		require.NoError(t, model.DB.Create(token).Error)
		remain, used := 600, 0
		if tc.debitFirst {
			remain, used = 500, 100
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).
				Updates(map[string]any{"remain_quota": remain, "used_quota": used}).Error)
		}
		if tc.midjourney {
			row := &model.Midjourney{
				UserId:        user.Id,
				MjId:          "mj-order-" + tc.name,
				Action:        "IMAGINE",
				Status:        "FAILURE",
				Progress:      "100%",
				Quota:         100,
				TokenId:       token.Id,
				DiscountRatio: 0.8575,
			}
			require.NoError(t, model.DB.Create(row).Error)
			require.True(t, RefundMidjourneyQuota(context.Background(), row, "order test"))
		} else {
			row := &model.Task{
				UserId:        user.Id,
				TaskID:        "task-order-" + tc.name,
				Status:        model.TaskStatusFailure,
				Quota:         100,
				DiscountRatio: 0.8575,
				PrivateData:   model.TaskPrivateData{BillingSource: BillingSourceWallet, TokenId: token.Id},
			}
			require.NoError(t, model.DB.Create(row).Error)
			require.True(t, RefundTaskQuota(context.Background(), row, "order test"))
		}
		if !tc.debitFirst {
			// Another node's batch queue flushes the original token debit late.
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).
				Updates(map[string]any{
					"remain_quota": gorm.Expr("remain_quota - ?", 100),
					"used_quota":   gorm.Expr("used_quota + ?", 100),
				}).Error)
		}
		storedToken, err := model.GetTokenById(token.Id)
		require.NoError(t, err)
		require.Equal(t, 600, storedToken.RemainQuota, tc.name)
		require.Zero(t, storedToken.UsedQuota, tc.name)
	}
}

func TestDurableRefundRetryRestoresPendingBatchDeltasAfterApplyFailure(t *testing.T) {
	setupServiceTestDB(t)
	previousBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatchEnabled })

	user := createServiceTestUser(t, "refund-batch-fail", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
	task := &model.Task{
		UserId:        user.Id,
		TaskID:        "task-refund-batch-fail",
		Status:        model.TaskStatusFailure,
		Quota:         100,
		DiscountRatio: 0.8575,
		PrivateData:   model.TaskPrivateData{BillingSource: BillingSourceWallet},
	}
	require.NoError(t, model.DB.Create(task).Error)
	// Simulate the task submission's used-quota increment still in the batch queue.
	model.UpdateUserUsedQuota(user.Id, 100)

	failing := true
	callbackName := "test:refund-batch-delta-failure"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if failing && tx.Statement != nil && tx.Statement.Table == "users" {
			_ = tx.AddError(errors.New("injected batch delta persistence failure"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })

	require.False(t, RefundTaskQuota(context.Background(), task, "injected failure"))
	require.True(t, model.HasPendingAsyncRefundRetries())
	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 100, storedTask.Quota)

	failing = false
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.TasksRefunded)
	require.Zero(t, summary.Failed)

	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Zero(t, storedTask.Quota)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, user.Id).Error)
	require.Equal(t, 1100, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
}

func TestRetryPendingAsyncRefundsCoversLegacyRowsAndFailReason(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "legacy-refund-retry", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": common.MaxWalletQuota, "used_quota": 200}).Error)
	// Pre-upgrade rows have no refund_pending marker and are not picked until a
	// refund attempt stamps it. Midjourney may carry a FailReason without a
	// canonical FAILURE status.
	legacyTask := &model.Task{
		UserId: user.Id,
		TaskID: "legacy-retry-task",
		Status: model.TaskStatusFailure,
		Quota:  100,
		PrivateData: model.TaskPrivateData{
			BillingSource:  BillingSourceWallet,
			BillingContext: &model.TaskBillingContext{UserModelDiscount: 0.8575},
		},
	}
	require.NoError(t, model.DB.Create(legacyTask).Error)
	legacyMJ := &model.Midjourney{
		UserId:     user.Id,
		MjId:       "legacy-retry-mj",
		Action:     "IMAGINE",
		Status:     "SUBMITTED",
		Progress:   "100%",
		FailReason: "构图失败",
		Quota:      100,
	}
	require.NoError(t, model.DB.Create(legacyMJ).Error)
	require.False(t, model.HasPendingAsyncRefundRetries())

	require.False(t, RefundTaskQuota(context.Background(), legacyTask, "forced failure"))
	require.False(t, RefundMidjourneyQuota(context.Background(), legacyMJ, "forced failure"))
	require.True(t, model.HasPendingAsyncRefundRetries())

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.TasksRefunded)
	require.Equal(t, 1, summary.MidjourneysRefunded)
	require.Zero(t, summary.Failed)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, legacyTask.ID).Error)
	require.Zero(t, storedTask.Quota)
	require.Equal(t, 0.8575, storedTask.DiscountRatio)
	var storedMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedMJ, legacyMJ.Id).Error)
	require.Zero(t, storedMJ.Quota)
	require.Equal(t, 1.0, storedMJ.DiscountRatio)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, user.Id).Error)
	require.Equal(t, 1200, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
	require.False(t, model.HasPendingAsyncRefundRetries())
}

func TestTerminalTransitionsPersistRefundRetryMarkers(t *testing.T) {
	setupServiceTestDB(t)
	runTerminalRetryMarkerCases(t, "")
}

func TestTerminalTransitionsPersistRefundRetryMarkersExternalDatabases(t *testing.T) {
	if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN to run the external-database marker tests")
	}
	db, databaseType := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Task{}, &model.Midjourney{}, &model.Log{}))
	if databaseType == "mysql" {
		// Exercise a PAD SPACE collation like MySQL 5.7's default: whitespace-only
		// fail_reason values must still match the retry predicate.
		require.NoError(t, db.Exec("ALTER TABLE midjourneys MODIFY fail_reason LONGTEXT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci").Error)
	}
	runTerminalRetryMarkerCases(t, common.GetRandomString(6))
}

func runTerminalRetryMarkerCases(t *testing.T, suffix string) {
	t.Helper()
	user := createServiceTestUser(t, "terminal-retry-marker"+suffix, common.RoleCommonUser)

	task := &model.Task{
		UserId: user.Id,
		TaskID: "terminal-retry-task" + suffix,
		Status: model.TaskStatusInProgress,
		Quota:  100,
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{UserModelDiscount: 0.8575},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)
	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.True(t, storedTask.Status == model.TaskStatusFailure)
	require.Equal(t, 0.8575, storedTask.DiscountRatio)
	require.True(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	settlementRows, err := model.GetTasksPendingSettlement(0, 1000, 0)
	require.NoError(t, err)
	foundSettlement := false
	for _, row := range settlementRows {
		if row.ID == task.ID {
			foundSettlement = true
			break
		}
	}
	require.True(t, foundSettlement)

	staleTask := storedTask
	claimed, err := storedTask.ClaimSettlementOwnership()
	require.NoError(t, err)
	require.True(t, claimed)
	settled, retryable := RecalculateTaskQuota(context.Background(), &storedTask,
		TaskQuotaCharge{Quota: 100, Exact: decimal.NewFromInt(100)}, "claim fence check")
	require.True(t, settled)
	require.False(t, retryable)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.False(t, storedTask.SettlementPending)
	require.Zero(t, storedTask.SettlementClaimedAt)
	require.False(t, storedTask.RefundPending)

	staleTask.Progress = "42%"
	won, err = staleTask.UpdateWithStatus(model.TaskStatusFailure)
	require.NoError(t, err)
	require.False(t, won)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Empty(t, storedTask.Progress)
	require.False(t, storedTask.SettlementPending)

	mj := &model.Midjourney{
		UserId:   user.Id,
		MjId:     "terminal-retry-mj" + suffix,
		Action:   "IMAGINE",
		Status:   "SUBMITTED",
		Progress: "0%",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(mj).Error)
	mj.Progress = "100%"
	mj.FailReason = "构图失败"
	won, err = mj.UpdateWithStatus("SUBMITTED")
	require.NoError(t, err)
	require.True(t, won)
	var storedMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedMJ, mj.Id).Error)
	require.Equal(t, 1.0, storedMJ.DiscountRatio)
	require.True(t, storedMJ.RefundPending)

	whitespaceMJ := &model.Midjourney{
		UserId:   user.Id,
		MjId:     "terminal-retry-mj-whitespace" + suffix,
		Action:   "IMAGINE",
		Status:   "SUBMITTED",
		Progress: "0%",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(whitespaceMJ).Error)
	whitespaceMJ.Progress = "100%"
	whitespaceMJ.FailReason = "   "
	won, err = whitespaceMJ.UpdateWithStatus("SUBMITTED")
	require.NoError(t, err)
	require.True(t, won)
	var storedWhitespaceMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedWhitespaceMJ, whitespaceMJ.Id).Error)
	require.Equal(t, 1.0, storedWhitespaceMJ.DiscountRatio)
	require.True(t, storedWhitespaceMJ.RefundPending)

	nonTerminalProgressMJ := &model.Midjourney{
		UserId:   user.Id,
		MjId:     "terminal-retry-mj-progress-" + suffix,
		Action:   "IMAGINE",
		Status:   "SUBMITTED",
		Progress: "50%",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(nonTerminalProgressMJ).Error)
	nonTerminalProgressMJ.Status = "FAILURE"
	won, err = nonTerminalProgressMJ.UpdateWithStatus("SUBMITTED")
	require.NoError(t, err)
	require.True(t, won)
	var storedProgressMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedProgressMJ, nonTerminalProgressMJ.Id).Error)
	require.True(t, storedProgressMJ.RefundPending)
	require.Equal(t, "50%", storedProgressMJ.Progress)

	staleStatusMJ := &model.Midjourney{
		UserId:   user.Id,
		MjId:     "terminal-retry-mj-stale-status" + suffix,
		Action:   "IMAGINE",
		Status:   "SUBMITTED",
		Progress: "50%",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(staleStatusMJ).Error)
	staleStatusMJ.Status = "FAILURE"
	staleStatusMJ.FailReason = "stale status check"
	won, err = staleStatusMJ.UpdateWithStatus("SUBMITTED")
	require.NoError(t, err)
	require.True(t, won)
	loadedStaleMJ := &model.Midjourney{}
	require.NoError(t, model.DB.First(loadedStaleMJ, staleStatusMJ.Id).Error)
	require.NoError(t, model.DB.Model(&model.Midjourney{}).Where("id = ?", staleStatusMJ.Id).
		Updates(map[string]any{"quota": 0, "refund_pending": false}).Error)
	loadedStaleMJ.Status = "FAILED"
	loadedStaleMJ.Progress = "100%"
	won, err = loadedStaleMJ.UpdateWithStatus("FAILURE")
	require.NoError(t, err)
	require.False(t, won)
	var storedStaleMJ model.Midjourney
	require.NoError(t, model.DB.First(&storedStaleMJ, staleStatusMJ.Id).Error)
	require.Equal(t, "FAILURE", storedStaleMJ.Status)
	require.Zero(t, storedStaleMJ.Quota)
	require.False(t, storedStaleMJ.RefundPending)

	pendingRows, err := model.GetFailedMidjourneysPendingRefund(0, 1000)
	require.NoError(t, err)
	pendingIDs := make(map[int]bool)
	for _, row := range pendingRows {
		pendingIDs[row.Id] = true
	}
	require.True(t, pendingIDs[storedMJ.Id])
	require.True(t, pendingIDs[storedWhitespaceMJ.Id])
	require.True(t, pendingIDs[storedProgressMJ.Id])
}

func TestRetryPendingAsyncRefundsProcessesBeyondFirstBatch(t *testing.T) {
	setupServiceTestDB(t)
	blockedUser := createServiceTestUser(t, "retry-batch-blocked", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", blockedUser.Id).
		Update("quota", common.MaxWalletQuota).Error)
	for i := 0; i < asyncRefundRetryBatchSize; i++ {
		task := &model.Task{
			UserId:        blockedUser.Id,
			TaskID:        fmt.Sprintf("starve-task-%d", i),
			Status:        model.TaskStatusFailure,
			Quota:         100,
			DiscountRatio: 0.8575,
			RefundPending: true,
			PrivateData:   model.TaskPrivateData{BillingSource: BillingSourceWallet},
		}
		require.NoError(t, model.DB.Create(task).Error)
	}
	healthyUser := createServiceTestUser(t, "retry-batch-healthy", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", healthyUser.Id).
		Updates(map[string]any{"quota": 1000, "used_quota": 100}).Error)
	healthyTask := &model.Task{
		UserId:        healthyUser.Id,
		TaskID:        "starve-task-last",
		Status:        model.TaskStatusFailure,
		Quota:         100,
		DiscountRatio: 0.8575,
		RefundPending: true,
		PrivateData:   model.TaskPrivateData{BillingSource: BillingSourceWallet},
	}
	require.NoError(t, model.DB.Create(healthyTask).Error)

	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, asyncRefundRetryBatchSize+1, summary.TasksAttempted)
	require.Equal(t, 1, summary.TasksRefunded)
	require.Equal(t, asyncRefundRetryBatchSize, summary.Failed)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, healthyTask.ID).Error)
	require.Zero(t, storedTask.Quota)
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedUser, healthyUser.Id).Error)
	require.Equal(t, 1100, storedUser.Quota)
	require.Zero(t, storedUser.UsedQuota)
}

func TestRetryPendingAsyncRefundsSkipsSettledFailedTaskUsage(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	user := createServiceTestUser(t, "failed-usage-settled", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-failed-usage-settled",
		Name:        "failed-usage",
		Status:      common.TokenStatusEnabled,
		RemainQuota: 6000,
		UsedQuota:   4000,
	}
	require.NoError(t, model.DB.Create(token).Error)
	channel := &model.Channel{
		Name:      "failed-usage-settled",
		Key:       "sk-test",
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 4000,
	}
	require.NoError(t, model.DB.Create(channel).Error)

	task := &model.Task{
		UserId:    user.Id,
		ChannelId: channel.Id,
		TaskID:    "failed-usage-settled-task",
		Group:     "default",
		Status:    model.TaskStatusInProgress,
		Quota:     4000,
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource: BillingSourceWallet,
			TokenId:       token.Id,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "test-model",
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, &relaycommon.TaskInfo{Status: model.TaskStatusFailure, TotalTokens: 80}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)

	// The poller settles failed tasks that report token usage and retains the
	// usage charge instead of refunding the pre-charge.
	settled := settleTaskFromSnapshot(context.Background(), task)
	require.True(t, settled)
	require.Equal(t, 80, task.Quota)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.True(t, storedTask.Status == model.TaskStatusFailure)
	require.Equal(t, 80, storedTask.Quota)
	require.Greater(t, storedTask.DiscountRatio, 0.0)
	require.False(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	require.False(t, model.HasPendingAsyncRefundRetries())

	// Same-status updates (for example the realtime task fetch mirror) must
	// preserve the persisted settlement/refund decision.
	task.Progress = "90%"
	_, err = task.UpdateWithStatus(model.TaskStatusFailure)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 80, storedTask.Quota)
	require.False(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	require.False(t, model.HasPendingAsyncRefundRetries())

	var userBefore model.User
	var storedToken model.Token
	require.NoError(t, model.DB.First(&userBefore, user.Id).Error)
	require.NoError(t, model.DB.First(&storedToken, token.Id).Error)

	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Zero(t, summary.TasksAttempted)
	require.Zero(t, summary.TasksRefunded)

	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 80, storedTask.Quota)
	var userAfter model.User
	var tokenAfter model.Token
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, userBefore.Quota, userAfter.Quota)
	require.Equal(t, storedToken.RemainQuota, tokenAfter.RemainQuota)
	require.Equal(t, storedToken.UsedQuota, tokenAfter.UsedQuota)
}

func TestRetryPendingAsyncRefundQueriesPropagateErrors(t *testing.T) {
	for _, table := range []string{"tasks", "midjourneys"} {
		t.Run(table, func(t *testing.T) {
			setupServiceTestDB(t)
			callbackName := "test:retry-refund-query-failure-" + table
			require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
				if tx.Statement != nil && tx.Statement.Table == table {
					_ = tx.AddError(errors.New("injected pending refund query failure"))
				}
			}))
			t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

			summary, err := retryPendingAsyncRefunds(context.Background())
			require.Error(t, err)
			require.Contains(t, err.Error(), "injected pending refund query failure")
			require.Zero(t, summary.TasksAttempted)
			require.Zero(t, summary.MidjourneysAttempted)
		})
	}
}

func TestAsyncRefundRetryHandlerMarksQueryFailureAsFailedSystemTask(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	taskID := "systask_retry_query_failure"
	systemTask := &model.SystemTask{
		TaskID:    taskID,
		Type:      "async_refund_retry",
		Status:    model.SystemTaskStatusRunning,
		LockedBy:  "runner-test",
		CreatedAt: common.GetTimestamp(),
		UpdatedAt: common.GetTimestamp(),
	}
	require.NoError(t, model.DB.Create(systemTask).Error)
	lock := &model.SystemTaskLock{
		Type:        "async_refund_retry",
		TaskID:      taskID,
		LockedBy:    "runner-test",
		LockedUntil: common.GetTimestamp() + 60,
		UpdatedAt:   common.GetTimestamp(),
	}
	require.NoError(t, model.DB.Create(lock).Error)

	callbackName := "test:retry-refund-handler-query-failure"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tasks" {
			_ = tx.AddError(errors.New("injected pending refund query failure"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	asyncRefundRetryHandler{}.Run(context.Background(), systemTask, "runner-test")

	var stored model.SystemTask
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&stored).Error)
	require.True(t, stored.Status == model.SystemTaskStatusFailed)
	require.Contains(t, stored.Error, "injected pending refund query failure")
}

func TestSettlementAndRefundRetryOwnership(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	cases := []struct {
		name        string
		key         string
		totalTokens int
	}{
		{name: "poller settlement completes before retry", key: "settle", totalTokens: 4000},
		{name: "retry worker replays settlement before poller", key: "retry", totalTokens: 4000},
		{name: "retry worker recovers refund when no usage settlement applies", key: "refund", totalTokens: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user := createServiceTestUser(t, "ownership-"+tc.key, common.RoleCommonUser)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
				Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
			token := &model.Token{
				UserId:      user.Id,
				Key:         "sk-ownership-" + tc.key,
				Name:        "ownership",
				Status:      common.TokenStatusEnabled,
				RemainQuota: 6000,
				UsedQuota:   4000,
			}
			require.NoError(t, model.DB.Create(token).Error)
			channel := &model.Channel{
				Name:      "ownership-" + tc.key,
				Key:       "sk-test",
				Status:    common.ChannelStatusEnabled,
				UsedQuota: 4000,
			}
			require.NoError(t, model.DB.Create(channel).Error)

			task := &model.Task{
				UserId:    user.Id,
				ChannelId: channel.Id,
				TaskID:    "ownership-task-" + tc.key,
				Group:     "default",
				Status:    model.TaskStatusInProgress,
				Quota:     4000,
				Properties: model.Properties{
					OriginModelName: "test-model",
				},
				PrivateData: model.TaskPrivateData{
					BillingSource: BillingSourceWallet,
					TokenId:       token.Id,
					BillingContext: &model.TaskBillingContext{
						ModelPrice:      0.02,
						GroupRatio:      1.0,
						OriginModelName: "test-model",
					},
				},
			}
			require.NoError(t, model.DB.Create(task).Error)
			task.Status = model.TaskStatusFailure
			taskResult := &relaycommon.TaskInfo{
				Status:      string(model.TaskStatusFailure),
				TotalTokens: tc.totalTokens,
			}
			require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, taskResult))
			won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
			require.NoError(t, err)
			require.True(t, won)

			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.True(t, stored.SettlementPending)
			require.False(t, stored.RefundPending)

			switch tc.key {
			case "settle":
				require.True(t, settleTaskFromSnapshot(context.Background(), task))
				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				require.Equal(t, 4000, stored.Quota)
				require.False(t, stored.SettlementPending)
				require.False(t, stored.RefundPending)

				summary, err := retryPendingAsyncRefunds(context.Background())
				require.NoError(t, err)
				require.Zero(t, summary.SettlementsAttempted)
				require.Zero(t, summary.TasksAttempted)

				var userAfter model.User
				require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
				require.Equal(t, 10000, userAfter.Quota)
				require.Equal(t, 4000, userAfter.UsedQuota)
				var tokenAfter model.Token
				require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
				require.Equal(t, 6000, tokenAfter.RemainQuota)
				require.Equal(t, 4000, tokenAfter.UsedQuota)
			case "retry":
				summary, err := retryPendingAsyncRefunds(context.Background())
				require.NoError(t, err)
				require.Equal(t, 1, summary.SettlementsAttempted)
				require.Equal(t, 1, summary.SettlementsResolved)
				require.Zero(t, summary.TasksAttempted)
				require.Zero(t, summary.Failed)

				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				require.Equal(t, 4000, stored.Quota)
				require.False(t, stored.SettlementPending)
				require.False(t, stored.RefundPending)

				// The late poller still holds its pre-settlement snapshot; its
				// settlement must lose ownership and leave the retained charge.
				require.True(t, settleTaskFromSnapshot(context.Background(), task))
				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				require.Equal(t, 4000, stored.Quota)
				require.False(t, stored.SettlementPending)
				require.False(t, stored.RefundPending)
				var userAfter model.User
				require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
				require.Equal(t, 10000, userAfter.Quota)
				require.Equal(t, 4000, userAfter.UsedQuota)
				var tokenAfter model.Token
				require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
				require.Equal(t, 6000, tokenAfter.RemainQuota)
				require.Equal(t, 4000, tokenAfter.UsedQuota)

				// A stale refund attempt holding the pre-settlement snapshot must
				// not re-arm refund_pending after settlement already took ownership.
				require.True(t, RefundTaskQuota(context.Background(), task, "stale refund"))
				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				require.Equal(t, 4000, stored.Quota)
				require.False(t, stored.SettlementPending)
				require.False(t, stored.RefundPending)
				require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
				require.Equal(t, 10000, userAfter.Quota)
				require.Equal(t, 4000, userAfter.UsedQuota)
			case "refund":
				summary, err := retryPendingAsyncRefunds(context.Background())
				require.NoError(t, err)
				require.Equal(t, 1, summary.SettlementsAttempted)
				require.Equal(t, 1, summary.SettlementsResolved)
				require.Zero(t, summary.Failed)

				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				require.Zero(t, stored.Quota)
				require.False(t, stored.SettlementPending)
				require.False(t, stored.RefundPending)
				var userAfter model.User
				require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
				require.Equal(t, 14000, userAfter.Quota)
				require.Zero(t, userAfter.UsedQuota)
				var tokenAfter model.Token
				require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
				require.Equal(t, 10000, tokenAfter.RemainQuota)
				require.Zero(t, tokenAfter.UsedQuota)
			}
		})
	}
}

func TestPendingSettlementRecoversAfterExpiredClaim(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	user := createServiceTestUser(t, "settlement-lease-recovery", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-settlement-lease-recovery",
		Name:        "lease-recovery",
		Status:      common.TokenStatusEnabled,
		RemainQuota: 6000,
		UsedQuota:   4000,
	}
	require.NoError(t, model.DB.Create(token).Error)
	channel := &model.Channel{
		Name:      "settlement-lease-recovery",
		Key:       "sk-test",
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 4000,
	}
	require.NoError(t, model.DB.Create(channel).Error)

	task := &model.Task{
		UserId:    user.Id,
		ChannelId: channel.Id,
		TaskID:    "settlement-lease-recovery-task",
		Group:     "default",
		Status:    model.TaskStatusInProgress,
		Quota:     4000,
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource: BillingSourceWallet,
			TokenId:       token.Id,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "test-model",
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, &relaycommon.TaskInfo{
		Status:      string(model.TaskStatusFailure),
		TotalTokens: 3000,
	}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)

	// Simulate a poller that claimed ownership and then exited before settling.
	claimed, err := task.ClaimSettlementOwnership()
	require.NoError(t, err)
	require.True(t, claimed)
	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.True(t, storedTask.SettlementPending)
	require.Greater(t, storedTask.SettlementClaimedAt, int64(0))

	// A fresh claim must not be picked up by the retry worker yet.
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Zero(t, summary.SettlementsAttempted)
	require.Zero(t, summary.TasksAttempted)

	// After the lease expires the persisted settlement snapshot is replayed.
	require.NoError(t, model.DB.Model(&model.Task{}).Where("id = ?", task.ID).
		Update("settlement_claimed_at", common.GetTimestamp()-model.TaskSettlementClaimLeaseSeconds-1).Error)
	summary, err = retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.SettlementsAttempted)
	require.Equal(t, 1, summary.SettlementsResolved)
	require.Zero(t, summary.Failed)

	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 3000, storedTask.Quota)
	require.False(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	require.Zero(t, storedTask.SettlementClaimedAt)
	var userAfter model.User
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
	require.Equal(t, 3000, userAfter.UsedQuota)
	var tokenAfter model.Token
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 7000, tokenAfter.RemainQuota)
	require.Equal(t, 3000, tokenAfter.UsedQuota)
	var channelAfter model.Channel
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(3000), channelAfter.UsedQuota)
}

func TestExpiredSettlementClaimCannotDoubleApplyAfterRecovery(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	runExpiredSettlementClaimCannotDoubleApplyAfterRecovery(t, "")
}

func TestExpiredSettlementClaimCannotDoubleApplyAfterRecoveryExternalDatabases(t *testing.T) {
	if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN to run the external-database settlement lease test")
	}
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Task{}, &model.Channel{}, &model.Midjourney{}, &model.Log{}))
	runExpiredSettlementClaimCannotDoubleApplyAfterRecovery(t, common.GetRandomString(6))
}

func runExpiredSettlementClaimCannotDoubleApplyAfterRecovery(t *testing.T, suffix string) {
	t.Helper()
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	user := createServiceTestUser(t, "settlement-stale-worker"+suffix, common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-settlement-stale-worker" + suffix,
		Name:        "stale-worker" + suffix,
		Status:      common.TokenStatusEnabled,
		RemainQuota: 6000,
		UsedQuota:   4000,
	}
	require.NoError(t, model.DB.Create(token).Error)
	channel := &model.Channel{
		Name:      "settlement-stale-worker" + suffix,
		Key:       "sk-test",
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 4000,
	}
	require.NoError(t, model.DB.Create(channel).Error)

	task := &model.Task{
		UserId:    user.Id,
		ChannelId: channel.Id,
		TaskID:    "settlement-stale-worker-task" + suffix,
		Group:     "default",
		Status:    model.TaskStatusInProgress,
		Quota:     4000,
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource: BillingSourceWallet,
			TokenId:       token.Id,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "test-model",
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, &relaycommon.TaskInfo{
		Status:      string(model.TaskStatusFailure),
		TotalTokens: 3000,
	}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)

	// Worker A claims ownership, then pauses long enough for its lease to expire.
	claimed, err := task.ClaimSettlementOwnership()
	require.NoError(t, err)
	require.True(t, claimed)
	task.SettlementClaimedAt -= model.TaskSettlementClaimLeaseSeconds + 1
	require.NoError(t, model.DB.Model(&model.Task{}).Where("id = ?", task.ID).
		Update("settlement_claimed_at", task.SettlementClaimedAt).Error)

	// Worker B loads the expired row, claims a new lease, and must not be
	// released by A's stale claim handle.
	taskB := &model.Task{}
	require.NoError(t, model.DB.First(taskB, task.ID).Error)
	claimed, err = taskB.ClaimSettlementOwnership()
	require.NoError(t, err)
	require.True(t, claimed)
	require.Greater(t, taskB.SettlementClaimedAt, task.SettlementClaimedAt)
	require.NoError(t, task.ReleaseSettlementClaim())
	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, taskB.SettlementClaimedAt, storedTask.SettlementClaimedAt)

	// Worker B completes the settlement exactly once.
	settled, retryable := RecalculateTaskQuota(context.Background(), taskB,
		TaskQuotaCharge{Quota: 3000, Exact: decimal.NewFromInt(3000)}, "worker B")
	require.True(t, settled)
	require.False(t, retryable)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 3000, storedTask.Quota)
	require.False(t, storedTask.SettlementPending)
	var userAfter model.User
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
	require.Equal(t, 3000, userAfter.UsedQuota)
	var tokenAfter model.Token
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 7000, tokenAfter.RemainQuota)
	require.Equal(t, 3000, tokenAfter.UsedQuota)
	var channelAfter model.Channel
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(3000), channelAfter.UsedQuota)

	// Worker A resumes with its stale pre-settlement quota; the transaction
	// must reject ownership and roll back instead of refunding another 1000.
	settled, retryable = RecalculateTaskQuota(context.Background(), task,
		TaskQuotaCharge{Quota: 3000, Exact: decimal.NewFromInt(3000)}, "late worker A")
	require.False(t, settled)
	require.True(t, retryable)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 3000, storedTask.Quota)
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
	require.Equal(t, 3000, userAfter.UsedQuota)
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 7000, tokenAfter.RemainQuota)
	require.Equal(t, 3000, tokenAfter.UsedQuota)
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(3000), channelAfter.UsedQuota)
}

func TestSettlementPersistenceFailureDoesNotAuthorizeFullRefund(t *testing.T) {
	setupServiceTestDB(t)
	runSettlementPersistenceFailureDoesNotAuthorizeFullRefund(t, "")
}

func TestSettlementPersistenceFailureDoesNotAuthorizeFullRefundExternalDatabases(t *testing.T) {
	if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN to run the external-database settlement persistence test")
	}
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Task{}, &model.Midjourney{}, &model.Channel{}, &model.Log{}))
	require.NoError(t, db.Exec("DELETE FROM tasks").Error)
	require.NoError(t, db.Exec("DELETE FROM midjourneys").Error)
	runSettlementPersistenceFailureDoesNotAuthorizeFullRefund(t, common.GetRandomString(6))
}

func runSettlementPersistenceFailureDoesNotAuthorizeFullRefund(t *testing.T, suffix string) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	user := createServiceTestUser(t, "settlement-persist-failure"+suffix, common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-settlement-persist-failure" + suffix,
		Name:        "persist-failure" + suffix,
		Status:      common.TokenStatusEnabled,
		RemainQuota: 6000,
		UsedQuota:   4000,
	}
	require.NoError(t, model.DB.Create(token).Error)
	channel := &model.Channel{
		Name:      "settlement-persist-failure" + suffix,
		Key:       "sk-test" + suffix,
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 4000,
	}
	require.NoError(t, model.DB.Create(channel).Error)

	task := &model.Task{
		UserId:    user.Id,
		ChannelId: channel.Id,
		TaskID:    "settlement-persist-failure-task" + suffix,
		Group:     "default",
		Status:    model.TaskStatusInProgress,
		Quota:     4000,
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource: BillingSourceWallet,
			TokenId:       token.Id,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "test-model",
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, &relaycommon.TaskInfo{
		Status:      string(model.TaskStatusFailure),
		TotalTokens: 3000,
	}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)

	failing := true
	taskUpdates := 0
	callbackName := "test:settlement-persist-failure" + suffix
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if failing && tx.Statement != nil && tx.Statement.Table == "tasks" {
			taskUpdates++
			if taskUpdates == 2 {
				_ = tx.AddError(errors.New("injected settlement quota persist failure"))
			}
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })

	require.True(t, settleTaskFromSnapshot(context.Background(), task))

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 4000, storedTask.Quota, "transaction rollback leaves the old quota")
	require.True(t, storedTask.SettlementPending, "settlement stays pending for replay")
	require.False(t, storedTask.RefundPending)
	require.Zero(t, storedTask.SettlementClaimedAt)

	// The funding/token/user/channel adjustments rolled back with the task write.
	var userAfter model.User
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 10000, userAfter.Quota)
	require.Equal(t, 4000, userAfter.UsedQuota)
	var tokenAfter model.Token
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 6000, tokenAfter.RemainQuota)
	require.Equal(t, 4000, tokenAfter.UsedQuota)
	var channelAfter model.Channel
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(4000), channelAfter.UsedQuota)

	// A retry worker that hits the same deferred settlement failure must report
	// it as failed instead of resolved, while still leaving the pending marker
	// and no refund authorization behind.
	taskUpdates = 0
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.SettlementsAttempted)
	require.Zero(t, summary.SettlementsResolved)
	require.Equal(t, 1, summary.Failed)
	require.Zero(t, summary.TasksAttempted)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 4000, storedTask.Quota)
	require.True(t, storedTask.SettlementPending)
	require.Zero(t, storedTask.SettlementClaimedAt)
	require.False(t, storedTask.RefundPending)

	failing = false
	taskUpdates = 0
	summary, err = retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.SettlementsAttempted)
	require.Equal(t, 1, summary.SettlementsResolved)
	require.Zero(t, summary.TasksAttempted)
	require.Zero(t, summary.Failed)
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 3000, storedTask.Quota)
	require.False(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
	require.Equal(t, 3000, userAfter.UsedQuota)
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 7000, tokenAfter.RemainQuota)
	require.Equal(t, 3000, tokenAfter.UsedQuota)
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(3000), channelAfter.UsedQuota)

	summary, err = retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Zero(t, summary.SettlementsAttempted)
	require.Zero(t, summary.TasksAttempted)
	require.Zero(t, summary.TasksRefunded)
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
}

func createOrgRefundChannelForTest(t *testing.T) *model.Channel {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	channel := &model.Channel{
		Name:   "org-refund-batch-channel",
		Key:    "sk-test",
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	return channel
}

func TestOrganizationRefundReconcilesPendingChannelBatchDelta(t *testing.T) {
	cases := []struct {
		name       string
		key        string
		midjourney bool
		session    bool
	}{
		{name: "task without session", key: "task", midjourney: false, session: false},
		{name: "task with session", key: "task-session", midjourney: false, session: true},
		{name: "midjourney without session", key: "mj", midjourney: true, session: false},
		{name: "midjourney with session", key: "mj-session", midjourney: true, session: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, member, organization := createOrganizationTokenTestOrg(t)
			channel := createOrgRefundChannelForTest(t)
			previousBatch := common.BatchUpdateEnabled
			common.BatchUpdateEnabled = true
			t.Cleanup(func() {
				_, _ = model.TakeRefundBatchDeltas(context.Background(), 0, 0, channel.Id)
				common.BatchUpdateEnabled = previousBatch
			})
			token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
				Name:        "org-refund-channel-" + tc.key,
				ExpiredTime: -1,
				RemainQuota: 1000,
			})
			require.NoError(t, err)

			sessionID := 0
			sessionKey := ""
			if tc.session {
				relayInfo := organizationBillingRelayInfo(token, organization.Id)
				relayInfo.RequestId = "org-refund-channel-" + tc.key
				_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
				require.Nil(t, apiErr)
				sessionID = relayInfo.OrganizationBillingSessionId
				sessionKey = relayInfo.OrganizationBillingSessionKey
			}

			if tc.midjourney {
				task := &model.Midjourney{
					UserId:                        member.Id,
					Quota:                         100,
					MjId:                          "org-refund-channel-" + tc.key,
					ChannelId:                     channel.Id,
					TokenId:                       token.Id,
					TokenKey:                      token.Key,
					TokenUnlimited:                token.UnlimitedQuota,
					BillingAccountType:            model.AccountContextTypeOrganization,
					BillingAccountId:              organization.Id,
					OrganizationId:                organization.Id,
					ScopeType:                     model.AccountContextTypeOrganization,
					ScopeId:                       organization.Id,
					ResponsibleUserId:             member.Id,
					OrganizationBillingSessionId:  sessionID,
					OrganizationBillingSessionKey: sessionKey,
				}
				require.NoError(t, model.DB.Create(task).Error)
				if !tc.session {
					require.NoError(t, PostConsumeQuota(MidjourneyBillingRelayInfo(task), 100, 0, false))
				}
				model.UpdateChannelUsedQuota(channel.Id, 100)
				require.True(t, RefundMidjourneyQuota(context.Background(), task, "test"))
			} else {
				task := &model.Task{
					UserId:                        member.Id,
					Quota:                         100,
					TaskID:                        "org-refund-channel-" + tc.key,
					ChannelId:                     channel.Id,
					TokenId:                       token.Id,
					TokenKey:                      token.Key,
					TokenUnlimited:                token.UnlimitedQuota,
					BillingAccountType:            model.AccountContextTypeOrganization,
					BillingAccountId:              organization.Id,
					OrganizationId:                organization.Id,
					ScopeType:                     model.AccountContextTypeOrganization,
					ScopeId:                       organization.Id,
					ResponsibleUserId:             member.Id,
					OrganizationBillingSessionId:  sessionID,
					OrganizationBillingSessionKey: sessionKey,
				}
				require.NoError(t, model.DB.Create(task).Error)
				if !tc.session {
					require.NoError(t, PostConsumeQuota(TaskBillingRelayInfo(task), 100, 0, false))
				}
				model.UpdateChannelUsedQuota(channel.Id, 100)
				require.True(t, RefundTaskQuota(context.Background(), task, "test"))
			}

			var storedChannel model.Channel
			require.NoError(t, model.DB.First(&storedChannel, channel.Id).Error)
			require.Zero(t, storedChannel.UsedQuota)

			// Simulate the periodic batch flush: no stale channel delta may remain
			// in the queue after the refund transaction committed.
			remaining, err := model.TakeRefundBatchDeltas(context.Background(), 0, 0, channel.Id)
			require.NoError(t, err)
			require.NoError(t, remaining.ApplyTx(model.DB))
			require.NoError(t, model.DB.First(&storedChannel, channel.Id).Error)
			require.Zero(t, storedChannel.UsedQuota)
		})
	}
}

func TestPersonalRefundUnlimitedTokenRestoresRemainQuota(t *testing.T) {
	cases := []struct {
		name            string
		batch           bool
		switchToLimited bool
	}{
		{name: "batch disabled"},
		{name: "batch enabled", batch: true},
		{name: "switched to limited after debit", switchToLimited: true},
		{name: "switched to limited after debit with batch", batch: true, switchToLimited: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupServiceTestDB(t)
			previousBatch := common.BatchUpdateEnabled
			common.BatchUpdateEnabled = tc.batch
			t.Cleanup(func() { common.BatchUpdateEnabled = previousBatch })

			key := fmt.Sprintf("unlimited-refund-%t-%t", tc.batch, tc.switchToLimited)
			user := createServiceTestUser(t, key, common.RoleCommonUser)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
				Updates(map[string]any{"quota": 1000, "used_quota": 100}).Error)
			token := &model.Token{
				UserId:         user.Id,
				Key:            "sk-" + key,
				Name:           key,
				Status:         common.TokenStatusEnabled,
				RemainQuota:    6000,
				UsedQuota:      4000,
				UnlimitedQuota: true,
			}
			require.NoError(t, model.DB.Create(token).Error)
			t.Cleanup(func() {
				_, _ = model.TakeRefundBatchDeltas(context.Background(), user.Id, token.Id, 0)
			})

			reserved, err := model.TryReserveTokenQuota(token.Id, token.Key, 100, true)
			require.NoError(t, err)
			require.True(t, reserved)
			if tc.switchToLimited {
				require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", token.Id).
					Update("unlimited_quota", false).Error)
			}

			task := &model.Task{
				UserId:         user.Id,
				TaskID:         "unlimited-refund-task-" + key,
				Status:         model.TaskStatusFailure,
				Quota:          100,
				DiscountRatio:  0.8575,
				TokenId:        token.Id,
				TokenUnlimited: true,
				PrivateData: model.TaskPrivateData{
					BillingSource: BillingSourceWallet,
					TokenId:       token.Id,
				},
			}
			require.NoError(t, model.DB.Create(task).Error)
			require.True(t, RefundTaskQuota(context.Background(), task, "test"))

			var storedToken model.Token
			require.NoError(t, model.DB.First(&storedToken, token.Id).Error)
			require.Equal(t, 6000, storedToken.RemainQuota)
			require.Equal(t, 4000, storedToken.UsedQuota)
		})
	}
}

func TestOrganizationSessionSettlementAdjustsChannelBatchUsage(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	channel := createOrgRefundChannelForTest(t)
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() {
		_, _ = model.TakeRefundBatchDeltas(context.Background(), 0, 0, channel.Id)
		common.BatchUpdateEnabled = previousBatch
	})
	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{
		Name:        "org-settlement-channel-key",
		ExpiredTime: -1,
		RemainQuota: 1000,
	})
	require.NoError(t, err)
	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "org-settlement-channel"
	_, apiErr := NewBillingSession(&gin.Context{}, relayInfo, 100)
	require.Nil(t, apiErr)

	task := &model.Task{
		UserId:                        member.Id,
		Quota:                         100,
		TaskID:                        "org-settlement-channel-task",
		ChannelId:                     channel.Id,
		TokenId:                       token.Id,
		TokenKey:                      token.Key,
		TokenUnlimited:                token.UnlimitedQuota,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              organization.Id,
		OrganizationId:                organization.Id,
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       organization.Id,
		ResponsibleUserId:             member.Id,
		RequestId:                     relayInfo.RequestId,
		OrganizationBillingSessionId:  relayInfo.OrganizationBillingSessionId,
		OrganizationBillingSessionKey: relayInfo.OrganizationBillingSessionKey,
	}
	require.NoError(t, model.DB.Create(task).Error)
	// Submission already queued the pre-charge channel delta.
	model.UpdateChannelUsedQuota(channel.Id, 100)

	settled, _ := RecalculateTaskQuota(context.Background(), task,
		TaskQuotaCharge{Quota: 60, Exact: decimal.NewFromInt(60)}, "test")
	require.True(t, settled)

	var storedChannel model.Channel
	require.NoError(t, model.DB.First(&storedChannel, channel.Id).Error)
	require.Equal(t, int64(60), storedChannel.UsedQuota)

	remaining, err := model.TakeRefundBatchDeltas(context.Background(), 0, 0, channel.Id)
	require.NoError(t, err)
	require.NoError(t, remaining.ApplyTx(model.DB))
	require.NoError(t, model.DB.First(&storedChannel, channel.Id).Error)
	require.Equal(t, int64(60), storedChannel.UsedQuota)
}

func TestPendingSettlementClaimRaceReportsUnresolvedUntilCompleted(t *testing.T) {
	setupServiceTestDB(t)
	runPendingSettlementClaimRaceReportsUnresolvedUntilCompleted(t, "")
}

func TestPendingSettlementClaimRaceReportsUnresolvedUntilCompletedExternalDatabases(t *testing.T) {
	if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN to run the external-database settlement claim race test")
	}
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	runPendingSettlementClaimRaceReportsUnresolvedUntilCompleted(t, common.GetRandomString(6))
}

func runPendingSettlementClaimRaceReportsUnresolvedUntilCompleted(t *testing.T, suffix string) {
	t.Helper()
	task := &model.Task{
		UserId:            13,
		TaskID:            "settlement-claim-race" + suffix,
		Status:            model.TaskStatusFailure,
		Quota:             100,
		SettlementPending: true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	owner := &model.Task{}
	require.NoError(t, model.DB.First(owner, task.ID).Error)
	claimed, err := owner.ClaimSettlementOwnership()
	require.NoError(t, err)
	require.True(t, claimed)

	cases := []struct {
		name        string
		clear       bool
		wantResolve bool
	}{
		{name: "active owner keeps settlement pending", clear: false, wantResolve: false},
		{name: "completed settlement resolves", clear: true, wantResolve: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.clear {
				require.NoError(t, model.DB.Model(&model.Task{}).Where("id = ?", task.ID).
					Updates(map[string]any{"settlement_pending": false, "settlement_claimed_at": 0}).Error)
			}
			handled, resolved := settleTaskFromSnapshotResult(context.Background(), task)
			require.True(t, handled)
			require.Equal(t, tc.wantResolve, resolved)
		})
	}
}

func TestLegacyFailureSettlementPlan(t *testing.T) {
	setupServiceTestDB(t)
	runLegacyFailureSettlementPlan(t)
}

func TestLegacyFailureSettlementPlanExternalDatabases(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Task{}, &model.Log{}))
	runLegacyFailureSettlementPlan(t)
}

func runLegacyFailureSettlementPlan(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db := model.DB
	oldModel := ratio_setting.ModelRatio2JSONString()
	oldGroup := ratio_setting.GroupRatio2JSONString()
	oldGroupGroup := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		assert.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldModel))
		assert.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroup))
		assert.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(oldGroupGroup))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{}`))

	t.Run("expired owner cannot overwrite a recovered plan or authorize a refund", func(t *testing.T) {
		task := model.Task{
			TaskID: "expired-" + common.GetRandomString(8), Status: model.TaskStatusFailure, Quota: 100,
			SettlementPending: true, SettlementClaimedAt: common.GetTimestamp() - model.TaskSettlementClaimLeaseSeconds - 1,
			PrivateData: model.TaskPrivateData{PendingSettlement: &model.TaskPendingSettlement{AdjustedQuota: 80}},
		}
		require.NoError(t, db.Create(&task).Error)
		t.Cleanup(func() { assert.NoError(t, db.Delete(&task).Error) })
		err := task.FreezeClaimedFailurePlan(func(*model.TaskPendingSettlement) (*model.TaskPendingSettlementPlan, error) {
			// The other worker takes over between the old owner's read and write.
			owner := reloadTask(t, task.ID)
			claimed, err := owner.ClaimSettlementOwnership()
			require.NoError(t, err)
			require.True(t, claimed)
			require.NoError(t, owner.FreezeClaimedFailurePlan(func(snapshot *model.TaskPendingSettlement) (*model.TaskPendingSettlementPlan, error) {
				return planTaskSettlement(ctx, &owner, snapshot)
			}))
			return &model.TaskPendingSettlementPlan{}, nil
		})
		require.ErrorIs(t, err, model.ErrSettlementOwnershipLost)
		handled, resolved := authorizePendingFailureRefundResult(ctx, &task)
		assert.True(t, handled)
		assert.False(t, resolved)
		stored := reloadTask(t, task.ID)
		assert.True(t, stored.SettlementPending)
		assert.False(t, stored.RefundPending)
		require.NotNil(t, stored.PrivateData.PendingSettlement)
		require.NotNil(t, stored.PrivateData.PendingSettlement.Plan)
		assert.Equal(t, 80, stored.PrivateData.PendingSettlement.Plan.Quota)
	})

	for _, tc := range []struct {
		name       string
		snapshot   *model.TaskPendingSettlement
		wantCharge int
	}{
		{name: "pricing changes after adjustment rolls back", snapshot: &model.TaskPendingSettlement{TotalTokens: 3000}, wantCharge: 3000},
		{name: "missing snapshot and failed plan write still refund once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"legacy-task":1}`))
			name := "legacy-" + common.GetRandomString(8)
			user := createServiceTestUser(t, name, common.RoleCommonUser)
			require.NoError(t, db.Model(&user).Updates(map[string]any{"quota": 6000, "used_quota": 4000}).Error)
			task := &model.Task{
				TaskID: name, UserId: user.Id, Group: "default", Status: model.TaskStatusFailure,
				Quota: 4000, SettlementPending: true, DiscountRatio: 1,
				Properties:  model.Properties{OriginModelName: "legacy-task"},
				PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet, PendingSettlement: tc.snapshot},
			}
			require.NoError(t, db.Create(task).Error)
			t.Cleanup(func() {
				assert.NoError(t, db.Where("user_id = ?", user.Id).Delete(&model.Log{}).Error)
				assert.NoError(t, db.Delete(task).Error)
				assert.NoError(t, db.Unscoped().Delete(&user).Error)
			})
			stale := reloadTask(t, task.ID)
			require.NoError(t, model.SetTaskResponsesBackground(task.ID))

			// Fail the charge only after the plan commits, or fail the plan
			// itself before the full refund can be authorized.
			injected := false
			callback := "test:legacy-plan-" + name
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
				updates, _ := tx.Statement.Dest.(map[string]any)
				if !injected && tx.Statement.Table == "tasks" && (updates["quota"] != nil ||
					(tc.snapshot == nil && updates["private_data"] != nil)) {
					injected = true
					_ = tx.AddError(errors.New("injected legacy settlement failure"))
				}
			}))
			t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove(callback)) })
			require.False(t, recoverPendingTaskSettlement(ctx, task))
			require.True(t, injected)
			pending := reloadTask(t, task.ID)
			assert.True(t, pending.SettlementPending)
			assert.False(t, pending.RefundPending)
			assert.Zero(t, pending.SettlementClaimedAt)
			assert.Equal(t, 4000, pending.Quota)
			assert.Equal(t, 6000, getUserQuota(t, user.Id))
			if tc.snapshot != nil {
				require.NotNil(t, pending.PrivateData.PendingSettlement)
				require.NotNil(t, pending.PrivateData.PendingSettlement.Plan)
				assert.Equal(t, tc.wantCharge, pending.PrivateData.PendingSettlement.Plan.Quota)
				assert.Equal(t, "3000", pending.PrivateData.PendingSettlement.Plan.ExactQuota)
			} else {
				assert.Nil(t, pending.PrivateData.PendingSettlement)
			}

			// A worker that loaded the old row before the first attempt must
			// reuse the saved decision even if today's price implies a refund.
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"legacy-task":0}`))
			require.True(t, recoverPendingTaskSettlement(ctx, &stale))
			require.True(t, recoverPendingTaskSettlement(ctx, &pending))
			stored := reloadTask(t, task.ID)
			assert.False(t, stored.SettlementPending)
			assert.False(t, stored.RefundPending)
			assert.Zero(t, stored.SettlementClaimedAt)
			assert.True(t, stored.PrivateData.ResponsesBackground)
			require.NotNil(t, stored.PrivateData.PendingSettlement)
			require.NotNil(t, stored.PrivateData.PendingSettlement.Plan)
			assert.Equal(t, tc.wantCharge != 0, stored.PrivateData.PendingSettlement.Plan.Settle)
			assert.Equal(t, tc.wantCharge, stored.Quota)
			assert.Equal(t, 10000-tc.wantCharge, getUserQuota(t, user.Id))
			used, _ := getUserUsageAccounting(t, user.Id)
			assert.Equal(t, tc.wantCharge, used)
		})
	}
}

func TestPendingSettlementPlanFreezesChargeAcrossPricingChange(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"plan-freeze-model":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})

	user := createServiceTestUser(t, "plan-freeze", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 10000, "used_quota": 4000}).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-plan-freeze",
		Name:        "plan-freeze",
		Status:      common.TokenStatusEnabled,
		RemainQuota: 6000,
		UsedQuota:   4000,
	}
	require.NoError(t, model.DB.Create(token).Error)
	channel := &model.Channel{
		Name:      "plan-freeze",
		Key:       "sk-test",
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 4000,
	}
	require.NoError(t, model.DB.Create(channel).Error)

	task := &model.Task{
		UserId:    user.Id,
		ChannelId: channel.Id,
		TaskID:    "plan-freeze-task",
		Group:     "default",
		Status:    model.TaskStatusInProgress,
		Quota:     4000,
		Properties: model.Properties{
			OriginModelName: "plan-freeze-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource: BillingSourceWallet,
			TokenId:       token.Id,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "plan-freeze-model",
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(context.Background(), task, &mockAdaptor{}, &relaycommon.TaskInfo{
		Status:      string(model.TaskStatusFailure),
		TotalTokens: 3000,
	}))
	require.NotNil(t, task.PrivateData.PendingSettlement)
	require.NotNil(t, task.PrivateData.PendingSettlement.Plan)
	require.True(t, task.PrivateData.PendingSettlement.Plan.Settle)
	require.Equal(t, 3000, task.PrivateData.PendingSettlement.Plan.Quota)
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)

	// Pricing changes after the terminal CAS must not alter replayed settlement.
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"plan-freeze-model":0}`))
	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, summary.SettlementsAttempted)
	require.Equal(t, 1, summary.SettlementsResolved)
	require.Zero(t, summary.Failed)

	var storedTask model.Task
	require.NoError(t, model.DB.First(&storedTask, task.ID).Error)
	require.Equal(t, 3000, storedTask.Quota)
	require.False(t, storedTask.SettlementPending)
	require.False(t, storedTask.RefundPending)
	require.NotNil(t, storedTask.PrivateData.BillingContext)
	require.Equal(t, "3000", storedTask.PrivateData.BillingContext.ExactQuota)
	var userAfter model.User
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 11000, userAfter.Quota)
	require.Equal(t, 3000, userAfter.UsedQuota)
	var tokenAfter model.Token
	require.NoError(t, model.DB.First(&tokenAfter, token.Id).Error)
	require.Equal(t, 7000, tokenAfter.RemainQuota)
	require.Equal(t, 3000, tokenAfter.UsedQuota)
	var channelAfter model.Channel
	require.NoError(t, model.DB.First(&channelAfter, channel.Id).Error)
	require.Equal(t, int64(3000), channelAfter.UsedQuota)
}

func TestMjBulkFailureTransitionsMarkRefundPending(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "mj-bulk-failure", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"quota": 1000, "used_quota": 200}).Error)

	nullMJ := &model.Midjourney{
		UserId:        user.Id,
		MjId:          "mj-bulk-null",
		Action:        "IMAGINE",
		Status:        "SUBMITTED",
		Progress:      "0%",
		Quota:         100,
		DiscountRatio: 0.8575,
	}
	channelMJ := &model.Midjourney{
		UserId:        user.Id,
		MjId:          "mj-bulk-channel",
		Action:        "IMAGINE",
		Status:        "SUBMITTED",
		Progress:      "0%",
		Quota:         100,
		DiscountRatio: 0.8575,
	}
	require.NoError(t, model.DB.Create(nullMJ).Error)
	require.NoError(t, model.DB.Create(channelMJ).Error)

	require.NoError(t, model.MjBulkUpdateByTaskIds([]int{nullMJ.Id}, map[string]any{
		"status":   "FAILURE",
		"progress": "100%",
	}))
	require.NoError(t, model.MjBulkUpdate([]string{channelMJ.MjId}, map[string]any{
		"fail_reason": "渠道信息获取失败",
		"status":      "FAILURE",
		"progress":    "100%",
	}))

	for _, id := range []int{nullMJ.Id, channelMJ.Id} {
		var stored model.Midjourney
		require.NoError(t, model.DB.First(&stored, id).Error)
		require.True(t, stored.RefundPending)
	}

	transientMJ := &model.Midjourney{
		UserId:        user.Id,
		MjId:          "mj-bulk-transient",
		Action:        "IMAGINE",
		Status:        "SUBMITTED",
		Progress:      "50%",
		Quota:         100,
		DiscountRatio: 0.8575,
	}
	require.NoError(t, model.DB.Create(transientMJ).Error)
	transientMJ.FailReason = "temporary upstream diagnostic"
	won, err := transientMJ.UpdateWithStatus("SUBMITTED")
	require.NoError(t, err)
	require.True(t, won)
	var storedTransient model.Midjourney
	require.NoError(t, model.DB.First(&storedTransient, transientMJ.Id).Error)
	require.False(t, storedTransient.RefundPending)
	require.NoError(t, model.MjBulkUpdateByTaskIds([]int{transientMJ.Id}, map[string]any{
		"status":      "SUBMITTED",
		"progress":    "50%",
		"fail_reason": "temporary upstream diagnostic",
	}))
	require.NoError(t, model.DB.First(&storedTransient, transientMJ.Id).Error)
	require.False(t, storedTransient.RefundPending)
	// Even a stale marker on an active row must not be picked up by the retry worker.
	require.NoError(t, model.DB.Model(&model.Midjourney{}).Where("id = ?", transientMJ.Id).
		Update("refund_pending", true).Error)
	pendingRows, err := model.GetFailedMidjourneysPendingRefund(0, 1000)
	require.NoError(t, err)
	for _, row := range pendingRows {
		require.NotEqual(t, transientMJ.Id, row.Id)
	}
	require.True(t, model.HasPendingAsyncRefundRetries())

	summary, err := retryPendingAsyncRefunds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, summary.MidjourneysAttempted)
	require.Equal(t, 2, summary.MidjourneysRefunded)
	require.Zero(t, summary.Failed)

	for _, id := range []int{nullMJ.Id, channelMJ.Id} {
		var stored model.Midjourney
		require.NoError(t, model.DB.First(&stored, id).Error)
		require.Zero(t, stored.Quota)
		require.False(t, stored.RefundPending)
	}
	var userAfter model.User
	require.NoError(t, model.DB.First(&userAfter, user.Id).Error)
	require.Equal(t, 1200, userAfter.Quota)
	require.Zero(t, userAfter.UsedQuota)
}

func TestFailedTaskZeroPrechargeRetainsReportedUsage(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	seedUser(t, 586, 1000)
	task := makeTask(586, 0, 0, 0, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusFailure
	require.NoError(t, prepareTaskSettlementSnapshot(ctx, task, &mockAdaptor{adjustReturn: 80}, &relaycommon.TaskInfo{Status: model.TaskStatusFailure}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)
	summary, err := retryPendingAsyncRefunds(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.SettlementsResolved)
	assert.Zero(t, summary.TasksAttempted)
	stored := reloadTask(t, task.ID)
	assert.Equal(t, 80, stored.Quota)
	assert.False(t, stored.SettlementPending)
	assert.False(t, stored.RefundPending)
	assert.Equal(t, 920, getUserQuota(t, task.UserId))
}
