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
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	redisserver "github.com/alicebob/miniredis/v2/server"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAsyncChargeSurvivesSubmitterLoss(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	runAsyncChargeLossCases(t)
}

func TestAsyncChargeSurvivesSubmitterLossExternalDatabases(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{}, &model.Midjourney{}, &model.Log{}))
	runAsyncChargeLossCases(t)
}

// Drop a successful Lua response after Redis has applied the reservation.
type lostReservationReply struct {
	key          string
	compensation bool
	lost         atomic.Bool
	replayed     atomic.Bool
}

func (h *lostReservationReply) BeforeProcess(ctx context.Context, _ redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (h *lostReservationReply) AfterProcess(_ context.Context, cmd redis.Cmder) error {
	args := cmd.Args()
	if cmd.Name() == "eval" && len(args) > 3 && args[3] == h.key && (!h.compensation || args[2] == 1) && cmd.Err() == nil && h.lost.CompareAndSwap(false, true) {
		// Simulate a transparent transport retry before the final error.
		result, err := common.RDB.Do(context.Background(), args...).Int()
		h.replayed.Store(err == nil && (h.compensation || result == 1))
		return errors.New("lost reservation reply")
	}
	return nil
}

func (h *lostReservationReply) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (h *lostReservationReply) AfterProcessPipeline(context.Context, []redis.Cmder) error { return nil }

func runAsyncChargeLossCases(t *testing.T) {
	t.Helper()
	var version string
	query := "SELECT version()"
	if model.DB.Dialector.Name() == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	require.NoError(t, model.DB.Raw(query).Scan(&version).Error)
	t.Log(model.DB.Dialector.Name(), version)
	t.Run("refill-before-write", runAsyncChargeCacheRefillDuringSlowWrite)
	t.Run("commit-response-lost", runAsyncChargeCommitResponseLost)
	for _, kind := range []string{"wallet-debit", "token-credit", "mj-token", "unlimited", "initial-wallet", "initial-token"} {
		t.Run("tracking/"+kind, func(t *testing.T) { runAsyncChargeLossCase(t, kind, true) })
	}
	for _, scenario := range []string{"reserve", "rollback", "wallet-refund", "token-refund", "settle", "token-credit-rejected", "token-debit-failed"} {
		t.Run(scenario, func(t *testing.T) { runAsyncChargeWriteFailure(t, scenario, false) })
	}
	for _, scenario := range []string{"reserve-rollback", "rollback", "wallet-refund", "token-refund", "settle", "wallet-settle"} {
		t.Run("pending-"+scenario, func(t *testing.T) { runAsyncChargeWriteFailure(t, scenario, true) })
	}
	for _, batch := range []bool{false, true} {
		for _, kind := range []string{"redis-ack-wallet", "redis-ack-token", "redis-ack-reserve", "compensate-wallet", "compensate-token", "unlimited-refund", "task", "midjourney", "task-lost-ack", "midjourney-lost-ack"} {
			t.Run(fmt.Sprintf("%s/batch=%t", kind, batch), func(t *testing.T) {
				runAsyncChargeLossCase(t, kind, batch)
			})
		}
	}
}

func runAsyncChargeLossCase(t *testing.T, kind string, batch bool) {
	t.Helper()
	ctx := context.Background()
	cache := useMemberModelAccessMiniRedis(t)
	oldBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = batch
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatch
	})
	const charge = 100
	suffix := common.GetRandomString(8)
	u := model.User{Username: "loss" + suffix, AffCode: suffix, Quota: 1000, AuthVersion: 1, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&u).Error)
	tok := model.Token{UserId: u.Id, Key: "loss" + suffix, Name: "test", RemainQuota: 600, UsedQuota: 17, Status: common.TokenStatusEnabled}
	require.NoError(t, tok.Insert())
	ch := model.Channel{Name: "loss" + suffix, Key: "test", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(&ch).Error)
	t.Cleanup(func() {
		WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		for _, row := range []any{&model.Task{}, &model.Midjourney{}, &model.Log{}} {
			assert.NoError(t, model.DB.Where("user_id = ?", u.Id).Delete(row).Error)
		}
		assert.NoError(t, model.DB.Unscoped().Delete(&tok).Error)
		assert.NoError(t, model.DB.Delete(&ch).Error)
		assert.NoError(t, model.DB.Unscoped().Delete(&u).Error)
	})
	_, err := model.GetUserCache(u.Id)
	require.NoError(t, err)
	tokenKey := "token:" + common.GenerateHMAC(tok.Key)
	cache.HSet(tokenKey, "Id", strconv.Itoa(tok.Id), "RemainQuota", "600", "UsedQuota", "17")
	info := &relaycommon.RelayInfo{UserId: u.Id, TokenId: tok.Id, TokenKey: tok.Key, UserQuota: u.Quota, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: ch.Id}}
	info.UserSetting.BillingPreference = "wallet_only"
	info.UserSetting.QuotaWarningThreshold = 1
	info.PriceData.Quota = charge
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	if strings.HasPrefix(kind, "compensate-") {
		userKey := fmt.Sprintf("user:%d", u.Id)
		h := &lostReservationReply{key: tokenKey, compensation: true}
		table := "tokens"
		if kind == "compensate-wallet" {
			table = "users"
			h.key = userKey
		}
		common.RDB.AddHook(h)
		callback := "test:reject-debit-" + suffix
		require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == table {
				tx.AddError(errors.New("reject debit before commit"))
			}
		}))
		info.ForcePreConsume = true
		apiErr := PreConsumeBilling(c, charge, info)
		require.NoError(t, model.DB.Callback().Update().Remove(callback))
		require.NotNil(t, apiErr)
		model.WaitForQuotaCacheWorkers()
		require.True(t, h.replayed.Load())
		assert.Nil(t, info.Billing)
		assert.Equal(t, 1000, getUserQuota(t, u.Id))
		assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
		assert.Equal(t, "1000", cache.HGet(userKey, "Quota"))
		assert.Equal(t, "600", cache.HGet(tokenKey, "RemainQuota"))
		assert.Equal(t, "17", cache.HGet(tokenKey, "UsedQuota"))
		ok, err := model.TryReserveUserQuota(u.Id, 1001)
		require.NoError(t, err)
		assert.False(t, ok)
		ok, err = model.TryReserveTokenQuota(tok.Id, tok.Key, 601, false)
		require.NoError(t, err)
		assert.False(t, ok)
		_, err = model.TakeRefundBatchDeltas(ctx, u.Id, tok.Id, 0)
		require.NoError(t, err)
		return
	}
	if kind == "redis-ack-reserve" {
		info.ForcePreConsume = true
		require.Nil(t, PreConsumeBilling(c, 80, info))
		h := &lostReservationReply{key: tokenKey}
		common.RDB.AddHook(h)
		require.ErrorIs(t, info.Billing.Reserve(charge), ErrTaskBillingReconciliation)
		require.True(t, h.lost.Load())
		require.ErrorIs(t, info.Billing.Refund(c), ErrTaskBillingReconciliation)
		require.ErrorIs(t, info.Billing.Refund(c), ErrTaskBillingReconciliation)
		// The extra 20 only reached Redis. Restore the original 80 on
		// both sides without publishing a credit for the unknown delta.
		assert.Equal(t, 1000, getUserQuota(t, u.Id))
		assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
		assert.Equal(t, "1000", cache.HGet(fmt.Sprintf("user:%d", u.Id), "Quota"))
		assert.Equal(t, "580", cache.HGet(tokenKey, "RemainQuota"))
		assert.Equal(t, "37", cache.HGet(tokenKey, "UsedQuota"))
		return
	}
	if strings.HasPrefix(kind, "redis-ack-") {
		userKey := fmt.Sprintf("user:%d", u.Id)
		h := &lostReservationReply{key: tokenKey}
		wantWallet, wantToken, wantUsed := "1000", "500", "117"
		if kind == "redis-ack-wallet" {
			h.key = userKey
			wantWallet, wantToken, wantUsed = "900", "600", "17"
		}
		common.RDB.AddHook(h)
		info.ForcePreConsume = true
		apiErr := PreConsumeBilling(c, charge, info)
		require.True(t, h.lost.Load())
		require.True(t, h.replayed.Load())
		assert.Nil(t, info.Billing)
		assert.Equal(t, 1000, getUserQuota(t, u.Id))
		assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
		assert.Equal(t, wantWallet, cache.HGet(userKey, "Quota"))
		assert.Equal(t, wantToken, cache.HGet(tokenKey, "RemainQuota"))
		assert.Equal(t, wantUsed, cache.HGet(tokenKey, "UsedQuota"))
		require.NotNil(t, apiErr)
		assert.ErrorIs(t, apiErr, ErrTaskBillingReconciliation)
		return
	}
	if kind == "unlimited-refund" {
		require.NoError(t, model.DB.Model(&tok).Update("unlimited_quota", true).Error)
		info.ForcePreConsume, info.TokenUnlimited = true, true
		require.Nil(t, PreConsumeBilling(c, charge, info))
		assert.Equal(t, 500, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 117, getTokenUsedQuota(t, tok.Id))
		require.NoError(t, info.Billing.Refund(c))
		require.NoError(t, info.Billing.Refund(c))
		assert.Equal(t, 1000, getUserQuota(t, u.Id))
		assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
		assert.Equal(t, "600", cache.HGet(tokenKey, "RemainQuota"))
		assert.Equal(t, "17", cache.HGet(tokenKey, "UsedQuota"))
		return
	}
	lostInsert := strings.HasSuffix(kind, "-lost-ack")
	kind = strings.TrimSuffix(kind, "-lost-ack")
	if kind != "task" && kind != "midjourney" {
		// Another node has reserved 30 in Redis, still absent from SQL.
		ok, err := model.TryReserveUserQuota(u.Id, 30)
		require.NoError(t, err)
		require.True(t, ok)
		t.Cleanup(func() { _, err := model.TakeRefundBatchDeltas(ctx, u.Id, tok.Id, 0); assert.NoError(t, err) })
		ok, err = model.TryReserveTokenQuota(tok.Id, tok.Key, 30, false)
		require.NoError(t, err)
		require.True(t, ok)
		userKey := fmt.Sprintf("user:%d", u.Id)
		target := tokenKey
		if kind == "wallet-debit" || kind == "initial-wallet" {
			target = userKey
		}
		cache.Server().SetPreHook(func(peer *redisserver.Peer, cmd string, args ...string) bool {
			if cmd == "EVAL" && len(args) >= 3 && args[2] == target {
				peer.WriteError("ERR tracking unavailable")
				return true
			}
			return false
		})
		switch kind {
		case "wallet-debit":
			assert.Error(t, (taskQuotaAdjustment{userID: u.Id, delta: -charge}).post(nil))
		case "token-credit":
			slot := relaycommon.ReserveTaskRetries(1)
			defer slot.Release()
			retry, err := (taskQuotaAdjustment{tokenID: tok.Id, tokenKey: tok.Key, delta: charge, slot: slot}).apply()
			assert.Error(t, err)
			assert.True(t, retry)
		case "initial-wallet", "initial-token":
			info.ForcePreConsume = true
			require.NotNil(t, PreConsumeBilling(c, charge, info))
			assert.Nil(t, info.Billing)
		case "unlimited":
			ok, err := model.ReserveTokenQuota(tok.Id, tok.Key, charge, true, true, nil)
			assert.Error(t, err)
			assert.False(t, ok)
		case "mj-token":
			mj := &model.Midjourney{UserId: u.Id, ChannelId: ch.Id, MjId: "track" + suffix, Action: "IMAGINE"}
			model.ApplyMidjourneyBillingScope(mj, info)
			prepared, err := PrepareMidjourneyTaskBilling(info, mj, charge, true)
			require.NoError(t, err)
			billed, _, insertErr := InsertMidjourneyTask(info, mj, prepared)
			assert.Error(t, insertErr)
			assert.False(t, billed)
			var visible int64
			require.NoError(t, model.DB.Model(&model.Midjourney{}).Where("mj_id = ?", mj.MjId).Count(&visible).Error)
			assert.Zero(t, visible)
		}
		cache.Server().SetPreHook(nil)
		model.WaitForQuotaCacheWorkers()
		assert.Equal(t, 1000, getUserQuota(t, u.Id))
		assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
		assert.Equal(t, "970", cache.HGet(userKey, "Quota"))
		assert.Equal(t, "570", cache.HGet(tokenKey, "RemainQuota"))
		assert.Equal(t, "47", cache.HGet(tokenKey, "UsedQuota"))
		ok, err = model.TryReserveUserQuota(u.Id, 971)
		require.NoError(t, err)
		assert.False(t, ok)
		ok, err = model.TryReserveTokenQuota(tok.Id, tok.Key, 571, false)
		require.NoError(t, err)
		assert.False(t, ok)
		return
	}
	var task *model.Task
	var mj *model.Midjourney
	if kind == "task" {
		info.TaskRelayInfo = &relaycommon.TaskRelayInfo{Action: "GENERATE"}
		info.ForcePreConsume = true
		require.Nil(t, PreConsumeBilling(c, 80, info))
		require.NoError(t, info.Billing.Reserve(charge))
		task = makeTask(u.Id, ch.Id, charge, tok.Id, BillingSourceWallet, 0)
		task.TaskID = "loss" + suffix
		task.TokenKey = tok.Key
		task.TokenId = tok.Id
		if lostInsert {
			loseNextTaskCommitReply(t)
		}
		insertErr := InsertSubmittedTask(ctx, task)
		if lostInsert {
			assert.ErrorIs(t, insertErr, ErrTaskBillingReconciliation)
		} else {
			require.NoError(t, insertErr)
		}
		assert.Equal(t, 900, getUserQuota(t, u.Id))
		assert.Equal(t, 500, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 117, getTokenUsedQuota(t, tok.Id))
		if !lostInsert {
			require.NoError(t, SettleSubmittedTask(c, info, task))
			LogTaskConsumption(c, info, task)
		}
	} else {
		mj = &model.Midjourney{UserId: u.Id, ChannelId: ch.Id, MjId: "loss" + suffix, Action: "IMAGINE"}
		model.ApplyMidjourneyBillingScope(mj, info)
		prepared, err := PrepareMidjourneyTaskBilling(info, mj, charge, true)
		require.NoError(t, err)
		// Use a second connection during the wallet write to check the
		// publish boundary, including with batching disabled.
		checkVisibility := model.DB.Dialector.Name() != "sqlite"
		var observed bool
		if checkVisibility {
			callback := "test:mj-visibility-" + suffix
			require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
				if tx.Statement.Table != "users" || observed {
					return
				}
				observed = true
				var visible int64
				assert.NoError(t, model.DB.Model(&model.Midjourney{}).Where("mj_id = ?", mj.MjId).Count(&visible).Error)
				assert.Zero(t, visible, "a poller saw the job before the wallet debit")
			}))
			t.Cleanup(func() { assert.NoError(t, model.DB.Callback().Update().Remove(callback)) })
		}
		if lostInsert {
			loseNextTaskCommitReply(t)
		}
		billed, err, insertErr := InsertMidjourneyTask(info, mj, prepared)
		if checkVisibility {
			require.True(t, observed)
		}
		if lostInsert {
			assert.ErrorIs(t, insertErr, ErrTaskBillingReconciliation)
			assert.False(t, billed)
			require.NoError(t, model.DB.Where("mj_id = ?", mj.MjId).First(mj).Error)
		} else {
			require.NoError(t, insertErr)
			require.NoError(t, err)
			require.True(t, billed)
		}
	}
	WaitForBackgroundWork()
	model.WaitForQuotaCacheWorkers()
	// Drop only this submitter's buffered writes. A different poller sees
	// the shared Redis and database, but cannot flush the lost process.
	_, err = model.TakeRefundBatchDeltas(ctx, u.Id, tok.Id, ch.Id)
	require.NoError(t, err)
	assert.Equal(t, "900", cache.HGet(fmt.Sprintf("user:%d", u.Id), "Quota"))
	assert.Equal(t, "500", cache.HGet(tokenKey, "RemainQuota"))
	assert.Equal(t, "117", cache.HGet(tokenKey, "UsedQuota"))
	assert.Equal(t, 900, getUserQuota(t, u.Id))
	assert.Equal(t, 500, getTokenRemainQuota(t, tok.Id))
	assert.Equal(t, 117, getTokenUsedQuota(t, tok.Id))
	if task != nil {
		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		stale := stored
		pollTaskForBillingTest(t, ctx, &stored, model.TaskStatusFailure, 0)
		assert.Zero(t, getTaskQuota(t, task.ID))
		require.True(t, RefundTaskQuota(ctx, &stale, "retry"))
		assert.Zero(t, getTaskQuota(t, task.ID))
	} else {
		stored := getMidjourneyTask(t, mj.Id)
		previous := stored.Status
		stored.Status = "FAILURE"
		won, err := stored.UpdateWithStatus(previous)
		require.NoError(t, err)
		require.True(t, won)
		stale := stored
		require.True(t, RefundMidjourneyQuota(ctx, &stored, "failure"))
		require.True(t, RefundMidjourneyQuota(ctx, &stale, "retry"))
		assert.Zero(t, getMidjourneyTask(t, mj.Id).Quota)
	}
	model.WaitForQuotaCacheWorkers()
	assert.Equal(t, "1000", cache.HGet(fmt.Sprintf("user:%d", u.Id), "Quota"))
	assert.False(t, cache.Exists(tokenKey), "refunded token must be reloaded from durable storage")
	assert.Equal(t, 1000, getUserQuota(t, u.Id))
	assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
	assert.Equal(t, 17, getTokenUsedQuota(t, tok.Id))
	used, requests := getUserUsageAccounting(t, u.Id)
	assert.Zero(t, used)
	assert.Equal(t, 1, requests)
	assert.Zero(t, getChannelUsedQuota(t, ch.Id))
}

