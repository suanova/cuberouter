package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type cacheQuotaResult int

const (
	cacheQuotaInsufficient cacheQuotaResult = iota
	cacheQuotaOK
	cacheQuotaMiss
)

const userQuotaReserveScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
local quota = tonumber(redis.call('HGET', KEYS[1], 'Quota'))
if quota == nil or quota < tonumber(ARGV[1]) then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'Quota', -tonumber(ARGV[1]))
return 1`

const userQuotaDeltaScript = `
if ARGV[4] and redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[4] then
  return -1
end
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'Quota', tonumber(ARGV[1]))
return 1`

const tokenQuotaReserveScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
local remain = tonumber(redis.call('HGET', KEYS[1], 'RemainQuota'))
if remain == nil or remain < tonumber(ARGV[1]) then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', -tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

const tokenQuotaDeltaScript = `
if ARGV[4] and redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[4] then
  return -1
end
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', -tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

func quotaResultFromLua(result int, err error) (cacheQuotaResult, error) {
	if err != nil {
		return cacheQuotaMiss, err
	}
	switch result {
	case 1:
		return cacheQuotaOK, nil
	case 0:
		return cacheQuotaInsufficient, nil
	default:
		return cacheQuotaMiss, nil
	}
}

func cacheTryReserveUserQuota(userID int, amount int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaReserveScript,
		[]string{getUserCacheKey(userID)}, amount, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheTryReserveTokenQuota(id int, key string, amount int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), tokenQuotaReserveScript,
		[]string{getTokenCacheKey(key)}, amount, id, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), tokenQuotaDeltaScript,
		[]string{getTokenCacheKey(key)}, delta, id, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

// persistUserQuotaDelta 把已在缓存侧预扣成功的增量落库；批量模式下入队，
// 直写模式下要求行存在（用户已删除时报错，交由调用方补偿缓存）。
func persistUserQuotaDelta(id int, delta int, immediate bool) error {
	if !immediate && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUserQuota, id, delta)
		return nil
	}
	result := DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota + ?", delta))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ApplyTokenQuotaDeltaTx preserves personal token accounting, including the
// remain/used pair on unlimited tokens. The caller syncs Redis after commit.
func ApplyTokenQuotaDeltaTx(tx *gorm.DB, id int, delta int) error {
	if delta == 0 {
		return nil
	}
	result := tx.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota + ?", delta),
			"used_quota":    gorm.Expr("used_quota - ?", delta),
			"accessed_time": common.GetTimestamp(),
		},
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// QuotaCacheChange targets only the live hash that preceded a database
// adjustment. A replacement hash may already include the committed delta.
type QuotaCacheChange struct {
	key, generation string
	id              int
	token           bool
	trackingFailed  bool
}

func TrackUserQuotaCache(ctx context.Context, id int) QuotaCacheChange {
	return trackQuotaCache(ctx, getUserCacheKey(id), id, false)
}

func TrackTokenQuotaCache(ctx context.Context, id int, key string) QuotaCacheChange {
	if key == "" || !common.RedisEnabled {
		return QuotaCacheChange{}
	}
	return trackQuotaCache(ctx, getTokenCacheKey(key), id, true)
}

