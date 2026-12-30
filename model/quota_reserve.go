package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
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
if KEYS[2] then redis.call('SET', KEYS[2], 1, 'EX', ARGV[4]) end
redis.call('HINCRBY', KEYS[1], 'Quota', -tonumber(ARGV[1]))
return 1`

const userQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
if ARGV[4] and redis.call('HDEL', KEYS[1], ARGV[4]) == 0 then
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
if KEYS[2] then redis.call('SET', KEYS[2], 1, 'EX', ARGV[4]) end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', -tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

const tokenQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
if ARGV[4] and redis.call('HDEL', KEYS[1], ARGV[4]) == 0 then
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

// Set the cold-fill fence atomically with the immediate Redis debit. The
// live hash is already charged, so it needs no second delta on SQL commit.
func quotaReservationKeys(key string, immediate bool) []string {
	if immediate {
		return []string{key, key + ":quota-fence"}
	}
	return []string{key}
}

func cacheTryReserveUserQuota(userID int, amount int64, immediate bool) (cacheQuotaResult, error) {
	keys := quotaReservationKeys(getUserCacheKey(userID), immediate)
	result, err := common.RDB.Eval(context.Background(), userQuotaReserveScript,
		keys, amount, userID, userCacheSchemaVersion, tokenCacheFenceSeconds).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheTryReserveTokenQuota(id int, key string, amount int64, immediate bool) (cacheQuotaResult, error) {
	keys := quotaReservationKeys(getTokenCacheKey(key), immediate)
	result, err := common.RDB.Eval(context.Background(), tokenQuotaReserveScript,
		keys, amount, id, common.GetTimestamp(), tokenCacheFenceSeconds).Int()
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
	key, marker    string
	id             int
	token          bool
	trackingFailed bool
}

func TrackUserQuotaCache(ctx context.Context, id int) (QuotaCacheChange, error) {
	return trackQuotaCache(ctx, getUserCacheKey(id), id, false)
}

func TrackTokenQuotaCache(ctx context.Context, id int, key string) (QuotaCacheChange, error) {
	if key == "" || !common.RedisEnabled {
		return QuotaCacheChange{}, nil
	}
	return trackQuotaCache(ctx, getTokenCacheKey(key), id, true)
}

func trackQuotaCache(ctx context.Context, key string, id int, token bool) (QuotaCacheChange, error) {
	if !common.RedisEnabled || id <= 0 {
		return QuotaCacheChange{}, nil
	}
	// Each writer gets a single-use field in the live hash. A successful
	// delta consumes its field atomically. A cold fill after eviction has
	// no such field, so it cannot replay a change already included by SQL.
	const script = `
redis.call('SET', KEYS[2], 1, 'EX', ARGV[1])
if redis.call('HEXISTS', KEYS[1], ARGV[2]) == 0 then return '' end
redis.call('HSET', KEYS[1], ARGV[3], 1)
return ARGV[3]`
	field := "Quota"
	if token {
		field = "RemainQuota"
	}
	pending := "QuotaPending:" + common.GetUUID()
	track := func() (string, error) {
		return common.RDB.Eval(context.Background(), script, []string{key, key + ":quota-fence"},
			tokenCacheFenceSeconds, field, pending).Text()
	}
	marker, err := track()
	if err != nil {
		// A lost reply can leave the field set. Reuse the same marker.
		marker, err = track()
	}
	if err != nil {
		common.SysError("failed to track quota cache: " + err.Error())
		if common.BatchUpdateEnabled {
			// Invalidating a live hash would discard other nodes' pending
			// debits. Abort before COMMIT and remove only our own marker.
			common.RDB.HDel(context.Background(), key, pending)
			return QuotaCacheChange{}, errors.New("cannot track batched quota reservations")
		}
		return QuotaCacheChange{key: key, id: id, token: token, trackingFailed: true}, nil
	}
	renewQuotaCacheFence(ctx, key)
	return QuotaCacheChange{key: key, marker: marker, id: id, token: token}, nil
}

// Discard releases only this transaction's marker on rollback.
func (c QuotaCacheChange) Discard() {
	if c.marker != "" {
		common.RDB.HDel(context.Background(), c.key, c.marker)
	}
}

func renewQuotaCacheFence(ctx context.Context, key string) {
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
}

// Apply publishes a committed change, preserving unrelated Redis reservations.
func (c QuotaCacheChange) Apply(delta int) {
	if delta == 0 || (c.marker == "" && !c.trackingFailed) {
		return
	}
	client := common.RDB
	script, arg := userQuotaDeltaScript, int64(userCacheSchemaVersion)
	if c.token {
		script, arg = tokenQuotaDeltaScript, common.GetTimestamp()
	}
	publish := func() error {
		if c.trackingFailed {
			const invalidate = `
redis.call('SET', KEYS[2], 1, 'EX', ARGV[1])
return redis.call('DEL', KEYS[1])`
			return client.Eval(context.Background(), invalidate, []string{c.key, c.key + ":quota-fence"},
				tokenCacheFenceSeconds).Err()
		}
		return client.Eval(context.Background(), script, []string{c.key}, delta, c.id, arg, c.marker).Err()
	}
	err := publish()
	if err == nil {
		return
	}
	common.SysError(fmt.Sprintf("failed to publish committed task quota (id=%d token=%t): %v", c.id, c.token, err))
	// Do not evict a tracked hash: its balance may include ordinary
	// reservations on other nodes which have not yet reached SQL.
	goQuotaCacheUpdate(func() {
		for delay := 100 * time.Millisecond; ; delay = min(2*delay, 30*time.Second) {
			time.Sleep(delay)
			err := publish()
			if err == nil || errors.Is(err, redis.ErrClosed) {
				return
			}
			// Without a marker a late eviction could hit a replacement hash.
			if c.trackingFailed && delay >= time.Second {
				common.SysError(fmt.Sprintf("failed to invalidate untracked quota cache (id=%d token=%t): %v", c.id, c.token, err))
				return
			}
		}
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

	result, err := cacheTryReserveUserQuota(id, int64(quota), immediate)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetUserCache(id); hydrateErr == nil {
			result, err = cacheTryReserveUserQuota(id, int64(quota), immediate)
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
	if immediate {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		renewQuotaCacheFence(ctx, getUserCacheKey(id))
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
			cache, err := TrackTokenQuotaCache(ctx, id, key)
			if err != nil {
				return false, err
			}
			if err := ApplyTokenQuotaDeltaTx(DB, id, -quota); err != nil {
				cache.Discard()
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

	result, err := cacheTryReserveTokenQuota(id, key, int64(quota), immediate)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetTokenByKey(key, true); hydrateErr == nil {
			result, err = cacheTryReserveTokenQuota(id, key, int64(quota), immediate)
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
	if immediate {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		renewQuotaCacheFence(ctx, getTokenCacheKey(key))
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