func TestAsyncChargeRollsBackOnSubmissionFailure(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	old := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() {
		WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		common.BatchUpdateEnabled = old
	})
	u := createServiceTestUser(t, "failed-submit", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&u).Update("quota", 1000).Error)
	tok := model.Token{UserId: u.Id, Key: "failed-submit", RemainQuota: 600, Status: common.TokenStatusEnabled}
	require.NoError(t, tok.Insert())
	info := &relaycommon.RelayInfo{UserId: u.Id, TokenId: tok.Id, TokenKey: tok.Key, ForcePreConsume: true}
	info.UserSetting.BillingPreference = "wallet_only"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	require.Nil(t, PreConsumeBilling(c, 100, info))
	// A missing channel aborts publication after usage was written.
	task := makeTask(u.Id, 99, 100, tok.Id, BillingSourceWallet, 0)
	require.Error(t, InsertSubmittedTask(c.Request.Context(), task))
	info.Billing.Refund(c)
	info.Billing.Refund(c)
	WaitForBackgroundWork()
	model.WaitForQuotaCacheWorkers()
	var count int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
	assert.Zero(t, count)
	assert.Equal(t, 1000, getUserQuota(t, u.Id))
	assert.Equal(t, 600, getTokenRemainQuota(t, tok.Id))
	assert.Zero(t, getTokenUsedQuota(t, tok.Id))
	used, requests := getUserUsageAccounting(t, u.Id)
	assert.Zero(t, used)
	assert.Zero(t, requests)
}

