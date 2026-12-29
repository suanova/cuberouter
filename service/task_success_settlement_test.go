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
	"strconv"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSuccessfulTaskSettlementRetry(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	runSuccessfulTaskSettlementRetry(t)
}

func TestSuccessfulTaskSettlementRetryExternalDatabases(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSubscription{},
		&model.Channel{}, &model.Task{}, &model.Midjourney{}, &model.Log{}))
	runSuccessfulTaskSettlementRetry(t)
}

func runSuccessfulTaskSettlementRetry(t *testing.T) {
	t.Helper()
	db := model.DB
	oldCache, oldLogging := common.MemoryCacheEnabled, common.LogConsumeEnabled
	oldModel := ratio_setting.ModelRatio2JSONString()
	oldGroup := ratio_setting.GroupRatio2JSONString()
	oldGroupGroup := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		common.MemoryCacheEnabled, common.LogConsumeEnabled = oldCache, oldLogging
		assert.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldModel))
		assert.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroup))
		assert.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(oldGroupGroup))
	})
	common.MemoryCacheEnabled, common.LogConsumeEnabled = false, true
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{}`))

	t.Run("billing log distinguishes missing identities from lookup errors", func(t *testing.T) {
		tx := db.Begin()
		require.NoError(t, tx.Error)
		t.Cleanup(func() { assert.NoError(t, tx.Rollback().Error) })

		name := "removed-" + common.GetRandomString(8)
		user := model.User{Username: name, AffCode: name}
		require.NoError(t, tx.Create(&user).Error)
		token := model.Token{UserId: user.Id, Key: "sk-" + name, Name: name}
		require.NoError(t, tx.Create(&token).Error)
		require.NoError(t, tx.Delete(&token).Error)
		require.NoError(t, tx.Unscoped().Delete(&user).Error)

		params := model.RecordTaskBillingLogParams{UserId: user.Id, TokenId: token.Id, LogType: model.LogTypeRefund, Quota: 25}
		log, err := model.RecordTaskBillingLogTx(tx, params)
		require.NoError(t, err)
		require.NotNil(t, log)
		var stored model.Log
		require.NoError(t, tx.First(&stored, log.Id).Error)
		assert.Empty(t, stored.Username)
		assert.Empty(t, stored.TokenName)
		assert.Equal(t, user.Id, stored.UserId)
		assert.Equal(t, token.Id, stored.TokenId)

		// A failed lookup must propagate so the caller can roll back settlement.
		lookupErr := errors.New("injected token lookup failure")
		callback := "test:fail-billing-log-lookup-" + name
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(query *gorm.DB) {
			if query.Statement.Table == "tokens" {
				_ = query.AddError(lookupErr)
			}
		}))
		t.Cleanup(func() { assert.NoError(t, db.Callback().Query().Remove(callback)) })
		log, err = model.RecordTaskBillingLogTx(tx, params)
		require.ErrorIs(t, err, lookupErr)
		assert.Nil(t, log)
	})

	for _, tc := range []struct {
		name          string
		source        string
		precharge     int
		actual        int
		logType       int
		logQuota      int
		exactDelta    string
		exactQuota    string
		tiered        bool
		autoDuration  bool
		batch         bool
		expiredWorker bool
		nullNames     bool
	}{
		{
			name: "wallet debit", source: BillingSourceWallet, precharge: 4000, actual: 5000,
			logType: model.LogTypeConsume, logQuota: 1000, exactDelta: "999.75", expiredWorker: true,
		},
		{
			name: "wallet debit with NULL log names", source: BillingSourceWallet, precharge: 4000, actual: 5000,
			logType: model.LogTypeConsume, logQuota: 1000, exactDelta: "999.75", nullNames: true,
		},
		{
			name: "wallet refund", source: BillingSourceWallet, precharge: 4000, actual: 3000,
			logType: model.LogTypeRefund, logQuota: 1000, exactDelta: "1000.25", batch: true,
		},
		{
			name: "zero precharge", source: BillingSourceWallet, precharge: 0, actual: 5000,
			logType: model.LogTypeConsume, logQuota: 5000, exactDelta: "5000",
		},
		{
			name: "subscription", source: BillingSourceSubscription, precharge: 4000, actual: 3000,
			logType: model.LogTypeRefund, logQuota: 1000, exactDelta: "1000.25",
		},
		{
			name: "auto duration", source: BillingSourceWallet, precharge: 4000, actual: 3000,
			logType: model.LogTypeRefund, logQuota: 1000, exactDelta: "1000.0625", exactQuota: "3000.1875", autoDuration: true,
		},
		{
			name: "tiered debit", source: BillingSourceWallet, precharge: 4000, actual: 5000,
			logType: model.LogTypeConsume, logQuota: 1000, exactDelta: "1000.24", exactQuota: "5000.49", tiered: true,
		},
		{
			name: "tiered exact change without integer delta", source: BillingSourceWallet, precharge: 4000, actual: 4000,
			exactQuota: "4000.49", tiered: true, batch: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
			name := "settle-" + common.GetRandomString(8)
			user := createServiceTestUser(t, name, common.RoleCommonUser)
			require.NoError(t, db.Model(&user).Updates(map[string]any{
				"quota": 10000, "used_quota": tc.precharge, "request_count": 1,
			}).Error)
			token := model.Token{
				UserId: user.Id, Key: "sk-" + name, Name: "token-" + name, Status: common.TokenStatusEnabled,
				RemainQuota: 10000 - tc.precharge, UsedQuota: tc.precharge,
			}
			require.NoError(t, db.Create(&token).Error)
			channel := model.Channel{
				Name: name, Type: constant.ChannelTypeKling, Key: "sk-test",
				Status: common.ChannelStatusEnabled, UsedQuota: int64(tc.precharge),
			}
			require.NoError(t, db.Create(&channel).Error)
			var sub model.UserSubscription
			if tc.source == BillingSourceSubscription {
				sub = model.UserSubscription{UserId: user.Id, Status: "active", AmountTotal: 10000, AmountUsed: int64(tc.precharge)}
				require.NoError(t, db.Create(&sub).Error)
			}
			task := makeTask(user.Id, channel.Id, tc.precharge, token.Id, tc.source, sub.Id)
			task.TaskID = name
			task.TokenId = token.Id
			task.Data = nil
			bc := task.PrivateData.BillingContext
			bc.ModelPrice, bc.ModelRatio = 0, 1
			bc.BillingRuleVersion = common.BillingRuleVersionA1
			bc.ExactQuota = "4000.25"
			if tc.precharge == 0 {
				bc.ExactQuota = "0"
			}
			info := relaycommon.TaskInfo{TaskID: name, Status: model.TaskStatusSuccess, TotalTokens: tc.actual}
			if tc.tiered {
				const expr = `u("seconds") > 0 ? tier("final", u("seconds") * 1000 + 0.49) : tier("estimate", 4000.25)`
				bc.TieredSnapshot = &billingexpr.BillingSnapshot{
					ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), GroupRatio: 1, QuotaPerUnit: 1, ExprVersion: 1, TaskUsageBilling: true,
					UsageFacts: map[string]any{"seconds": float64(0)}, EstimatedTier: "estimate",
				}
				info.UsageFacts = map[string]any{"seconds": float64(tc.actual / 1000)}
			}
			if tc.autoDuration {
				bc.PerCallBilling, bc.AutoDuration = true, true
				bc.OtherRatios = map[string]float64{"seconds": 4}
				info.UsageFacts = map[string]any{"seconds": float64(3)}
			}
			preExact := bc.ExactQuota
			require.NoError(t, db.Create(task).Error)
			t.Cleanup(func() {
				assert.NoError(t, db.Where("user_id = ?", user.Id).Delete(&model.Log{}).Error)
				assert.NoError(t, db.Delete(task).Error)
				if sub.Id != 0 {
					assert.NoError(t, db.Delete(&sub).Error)
				}
				assert.NoError(t, db.Delete(&channel).Error)
				assert.NoError(t, db.Unscoped().Delete(&token).Error)
				assert.NoError(t, db.Unscoped().Delete(&user).Error)
			})

			// The terminal transition and lease claim must succeed. Fail only the
			// final quota write after funding, token and usage changes have run.
			injected := false
			callback := "test:fail-quota-write-" + name
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
				if tx.Statement.Table != "tasks" || injected {
					return
				}
				updates, _ := tx.Statement.Dest.(map[string]any)
				if _, ok := updates["quota"]; ok {
					injected = true
					_ = tx.AddError(errors.New("injected final quota write failure"))
				}
			}))
			t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove(callback)) })

			tasks := map[string]*model.Task{name: task}
			if tc.batch {
				adaptor := &scriptedBatchPollingAdaptor{results: map[string]*BatchTaskResult{name: {TaskInfo: info}}}
				require.NoError(t, updateBatchTasks(ctx, adaptor, channel.Id, []string{name}, tasks))
			} else {
				require.NoError(t, updateVideoSingleTask(ctx, &scriptedPollingAdaptor{parse: &info}, &channel, name, tasks))
			}
			require.True(t, injected)
			assert.Equal(t, tc.precharge, task.Quota)
			assert.Equal(t, preExact, task.PrivateData.BillingContext.ExactQuota)
			var pending model.Task
			require.NoError(t, db.First(&pending, task.ID).Error)
			require.EqualValues(t, model.TaskStatusSuccess, pending.Status)
			require.True(t, pending.SettlementPending)
			assert.False(t, pending.RefundPending)
			assert.Zero(t, pending.SettlementClaimedAt)
			require.NotNil(t, pending.PrivateData.BillingContext)
			assert.Equal(t, preExact, pending.PrivateData.BillingContext.ExactQuota)
			assertSuccessfulTaskAccounting(t, &pending, tc.precharge, 10000)
			var logs []model.Log
			require.NoError(t, db.Where("user_id = ?", user.Id).Find(&logs).Error)
			assert.Empty(t, logs)
			require.True(t, asyncRefundRetryHandler{}.Enabled())

			wantUsername, wantTokenName := user.Username, token.Name
			if tc.nullNames {
				require.NoError(t, db.Model(&user).UpdateColumn("username", nil).Error)
				require.NoError(t, db.Model(&token).UpdateColumn("name", nil).Error)
				wantUsername, wantTokenName = "", ""
			}

			// A restart can see different live prices. Recovery must use the
			// original charge and, if another owner is still active, wait for it.
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":2}`))
			if tc.expiredWorker {
				candidates := [2]model.Task{pending, pending}
				var claimed [2]bool
				var claimErr [2]error
				start := make(chan struct{})
				var claims sync.WaitGroup
				for i := range candidates {
					claims.Go(func() {
						<-start
						claimed[i], claimErr[i] = candidates[i].ClaimSettlementOwnership()
					})
				}
				close(start)
				claims.Wait()
				require.NoError(t, claimErr[0])
				require.NoError(t, claimErr[1])
				require.NotEqual(t, claimed[0], claimed[1], "only one worker can own the pending settlement")
				if claimed[0] {
					pending = candidates[0]
				} else {
					pending = candidates[1]
				}
				summary, err := retryPendingAsyncRefunds(ctx)
				require.NoError(t, err)
				require.Zero(t, summary.SettlementsAttempted)
				pending.SettlementClaimedAt -= model.TaskSettlementClaimLeaseSeconds + 1
				require.NoError(t, db.Model(&pending).Update("settlement_claimed_at", pending.SettlementClaimedAt).Error)
			}
			summary, err := retryPendingAsyncRefunds(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, summary.SettlementsAttempted)
			require.Equal(t, 1, summary.SettlementsResolved)
			assert.Zero(t, summary.TasksAttempted)
			assert.Zero(t, summary.Failed)
			if tc.expiredWorker {
				settled, _ := RecalculateTaskQuota(ctx, &pending, TaskQuotaCharge{
					Quota: tc.actual, Exact: decimal.NewFromInt(int64(tc.actual)),
				}, "resumed stale worker")
				assert.False(t, settled)
			}
			summary, err = retryPendingAsyncRefunds(ctx)
			require.NoError(t, err)
			assert.Zero(t, summary.SettlementsAttempted)
			assert.Zero(t, summary.TasksAttempted)
			var completed model.Task
			require.NoError(t, db.First(&completed, task.ID).Error)
			assert.EqualValues(t, model.TaskStatusSuccess, completed.Status)
			assert.False(t, completed.SettlementPending)
			assert.False(t, completed.RefundPending)
			assert.Zero(t, completed.SettlementClaimedAt)
			require.NotNil(t, completed.PrivateData.BillingContext)
			assert.Equal(t, sub.Id, completed.PrivateData.SubscriptionId)
			wantExact := tc.exactQuota
			if wantExact == "" {
				wantExact = strconv.Itoa(tc.actual)
			}
			assert.Equal(t, wantExact, completed.PrivateData.BillingContext.ExactQuota)
			if tc.tiered {
				tier := completed.PrivateData.BillingContext.TieredSnapshot
				require.NotNil(t, tier)
				assert.Equal(t, "final", tier.EstimatedTier)
				assert.Equal(t, info.UsageFacts, tier.UsageFacts)
			}
			wantWallet := 10000
			if tc.source == BillingSourceWallet {
				wantWallet += tc.precharge - tc.actual
			}
			assertSuccessfulTaskAccounting(t, &completed, tc.actual, wantWallet)
			require.NoError(t, db.Where("user_id = ?", user.Id).Find(&logs).Error)
			if tc.actual == tc.precharge {
				assert.Empty(t, logs)
				return
			}
			require.Len(t, logs, 1)
			assert.Equal(t, tc.logType, logs[0].Type)
			assert.Equal(t, tc.logQuota, logs[0].Quota)
			assert.Equal(t, wantTokenName, logs[0].TokenName)
			assert.Equal(t, wantUsername, logs[0].Username)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
			assert.Equal(t, name, other["task_id"])
			assert.Equal(t, tc.exactDelta, other[common.BillingExactQuotaKey])
			if tc.tiered {
				assert.Equal(t, "final", other["matched_tier"])
				assert.Equal(t, info.UsageFacts, other["usage_facts"])
			}
		})
	}
}

