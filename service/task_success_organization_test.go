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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSuccessfulTaskOrganizationSettlement(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	runSuccessfulTaskOrganizationSettlement(t)
}

func TestSuccessfulTaskOrganizationSettlementExternalDatabases(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{},
		&model.Midjourney{}, &model.Log{}, &model.Organization{}, &model.OrganizationMember{},
		&model.OrganizationBillingSession{}, &model.OrganizationBillingRecord{}, &model.OrganizationExchangeRate{}))
	runSuccessfulTaskOrganizationSettlement(t)
}

func runSuccessfulTaskOrganizationSettlement(t *testing.T) {
	t.Helper()
	db := model.DB
	for _, tc := range []struct {
		name           string
		session        bool
		alreadySettled bool
		invalidTier    bool
		repairFirst    bool
		raceRepair     bool
		actual         int
		wantCharge     int
	}{
		{name: "repair before success", session: true, repairFirst: true, actual: 140, wantCharge: 140},
		{name: "repair races success", session: true, raceRepair: true, actual: 60, wantCharge: 60},
		{name: "repair before fixed price success", session: true, repairFirst: true, wantCharge: 100},
		{name: "repair before expression fallback", session: true, repairFirst: true, invalidTier: true, wantCharge: 100},
		{name: "open session rolls back with task", session: true, actual: 140, wantCharge: 140},
		{name: "settled session keeps original charge", session: true, alreadySettled: true, actual: 140, wantCharge: 100},
		{name: "without session rolls back with log", actual: 60, wantCharge: 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			name := "org-task-" + common.GetRandomString(8)
			org := createPlaygroundOrganizationFixture(t, name, "default", 2000, 0)
			member := createMemberQuotaTestMember(t, org.Id, name, model.OrganizationMemberStatusActive, 1000, 0)
			token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{
				Name: name, ExpiredTime: -1, RemainQuota: 1000,
			})
			require.NoError(t, err)
			channel := model.Channel{Name: name, Key: "sk-test", Status: common.ChannelStatusEnabled, UsedQuota: 100}
			require.NoError(t, db.Create(&channel).Error)
			t.Cleanup(func() {
				for _, row := range []any{&model.Log{}, &model.Task{}, &model.OrganizationBillingRecord{},
					&model.OrganizationBillingSession{}, &model.OrganizationMember{}} {
					assert.NoError(t, db.Where("organization_id = ?", org.Id).Delete(row).Error)
				}
				assert.NoError(t, db.Unscoped().Delete(token).Error)
				assert.NoError(t, db.Delete(&channel).Error)
				assert.NoError(t, db.Delete(org).Error)
				assert.NoError(t, db.Unscoped().Delete(&member).Error)
			})

			info := organizationBillingRelayInfo(token, org.Id)
			info.RequestId = name
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: channel.Id}
			if tc.session {
				funding := &OrganizationFunding{relayInfo: info}
				require.NoError(t, funding.PreConsumeWithToken(100))
				if tc.alreadySettled {
					require.NoError(t, funding.SettleWithTokenActual(100))
				}
			} else {
				require.NoError(t, PostConsumeQuota(info, 100, 0, false))
			}
			task := model.InitTask(constant.TaskPlatformSuno, info)
			task.Status, task.Quota = model.TaskStatusInProgress, 100
			task.PrivateData.TokenId = token.Id
			task.PrivateData.BillingContext = &model.TaskBillingContext{ExactQuota: "100", BillingRuleVersion: common.BillingRuleVersionA1}
			if tc.invalidTier {
				const expr = "invalid("
				task.PrivateData.BillingContext.TieredSnapshot = &billingexpr.BillingSnapshot{
					ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true,
					EstimatedTier: "estimate", UsageFacts: map[string]any{"seconds": float64(5)},
				}
			} else if tc.actual == 0 {
				task.PrivateData.BillingContext.PerCallBilling = true
			}
			require.NoError(t, task.Insert())

			if tc.repairFirst || tc.raceRepair {
				var session model.OrganizationBillingSession
				require.NoError(t, db.First(&session, task.OrganizationBillingSessionId).Error)
				now := session.ExpiresAt + 1
				claimed, err := claimExpiredOrganizationBillingSession(session.Id, now)
				require.NoError(t, err)
				require.NotNil(t, claimed)

				// The poller already has SUCCESS, but repair can still see the
				// persisted IN_PROGRESS row. Exercise both a repair that finishes
				// first and one that competes with the terminal commit.
				task.Status = model.TaskStatusSuccess
				start := make(chan struct{})
				done := make(chan error, 1)
				go func() {
					<-start
					done <- finalizePolledTask(ctx, task, model.TaskStatusInProgress,
						&mockAdaptor{adjustReturn: tc.actual}, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess})
				}()
				if tc.raceRepair {
					close(start)
				}
				repaired, repairErr := RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
				if tc.repairFirst {
					close(start)
				}
				require.NoError(t, <-done)
				require.NoError(t, repairErr)
				assert.Zero(t, repaired)
				// A stale repair worker must not undo the final charge.
				repaired, err = RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
				require.NoError(t, err)
				assert.Zero(t, repaired)
				assertOrganizationTaskSettlement(t, task, tc.wantCharge, false)
				if tc.invalidTier {
					stored := reloadTask(t, task.ID)
					require.NotNil(t, stored.PrivateData.BillingContext)
					tier := stored.PrivateData.BillingContext.TieredSnapshot
					require.NotNil(t, tier)
					assert.Equal(t, "estimate", tier.EstimatedTier)
					assert.Equal(t, map[string]any{"seconds": float64(5)}, tier.UsageFacts)
				}
				return
			}

			task.Status = model.TaskStatusSuccess
			require.NoError(t, prepareTaskSettlementSnapshot(ctx, task, &mockAdaptor{adjustReturn: tc.actual}, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}))
			won, err := commitPolledTaskStatus(task, model.TaskStatusInProgress)
			require.NoError(t, err)
			require.True(t, won)

			if !tc.alreadySettled {
				// Both errors occur after the organization, member, token and
				// channel have been adjusted in the settlement transaction.
				injected := false
				callback := "test:fail-org-settlement-" + name
				if tc.session {
					require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
						updates, _ := tx.Statement.Dest.(map[string]any)
						if tx.Statement.Table == "tasks" && updates["quota"] != nil && !injected {
							injected = true
							_ = tx.AddError(errors.New("injected task write failure"))
						}
					}))
					t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove(callback)) })
				} else {
					require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
						if tx.Statement.Table == "logs" && !injected {
							injected = true
							_ = tx.AddError(errors.New("injected adjustment log failure"))
						}
					}))
					t.Cleanup(func() { assert.NoError(t, db.Callback().Create().Remove(callback)) })
				}
				settleTaskFromSnapshot(ctx, task)
				require.True(t, injected)
				assertOrganizationTaskSettlement(t, task, 100, true)
				if tc.session {
					// Expiry repair must leave the durable successful task to
					// the settlement worker even when both leases have expired.
					var session model.OrganizationBillingSession
					require.NoError(t, db.First(&session, task.OrganizationBillingSessionId).Error)
					require.Positive(t, session.ExpiresAt)
					now := session.ExpiresAt + 1
					claimed, err := claimExpiredOrganizationBillingSession(task.OrganizationBillingSessionId, now)
					require.NoError(t, err)
					require.NotNil(t, claimed)
					repaired, err := RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
					require.NoError(t, err)
					assert.Zero(t, repaired)
				}
			}

			// For an already settled session the worker starts immediately
			// after the terminal CAS, as it would after a process restart.
			summary, err := retryPendingAsyncRefunds(ctx)
			require.NoError(t, err)
			assert.Equal(t, 1, summary.SettlementsAttempted)
			assert.Equal(t, 1, summary.SettlementsResolved)
			assert.Zero(t, summary.TasksAttempted)
			assert.Zero(t, summary.Failed)
			summary, err = retryPendingAsyncRefunds(ctx)
			require.NoError(t, err)
			assert.Zero(t, summary.SettlementsAttempted)
			assert.Zero(t, summary.TasksAttempted)
			assertOrganizationTaskSettlement(t, task, tc.wantCharge, false)
		})
	}
}