func TestAsyncChargeOrganizationMidjourney(t *testing.T) {
	for _, session := range []bool{true, false} {
		t.Run(fmt.Sprintf("session=%t", session), func(t *testing.T) {
			_, member, org := createOrganizationTokenTestOrg(t)
			require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
			old := common.BatchUpdateEnabled
			common.BatchUpdateEnabled = true
			t.Cleanup(func() {
				WaitForBackgroundWork()
				model.WaitForQuotaCacheWorkers()
				common.BatchUpdateEnabled = old
			})
			token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: "org-loss", ExpiredTime: -1, RemainQuota: 600})
			require.NoError(t, err)
			ch := model.Channel{Name: "org-loss", Key: "test", UsedQuota: 37}
			require.NoError(t, model.DB.Create(&ch).Error)
			info := organizationBillingRelayInfo(token, org.Id)
			info.RequestId = "org-mj-loss"
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: ch.Id}
			if session {
				require.Nil(t, PreConsumeBilling(&gin.Context{}, 100, info))
			}
			mj := &model.Midjourney{UserId: member.Id, MjId: "org-mj-loss", ChannelId: ch.Id}
			model.ApplyMidjourneyBillingScope(mj, info)
			prepared, err := PrepareMidjourneyTaskBilling(info, mj, 100, true)
			require.NoError(t, err)
			billed, err, insertErr := InsertMidjourneyTask(info, mj, prepared)
			require.NoError(t, insertErr)
			require.NoError(t, err)
			require.True(t, billed)
			_, err = model.TakeRefundBatchDeltas(context.Background(), member.Id, token.Id, ch.Id)
			require.NoError(t, err)
			assert.EqualValues(t, 137, getChannelUsedQuota(t, ch.Id))
			assert.Equal(t, 500, getTokenRemainQuota(t, token.Id))
			stored := getMidjourneyTask(t, mj.Id)
			require.True(t, RefundMidjourneyQuota(context.Background(), &stored, "failure"))
			assert.EqualValues(t, 37, getChannelUsedQuota(t, ch.Id))
			assert.Equal(t, 600, getTokenRemainQuota(t, token.Id))
			assert.Zero(t, getTokenUsedQuota(t, token.Id))
			var updated model.Organization
			require.NoError(t, model.DB.First(&updated, org.Id).Error)
			assert.Equal(t, org.UsedQuota, updated.UsedQuota)
			assert.Equal(t, org.RequestCount+1, updated.RequestCount)
			assert.Equal(t, member.Quota, getUserQuota(t, member.Id))
		})
	}
}

