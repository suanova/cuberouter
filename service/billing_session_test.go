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
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingSessionTokenQuotaTxHelpersRespectUnlimitedToken(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	limitedToken, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "tx-limited-key", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	unlimitedToken, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "tx-unlimited-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)

	limitedRelayInfo := organizationBillingRelayInfo(limitedToken, organization.Id)
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		deducted, err := DecreaseTokenQuotaTx(tx, limitedRelayInfo, 40)
		require.NoError(t, err)
		require.Equal(t, 40, deducted)
		refunded, err := IncreaseTokenQuotaTx(tx, limitedRelayInfo, 15)
		require.NoError(t, err)
		require.Equal(t, 15, refunded)
		return nil
	}))
	storedLimited, err := model.GetTokenById(limitedToken.Id)
	require.NoError(t, err)
	require.Equal(t, 75, storedLimited.RemainQuota)
	require.Equal(t, 25, storedLimited.UsedQuota)

	unlimitedRelayInfo := organizationBillingRelayInfo(unlimitedToken, organization.Id)
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		deducted, err := DecreaseTokenQuotaTx(tx, unlimitedRelayInfo, 40)
		require.NoError(t, err)
		require.Zero(t, deducted)
		refunded, err := IncreaseTokenQuotaTx(tx, unlimitedRelayInfo, 15)
		require.NoError(t, err)
		require.Zero(t, refunded)
		return nil
	}))
	storedUnlimited, err := model.GetTokenById(unlimitedToken.Id)
	require.NoError(t, err)
	require.Zero(t, storedUnlimited.RemainQuota)
	require.Equal(t, 25, storedUnlimited.UsedQuota)
}

func TestPreConsumeTokenQuotaInsufficientReturnsSentinel(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	model.DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
	})
	token := &model.Token{UserId: 1, Key: "insufficient-token-key", Name: "limited", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 10, UnlimitedQuota: false}
	require.NoError(t, db.Create(token).Error)

	err = PreConsumeTokenQuota(&relaycommon.RelayInfo{TokenId: token.Id, TokenKey: token.Key}, 100)
	require.ErrorIs(t, err, ErrInsufficientTokenQuota)
	require.Contains(t, err.Error(), "token quota is not enough, token remain quota:")
}

func TestBillingSessionReserveTokenMapsGatewayErrors(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	model.DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
	})
	token := &model.Token{UserId: 1, Key: "reserve-token-key", Name: "limited", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 10}
	require.NoError(t, db.Create(token).Error)
	hold := personalTokenHold{id: token.Id, key: token.Key}

	err = hold.applyTx(db, 100)
	require.Error(t, err)
	err = prepaidBillingError(err)
	var apiErr *types.NewAPIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())

	require.NoError(t, db.Migrator().DropTable(&model.Token{}))
	err = hold.applyTx(db, 100)
	require.Error(t, err)
	err = prepaidBillingError(err)
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, types.ErrorCodeUpdateDataError, apiErr.GetErrorCode())
}

func TestPrepaidConcurrentReservations(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		setupServiceTestDB(t)
		sqlDB, err := model.DB.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		runPrepaidReservations(t)
	})
	t.Run("external", func(t *testing.T) {
		db, _ := setupOrganizationExternalConcurrencyDB(t)
		require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
		runPrepaidReservations(t)
	})
}

func runPrepaidReservations(t *testing.T) {
	t.Helper()
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatch })
	user := createServiceTestUser(t, common.GetUUID()[:8], common.RoleCommonUser)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.Token{}).Error)
		require.NoError(t, model.DB.Unscoped().Delete(&user).Error)
	})
	unit := int(common.QuotaPerUnit)
	require.NoError(t, model.DB.Model(&user).Update("quota", 100*unit).Error)
	var keys [2]model.Token
	for i := range keys {
		keys[i] = model.Token{UserId: user.Id, Key: common.GetUUID(), Name: "prepaid", RemainQuota: 100 * unit, ExpiredTime: -1}
		require.NoError(t, model.DB.Create(&keys[i]).Error)
	}
	type attempt struct {
		session *BillingSession
		err     *types.NewAPIError
	}
	results := make(chan attempt, 20)
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		go func(k model.Token) {
			ctx := &gin.Context{}
			ctx.Set("token_quota", 100*unit)
			info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: k.Id, TokenKey: k.Key}
			info.UserSetting.BillingPreference = "wallet_only"
			<-start
			session, err := NewBillingSession(ctx, info, 20*unit)
			results <- attempt{session, err}
		}(keys[i%2])
	}
	close(start)
	var granted []*BillingSession
	for range 20 {
		r := <-results
		if r.err != nil {
			assert.Equal(t, types.ErrorCodeInsufficientUserQuota, r.err.GetErrorCode())
			continue
		}
		granted = append(granted, r.session)
	}
	require.Len(t, granted, 5)
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Zero(t, quota)
	require.Error(t, granted[0].Reserve(21*unit))
	for _, session := range granted {
		require.NoError(t, session.Settle(11*unit))
		require.NoError(t, session.Settle(11*unit))
	}
	quota, err = model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 45*unit, quota)
	var used int
	for _, key := range keys {
		var row model.Token
		require.NoError(t, model.DB.First(&row, key.Id).Error)
		assert.Equal(t, 100*unit, row.RemainQuota+row.UsedQuota)
		used += row.UsedQuota
	}
	assert.Equal(t, 55*unit, used)
}