func assertOrganizationTaskSettlement(t *testing.T, task *model.Task, charge int, pending bool) {
	t.Helper()
	db := model.DB
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.EqualValues(t, model.TaskStatusSuccess, stored.Status)
	assert.Equal(t, charge, stored.Quota)
	assert.Equal(t, pending, stored.SettlementPending)
	assert.Zero(t, stored.SettlementClaimedAt)
	assert.False(t, stored.RefundPending)
	require.NotNil(t, stored.PrivateData.BillingContext)
	if charge == 100 {
		assert.Equal(t, "100", stored.PrivateData.BillingContext.ExactQuota)
	} else {
		assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
	}
	var org model.Organization
	require.NoError(t, db.First(&org, task.OrganizationId).Error)
	assert.Equal(t, charge, org.UsedQuota)
	_, memberUsed := storedMemberQuota(t, org.Id, task.UserId)
	assert.Equal(t, charge, memberUsed)
	assert.Equal(t, charge, getTokenUsedQuota(t, task.TokenId))
	assert.Equal(t, 1000-charge, getTokenRemainQuota(t, task.TokenId))
	assert.Equal(t, int64(charge), getChannelUsedQuota(t, task.ChannelId))
	assert.Zero(t, getUserQuota(t, task.UserId))
	used, requests := getUserUsageAccounting(t, task.UserId)
	assert.Zero(t, used)
	assert.Zero(t, requests)

	var logs []model.Log
	require.NoError(t, db.Where("user_id = ?", task.UserId).Find(&logs).Error)
	if task.OrganizationBillingSessionId == 0 {
		assert.Equal(t, 1, org.RequestCount)
		if pending {
			assert.Empty(t, logs)
			return
		}
		require.Len(t, logs, 1)
		assert.Equal(t, model.LogTypeRefund, logs[0].Type)
		assert.Equal(t, 40, logs[0].Quota)
		assert.Equal(t, org.Id, logs[0].OrganizationId)
		assert.Equal(t, model.AccountContextTypeOrganization, logs[0].BillingAccountType)
		return
	}

	assert.Empty(t, logs)
	var session model.OrganizationBillingSession
	require.NoError(t, db.First(&session, task.OrganizationBillingSessionId).Error)
	var records []model.OrganizationBillingRecord
	require.NoError(t, db.Where("session_id = ?", session.Id).Order("id").Find(&records).Error)
	assert.Zero(t, session.RefundedQuota)
	if pending {
		assert.Zero(t, org.RequestCount)
		assert.Equal(t, model.OrganizationBillingSessionStatusPreConsumed, session.Status)
		require.Len(t, records, 1)
		assert.Equal(t, model.OrganizationBillingRecordTypePreConsume, records[0].RecordType)
		return
	}
	assert.Equal(t, 1, org.RequestCount)
	assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
	assert.Equal(t, charge, session.SettledQuota)
	require.Len(t, records, 2)
	assert.Equal(t, model.OrganizationBillingRecordTypeSettle, records[1].RecordType)
	assert.Equal(t, charge, records[1].UsageQuota)
	assert.Equal(t, charge-100, records[1].UsedQuotaDelta)
}