func runAsyncChargeWriteFailure(t *testing.T, scenario string, pending bool) {
	t.Helper()
	cache := useMemberModelAccessMiniRedis(t)
	oldBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = scenario != "wallet-refund"
	suffix := common.GetRandomString(8)
	user := model.User{Username: "retry" + suffix, AffCode: suffix, Quota: 1000, AuthVersion: 1, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "retry" + suffix, RemainQuota: 600, Status: common.TokenStatusEnabled}
	require.NoError(t, token.Insert())
	cache.HSet("token:"+common.GenerateHMAC(token.Key), "Id", strconv.Itoa(token.Id), "RemainQuota", "600", "UsedQuota", "0")
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, ForcePreConsume: true}
	info.UserSetting.BillingPreference = "wallet_only"
	info.TaskRetries = relaycommon.ReserveTaskRetries(relaycommon.TaskRetrySlots)
	require.NotNil(t, info.TaskRetries)
	defer info.TaskRetries.Release()
	// Even when every other slot belongs to new work, a previously
	// admitted task must finish its refunds and any subsequent publication.
	full := relaycommon.ReserveTaskRetries(relaycommon.TaskRetryCapacity - relaycommon.TaskRetrySlots)
	require.NotNil(t, full)
	defer full.Release()
	var publicationFailed atomic.Bool
	if scenario == "wallet-refund" && pending {
		key := fmt.Sprintf("user:%d", user.Id)
		cache.Server().SetPreHook(func(peer *redisserver.Peer, cmd string, args ...string) bool {
			if cmd == "EVAL" && len(args) > 3 && args[2] == key && args[3] == "100" && strings.Contains(args[0], "HDEL") && publicationFailed.CompareAndSwap(false, true) {
				peer.WriteError("ERR publication unavailable")
				return true
			}
			return false
		})
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	callback := "test:retry-" + suffix
	t.Cleanup(func() {
		WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		assert.NoError(t, model.DB.Callback().Update().Remove(callback))
		assert.NoError(t, model.DB.Unscoped().Delete(&token).Error)
		assert.NoError(t, model.DB.Unscoped().Delete(&user).Error)
		common.BatchUpdateEnabled = oldBatch
	})
	// Fail one credit for synchronous recovery, or fail both synchronous
	// attempts so the worker must complete only the outstanding leg.
	lastFailure := int32(2)
	if pending {
		lastFailure++
	}
	var userWrites, tokenWrites atomic.Int32
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "users":
			n := userWrites.Add(1)
			switch scenario {
			case "rollback":
				if n == 1 {
					tx.AddError(errors.New("injected initial charge failure"))
				}
			case "reserve-rollback":
				// Both the original charge and extra reservation succeeded.
				if n == 3 || n == 4 {
					tx.AddError(errors.New("injected reserve rollback failure"))
				}
			case "reserve", "wallet-refund", "wallet-settle":
				if n >= 2 && n <= lastFailure {
					tx.AddError(errors.New("injected wallet failure"))
				}
			}
		case "tokens":
			n := tokenWrites.Add(1)
			switch scenario {
			case "reserve-rollback":
				if n == 2 {
					tx.AddError(errors.New("injected extra token reservation failure"))
				}
			case "token-credit-rejected":
				if n == 2 {
					tx.AddError(gorm.ErrRecordNotFound)
				}
			case "token-debit-failed":
				if n == 2 {
					tx.AddError(errors.New("injected token debit failure"))
				}
			case "rollback", "token-refund", "settle":
				if n >= 2 && n <= lastFailure {
					tx.AddError(errors.New("injected token failure"))
				}
			}
		}
	}))
	initial := 100
	if scenario == "reserve" || scenario == "reserve-rollback" {
		initial = 80
	}
	charged := 0
	if scenario == "rollback" {
		apiErr := PreConsumeBilling(ctx, initial, info)
		require.NotNil(t, apiErr)
		require.Nil(t, info.Billing, "the submission defer must not refund a failed precharge again")
		if pending {
			assert.ErrorIs(t, apiErr, ErrTaskBillingReconciliation)
			assert.NotContains(t, apiErr.Error(), "injected")
		} else {
			assert.NotErrorIs(t, apiErr, ErrTaskBillingReconciliation)
		}
	} else {
		session, apiErr := NewBillingSession(ctx, info, initial)
		require.Nil(t, apiErr)
		var err error
		switch scenario {
		case "reserve":
			require.Error(t, session.Reserve(100))
			assert.Equal(t, "920", cache.HGet(fmt.Sprintf("user:%d", user.Id), "Quota"))
		case "reserve-rollback":
			err = session.Reserve(100)
			assert.True(t, session.NeedsRefund(), "the original charge is still refundable")
		case "token-credit-rejected", "token-debit-failed":
			// The wallet has committed. Neither an unqueued token failure
			// nor a later call may turn the partial settlement into success.
			charged = 60
			if scenario == "token-debit-failed" {
				charged = 140
			}
			err = session.Settle(charged)
			require.ErrorIs(t, err, ErrTaskBillingReconciliation)
			assert.NotErrorIs(t, err, errTaskCreditPending)
			if scenario == "token-credit-rejected" {
				assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			} else {
				assert.ErrorContains(t, err, "injected token debit failure")
			}
			assert.ErrorIs(t, session.Refund(ctx), ErrTaskBillingReconciliation)
			assert.ErrorIs(t, session.Reserve(160), ErrTaskBillingReconciliation)
			assert.ErrorIs(t, session.Settle(charged), ErrTaskBillingReconciliation)
			WaitForBackgroundWork()
			model.WaitForQuotaCacheWorkers()
			assert.Equal(t, 1000-charged, getUserQuota(t, user.Id))
			assert.Equal(t, 500, getTokenRemainQuota(t, token.Id))
			assert.Equal(t, 100, getTokenUsedQuota(t, token.Id))
			assert.Equal(t, strconv.Itoa(1000-charged), cache.HGet(fmt.Sprintf("user:%d", user.Id), "Quota"))
			assert.Equal(t, "500", cache.HGet("token:"+common.GenerateHMAC(token.Key), "RemainQuota"))
			return
		case "settle", "wallet-settle":
			charged = 60
			err = session.Settle(charged)
		default:
			err = session.Refund(ctx)
		}
		if pending {
			require.ErrorIs(t, err, errTaskCreditPending)
			assert.ErrorIs(t, session.Reserve(120), errTaskCreditPending)
			assert.ErrorIs(t, session.Settle(60), errTaskCreditPending)
			assert.ErrorIs(t, session.Refund(ctx), errTaskCreditPending)
			assert.False(t, session.NeedsRefund())
			WaitForBackgroundWork()
			assert.ErrorIs(t, session.Refund(ctx), errTaskCreditPending)
			assert.ErrorIs(t, session.Settle(60), errTaskCreditPending)
		} else {
			require.NoError(t, err)
			if scenario == "settle" {
				require.NoError(t, session.Settle(charged))
			}
			require.NoError(t, session.Refund(ctx))
			require.NoError(t, session.Refund(ctx))
		}
	}
	WaitForBackgroundWork()
	model.WaitForQuotaCacheWorkers()
	if scenario == "wallet-refund" && pending {
		assert.True(t, publicationFailed.Load())
	}
	assert.Equal(t, 1000-charged, getUserQuota(t, user.Id))
	assert.Equal(t, 600-charged, getTokenRemainQuota(t, token.Id))
	assert.Equal(t, charged, getTokenUsedQuota(t, token.Id))
	assert.Equal(t, strconv.Itoa(1000-charged), cache.HGet(fmt.Sprintf("user:%d", user.Id), "Quota"))
	assert.Equal(t, strconv.Itoa(600-charged), cache.HGet("token:"+common.GenerateHMAC(token.Key), "RemainQuota"))
}