func TestPrepaidRedisFailoverAndKeyRollback(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "prepay", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&user).Update("quota", 10).Error)
	key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 9}
	require.NoError(t, model.DB.Create(&key).Error)
	server := useMemberModelAccessMiniRedis(t)
	old := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = old })
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
	info.UserSetting.BillingPreference = "wallet_only"
	ctx := &gin.Context{}
	session, apiErr := NewBillingSession(ctx, info, 8)
	require.Nil(t, apiErr)
	server.Close()
	_, apiErr = NewBillingSession(ctx, info, 3)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
	require.Error(t, session.Reserve(10))
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 2, quota)
	common.RedisEnabled = false
	session.Refund(ctx)
	session.Refund(ctx)
	WaitForBackgroundWork()
	quota, err = model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 10, quota)
	require.NoError(t, model.DB.First(&key, key.Id).Error)
	assert.Equal(t, 9, key.RemainQuota)
	assert.Zero(t, key.UsedQuota)
}

func TestPrepaidSubscriptionAndKeyRefund(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		setupServiceTestDB(t)
		runPrepaidSubscriptionRefund(t)
	})
	t.Run("external", func(t *testing.T) {
		db, _ := setupOrganizationExternalConcurrencyDB(t)
		require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSubscription{}))
		runPrepaidSubscriptionRefund(t)
	})
}

func runPrepaidSubscriptionRefund(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}))
	user := createServiceTestUser(t, common.GetUUID()[:8], common.RoleCommonUser)
	plan := model.SubscriptionPlan{Title: "test"}
	require.NoError(t, model.DB.Create(&plan).Error)
	t.Cleanup(func() {
		model.InvalidateSubscriptionPlanCache(plan.Id)
		require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
		require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.UserSubscription{}).Error)
		require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.Token{}).Error)
		require.NoError(t, model.DB.Unscoped().Delete(&plan).Error)
		require.NoError(t, model.DB.Unscoped().Delete(&user).Error)
	})
	sub := model.UserSubscription{UserId: user.Id, PlanId: plan.Id, Status: "active", EndTime: common.GetTimestamp() + 3600, AmountTotal: 100}
	require.NoError(t, model.DB.Create(&sub).Error)
	key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 70}
	require.NoError(t, model.DB.Create(&key).Error)
	ctx := &gin.Context{}
	info := &relaycommon.RelayInfo{RequestId: common.GetUUID(), UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
	info.UserSetting.BillingPreference = "subscription_only"
	_, apiErr := NewBillingSession(ctx, info, 80)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())
	session, apiErr := NewBillingSession(ctx, info, 40)
	require.Nil(t, apiErr)
	require.NoError(t, session.Reserve(60))
	require.Error(t, session.Reserve(80))
	require.NoError(t, model.DB.First(&sub, sub.Id).Error)
	assert.EqualValues(t, 60, sub.AmountUsed)
	session.Refund(ctx)
	WaitForBackgroundWork()
	require.NoError(t, model.DB.First(&sub, sub.Id).Error)
	assert.Zero(t, sub.AmountUsed)
	require.NoError(t, model.DB.First(&key, key.Id).Error)
	assert.Equal(t, 70, key.RemainQuota)
	assert.Zero(t, key.UsedQuota)
}

