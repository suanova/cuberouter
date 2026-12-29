package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

const (
	BatchUpdateTypeUserQuota = iota
	BatchUpdateTypeTokenQuota
	BatchUpdateTypeUsedQuota
	BatchUpdateTypeChannelUsedQuota
	BatchUpdateTypeRequestCount
	BatchUpdateTypeTotalPromptTokens
	BatchUpdateTypeTotalCompletionTokens
	BatchUpdateTypeTotalCacheTokens
	BatchUpdateTypeCount // if you add a new type, you need to add a new map and a new lock
)

var batchUpdateStores []map[int]int
var batchUpdateLocks []sync.Mutex
var batchUpdateMu sync.Mutex
var batchFlushMu sync.Mutex
var batchFlushDone chan struct{}
var batchInflightUsers map[int]struct{}
var batchInflightTokens map[int]struct{}
var batchInflightChannels map[int]struct{}

func init() {
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateStores = append(batchUpdateStores, make(map[int]int))
		batchUpdateLocks = append(batchUpdateLocks, sync.Mutex{})
	}
}

func InitBatchUpdater() {
	gopool.Go(func() {
		for {
			time.Sleep(time.Duration(common.BatchUpdateInterval) * time.Second)
			batchUpdate()
		}
	})
}

func addNewRecord(type_ int, id int, value int) {
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	old, ok := batchUpdateStores[type_][id]
	if !ok {
		batchUpdateStores[type_][id] = value
		return
	}

	sum := old + value
	if (value > 0 && sum < old) || (value < 0 && sum > old) {
		common.SysError(fmt.Sprintf("batch update overflow: type=%d id=%d old=%d value=%d", type_, id, old, value))
		if value > 0 {
			sum = math.MaxInt
		} else {
			sum = math.MinInt
		}
	}
	batchUpdateStores[type_][id] = sum
}

// RefundBatchDeltas carries queued batch deltas for the user, token and
// channel touched by one async refund. Taking them out of the in-memory queue
// lets the refund transaction persist them together with the refund, so a
// failure for unrelated queued entries cannot block or strand the refund.
type RefundBatchDeltas struct {
	userID           int
	tokenID          int
	channelID        int
	userQuota        int
	userUsedQuota    int
	userRequestCount int
	tokenQuota       int
	channelUsedQuota int
}

func takeBatchDelta(type_ int, id int) int {
	if id <= 0 {
		return 0
	}
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	delta := batchUpdateStores[type_][id]
	if delta != 0 {
		delete(batchUpdateStores[type_], id)
	}
	return delta
}

const refundBatchWaitTimeout = 5 * time.Second

// TakeRefundBatchDeltas removes the pending batch deltas relevant to one
// refund. Call RestoreRefundBatchDeltas if the refund transaction is not
// committed, and ApplyTx inside the transaction otherwise. If the same keys
// are currently in an in-flight batch flush, wait with cancellation/timeout.
func TakeRefundBatchDeltas(ctx context.Context, userID, tokenID, channelID int) (RefundBatchDeltas, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		batchUpdateMu.Lock()
		if !batchRefundKeyInFlightLocked(userID, tokenID, channelID) {
			deltas := RefundBatchDeltas{
				userID:           userID,
				tokenID:          tokenID,
				channelID:        channelID,
				userQuota:        takeBatchDelta(BatchUpdateTypeUserQuota, userID),
				userUsedQuota:    takeBatchDelta(BatchUpdateTypeUsedQuota, userID),
				userRequestCount: takeBatchDelta(BatchUpdateTypeRequestCount, userID),
				tokenQuota:       takeBatchDelta(BatchUpdateTypeTokenQuota, tokenID),
				channelUsedQuota: takeBatchDelta(BatchUpdateTypeChannelUsedQuota, channelID),
			}
			batchUpdateMu.Unlock()
			return deltas, nil
		}
		done := batchFlushDone
		batchUpdateMu.Unlock()
		if done == nil {
			return RefundBatchDeltas{}, fmt.Errorf("batch flush in-flight without completion signal")
		}
		timer := time.NewTimer(refundBatchWaitTimeout)
		select {
		case <-done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return RefundBatchDeltas{}, ctx.Err()
		case <-timer.C:
			return RefundBatchDeltas{}, fmt.Errorf("timed out waiting for in-flight batch flush")
		}
	}
}