func assertSuccessfulTaskAccounting(t *testing.T, task *model.Task, charged, wallet int) {
	t.Helper()
	assert.Equal(t, charged, task.Quota)
	assert.Equal(t, wallet, getUserQuota(t, task.UserId))
	if subID := task.PrivateData.SubscriptionId; subID > 0 {
		assert.Equal(t, int64(charged), getSubscriptionUsed(t, subID))
	}
	used, requests := getUserUsageAccounting(t, task.UserId)
	assert.Equal(t, charged, used)
	assert.Equal(t, 1, requests)
	assert.Equal(t, int64(charged), getChannelUsedQuota(t, task.ChannelId))
	assert.Equal(t, charged, getTokenUsedQuota(t, task.TokenId))
	assert.Equal(t, 10000-charged, getTokenRemainQuota(t, task.TokenId))
}

// The worker may be the very first caller after the status CAS. A stale
// realtime response and a duplicate poll must not reopen or reprice the task.
func TestSuccessfulTaskRecoveryAfterTerminalCommit(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	const userID = 595
	seedUser(t, userID, 10000)
	task := makeTask(userID, 0, 100, 0, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusSuccess
	require.NoError(t, prepareTaskSettlementSnapshot(ctx, task, &mockAdaptor{adjustReturn: 140}, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)
	stale := *task
	stale.Status = model.TaskStatusInProgress
	won, err = stale.UpdateWithStatus(model.TaskStatusSuccess)
	require.NoError(t, err)
	require.False(t, won)
	authorized, err := task.AuthorizeRefundFromSettlement()
	require.NoError(t, err)
	assert.False(t, authorized)
	assert.False(t, RefundTaskQuota(ctx, task, "invalid success refund"))

	logs, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := logs.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previous := model.LOG_DB
	model.LOG_DB = logs
	t.Cleanup(func() { model.LOG_DB = previous; assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, logs.AutoMigrate(&model.Log{}))
	summary, err := retryPendingAsyncRefunds(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.SettlementsResolved)
	// A poller holding the original, still-pending snapshot resumes late.
	assert.True(t, settleTaskFromSnapshot(ctx, task))
	stored := reloadTask(t, task.ID)
	assert.False(t, stored.SettlementPending)
	assert.Equal(t, 140, stored.Quota)
	assert.Equal(t, 9960, getUserQuota(t, userID))
	assert.Equal(t, int64(1), countLogs(t))
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, 40, log.Quota)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	var mainLogs int64
	require.NoError(t, model.DB.Model(&model.Log{}).Count(&mainLogs).Error)
	assert.Zero(t, mainLogs)
}

func TestSuccessfulTaskGroupLookupFailureLeavesTaskPollable(t *testing.T) {
	fixture := setupTaskDiscountFixture(t, "legacy-group", 0.5)
	task := fixture.task
	require.NoError(t, model.DB.Model(task).Update("group", "").Error)
	require.Empty(t, task.Group)
	lookupFailure := errors.New("temporary user lookup failure")
	injected := false
	const callback = "test:fail-legacy-task-group-lookup"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if !injected && tx.Statement.Table == "users" {
			injected = true
			_ = tx.AddError(lookupFailure)
		}
	}))
	t.Cleanup(func() { assert.NoError(t, model.DB.Callback().Query().Remove(callback)) })
	ctx := context.Background()
	channel := &model.Channel{Id: task.ChannelId, Type: constant.ChannelTypeKling}
	adaptor := &scriptedPollingAdaptor{parse: &relaycommon.TaskInfo{Status: model.TaskStatusSuccess, TotalTokens: taskDiscountTotalTokens}}
	err := updateVideoSingleTask(ctx, adaptor, channel, task.TaskID, map[string]*model.Task{task.TaskID: task})
	require.ErrorIs(t, err, lookupFailure)
	retry := reloadTask(t, task.ID)
	require.EqualValues(t, model.TaskStatusInProgress, retry.Status)
	assert.Equal(t, taskDiscountPreConsumed, retry.Quota)
	assert.Equal(t, taskDiscountSeedQuota, getUserQuota(t, task.UserId))
	assert.Zero(t, countLogs(t))
	require.NoError(t, updateVideoSingleTask(ctx, adaptor, channel, task.TaskID, map[string]*model.Task{task.TaskID: &retry}))
	completed := reloadTask(t, task.ID)
	assert.EqualValues(t, model.TaskStatusSuccess, completed.Status)
	assert.False(t, completed.SettlementPending)
	assert.Equal(t, taskDiscountHalfPriceQuota, completed.Quota)
	assert.Equal(t, taskDiscountSeedQuota+taskDiscountPreConsumed-taskDiscountHalfPriceQuota, getUserQuota(t, task.UserId))
	assert.Equal(t, int64(1), countLogs(t))
}