func TestPrepaidMidjourneyWallet(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "mjhold", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&user).Update("quota", 100).Error)
	key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 75}
	require.NoError(t, model.DB.Create(&key).Error)
	ctx := &gin.Context{}
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
	require.Error(t, PreConsumeMidjourneyBilling(ctx, 80, info))
	assert.Nil(t, info.Billing)
	require.NoError(t, PreConsumeMidjourneyBilling(ctx, 60, info))
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 40, quota)
	info.Billing.Refund(ctx)
	WaitForBackgroundWork()
	require.NoError(t, PreConsumeMidjourneyBilling(ctx, 60, info))
	task := &model.Midjourney{UserId: user.Id, MjId: "prepaid-mj"}
	model.ApplyMidjourneyBillingScope(task, info)
	prepared, err := PrepareMidjourneyTaskBilling(info, task, 60, true)
	require.NoError(t, err)
	require.True(t, prepared)
	require.NoError(t, InsertMidjourneyTask(info, task, prepared))
	var stored model.Midjourney
	require.NoError(t, model.DB.First(&stored, task.Id).Error)
	assert.Equal(t, key.Id, stored.TokenId)
	assert.Equal(t, 60, stored.Quota)
	billed, err := SettleMidjourneyTaskBilling(info, task, prepared)
	require.NoError(t, err)
	assert.True(t, billed)
	info.Billing.Refund(ctx)
	WaitForBackgroundWork()
	quota, err = model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 40, quota)
	require.NoError(t, model.DB.First(&key, key.Id).Error)
	assert.Equal(t, 15, key.RemainQuota)
	assert.Equal(t, 60, key.UsedQuota)
}

func TestPrepaidMidjourneyImmediateRefundAndInsertRollback(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		setupServiceTestDB(t)
		require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
		runPrepaidMidjourneyRefund(t)
	})
	t.Run("external", func(t *testing.T) {
		db, _ := setupOrganizationExternalConcurrencyDB(t)
		require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Midjourney{}, &model.Log{}))
		runPrepaidMidjourneyRefund(t)
	})
}

func runPrepaidMidjourneyRefund(t *testing.T) {
	t.Helper()
	user := createServiceTestUser(t, common.GetUUID()[:8], common.RoleCommonUser)
	t.Cleanup(func() {
		WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		for _, row := range []any{&model.Log{}, &model.Midjourney{}, &model.Token{}} {
			require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(row).Error)
		}
		require.NoError(t, model.DB.Unscoped().Delete(&user).Error)
	})
	require.NoError(t, model.DB.Model(&user).Update("quota", 100).Error)
	channel := model.Channel{Name: common.GetUUID()}
	require.NoError(t, model.DB.Create(&channel).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Unscoped().Delete(&channel).Error) })
	missing := model.Channel{Name: common.GetUUID()}
	require.NoError(t, model.DB.Create(&missing).Error)
	require.NoError(t, model.DB.Unscoped().Delete(&missing).Error)
	key := model.Token{UserId: user.Id, Key: common.GetUUID(), UnlimitedQuota: true, RemainQuota: 17}
	require.NoError(t, model.DB.Create(&key).Error)
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: key.Id, TokenKey: key.Key, TokenUnlimited: true}
	ctx := &gin.Context{}
	for _, fail := range []bool{true, false} {
		require.NoError(t, PreConsumeMidjourneyBilling(ctx, 60, info))
		task := &model.Midjourney{UserId: user.Id, MjId: common.GetUUID(), ChannelId: channel.Id}
		model.ApplyMidjourneyBillingScope(task, info)
		prepared, err := PrepareMidjourneyTaskBilling(info, task, 60, true)
		require.NoError(t, err)
		if fail {
			task.BillingChannelId = missing.Id
			require.Error(t, InsertMidjourneyTask(info, task, prepared))
			var count int64
			require.NoError(t, model.DB.Model(&model.Midjourney{}).Where("user_id = ?", user.Id).Count(&count).Error)
			assert.Zero(t, count)
			assert.True(t, info.Billing.NeedsRefund())
		} else {
			require.NoError(t, InsertMidjourneyTask(info, task, prepared))
			assert.False(t, info.Billing.NeedsRefund())
			var worker model.Midjourney
			require.NoError(t, model.DB.First(&worker, task.Id).Error)
			require.True(t, RefundMidjourneyQuota(context.Background(), &worker, "provider failed"))
			applied, err := SettleMidjourneyTaskBilling(info, task, prepared)
			require.NoError(t, err)
			assert.True(t, applied)
			require.True(t, RefundMidjourneyQuota(context.Background(), task, "replay"))
		}
		info.Billing.Refund(ctx)
		WaitForBackgroundWork()
		require.NoError(t, model.DB.First(&key, key.Id).Error)
		assert.Equal(t, 17, key.RemainQuota)
		assert.Zero(t, key.UsedQuota)
		require.NoError(t, model.DB.First(&user, user.Id).Error)
		assert.Equal(t, 100, user.Quota)
		assert.Zero(t, user.UsedQuota)
		require.NoError(t, model.DB.First(&channel, channel.Id).Error)
		assert.Zero(t, channel.UsedQuota)
	}
}