// RestoreRefundBatchDeltas puts a previously taken delta set back into the
// batch queue after the refund transaction failed or found the task already
// claimed by another caller.
func RestoreRefundBatchDeltas(d RefundBatchDeltas) {
	if d.userQuota == 0 && d.userUsedQuota == 0 && d.userRequestCount == 0 &&
		d.tokenQuota == 0 && d.channelUsedQuota == 0 {
		return
	}
	batchUpdateMu.Lock()
	defer batchUpdateMu.Unlock()
	if d.userQuota != 0 {
		addNewRecord(BatchUpdateTypeUserQuota, d.userID, d.userQuota)
	}
	if d.userUsedQuota != 0 {
		addNewRecord(BatchUpdateTypeUsedQuota, d.userID, d.userUsedQuota)
	}
	if d.userRequestCount != 0 {
		addNewRecord(BatchUpdateTypeRequestCount, d.userID, d.userRequestCount)
	}
	if d.tokenQuota != 0 {
		addNewRecord(BatchUpdateTypeTokenQuota, d.tokenID, d.tokenQuota)
	}
	if d.channelUsedQuota != 0 {
		addNewRecord(BatchUpdateTypeChannelUsedQuota, d.channelID, d.channelUsedQuota)
	}
}

// ApplyTx persists the taken batch deltas inside the caller's refund
// transaction using the same additive semantics as the batch updater.
func (d RefundBatchDeltas) ApplyTx(tx *gorm.DB) error {
	if tx == nil {
		tx = DB
	}
	if d.userID > 0 {
		updates := make(map[string]any, 3)
		if d.userQuota != 0 {
			updates["quota"] = gorm.Expr("quota + ?", d.userQuota)
		}
		if d.userUsedQuota != 0 {
			updates["used_quota"] = gorm.Expr("used_quota + ?", d.userUsedQuota)
		}
		if d.userRequestCount != 0 {
			updates["request_count"] = gorm.Expr("request_count + ?", d.userRequestCount)
		}
		if len(updates) > 0 {
			if err := tx.Model(&User{}).Where("id = ?", d.userID).Updates(updates).Error; err != nil {
				return err
			}
		}
	}
	if d.tokenID > 0 && d.tokenQuota != 0 {
		if err := tx.Model(&Token{}).Where("id = ?", d.tokenID).Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota + ?", d.tokenQuota),
			"used_quota":    gorm.Expr("used_quota - ?", d.tokenQuota),
			"accessed_time": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}
	}
	if d.channelID > 0 && d.channelUsedQuota != 0 {
		if err := tx.Model(&Channel{}).Where("id = ?", d.channelID).
			Update("used_quota", gorm.Expr("used_quota + ?", d.channelUsedQuota)).Error; err != nil {
			return err
		}
	}
	return nil
}

func batchRefundKeyInFlightLocked(userID, tokenID, channelID int) bool {
	if userID > 0 {
		if _, ok := batchInflightUsers[userID]; ok {
			return true
		}
	}
	if tokenID > 0 {
		if _, ok := batchInflightTokens[tokenID]; ok {
			return true
		}
	}
	if channelID > 0 {
		if _, ok := batchInflightChannels[channelID]; ok {
			return true
		}
	}
	return false
}