func TestAsyncChargeOrganizationSettlementRollback(t *testing.T) {
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	runOrganizationMidjourneySettlementRollback(t)
}

func TestAsyncChargeOrganizationSettlementRollbackExternalDatabases(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{},
		&model.Midjourney{}, &model.Log{}, &model.Organization{}, &model.OrganizationMember{},
		&model.OrganizationBillingSession{}, &model.OrganizationBillingRecord{}, &model.OrganizationExchangeRate{}))
	runOrganizationMidjourneySettlementRollback(t)
}

func runOrganizationMidjourneySettlementRollback(t *testing.T) {
	t.Helper()
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			runMidjourneyRefundAfterRepair(t, legacy)
		})
	}
}

func runMidjourneyRefundAfterRepair(t *testing.T, legacy bool) {
	t.Helper()
	name := "org-mj-" + common.GetRandomString(8)
	org := createPlaygroundOrganizationFixture(t, name, "default", 2000, 0)
	member := createMemberQuotaTestMember(t, org.Id, name, model.OrganizationMemberStatusActive, 1000, 0)
	token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: name, ExpiredTime: -1, RemainQuota: 600})
	require.NoError(t, err)
	ch := model.Channel{Name: "org-mj-repair", Key: "test", UsedQuota: 37}
	require.NoError(t, model.DB.Create(&ch).Error)
	t.Cleanup(func() {
		for _, row := range []any{&model.Midjourney{}, &model.OrganizationBillingRecord{},
			&model.OrganizationBillingSession{}, &model.OrganizationMember{}} {
			assert.NoError(t, model.DB.Where("organization_id = ?", org.Id).Delete(row).Error)
		}
		assert.NoError(t, model.DB.Unscoped().Delete(token).Error)
		assert.NoError(t, model.DB.Delete(&ch).Error)
		assert.NoError(t, model.DB.Delete(org).Error)
		assert.NoError(t, model.DB.Unscoped().Delete(&member).Error)
	})
	info := organizationBillingRelayInfo(token, org.Id)
	info.RequestId = name
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: ch.Id}
	require.Nil(t, PreConsumeBilling(&gin.Context{}, 100, info))
	mj := &model.Midjourney{UserId: member.Id, MjId: info.RequestId, ChannelId: ch.Id}
	model.ApplyMidjourneyBillingScope(mj, info)
	prepared, err := PrepareMidjourneyTaskBilling(info, mj, 100, true)
	require.NoError(t, err)
	beforeRefund := 37
	if legacy {
		// Old tasks recorded channel usage independently of the session.
		mj.BillingChannelId = 0
		mj.TokenId = token.Id
		require.NoError(t, mj.Insert())
		beforeRefund += 100
		require.NoError(t, model.DB.Model(&ch).Update("used_quota", beforeRefund).Error)
	} else {
		const callback = "test:fail-mj-channel"
		require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "channels" {
				tx.AddError(errors.New("injected settlement failure"))
			}
		}))
		billed, billingErr, insertErr := InsertMidjourneyTask(info, mj, prepared)
		require.NoError(t, model.DB.Callback().Update().Remove(callback))
		require.NoError(t, insertErr)
		require.Error(t, billingErr)
		require.False(t, billed)
		require.Positive(t, mj.Id)
		assert.EqualValues(t, 37, getChannelUsedQuota(t, ch.Id))
	}
	now := common.GetTimestamp() + OrganizationAsyncTaskBillingTTLSeconds() + 100
	claimed, err := claimExpiredOrganizationBillingSession(info.OrganizationBillingSessionId, now)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	repaired, err := RepairOrganizationBillingSessions([]model.OrganizationBillingSession{*claimed}, now)
	require.NoError(t, err)
	require.Equal(t, 1, repaired)
	assert.Equal(t, 600, getTokenRemainQuota(t, token.Id))
	assert.Zero(t, getTokenUsedQuota(t, token.Id))
	var updated model.Organization
	require.NoError(t, model.DB.First(&updated, org.Id).Error)
	assert.Equal(t, org.UsedQuota, updated.UsedQuota)
	assert.EqualValues(t, beforeRefund, getChannelUsedQuota(t, ch.Id))
	stored := getMidjourneyTask(t, mj.Id)
	stale := stored
	require.True(t, RefundMidjourneyQuota(context.Background(), &stored, "late failure"))
	require.True(t, RefundMidjourneyQuota(context.Background(), &stale, "retry"))
	assert.EqualValues(t, 37, getChannelUsedQuota(t, ch.Id))
	assert.Zero(t, getMidjourneyTask(t, mj.Id).Quota)
}