// Inject only the commit acknowledgement failure. The database still performs
// the real insert, counter updates, and either commit or rollback.
type prepaidCommitPool struct {
	*sql.DB
	rollback, failLookup bool
	attempted            bool
}

func (p *prepaidCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if p.attempted {
		if p.failLookup {
			return nil, errors.New("lookup unavailable")
		}
		return p.DB.BeginTx(ctx, opts)
	}
	p.attempted = true
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &prepaidCommitTx{tx, p.rollback}, nil
}

type prepaidCommitTx struct {
	*sql.Tx
	rollback bool
}

func (tx prepaidCommitTx) Commit() error {
	if tx.rollback {
		return errors.New("commit rejected")
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("commit reply lost")
}

func TestPrepaidMidjourneyCommit(t *testing.T) {
	for _, engine := range []string{"sqlite", "external"} {
		t.Run(engine, func(t *testing.T) {
			if engine == "sqlite" {
				setupServiceTestDB(t)
			} else {
				db, _ := setupOrganizationExternalConcurrencyDB(t)
				require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Midjourney{}))
			}
			db := model.DB
			sqlDB, err := db.DB()
			require.NoError(t, err)
			for _, tc := range []struct {
				name                 string
				rollback, failLookup bool
			}{
				{"committed", false, false},
				{"rolled back", true, false},
				{"unknown", false, true},
				{"cannot confirm absence", true, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					user := createServiceTestUser(t, common.GetUUID()[:8], common.RoleCommonUser)
					t.Cleanup(func() {
						WaitForBackgroundWork()
						require.NoError(t, db.Where("user_id = ?", user.Id).Delete(&model.Midjourney{}).Error)
						require.NoError(t, db.Unscoped().Where("user_id = ?", user.Id).Delete(&model.Token{}).Error)
						require.NoError(t, db.Unscoped().Delete(&user).Error)
					})
					require.NoError(t, db.Model(&user).Update("quota", 100).Error)
					key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 100}
					require.NoError(t, db.Create(&key).Error)
					info := &relaycommon.RelayInfo{RequestId: common.GetUUID(), UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
					ctx := &gin.Context{}
					require.NoError(t, PreConsumeMidjourneyBilling(ctx, 60, info))
					task := &model.Midjourney{UserId: user.Id, MjId: common.GetUUID()}
					model.ApplyMidjourneyBillingScope(task, info)
					prepared, err := PrepareMidjourneyTaskBilling(info, task, 60, true)
					require.NoError(t, err)
					model.WaitForQuotaCacheWorkers()
					faultDB := db.WithContext(context.Background())
					faultDB.Statement.ConnPool = &prepaidCommitPool{DB: sqlDB, rollback: tc.rollback, failLookup: tc.failLookup}
					defer func() { model.DB = db }()
					model.DB = faultDB
					err = InsertMidjourneyTask(info, task, prepared)
					model.DB = db
					if tc.rollback || tc.failLookup {
						assert.Error(t, err)
					} else {
						assert.NoError(t, err)
					}
					assert.Equal(t, tc.rollback && !tc.failLookup, info.Billing.NeedsRefund())
					info.Billing.Refund(ctx)
					WaitForBackgroundWork()
					require.NoError(t, db.First(&user, user.Id).Error)
					require.NoError(t, db.First(&key, key.Id).Error)
					charge := 60
					if tc.rollback && !tc.failLookup {
						charge = 0
					}
					assert.Equal(t, 100-charge, user.Quota)
					if tc.rollback {
						assert.Zero(t, user.UsedQuota)
					} else {
						assert.Equal(t, charge, user.UsedQuota)
					}
					assert.Equal(t, 100-charge, key.RemainQuota)
					assert.Equal(t, charge, key.UsedQuota)
				})
			}
		})
	}
}

func TestPrepaidViolationFee(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		setupServiceTestDB(t)
		runPrepaidViolationFee(t)
	})
	t.Run("external", func(t *testing.T) {
		db, _ := setupOrganizationExternalConcurrencyDB(t)
		require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSubscription{}))
		runPrepaidViolationFee(t)
	})
}

