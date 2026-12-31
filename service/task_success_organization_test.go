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
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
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
		name              string
		session           bool
		alreadySettled    bool
		refunded          bool
		pendingAtRefund   bool
		channelPosted     bool
		immediate         model.TaskStatus
		interrupt         bool
		invalidTier       bool
		repairFirst       bool
		reserveAfterClaim bool
		raceRepair        bool
		actual            int
		wantCharge        int
	}{
		{name: "repair before success", session: true, repairFirst: true, actual: 140, wantCharge: 140},
		{name: "reserve after expiry claim", session: true, reserveAfterClaim: true, wantCharge: 140},
		{name: "repair races success", session: true, raceRepair: true, actual: 60, wantCharge: 60},
		{name: "repair before fixed price success", session: true, repairFirst: true, wantCharge: 100},
		{name: "late fixed price success after refund", session: true, refunded: true},
		{name: "late usage success after refund", session: true, refunded: true, actual: 140},
		{name: "legacy pending success after refund", session: true, refunded: true, pendingAtRefund: true, actual: 140},
		{name: "late success reverses only its channel charge", session: true, refunded: true, channelPosted: true, actual: 140},
		{name: "pending success reverses its channel charge on retry", session: true, refunded: true, pendingAtRefund: true, channelPosted: true, actual: 140},
		{name: "immediate success settles once", session: true, immediate: model.TaskStatusSuccess, wantCharge: 100},
		{name: "immediate success interrupted after insert", session: true, immediate: model.TaskStatusSuccess, interrupt: true, wantCharge: 100},
		{name: "immediate failure refunds once", session: true, immediate: model.TaskStatusFailure},
		{name: "immediate failure interrupted after insert", session: true, immediate: model.TaskStatusFailure, interrupt: true},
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
			channel := model.Channel{Name: name, Key: "sk-test", Status: common.ChannelStatusEnabled}
			// Only the historical row bypasses InsertSubmittedTask. New rows
			// publish channel usage at insert even without a billing session.
			if tc.alreadySettled {
				channel.UsedQuota = 100
			}
			if tc.refunded {
				channel.UsedQuota = 37 // Unrelated usage must survive reconciliation.
			}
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
			info.TaskRelayInfo = &relaycommon.TaskRelayInfo{Action: "GENERATE"}
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: channel.Id}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
			if tc.session {
				info.ForcePreConsume = true
				require.Nil(t, PreConsumeBilling(c, 100, info))
				if tc.alreadySettled {
					require.NoError(t, info.Billing.Settle(100))
				}
			} else {
				require.NoError(t, PostConsumeQuota(info, 100, 0, false))
			}
			task := model.InitTask(constant.TaskPlatformSuno, info)
			task.Status, task.Quota = model.TaskStatusInProgress, 100
			task.PrivateData.TokenId = token.Id
			task.PrivateData.BillingContext = &model.TaskBillingContext{ExactQuota: "100", BillingRuleVersion: common.BillingRuleVersionA1}
			if tc.reserveAfterClaim {
				var session model.OrganizationBillingSession
				require.NoError(t, db.First(&session, task.OrganizationBillingSessionId).Error)
				now := session.ExpiresAt + 1
				claimed, err := claimExpiredOrganizationBillingSession(session.Id, now)
				require.NoError(t, err)
				require.NotNil(t, claimed)
				require.NoError(t, info.Billing.Reserve(tc.wantCharge))
				task.Quota = tc.wantCharge
				task.PrivateData.BillingContext.ExactQuota = "140"
				repaired, err := RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
				require.NoError(t, err)
				assert.Zero(t, repaired)
				require.NoError(t, InsertSubmittedTask(ctx, task))
				require.NoError(t, SettleSubmittedTask(c, info, task))
				require.NoError(t, db.First(&session, session.Id).Error)
				assert.Equal(t, tc.wantCharge, session.SettledQuota)
				assert.Equal(t, tc.wantCharge, getTokenUsedQuota(t, token.Id))
				assert.Equal(t, int64(tc.wantCharge), getChannelUsedQuota(t, channel.Id))
				require.NoError(t, db.First(org, org.Id).Error)
				assert.Equal(t, tc.wantCharge, org.UsedQuota)
				return
			}
			if tc.invalidTier {
				const expr = "invalid("
				task.PrivateData.BillingContext.TieredSnapshot = &billingexpr.BillingSnapshot{
					ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true,
					EstimatedTier: "estimate", UsageFacts: map[string]any{"seconds": float64(5)},
				}
			} else if tc.actual == 0 {
				task.PrivateData.BillingContext.PerCallBilling = true
			}
			if tc.refunded {
				if tc.channelPosted {
					if tc.pendingAtRefund {
						task.Status = model.TaskStatusSuccess
					}
					require.NoError(t, InsertSubmittedTask(ctx, task))
					require.EqualValues(t, 137, getChannelUsedQuota(t, channel.Id))
					require.NoError(t, (&OrganizationFunding{relayInfo: info}).RefundWithToken())
				} else {
					// Simulate an older gateway persisting a row after repair
					// won the race. There was no channel posting in this case.
					require.Equal(t, 1, repairExpiredTaskSession(t, task))
					require.ErrorIs(t, InsertSubmittedTask(ctx, task), errOrganizationSessionRefunded)
					require.Zero(t, task.ID)
					if tc.pendingAtRefund {
						task.Status = model.TaskStatusSuccess
						task.SettlementPending = true
						require.NoError(t, prepareTaskSettlementSnapshot(ctx, task, &mockAdaptor{adjustReturn: tc.actual},
							&relaycommon.TaskInfo{Status: model.TaskStatusSuccess}))
					}
					require.NoError(t, task.Insert())
				}
				if !tc.pendingAtRefund {
					late := reloadTask(t, task.ID)
					late.Status = model.TaskStatusSuccess
					stale := late
					if tc.channelPosted {
						injected := errors.New("channel reversal failed")
						callback := "test:fail-channel-reversal-" + name
						require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
							if tx.Statement.Table == "channels" {
								_ = tx.AddError(injected)
							}
						}))
						_, err := commitPolledTaskStatus(&late, model.TaskStatusInProgress)
						require.NoError(t, db.Callback().Update().Remove(callback))
						require.ErrorIs(t, err, injected)
						assert.EqualValues(t, model.TaskStatusInProgress, reloadTask(t, task.ID).Status)
						assert.EqualValues(t, 137, getChannelUsedQuota(t, channel.Id))
					}
					require.NoError(t, finalizePolledTask(ctx, &late, model.TaskStatusInProgress,
						&mockAdaptor{adjustReturn: tc.actual}, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}))
					won, err := commitPolledTaskStatus(&stale, model.TaskStatusInProgress)
					require.NoError(t, err)
					assert.False(t, won)
				}
				summary, err := retryPendingAsyncRefunds(ctx)
				require.NoError(t, err)
				assert.Zero(t, summary.Failed)
				if tc.pendingAtRefund {
					assert.Equal(t, 1, summary.SettlementsResolved)
				} else {
					assert.Zero(t, summary.SettlementsAttempted)
				}
				stored := reloadTask(t, task.ID)
				assert.EqualValues(t, model.TaskStatusSuccess, stored.Status)
				assert.Zero(t, stored.Quota)
				assert.False(t, stored.SettlementPending)
				assert.False(t, stored.RefundPending)
				assert.Zero(t, stored.SettlementClaimedAt)
				require.NotNil(t, stored.PrivateData.BillingContext)
				assert.True(t, stored.PrivateData.BillingContext.OrganizationSessionRefunded)
				assert.False(t, stored.PrivateData.BillingContext.ChannelQuotaRecorded)
				assert.Empty(t, stored.PrivateData.BillingContext.ExactQuota)
				require.NoError(t, db.First(org, org.Id).Error)
				assert.Zero(t, org.UsedQuota)
				assert.Zero(t, org.RequestCount)
				assert.Equal(t, 1000, getTokenRemainQuota(t, token.Id))
				assert.EqualValues(t, 37, getChannelUsedQuota(t, channel.Id))
				var records []model.OrganizationBillingRecord
				require.NoError(t, db.Where("session_id = ?", task.OrganizationBillingSessionId).Order("id").Find(&records).Error)
				require.Len(t, records, 2)
				assert.Equal(t, model.OrganizationBillingRecordTypeRefund, records[1].RecordType)
				summary, err = retryPendingAsyncRefunds(ctx)
				require.NoError(t, err)
				assert.Zero(t, summary.SettlementsAttempted)
				return
			}
			if tc.immediate != "" {
				task.Status = tc.immediate
				if tc.immediate == model.TaskStatusFailure {
					task.FailReason = "upstream rejected submission"
					if tc.interrupt {
						// A zero submit price does not erase the reserved 100.
						task.Quota = 0
						task.PrivateData.BillingContext.ExactQuota = "0"
					}
				}
			}
			if tc.alreadySettled {
				require.NoError(t, task.Insert())
			} else {
				require.NoError(t, InsertSubmittedTask(ctx, task))
			}

			if !tc.session {
				require.EqualValues(t, 100, getChannelUsedQuota(t, channel.Id))
			}
			if tc.immediate != "" {
				require.True(t, reloadTask(t, task.ID).SettlementPending)
				require.ErrorIs(t, InsertSubmittedTask(ctx, task), ErrTaskSessionInUse)
				if !tc.interrupt {
					require.NoError(t, SettleSubmittedTask(c, info, task))
					previous := common.LogConsumeEnabled
					common.LogConsumeEnabled = tc.immediate == model.TaskStatusFailure
					t.Cleanup(func() { common.LogConsumeEnabled = previous })
					info.PriceData.Quota = 100
					LogTaskConsumption(c, info, task)
				} else {
					assert.Zero(t, repairExpiredTaskSession(t, task))
				}
				summary, err := retryPendingAsyncRefunds(ctx)
				require.NoError(t, err)
				if tc.interrupt {
					assert.Equal(t, 1, summary.SettlementsResolved)
					assert.Zero(t, summary.Failed)
					summary, err = retryPendingAsyncRefunds(ctx)
					require.NoError(t, err)
				}
				assert.Zero(t, summary.SettlementsAttempted)
				assert.Zero(t, summary.TasksAttempted)
				if tc.immediate == model.TaskStatusSuccess {
					assertOrganizationTaskSettlement(t, task, tc.wantCharge, false)
					return
				}

				stored := reloadTask(t, task.ID)
				assert.EqualValues(t, model.TaskStatusFailure, stored.Status)
				assert.Equal(t, "upstream rejected submission", stored.FailReason)
				assert.Zero(t, stored.Quota)
				assert.False(t, stored.SettlementPending)
				assert.False(t, stored.RefundPending)
				assert.Zero(t, stored.SettlementClaimedAt)
				require.NoError(t, db.First(org, org.Id).Error)
				assert.Zero(t, org.UsedQuota)
				assert.Zero(t, org.RequestCount)
				_, memberUsed := storedMemberQuota(t, org.Id, task.UserId)
				assert.Zero(t, memberUsed)
				assert.Equal(t, 1000, getTokenRemainQuota(t, token.Id))
				assert.Zero(t, getTokenUsedQuota(t, token.Id))
				assert.Zero(t, getChannelUsedQuota(t, channel.Id))
				var session model.OrganizationBillingSession
				require.NoError(t, db.First(&session, task.OrganizationBillingSessionId).Error)
				assert.Equal(t, model.OrganizationBillingSessionStatusRefunded, session.Status)
				assert.Equal(t, 100, session.RefundedQuota)
				var records []model.OrganizationBillingRecord
				require.NoError(t, db.Where("session_id = ?", session.Id).Order("id").Find(&records).Error)
				require.Len(t, records, 2)
				assert.Equal(t, model.OrganizationBillingRecordTypePreConsume, records[0].RecordType)
				assert.Equal(t, model.OrganizationBillingRecordTypeRefund, records[1].RecordType)
				assert.Equal(t, -100, records[1].UsedQuotaDelta)
				var charges int64
				require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", task.UserId, model.LogTypeConsume).Count(&charges).Error)
				assert.Zero(t, charges)
				return
			}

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
					assert.Zero(t, repairExpiredTaskSession(t, task))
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

func repairExpiredTaskSession(t *testing.T, task *model.Task) int {
	t.Helper()
	var session model.OrganizationBillingSession
	require.NoError(t, model.DB.First(&session, task.OrganizationBillingSessionId).Error)
	require.Positive(t, session.ExpiresAt)
	now := session.ExpiresAt + 1
	claimed, err := claimExpiredOrganizationBillingSession(session.Id, now)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	repaired, err := RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
	require.NoError(t, err)
	return repaired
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
