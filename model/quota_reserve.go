package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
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
if KEYS[2] and redis.call('HEXISTS', KEYS[1], ARGV[5]) == 1 then return 1 end
local quota = tonumber(redis.call('HGET', KEYS[1], 'Quota'))
if quota == nil or quota < tonumber(ARGV[1]) then
  return 0
end
if KEYS[2] then redis.call('SET', KEYS[2], 1, 'EX', ARGV[4]) end
redis.call('HINCRBY', KEYS[1], 'Quota', -tonumber(ARGV[1]))
if KEYS[2] then redis.call('HSET', KEYS[1], ARGV[5], 1) end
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
if KEYS[2] and redis.call('HEXISTS', KEYS[1], ARGV[5]) == 1 then return 1 end
local remain = tonumber(redis.call('HGET', KEYS[1], 'RemainQuota'))
if remain == nil or remain < tonumber(ARGV[1]) then
  return 0
end
if KEYS[2] then redis.call('SET', KEYS[2], 1, 'EX', ARGV[4]) end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', -tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
if KEYS[2] then redis.call('HSET', KEYS[1], ARGV[5], 1) end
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

// The live hash is already charged. Keep its marker through the SQL
// decision so both a transport retry and a compensating credit are single-use.
func (r *quotaReservation) reserveCache(immediate bool) (cacheQuotaResult, error) {
	key, script, arg := getUserCacheKey(r.id), userQuotaReserveScript, int64(userCacheSchemaVersion)
	if r.token {
		key, script, arg = getTokenCacheKey(r.key), tokenQuotaReserveScript, common.GetTimestamp()
	}
	keys := []string{key}
	marker := ""
	if immediate {
		keys = append(keys, key+":quota-fence")
		marker = "QuotaPending:" + common.GetUUID()
	}
	result, err := common.RDB.Eval(context.Background(), script, keys, r.quota, r.id, arg, tokenCacheFenceSeconds, marker).Int()
	if immediate && (err != nil || result == 1) {
		r.hold = QuotaCacheChange{key: key, marker: marker, id: r.id, token: r.token}
		if err != nil {
			// No SQL write follows an ambiguous admission. Release only
			// the retry marker, never the potential debit.
			r.hold.Discard()
		}
	}
	return quotaResultFromLua(result, err)
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), tokenQuotaDeltaScript,
		[]string{getTokenCacheKey(key)}, delta, id, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

// ErrQuotaReservationUnknown means SQL or Redis may already have debited the
// account. Returning the Redis reservation or replaying the debit is unsafe.
var ErrQuotaReservationUnknown = errors.New("quota reservation outcome unknown")

type quotaReservation struct {
	id, quota        int
	token, unlimited bool
	key              string
	cached           bool // admission and debit already happened in Redis
	hold             QuotaCacheChange
	slot             *relaycommon.TaskRetryBudget
}

func (r quotaReservation) debit(tx *gorm.DB) (bool, error) {
	if r.token && (r.cached || r.unlimited) {
		err := ApplyTokenQuotaDeltaTx(tx, r.id, -r.quota)
		return err == nil, err
	}
	var result *gorm.DB
	if r.token {
		result = tx.Model(&Token{}).Where("id = ? AND remain_quota >= ?", r.id, r.quota).Updates(map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", r.quota),
			"used_quota":    gorm.Expr("used_quota + ?", r.quota),
			"accessed_time": common.GetTimestamp(),
		})
	} else {
		query := tx.Model(&User{}).Where("id = ?", r.id)
		if !r.cached {
			query = query.Where("quota >= ?", r.quota)
		}
		result = query.Update("quota", gorm.Expr("quota - ?", r.quota))
	}
	if result.Error != nil {
		return false, result.Error
	}
	if r.cached && result.RowsAffected != 1 {
		return false, gorm.ErrRecordNotFound
	}
	return result.RowsAffected == 1, nil
}