func runAsyncChargeCacheRefillDuringSlowWrite(t *testing.T) {
	t.Helper()
	cache := useMemberModelAccessMiniRedis(t)
	user := createServiceTestUser(t, common.GetRandomString(8), common.RoleCommonUser)
	t.Cleanup(func() { assert.NoError(t, model.DB.Unscoped().Delete(&user).Error) })
	require.NoError(t, model.DB.Model(&user).Update("quota", 1000).Error)
	_, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	key := fmt.Sprintf("user:%d", user.Id)
	const callback = "test:refill-before-wallet-write"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "users" {
			return
		}
		cache.Del(key)
		cache.FastForward(11 * time.Second)
		_, err := model.GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, "1000", cache.HGet(key, "Quota"))
	}))
	t.Cleanup(func() { assert.NoError(t, model.DB.Callback().Update().Remove(callback)) })
	wallet := &WalletFunding{userId: user.Id, immediate: true}
	require.NoError(t, wallet.Settle(20))
	assert.Equal(t, 980, getUserQuota(t, user.Id))
	assert.Equal(t, "980", cache.HGet(key, "Quota"))
}

// Lose one acknowledgement only after the real database confirms the write.
func loseNextTaskCommitReply(t *testing.T) {
	t.Helper()
	model.WaitForQuotaCacheWorkers()
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	model.DB = db.Session(&gorm.Session{Context: context.Background()})
	model.DB.Statement.ConnPool = &lostTaskCommitPool{ConnPool: db.Statement.ConnPool, db: sqlDB, remaining: 1}
	t.Cleanup(func() { WaitForBackgroundWork(); model.WaitForQuotaCacheWorkers(); model.DB = db })
}