func batchUpdate() error {
	batchFlushMu.Lock()
	defer batchFlushMu.Unlock()

	batchUpdateMu.Lock()
	stores := make([]map[int]int, BatchUpdateTypeCount)
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateLocks[i].Lock()
		stores[i] = batchUpdateStores[i]
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
	}
	hasData := false
	for _, store := range stores {
		if len(store) > 0 {
			hasData = true
			break
		}
	}
	if !hasData {
		batchUpdateMu.Unlock()
		return nil
	}
	batchInflightUsers = make(map[int]struct{})
	batchInflightTokens = make(map[int]struct{})
	batchInflightChannels = make(map[int]struct{})
	doneCh := make(chan struct{})
	batchFlushDone = doneCh
	for key := range stores[BatchUpdateTypeUserQuota] {
		batchInflightUsers[key] = struct{}{}
	}
	for key := range stores[BatchUpdateTypeUsedQuota] {
		batchInflightUsers[key] = struct{}{}
	}
	for key := range stores[BatchUpdateTypeRequestCount] {
		batchInflightUsers[key] = struct{}{}
	}
	for key := range stores[BatchUpdateTypeTokenQuota] {
		batchInflightTokens[key] = struct{}{}
	}
	for key := range stores[BatchUpdateTypeChannelUsedQuota] {
		batchInflightChannels[key] = struct{}{}
	}
	batchUpdateMu.Unlock()

	common.SysLog("batch update started")
	var firstErr error
	for i, store := range stores {
		if i == BatchUpdateTypeUserQuota || i == BatchUpdateTypeUsedQuota || i == BatchUpdateTypeRequestCount {
			continue
		}
		for key, value := range store {
			var err error
			switch i {
			case BatchUpdateTypeTokenQuota:
				err = increaseTokenQuota(key, value)
			case BatchUpdateTypeChannelUsedQuota:
				err = updateChannelUsedQuota(key, value)
			case BatchUpdateTypeTotalPromptTokens:
				err = updateUserTotalPromptTokens(key, int64(value))
			case BatchUpdateTypeTotalCompletionTokens:
				err = updateUserTotalCompletionTokens(key, int64(value))
			case BatchUpdateTypeTotalCacheTokens:
				err = updateUserTotalCacheTokens(key, int64(value))
			}
			if err != nil {
				// 落库失败只丢这一条：把增量塞回缓冲、下个周期重试。丢一轮就是永久
				// 幻影——DB 从此偏高，之后每次水合都把丢掉的扣减复活成可用余额。
				common.SysError(fmt.Sprintf("failed to batch update (type=%d id=%d delta=%d, will retry): %s", i, key, value, err.Error()))
				addNewRecord(i, key, value)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	userQuotaStore := stores[BatchUpdateTypeUserQuota]
	usedQuotaStore := stores[BatchUpdateTypeUsedQuota]
	requestCountStore := stores[BatchUpdateTypeRequestCount]

	userIDs := make(map[int]struct{}, len(userQuotaStore)+len(usedQuotaStore)+len(requestCountStore))
	for key := range userQuotaStore {
		userIDs[key] = struct{}{}
	}
	for key := range usedQuotaStore {
		userIDs[key] = struct{}{}
	}
	for key := range requestCountStore {
		userIDs[key] = struct{}{}
	}
	for key := range userIDs {
		quota, usedQuota, requestCount := userQuotaStore[key], usedQuotaStore[key], requestCountStore[key]
		if err := updateUserQuotaUsedQuotaAndRequestCount(key, quota, usedQuota, requestCount); err != nil {
			// 用户三件套是合并成一条 UPDATE 写的，失败时三个分量一起回填（零增量跳过，
			// 避免往缓冲里塞无意义的 0 条目）。
			common.SysError(fmt.Sprintf("failed to batch update user quota (id=%d quota=%d used_quota=%d request_count=%d, will retry): %s",
				key, quota, usedQuota, requestCount, err.Error()))
			if quota != 0 {
				addNewRecord(BatchUpdateTypeUserQuota, key, quota)
			}
			if usedQuota != 0 {
				addNewRecord(BatchUpdateTypeUsedQuota, key, usedQuota)
			}
			if requestCount != 0 {
				addNewRecord(BatchUpdateTypeRequestCount, key, requestCount)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	batchUpdateMu.Lock()
	batchInflightUsers = nil
	batchInflightTokens = nil
	batchInflightChannels = nil
	if batchFlushDone == doneCh {
		close(doneCh)
		batchFlushDone = nil
	}
	batchUpdateMu.Unlock()
	common.SysLog("batch update finished")
	return firstErr
}

func RecordExist(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

func shouldUpdateRedis(fromDB bool, err error) bool {
	return common.RedisEnabled && fromDB && err == nil
}