func (r quotaReservation) persist(immediate bool) (bool, error) {
	if !immediate {
		if r.cached && common.BatchUpdateEnabled {
			kind := BatchUpdateTypeUserQuota
			if r.token {
				kind = BatchUpdateTypeTokenQuota
			}
			addNewRecord(kind, r.id, -r.quota)
			return true, nil
		}
		return r.debit(DB)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if r.cached {
		renewQuotaCacheFence(ctx, r.hold.key)
	}
	var cache QuotaCacheChange
	committing := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		ok, err := r.debit(tx)
		if err != nil || !ok {
			return err
		}
		// For a SQL-only reservation a hash may have been filled while
		// waiting on a row lock. Track it before allowing the commit.
		if !r.cached {
			if r.token {
				cache, err = TrackTokenQuotaCache(ctx, r.id, r.key)
			} else {
				cache, err = TrackUserQuotaCache(ctx, r.id)
			}
			if err != nil {
				return err
			}
		}
		committing = true
		return nil
	})
	if !committing {
		// Only a confirmed rollback may return a Redis-first debit.
		// Apply consumes the original marker even if its reply is lost.
		r.hold.Apply(r.quota, r.slot)
		return false, err
	}
	r.hold.Discard()
	// Keep the debit even if the commit reply was lost. A Redis-first
	// reservation already has it and therefore has no change to publish.
	cache.Apply(-r.quota, r.slot)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrQuotaReservationUnknown, err)
	}
	return true, nil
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
	key, marker string
	id          int
	token       bool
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
		// We cannot safely publish to an unidentified hash or evict it.
		// Abort before COMMIT and remove only this transaction's marker.
		common.RDB.HDel(context.Background(), key, pending)
		return QuotaCacheChange{}, errors.New("cannot track quota reservations")
	}
	renewQuotaCacheFence(ctx, key)
	return QuotaCacheChange{key: key, marker: marker, id: id, token: token}, nil
}