func trackQuotaCache(ctx context.Context, key string, id int, token bool) QuotaCacheChange {
	if !common.RedisEnabled || id <= 0 {
		return QuotaCacheChange{}
	}
	// Fence cold fills during the write. Keep live hashes and their pending
	// batched deltas. HSETNX lets concurrent writers share one generation.
	const script = `
redis.call('SET', KEYS[2], 1, 'EX', ARGV[1])
if redis.call('HEXISTS', KEYS[1], ARGV[2]) == 0 then return '' end
redis.call('HSETNX', KEYS[1], 'QuotaGeneration', ARGV[3])
return redis.call('HGET', KEYS[1], 'QuotaGeneration')`
	field := "Quota"
	if token {
		field = "RemainQuota"
	}
	generation, err := common.RDB.Eval(context.Background(), script, []string{key, key + ":quota-fence"},
		tokenCacheFenceSeconds, field, common.GetUUID()).Text()
	if err != nil {
		// We cannot tell a live stale hash from a cold miss. Only invalidate
		// after the caller confirms SQL committed, never on rollback.
		common.SysError("failed to track quota cache: " + err.Error())
		return QuotaCacheChange{key: key, id: id, token: token, trackingFailed: true}
	}
	// A blocked COMMIT can outlive a single lease. Keep cold fills fenced
	// until the caller finishes publication. On process loss the TTL still
	// releases readers, and concurrent writers never delete each other's fence.
	client := common.RDB
	const ttl = tokenCacheFenceSeconds * time.Second
	timer := time.AfterFunc(ttl/3, func() {
		ticker := time.NewTicker(ttl / 3)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := client.Set(ctx, key+":quota-fence", 1, ttl).Err(); err != nil && ctx.Err() == nil {
				common.SysError("failed to renew quota cache fence: " + err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	context.AfterFunc(ctx, func() { timer.Stop() })
	return QuotaCacheChange{key: key, generation: generation, id: id, token: token}
}

// Apply publishes a committed change, preserving unrelated Redis reservations.
func (c QuotaCacheChange) Apply(delta int) {
	if delta == 0 || (c.generation == "" && !c.trackingFailed) {
		return
	}
	client := common.RDB
	if !c.trackingFailed {
		script, arg := userQuotaDeltaScript, int64(userCacheSchemaVersion)
		if c.token {
			script, arg = tokenQuotaDeltaScript, common.GetTimestamp()
		}
		err := client.Eval(context.Background(), script, []string{c.key}, delta, c.id, arg, c.generation).Err()
		if err == nil {
			return
		}
		common.SysError("failed to sync task quota cache: " + err.Error())
	}

	// An EVAL response can be lost after the delta was applied. Retry only
	// invalidation, never the additive change. Fence late pre-commit snapshots
	// and leave a known replacement generation (and its reservations) alone.
	const invalidate = `
if ARGV[1] ~= '' and redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[1] then
  return 0
end
redis.call('SET', KEYS[2], 1, 'EX', ARGV[2])
return redis.call('DEL', KEYS[1])`
	repair := func() error {
		return client.Eval(context.Background(), invalidate, []string{c.key, c.key + ":quota-fence"},
			c.generation, tokenCacheFenceSeconds).Err()
	}
	if err := repair(); err == nil {
		return
	}
	goQuotaCacheUpdate(func() {
		var err error
		for _, delay := range []time.Duration{100 * time.Millisecond, time.Second, 3 * time.Second} {
			time.Sleep(delay)
			if err = repair(); err == nil {
				return
			}
		}
		common.SysError(fmt.Sprintf("failed to invalidate committed task quota cache (id=%d token=%t): %v", c.id, c.token, err))
	})
}

func reserveUserQuotaDB(id int, quota int) (bool, error) {
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	return result.RowsAffected == 1, result.Error
}

func reserveTokenQuotaDB(id int, quota int) (bool, error) {
	result := DB.Model(&Token{}).
		Where("id = ? AND remain_quota >= ?", id, quota).
		Updates(map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
	return result.RowsAffected == 1, result.Error
}

// TryReserveUserQuota atomically checks and deducts a user's wallet quota.
// 缓存命中时以缓存余额为准（避免批量模式下过期的数据库余额放大并发超扣）；
// Redis 异常或水合失败时降级为数据库条件更新，保证服务可用。
func TryReserveUserQuota(id int, quota int) (bool, error) {
	return ReserveUserQuota(id, quota, false)
}

// ReserveUserQuota keeps Redis admission authoritative, but an async caller
// must persist the debit before a different process can refund the task.
func ReserveUserQuota(id, quota int, immediate bool) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return true, nil
	}
	if !common.RedisEnabled {
		return reserveUserQuotaDB(id, quota)
	}

	result, err := cacheTryReserveUserQuota(id, int64(quota))
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetUserCache(id); hydrateErr == nil {
			result, err = cacheTryReserveUserQuota(id, int64(quota))
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog("user quota cache reserve unavailable, falling back to database: " + err.Error())
		}
		return reserveUserQuotaDB(id, quota)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if err = persistUserQuotaDelta(id, -quota, immediate); err != nil {
		compensated, compensateErr := cacheApplyUserQuotaDelta(id, int64(quota))
		if compensateErr != nil || compensated != cacheQuotaOK {
			common.SysError(fmt.Sprintf("failed to compensate reserved user quota: result=%d error=%v", compensated, compensateErr))
		}
		return false, err
	}
	return true, nil
}

// TryReserveTokenQuota atomically checks and deducts a token quota. Unlimited
// tokens skip the balance check but still update remain/used accounting.
func TryReserveTokenQuota(id int, key string, quota int, unlimited bool) (bool, error) {
	return ReserveTokenQuota(id, key, quota, unlimited, false)
}

// ReserveTokenQuota uses the same persistence policy as the funding source.
func ReserveTokenQuota(id int, key string, quota int, unlimited, immediate bool) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited {
		if immediate {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cache := TrackTokenQuotaCache(ctx, id, key)
			if err := ApplyTokenQuotaDeltaTx(DB, id, -quota); err != nil {
				return false, err
			}
			cache.Apply(-quota)
			return true, nil
		}
		return true, DecreaseTokenQuota(id, key, quota)
	}
	if !common.RedisEnabled {
		return reserveTokenQuotaDB(id, quota)
	}

	result, err := cacheTryReserveTokenQuota(id, key, int64(quota))
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetTokenByKey(key, true); hydrateErr == nil {
			result, err = cacheTryReserveTokenQuota(id, key, int64(quota))
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog("token quota cache reserve unavailable, falling back to database: " + err.Error())
		}
		return reserveTokenQuotaDB(id, quota)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if !immediate && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTokenQuota, id, -quota)
		return true, nil
	}
	if err = ApplyTokenQuotaDeltaTx(DB, id, -quota); err != nil {
		compensated, compensateErr := cacheApplyTokenQuotaDelta(id, key, int64(quota))
		if compensateErr != nil || compensated != cacheQuotaOK {
			common.SysError(fmt.Sprintf("failed to compensate reserved token quota: result=%d error=%v", compensated, compensateErr))
		}
		return false, err
	}
	return true, nil
}
