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
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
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

func runAsyncChargeLossCases(t *testing.T) {
	t.Helper()
	var version string
	query := "SELECT version()"
	if model.DB.Dialector.Name() == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	require.NoError(t, model.DB.Raw(query).Scan(&version).Error)
	t.Log(model.DB.Dialector.Name(), version)
	for _, scenario := range []string{"reserve", "rollback", "wallet-refund", "token-refund", "settle"} {
		t.Run(scenario, func(t *testing.T) { runAsyncChargeWriteFailure(t, scenario) })
	}
	for _, batch := range []bool{false, true} {
		for _, kind := range []string{"task", "midjourney"} {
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
		require.NoError(t, InsertSubmittedTask(ctx, task))
		assert.Equal(t, 900, getUserQuota(t, u.Id))
		assert.Equal(t, 500, getTokenRemainQuota(t, tok.Id))
		assert.Equal(t, 117, getTokenUsedQuota(t, tok.Id))
		require.NoError(t, SettleSubmittedTask(c, info, task))
		LogTaskConsumption(c, info, task)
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
		billed, err, insertErr := InsertMidjourneyTask(info, mj, prepared)
		if checkVisibility {
			require.True(t, observed)
		}
		require.NoError(t, insertErr)
		require.NoError(t, err)
		require.True(t, billed)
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

func runAsyncChargeWriteFailure(t *testing.T, scenario string) {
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
	var userWrites, tokenWrites atomic.Int32
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "users":
			n := userWrites.Add(1)
			if (scenario == "rollback" && n == 1) || ((scenario == "reserve" || scenario == "wallet-refund") && n == 2) {
				tx.AddError(errors.New("injected wallet failure"))
			}
		case "tokens":
			if tokenWrites.Add(1) == 2 && (scenario == "rollback" || scenario == "token-refund" || scenario == "settle") {
				tx.AddError(errors.New("injected token failure"))
			}
		}
	}))
	initial := 100
	if scenario == "reserve" {
		initial = 80
	}
	session, apiErr := NewBillingSession(ctx, info, initial)
	charged := 0
	if scenario == "rollback" {
		require.NotNil(t, apiErr)
		require.Nil(t, session)
	} else {
		require.Nil(t, apiErr)
		if scenario == "reserve" {
			require.Error(t, session.Reserve(100))
			assert.Equal(t, "920", cache.HGet(fmt.Sprintf("user:%d", user.Id), "Quota"))
		}
		if scenario == "settle" {
			charged = 60
			require.NoError(t, session.Settle(charged))
			require.NoError(t, session.Settle(charged))
		}
		session.Refund(ctx)
		session.Refund(ctx)
	}
	WaitForBackgroundWork()
	model.WaitForQuotaCacheWorkers()
	assert.Equal(t, 1000-charged, getUserQuota(t, user.Id))
	assert.Equal(t, 600-charged, getTokenRemainQuota(t, token.Id))
	assert.Equal(t, charged, getTokenUsedQuota(t, token.Id))
	assert.Equal(t, strconv.Itoa(1000-charged), cache.HGet(fmt.Sprintf("user:%d", user.Id), "Quota"))
	assert.Equal(t, strconv.Itoa(600-charged), cache.HGet("token:"+common.GenerateHMAC(token.Key), "RemainQuota"))
}

func TestAsyncChargeOrganizationSettlementRollback(t *testing.T) {
	_, member, org := createOrganizationTokenTestOrg(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	token, err := insertOrganizationTokenForTest(t, org, member, OrganizationTokenRequest{Name: "org-mj-repair", ExpiredTime: -1, RemainQuota: 600})
	require.NoError(t, err)
	ch := model.Channel{Name: "org-mj-repair", Key: "test", UsedQuota: 37}
	require.NoError(t, model.DB.Create(&ch).Error)
	info := organizationBillingRelayInfo(token, org.Id)
	info.RequestId = "org-mj-repair"
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: ch.Id}
	require.Nil(t, PreConsumeBilling(&gin.Context{}, 100, info))
	mj := &model.Midjourney{UserId: member.Id, MjId: info.RequestId, ChannelId: ch.Id}
	model.ApplyMidjourneyBillingScope(mj, info)
	prepared, err := PrepareMidjourneyTaskBilling(info, mj, 100, true)
	require.NoError(t, err)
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
	repaired, err := RepairExpiredOrganizationBillingSessions(10, common.GetTimestamp()+OrganizationAsyncTaskBillingTTLSeconds()+100)
	require.NoError(t, err)
	require.Equal(t, 1, repaired)
	assert.Equal(t, 600, getTokenRemainQuota(t, token.Id))
	assert.Zero(t, getTokenUsedQuota(t, token.Id))
	var updated model.Organization
	require.NoError(t, model.DB.First(&updated, org.Id).Error)
	assert.Equal(t, org.UsedQuota, updated.UsedQuota)
	assert.EqualValues(t, 37, getChannelUsedQuota(t, ch.Id))
	stored := getMidjourneyTask(t, mj.Id)
	require.True(t, RefundMidjourneyQuota(context.Background(), &stored, "late failure"))
	assert.EqualValues(t, 37, getChannelUsedQuota(t, ch.Id))
	assert.Zero(t, getMidjourneyTask(t, mj.Id).Quota)
}