type lostTaskCommitPool struct {
	gorm.ConnPool
	db        *sql.DB
	remaining int
	rollback  bool
}

func (pool *lostTaskCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := pool.db.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	pool.remaining--
	if pool.remaining == 0 {
		return &lostTaskCommit{Tx: tx, rollback: pool.rollback}, nil
	}
	return tx, nil
}

type lostTaskCommit struct {
	*sql.Tx
	rollback bool
}

func (tx lostTaskCommit) Commit() error {
	// The same lost reply can hide either database outcome.
	if tx.rollback {
		if err := tx.Tx.Rollback(); err != nil {
			return err
		}
	} else if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("lost COMMIT acknowledgement")
}

func runAsyncChargeCommitResponseLost(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		name                                                                         string
		lost, precharge, initialToken, wallet, tokenQuota, cachedWallet, cachedToken int
	}{
		{"initial-wallet", 2, 100, 600, 900, 600, 900, 600},
		{"initial-token", 1, 100, 600, 1000, 500, 1000, 500},
		{"initial-unlimited", 1, 100, 600, 1000, 500, 1000, 500},
		{"reserve-token", 2, 80, 600, 920, 500, 920, 500},
		{"wallet", 1, 100, 600, 940, 500, 900, 500},
		{"token", 2, 100, 600, 940, 540, 940, 500},
		{"reserve", 1, 80, 600, 900, 520, 900, 520},
		{"reserve-not-committed", 1, 80, 600, 920, 520, 900, 520},
		{"reserve-refund-lost", 1, 80, 600, 900, 520, 900, 520},
		{"reserve-rollback", 2, 80, 80, 920, 0, 900, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldBatch := common.BatchUpdateEnabled
			common.BatchUpdateEnabled = true
			t.Cleanup(func() { common.BatchUpdateEnabled = oldBatch })
			name := common.GetRandomString(8)
			u := createServiceTestUser(t, name, common.RoleCommonUser)
			require.NoError(t, model.DB.Model(&u).Update("quota", 1000).Error)
			token := model.Token{UserId: u.Id, Key: "ack-" + name, RemainQuota: tc.initialToken, Status: common.TokenStatusEnabled}
			require.NoError(t, token.Insert())
			cache := useMemberModelAccessMiniRedis(t)
			userKey, tokenKey := fmt.Sprintf("user:%d", u.Id), "token:"+common.GenerateHMAC(token.Key)
			cache.HSet(tokenKey, "Id", strconv.Itoa(token.Id), "RemainQuota", strconv.Itoa(tc.initialToken), "UsedQuota", "0")
			_, err := model.GetUserCache(u.Id)
			require.NoError(t, err)
			require.Equal(t, "1000", cache.HGet(userKey, "Quota"))
			info := &relaycommon.RelayInfo{UserId: u.Id, TokenId: token.Id, TokenKey: token.Key, ForcePreConsume: true}
			info.UserSetting.BillingPreference = "wallet_only"
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
			initial := strings.HasPrefix(tc.name, "initial-")
			if !initial {
				require.Nil(t, PreConsumeBilling(ctx, tc.precharge, info))
			}
			model.WaitForQuotaCacheWorkers()
			db := model.DB
			sqlDB, err := db.DB()
			require.NoError(t, err)
			model.DB = db.Session(&gorm.Session{Context: context.Background()})
			pool := &lostTaskCommitPool{
				ConnPool: db.Statement.ConnPool, db: sqlDB, remaining: tc.lost,
				rollback: tc.name == "reserve-not-committed",
			}
			model.DB.Statement.ConnPool = pool
			t.Cleanup(func() {
				WaitForBackgroundWork()
				model.WaitForQuotaCacheWorkers()
				model.DB = db
				assert.NoError(t, db.Unscoped().Delete(&token).Error)
				assert.NoError(t, db.Unscoped().Delete(&u).Error)
			})
			if initial {
				info.TokenUnlimited = tc.name == "initial-unlimited"
				apiErr := PreConsumeBilling(ctx, tc.precharge, info)
				require.NotNil(t, apiErr)
				assert.ErrorIs(t, apiErr, ErrTaskBillingReconciliation)
				assert.Nil(t, info.Billing)
				assert.Equal(t, tc.wallet, getUserQuota(t, u.Id))
				assert.Equal(t, tc.tokenQuota, getTokenRemainQuota(t, token.Id))
				assert.Equal(t, tc.initialToken-tc.tokenQuota, getTokenUsedQuota(t, token.Id))
				assert.Equal(t, strconv.Itoa(tc.wallet), cache.HGet(userKey, "Quota"))
				assert.Equal(t, strconv.Itoa(tc.tokenQuota), cache.HGet(tokenKey, "RemainQuota"))
				assert.Equal(t, strconv.Itoa(tc.initialToken-tc.tokenQuota), cache.HGet(tokenKey, "UsedQuota"))
				return
			}
			session := info.Billing
			if tc.precharge < 100 {
				require.Error(t, session.Reserve(100))
			} else {
				require.ErrorContains(t, session.Settle(60), "lost COMMIT acknowledgement")
			}
			assert.Equal(t, tc.wallet, getUserQuota(t, u.Id))
			assert.Equal(t, tc.tokenQuota, getTokenRemainQuota(t, token.Id))
			// Never publish an unconfirmed credit or release an uncertain
			// debit. A confirmed rollback of the other leg remains visible.
			assert.Equal(t, strconv.Itoa(tc.cachedWallet), cache.HGet(userKey, "Quota"))
			assert.Equal(t, strconv.Itoa(tc.cachedToken), cache.HGet(tokenKey, "RemainQuota"))
			assert.Equal(t, strconv.Itoa(tc.initialToken-tc.cachedToken), cache.HGet(tokenKey, "UsedQuota"))
			// Only a failed top-up before task insertion can release the
			// confirmed principal. Settlement failures remain fenced.
			principal := 0
			if strings.HasPrefix(tc.name, "reserve") {
				principal = tc.precharge
			}
			assert.Equal(t, principal > 0, session.NeedsRefund())
			if tc.name == "reserve-refund-lost" {
				pool.remaining = 1
			}
			require.ErrorIs(t, session.Refund(ctx), errTaskQuotaCommitUnknown)
			WaitForBackgroundWork()
			assert.False(t, session.NeedsRefund())
			assert.ErrorIs(t, session.Refund(ctx), errTaskQuotaCommitUnknown)
			assert.ErrorIs(t, session.Settle(60), errTaskQuotaCommitUnknown)
			assert.ErrorIs(t, session.Reserve(120), errTaskQuotaCommitUnknown)
			WaitForBackgroundWork()
			model.WaitForQuotaCacheWorkers()
			assert.Equal(t, tc.wallet+principal, getUserQuota(t, u.Id))
			assert.Equal(t, tc.tokenQuota+principal, getTokenRemainQuota(t, token.Id))
			assert.Equal(t, tc.initialToken-tc.tokenQuota-principal, getTokenUsedQuota(t, token.Id))
			walletCredit := principal
			if tc.name == "reserve-refund-lost" {
				walletCredit = 0 // Never publish a credit whose commit was not acknowledged.
			}
			assert.Equal(t, strconv.Itoa(tc.cachedWallet+walletCredit), cache.HGet(userKey, "Quota"))
			assert.Equal(t, strconv.Itoa(tc.cachedToken+principal), cache.HGet(tokenKey, "RemainQuota"))
			assert.Equal(t, strconv.Itoa(tc.initialToken-tc.cachedToken-principal), cache.HGet(tokenKey, "UsedQuota"))
		})
	}
}
