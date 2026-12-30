package model

import (
	"context"
	"math"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	redisserver "github.com/alicebob/miniredis/v2/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int) Token {
	t.Helper()
	token := Token{
		UserId:      1,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateLocks[i].Lock()
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
	}
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatchEnabled
		for i := 0; i < BatchUpdateTypeCount; i++ {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int)
			batchUpdateLocks[i].Unlock()
		}
	})
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 55, reloaded.RemainQuota)
	assert.Equal(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 55, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestRedisBatchReserveNeverFallsBackToStaleDatabaseBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id), "batch delta is not flushed yet")

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved, "stale DB balance must not authorize a second spend")
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, cachedUser.Quota)

	token := createReserveTestToken(t, 9)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 9, getTokenFromDB(t, token.Id).RemainQuota)

	batchUpdate()
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.Equal(t, 2, reloadedToken.RemainQuota)
	assert.Equal(t, 7, reloadedToken.UsedQuota)
}

func TestBatchUpdateAccumulatesTwoMaximumRequestCharges(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, common.MaxQuota*2+100)
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))

	batchUpdate()
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
}

func TestBatchUpdateAccumulatorSaturatesOverflow(t *testing.T) {
	resetBatchUpdateTestState(t)

	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MaxInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, 1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MaxInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUserQuota] = make(map[int]int)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MinInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, -1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MinInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveCompensatesCacheWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.Equal(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.Equal(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
}

func TestAsyncChargeCachePublicationAfterHydrationExternalDatabases(t *testing.T) {
	runQuotaExternalDatabases(t, runQuotaCachePublicationAfterHydration)
}

func TestAsyncChargeCachePublicationAfterHydration(t *testing.T) {
	runQuotaCachePublicationAfterHydration(t)
}

func runQuotaCachePublicationAfterHydration(t *testing.T) {
	t.Helper()
	t.Run("missing-reservation-row", func(t *testing.T) {
		resetBatchUpdateTestState(t)
		server := useUserCacheMiniRedis(t)
		user := createReserveTestUser(t, 10)
		token := createReserveTestToken(t, 12)
		require.NoError(t, populateUserCache(user))
		_, err := cacheInitToken(token)
		require.NoError(t, err)
		require.NoError(t, DB.Unscoped().Delete(&token).Error)
		require.NoError(t, DB.Unscoped().Delete(&user).Error)
		ok, err := ReserveUserQuota(user.Id, 6, true, nil)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
		assert.False(t, ok)
		ok, err = ReserveTokenQuota(token.Id, token.Key, 7, false, true, nil)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
		assert.False(t, ok)
		assert.Equal(t, "10", server.HGet(getUserCacheKey(user.Id), "Quota"))
		assert.Equal(t, "12", server.HGet(getTokenCacheKey(token.Key), "RemainQuota"))
		assert.Equal(t, "0", server.HGet(getTokenCacheKey(token.Key), "UsedQuota"))
		server.Del(getUserCacheKey(user.Id))
		server.Del(getTokenCacheKey(token.Key))
		ok, err = ReserveUserQuota(user.Id, 6, true, nil)
		require.NoError(t, err)
		assert.False(t, ok)
		ok, err = ReserveTokenQuota(token.Id, token.Key, 7, false, true, nil)
		require.NoError(t, err)
		assert.False(t, ok)
	})
	t.Run("reserve-refill", runImmediateReserveCacheRefill)
	t.Run("commit-wait", func(t *testing.T) {
		server := useUserCacheMiniRedis(t)
		user := createReserveTestUser(t, 150)
		token := createReserveTestToken(t, 150)
		t.Cleanup(func() {
			assert.NoError(t, DB.Unscoped().Delete(&token).Error)
			assert.NoError(t, DB.Unscoped().Delete(&user).Error)
		})
		require.NoError(t, populateUserCache(user))
		_, err := cacheInitToken(token)
		require.NoError(t, err)
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
			if err := UpdateUserQuotaForSettlementTx(tx, user.Id, -100); err != nil {
				return err
			}
			if err := ApplyTokenQuotaDeltaTx(tx, token.Id, -100); err != nil {
				return err
			}
			// Advance both clocks deterministically while the real transaction
			// is still uncommitted. A concurrent reader holds the old snapshot.
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				_, err := TrackUserQuotaCache(ctx, user.Id)
				require.NoError(t, err)
				_, err = TrackTokenQuotaCache(ctx, token.Id, token.Key)
				require.NoError(t, err)
				server.Del(getUserCacheKey(user.Id))
				server.Del(getTokenCacheKey(token.Key))
				for range 3 {
					server.FastForward(4 * time.Second)
					<-time.After(4 * time.Second)
					synctest.Wait()
				}
				require.NoError(t, populateUserCache(user))
				_, err = cacheInitToken(token)
				require.NoError(t, err)
				assert.False(t, server.Exists(getUserCacheKey(user.Id)))
				assert.False(t, server.Exists(getTokenCacheKey(token.Key)))
			})
			return nil
		}))
		server.FastForward((tokenCacheFenceSeconds + 1) * time.Second)
		u, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 50, u.Quota)
		tok, err := GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		assert.Equal(t, 50, tok.RemainQuota)
		assert.Equal(t, 100, tok.UsedQuota)
	})
	for _, scenario := range []string{"hot", "rehydrate", "track-error", "publish-error", "replacement-publish-error"} {
		t.Run(scenario, func(t *testing.T) {
			resetBatchUpdateTestState(t)
			server := useUserCacheMiniRedis(t)
			user := createReserveTestUser(t, 150)
			token := createReserveTestToken(t, 150)
			t.Cleanup(func() {
				assert.NoError(t, DB.Unscoped().Delete(&token).Error)
				assert.NoError(t, DB.Unscoped().Delete(&user).Error)
			})
			require.NoError(t, populateUserCache(user))
			_, err := GetTokenByKey(token.Key, true)
			require.NoError(t, err)

			if scenario == "publish-error" {
				common.BatchUpdateEnabled = true
				reserved, err := TryReserveUserQuota(user.Id, 30)
				require.NoError(t, err)
				require.True(t, reserved)
				reserved, err = TryReserveTokenQuota(token.Id, token.Key, 30, false)
				require.NoError(t, err)
				require.True(t, reserved)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var walletChange, tokenChange QuotaCacheChange
			txErr := DB.Transaction(func(tx *gorm.DB) error {
				if err := UpdateUserQuotaForSettlementTx(tx, user.Id, -100); err != nil {
					return err
				}
				if err := ApplyTokenQuotaDeltaTx(tx, token.Id, -100); err != nil {
					return err
				}
				if scenario == "track-error" {
					server.SetError("ERR tracking unavailable")
					defer server.SetError("")
				}
				walletChange, err = TrackUserQuotaCache(ctx, user.Id)
				if err != nil {
					return err
				}
				tokenChange, err = TrackTokenQuotaCache(ctx, token.Id, token.Key)
				return err
			})
			if scenario == "track-error" {
				require.Error(t, txErr)
				assert.Equal(t, 150, getUserQuotaFromDB(t, user.Id))
				assert.Equal(t, 150, getTokenFromDB(t, token.Id).RemainQuota)
				cachedUser, err := cacheGetUserBase(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 150, cachedUser.Quota)
				cachedToken, err := cacheGetTokenByKey(token.Key)
				require.NoError(t, err)
				assert.Equal(t, 150, cachedToken.RemainQuota)
				assert.Zero(t, cachedToken.UsedQuota)
				return
			}
			require.NoError(t, txErr)
			// Even after renewal stops, a delayed publication must skip a
			// replacement hash populated from an already committed balance.
			cancel()
			if scenario == "rehydrate" || scenario == "replacement-publish-error" {
				server.Del(getUserCacheKey(user.Id))
				server.Del(getTokenCacheKey(token.Key))
				require.NoError(t, populateUserCache(user))
				_, err = cacheInitToken(token)
				require.NoError(t, err)
				assert.False(t, server.Exists(getUserCacheKey(user.Id)))
				assert.False(t, server.Exists(getTokenCacheKey(token.Key)))
				// Delayed publication after the fill fence has expired.
				server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
				_, err = GetUserCache(user.Id)
				require.NoError(t, err)
				_, err = GetTokenByKey(token.Key, true)
				require.NoError(t, err)
			}
			var heldDuringRetry atomic.Bool
			if scenario == "publish-error" || scenario == "replacement-publish-error" {
				// Reject the first four publications per key. Only the
				// original live hash needs the delta after Redis recovers.
				var walletFailures, tokenFailures atomic.Int32
				server.Server().SetPreHook(func(peer *redisserver.Peer, cmd string, args ...string) bool {
					if cmd != "EVAL" || len(args) < 3 {
						return false
					}
					if (args[2] == getUserCacheKey(user.Id) && walletFailures.Add(1) <= 4) ||
						(args[2] == getTokenCacheKey(token.Key) && tokenFailures.Add(1) <= 4) {
						if args[2] == getUserCacheKey(user.Id) && walletFailures.Load() == 2 {
							spare := relaycommon.ReserveTaskRetries(1)
							heldDuringRetry.Store(spare == nil)
							spare.Release()
						}
						peer.WriteError("ERR cache temporarily unavailable")
						return true
					}
					return false
				})
			}
			walletSlot := relaycommon.ReserveTaskRetries(1)
			tokenSlot := relaycommon.ReserveTaskRetries(1)
			require.NotNil(t, walletSlot)
			require.NotNil(t, tokenSlot)
			defer walletSlot.Release()
			defer tokenSlot.Release()
			rest := relaycommon.ReserveTaskRetries(relaycommon.TaskRetryCapacity - 2)
			require.NotNil(t, rest)
			defer rest.Release()
			walletChange.Apply(-100, walletSlot)
			tokenChange.Apply(-100, tokenSlot)
			walletSlot.Release()
			tokenSlot.Release()
			WaitForQuotaCacheWorkers()
			if scenario == "publish-error" || scenario == "replacement-publish-error" {
				assert.True(t, heldDuringRetry.Load(), "in-flight retries must retain capacity")
			}
			replayWallet := relaycommon.ReserveTaskRetries(1)
			require.NotNil(t, replayWallet)
			defer replayWallet.Release()
			replayToken := relaycommon.ReserveTaskRetries(1)
			require.NotNil(t, replayToken, "completed publications must return both slots")
			defer replayToken.Release()
			server.Server().SetPreHook(nil)
			remaining := 50
			if scenario == "publish-error" {
				// Replay after an unacknowledged successful publication. The
				// original batch reservation is still present only in Redis.
				walletChange.Apply(-100, replayWallet)
				tokenChange.Apply(-100, replayToken)
				assert.Equal(t, 50, getUserQuotaFromDB(t, user.Id))
				assert.Equal(t, 50, getTokenFromDB(t, token.Id).RemainQuota)
				reserved, err := TryReserveUserQuota(user.Id, 21)
				require.NoError(t, err)
				assert.False(t, reserved)
				reserved, err = TryReserveTokenQuota(token.Id, token.Key, 21, false)
				require.NoError(t, err)
				assert.False(t, reserved)
				remaining = 20
			}
			cachedUser, err := cacheGetUserBase(user.Id)
			require.NoError(t, err)
			assert.Equal(t, remaining, cachedUser.Quota)
			cachedToken, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			assert.Equal(t, remaining, cachedToken.RemainQuota)
			assert.Equal(t, 150-remaining, cachedToken.UsedQuota)
		})
	}
}