// Discard removes a retry marker without changing the balance.
func (c QuotaCacheChange) Discard() {
	if c.marker != "" {
		if err := common.RDB.HDel(context.Background(), c.key, c.marker).Err(); err != nil {
			common.SysError("failed to remove quota reservation marker: " + err.Error())
		}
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

// Apply publishes a committed change or holds a possible debit for reconciliation.
// It preserves unrelated Redis reservations on a tracked hash.
func (c QuotaCacheChange) Apply(delta int, slot *relaycommon.TaskRetryBudget) {
	if delta == 0 || c.marker == "" {
		return
	}
	client := common.RDB
	script, arg := userQuotaDeltaScript, int64(userCacheSchemaVersion)
	if c.token {
		script, arg = tokenQuotaDeltaScript, common.GetTimestamp()
	}
	publish := func() error {
		return client.Eval(context.Background(), script, []string{c.key}, delta, c.id, arg, c.marker).Err()
	}
	err := publish()
	if err == nil {
		return
	}
	common.SysError(fmt.Sprintf("failed to publish committed task quota (id=%d token=%t): %v", c.id, c.token, err))
	// Do not evict a tracked hash: its balance may include ordinary
	// reservations on other nodes which have not yet reached SQL.
	// Share a timer across failed publications. A Redis outage must not
	// occupy a gopool worker per committed change during backoff.
	queued := slot.Queue()
	if queued == nil {
		return // This reservation already handed its marker to the worker.
	}
	quotaCacheRetries.Lock()
	defer quotaCacheRetries.Unlock()
	quotaCacheRetries.pending = append(quotaCacheRetries.pending, quotaCacheRetry{publish, queued})
	if !quotaCacheRetries.running {
		quotaCacheRetries.running = true
		quotaCacheRetries.delay = 100 * time.Millisecond
		quotaCacheWG.Add(1)
		time.AfterFunc(quotaCacheRetries.delay, retryQuotaCacheChanges)
	}
}

type quotaCacheRetry struct {
	publish func() error
	slot    *relaycommon.TaskRetryBudget
}

var quotaCacheRetries struct {
	sync.Mutex
	running bool
	delay   time.Duration
	pending []quotaCacheRetry
}

func retryQuotaCacheChanges() {
	quotaCacheRetries.Lock()
	pending := quotaCacheRetries.pending
	quotaCacheRetries.pending = nil
	quotaCacheRetries.Unlock()

	// Keep each marker independent. Combining deltas would lose the
	// distinction between an applied change and one still awaiting Redis.
	var failed []quotaCacheRetry
	for i, item := range pending {
		if err := item.publish(); err != nil && !errors.Is(err, redis.ErrClosed) {
			failed = append(failed, item)
		} else {
			item.slot.Release()
		}
		pending[i] = quotaCacheRetry{}
	}

	quotaCacheRetries.Lock()
	defer quotaCacheRetries.Unlock()
	if len(failed) == 0 {
		quotaCacheRetries.delay = 100 * time.Millisecond
	} else {
		quotaCacheRetries.delay = min(2*quotaCacheRetries.delay, 30*time.Second)
	}
	quotaCacheRetries.pending = append(quotaCacheRetries.pending, failed...)
	if len(quotaCacheRetries.pending) == 0 {
		quotaCacheRetries.running = false
		quotaCacheWG.Done()
		return
	}
	time.AfterFunc(quotaCacheRetries.delay, retryQuotaCacheChanges)
}

// TryReserveUserQuota atomically checks and deducts a user's wallet quota.
// 缓存命中时以缓存余额为准（避免批量模式下过期的数据库余额放大并发超扣）；
// Redis 异常或水合失败时降级为数据库条件更新，保证服务可用。
func TryReserveUserQuota(id int, quota int) (bool, error) {
	return ReserveUserQuota(id, quota, false, nil)
}

// ReserveUserQuota keeps Redis admission authoritative, but an async caller
// must persist the debit before a different process can refund the task.
func ReserveUserQuota(id, quota int, immediate bool, budget *relaycommon.TaskRetryBudget) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return true, nil
	}
	reservation := quotaReservation{id: id, quota: quota}
	if !common.RedisEnabled {
		return reservation.persist(immediate)
	}
	if immediate {
		reservation.slot = budget.Take()
		if reservation.slot == nil {
			return false, relaycommon.ErrTaskBillingBusy
		}
		defer reservation.slot.Release()
	}

	result, err := reservation.reserveCache(immediate)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetUserCache(id); hydrateErr == nil {
			result, err = reservation.reserveCache(immediate)
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			if immediate {
				return false, fmt.Errorf("%w: user cache: %w", ErrQuotaReservationUnknown, err)
			}
			common.SysLog("user quota cache reserve unavailable, falling back to database: " + err.Error())
		}
		return reservation.persist(immediate)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	reservation.cached = true
	reserved, err := reservation.persist(immediate)
	if immediate {
		return reserved, err
	}
	if err != nil || !reserved {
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
	return ReserveTokenQuota(id, key, quota, unlimited, false, nil)
}

// ReserveTokenQuota uses the same persistence policy as the funding source.
func ReserveTokenQuota(id int, key string, quota int, unlimited, immediate bool, budget *relaycommon.TaskRetryBudget) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited && !immediate {
		return true, DecreaseTokenQuota(id, key, quota)
	}
	reservation := quotaReservation{id: id, token: true, key: key, quota: quota, unlimited: unlimited}
	if immediate && common.RedisEnabled {
		reservation.slot = budget.Take()
		if reservation.slot == nil {
			return false, relaycommon.ErrTaskBillingBusy
		}
		defer reservation.slot.Release()
	}
	if unlimited || !common.RedisEnabled {
		return reservation.persist(immediate)
	}

	result, err := reservation.reserveCache(immediate)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetTokenByKey(key, true); hydrateErr == nil {
			result, err = reservation.reserveCache(immediate)
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			if immediate {
				return false, fmt.Errorf("%w: token cache: %w", ErrQuotaReservationUnknown, err)
			}
			common.SysLog("token quota cache reserve unavailable, falling back to database: " + err.Error())
		}
		return reservation.persist(immediate)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	reservation.cached = true
	reserved, err := reservation.persist(immediate)
	if immediate {
		return reserved, err
	}
	if err != nil || !reserved {
		compensated, compensateErr := cacheApplyTokenQuotaDelta(id, key, int64(quota))
		if compensateErr != nil || compensated != cacheQuotaOK {
			common.SysError(fmt.Sprintf("failed to compensate reserved token quota: result=%d error=%v", compensated, compensateErr))
		}
		return false, err
	}
	return true, nil
}