func runPrepaidViolationFee(t *testing.T) {
	t.Helper()
	configureViolationFeeQuota(t, 10)
	for _, pref := range []string{"wallet_only", "subscription_only"} {
		t.Run(pref, func(t *testing.T) {
			user := createServiceTestUser(t, common.GetUUID()[:8], common.RoleCommonUser)
			t.Cleanup(func() {
				WaitForBackgroundWork()
				require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.Token{}).Error)
				require.NoError(t, model.DB.Unscoped().Delete(&user).Error)
			})
			require.NoError(t, model.DB.Model(&user).Update("quota", 100).Error)
			key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 100}
			require.NoError(t, model.DB.Create(&key).Error)
			var sub model.UserSubscription
			if pref == "subscription_only" {
				require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}))
				plan := model.SubscriptionPlan{Title: "fee"}
				require.NoError(t, model.DB.Create(&plan).Error)
				t.Cleanup(func() {
					model.InvalidateSubscriptionPlanCache(plan.Id)
					require.NoError(t, model.DB.Where("user_id = ?", user.Id).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
					require.NoError(t, model.DB.Unscoped().Where("user_id = ?", user.Id).Delete(&model.UserSubscription{}).Error)
					require.NoError(t, model.DB.Unscoped().Delete(&plan).Error)
				})
				sub = model.UserSubscription{UserId: user.Id, PlanId: plan.Id, Status: "active", EndTime: common.GetTimestamp() + 3600, AmountTotal: 100}
				require.NoError(t, model.DB.Create(&sub).Error)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{RequestId: common.GetUUID(), UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
			info.UserSetting.BillingPreference = pref
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			require.Nil(t, PreConsumeBilling(ctx, 100, info))
			info.UserQuota = common.QuotaRemindThreshold + 100
			cancelled, cancel := context.WithCancel(ctx.Request.Context())
			cancel()
			ctx.Request = ctx.Request.WithContext(cancelled)
			RefundAndChargeViolationFee(ctx, info, organizationViolationFeeAPIError())
			WaitForBackgroundWork()
			require.NoError(t, model.DB.First(&key, key.Id).Error)
			assert.Equal(t, 90, key.RemainQuota)
			assert.Equal(t, 10, key.UsedQuota)
			require.NoError(t, model.DB.First(&user, user.Id).Error)
			if pref == "subscription_only" {
				require.NoError(t, model.DB.First(&sub, sub.Id).Error)
				assert.EqualValues(t, 10, sub.AmountUsed)
				assert.Equal(t, 100, user.Quota)
			} else {
				assert.Equal(t, 90, user.Quota)
			}
		})
	}
}

func TestPrepaidFailedSettlementRecordsUncollectedDelta(t *testing.T) {
	setupServiceTestDB(t)
	enabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = enabled })
	user := createServiceTestUser(t, "prepaidgap", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&user).Update("quota", 100).Error)
	key := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: 85}
	require.NoError(t, model.DB.Create(&key).Error)
	info := &relaycommon.RelayInfo{RequestId: common.GetUUID(), UserId: user.Id, TokenId: key.Id, TokenKey: key.Key}
	info.UserSetting.BillingPreference = "wallet_only"
	ctx := &gin.Context{}
	session, apiErr := NewBillingSession(ctx, info, 80)
	require.Nil(t, apiErr)
	require.ErrorIs(t, session.Settle(95), ErrInsufficientTokenQuota)
	session.Refund(ctx)
	WaitForBackgroundWork()
	require.Error(t, session.Settle(85))
	require.NoError(t, model.DB.First(&key, key.Id).Error)
	assert.Equal(t, 5, key.RemainQuota)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 20, user.Quota)
	// Exercise the same log listing and redaction used for reconciliation
	// by operators without root privileges, even with consume logs disabled.
	logs, total, err := model.GetAllLogs(model.LogTypeSystem, 0, 0, "", user.Username, "", 0, 100, 0, "", "", "", "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, logs, 1)
	model.FormatAdminLogs(logs)
	assert.Equal(t, user.Id, logs[0].UserId)
	assert.Equal(t, "预付费结算待核对", logs[0].Content)
	assert.NotContains(t, model.StripUserHiddenLogFields(logs[0].Other), "prepaid_settlement_pending")
	var entry struct {
		Admin map[string]any `json:"admin_info"`
	}
	require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &entry))
	assert.Equal(t, info.RequestId, entry.Admin["request_id"])
	assert.Equal(t, BillingSourceWallet, entry.Admin["funding_source"])
	assert.EqualValues(t, key.Id, entry.Admin["token_id"])
	assert.Equal(t, true, entry.Admin["prepaid_settlement_pending"])
	assert.EqualValues(t, 80, entry.Admin["reserved"])
	assert.EqualValues(t, 95, entry.Admin["actual"])
	assert.EqualValues(t, 15, entry.Admin["delta"])
	assert.NotContains(t, logs[0].Other, key.Key)
}