func runImmediateReserveCacheRefill(t *testing.T) {
	t.Helper()
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	token := createReserveTestToken(t, 600)
	require.NoError(t, populateUserCache(user))
	_, err := cacheInitToken(token)
	require.NoError(t, err)
	name := "test:refill-during-reservation"
	// A reader obtained the old snapshot just before the request.
	// Evict the charged hash and try to refill it while SQL is pending.
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "users":
			server.Del(getUserCacheKey(user.Id))
			if err := populateUserCache(user); err != nil {
				tx.AddError(err)
			}
		case "tokens":
			server.Del(getTokenCacheKey(token.Key))
			if _, err := cacheInitToken(token); err != nil {
				tx.AddError(err)
			}
		}
	}))
	t.Cleanup(func() {
		WaitForQuotaCacheWorkers()
		assert.NoError(t, DB.Callback().Update().Remove(name))
		assert.NoError(t, DB.Unscoped().Delete(&token).Error)
		assert.NoError(t, DB.Unscoped().Delete(&user).Error)
	})
	ok, err := ReserveUserQuota(user.Id, 100, true, nil)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = ReserveTokenQuota(token.Id, token.Key, 100, false, true, nil)
	require.NoError(t, err)
	require.True(t, ok)
	WaitForQuotaCacheWorkers()
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	cachedToken, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 900, getUserQuotaFromDB(t, user.Id))
	assert.Equal(t, 500, getTokenFromDB(t, token.Id).RemainQuota)
	assert.Equal(t, 900, cachedUser.Quota)
	assert.Equal(t, 500, cachedToken.RemainQuota)
	assert.Equal(t, 100, cachedToken.UsedQuota)
}