func TestSuccessfulTaskSaturationAuditSurvivesRestart(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	const userID, precharge = 596, 100
	seedUser(t, userID, common.MaxQuota)
	task := makeTask(userID, 0, precharge, 0, BillingSourceWallet, 0)
	bc := task.PrivateData.BillingContext
	bc.BillingRuleVersion, bc.ExactQuota = common.BillingRuleVersionA1, "100"
	const expr = `tier("large", u("seconds") * 1000000000)`
	bc.TieredSnapshot = &billingexpr.BillingSnapshot{
		ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), GroupRatio: 1, QuotaPerUnit: 1,
		ExprVersion: 1, TaskUsageBilling: true,
	}
	require.NoError(t, model.DB.Create(task).Error)
	task.Status = model.TaskStatusSuccess
	require.NoError(t, prepareTaskSettlementSnapshot(ctx, task, nil, &relaycommon.TaskInfo{
		Status: model.TaskStatusSuccess, UsageFacts: map[string]any{"seconds": 5.0},
	}))
	won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	require.True(t, won)
	summary, err := retryPendingAsyncRefunds(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, summary.SettlementsResolved)
	stored := reloadTask(t, task.ID)
	assert.Equal(t, common.MaxQuota, stored.Quota)
	assert.Equal(t, precharge, getUserQuota(t, userID))
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
	assert.Empty(t, stored.PrivateData.BillingContext.ExactQuota)
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, common.MaxQuota-precharge, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	admin, ok := other["admin_info"].(map[string]any)
	require.True(t, ok)
	clamp, ok := admin["quota_saturation"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "overflow", clamp["kind"])
	assert.Equal(t, 5e9, clamp["original"])
	assert.Equal(t, float64(common.MaxQuota), clamp["clamped"])
}
