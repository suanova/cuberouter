package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包 or 订阅）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet"、"subscription" 或 "organization"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

// ErrInsufficientWalletQuota 钱包原子预扣失败（余额不足），未发生任何扣减。
// BillingSession 据此映射为 ErrorCodeInsufficientUserQuota，
// 使 wallet_first 等计费偏好可以回退到订阅。
var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

type WalletFunding struct {
	retries   *relaycommon.TaskRetryBudget
	immediate bool
	userId    int
	consumed  int // 实际预扣的用户额度
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	reserved, err := model.ReserveUserQuota(w.userId, amount, w.immediate, w.retries)
	if err != nil {
		return err
	}
	if !reserved {
		return ErrInsufficientWalletQuota
	}
	w.consumed = amount
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if w.immediate {
		return taskQuotaAdjustment{userID: w.userId, delta: -delta}.post(w.retries)
	}
	return model.DeltaUpdateUserQuota(w.userId, -delta)
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	// 钱包加款没有幂等键。只有确定未提交的任务补款才能重试。
	return w.Settle(-w.consumed)
}

// ErrTaskBillingReconciliation is safe to return to the submitter. The
// detailed error is for operators only. Never replay the entire adjustment.
var ErrTaskBillingReconciliation = errors.New("task billing requires reconciliation")

var (
	errTaskQuotaCommitUnknown = fmt.Errorf("%w: task quota commit outcome unknown", ErrTaskBillingReconciliation)
	errTaskCreditPending      = fmt.Errorf("%w: task credit pending in memory", ErrTaskBillingReconciliation)
)

// A failed submission has no task row to drive refund recovery. Keep each
// unapplied credit separately so a retry never repeats its successful peer.
type taskQuotaAdjustment struct {
	slot            *relaycommon.TaskRetryBudget
	userID, tokenID int
	tokenKey        string
	delta           int
}

func (a taskQuotaAdjustment) apply() (retry bool, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cache model.QuotaCacheChange
	// Only retry failures before COMMIT. The outcome of a lost commit
	// response is ambiguous and an additive credit is not idempotent.
	committing := false
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		var writeErr error
		switch {
		case a.userID == 0:
			writeErr = model.ApplyTokenQuotaDeltaTx(tx, a.tokenID, a.delta)
		case a.delta > 0:
			writeErr = model.IncreaseUserQuotaForRefundTx(tx, a.userID, a.delta)
		default:
			writeErr = model.UpdateUserQuotaForSettlementTx(tx, a.userID, a.delta)
		}
		// A hash filled while SQL waits on a row lock still contains the
		// previous balance. Observe it after the write, just before commit.
		if writeErr == nil {
			if a.userID > 0 {
				cache, writeErr = model.TrackUserQuotaCache(ctx, a.userID)
			} else {
				cache, writeErr = model.TrackTokenQuotaCache(ctx, a.tokenID, a.tokenKey)
			}
		}
		committing = writeErr == nil
		return writeErr
	})
	if err != nil {
		if committing {
			// Keep a possible debit, but never make an unconfirmed
			// credit spendable. Neither outcome permits a SQL replay.
			if a.delta < 0 {
				cache.Apply(a.delta, a.slot)
			} else {
				cache.Discard()
			}
			return false, fmt.Errorf("%w (user=%d token=%d delta=%d): %w", errTaskQuotaCommitUnknown, a.userID, a.tokenID, a.delta, err)
		}
		return !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, model.ErrWalletQuotaLimitExceeded), err
	}
	cache.Apply(a.delta, a.slot)
	return false, nil
}

var taskCreditRetries struct {
	sync.Mutex
	pending []taskQuotaAdjustment
	running bool
}

func (a taskQuotaAdjustment) post(budget *relaycommon.TaskRetryBudget) error {
	a.slot = budget.Take()
	if a.slot == nil {
		return relaycommon.ErrTaskBillingBusy
	}
	defer a.slot.Release()
	retry, err := a.apply()
	// Never publish a task against a queued debit. Only rolled-back
	// compensations may transfer ownership to this process's retry worker.
	if !retry || a.delta <= 0 {
		return err
	}
	common.SysError(fmt.Sprintf("retrying task credit (user=%d token=%d quota=%d): %v", a.userID, a.tokenID, a.delta, err))
	retry, err = a.apply()
	if !retry {
		return err
	}
	pending := fmt.Errorf("%w (user=%d token=%d delta=%d): %w", errTaskCreditPending, a.userID, a.tokenID, a.delta, err)
	common.SysError(pending.Error())
	a.slot = a.slot.Queue()
	taskCreditRetries.Lock()
	defer taskCreditRetries.Unlock()
	taskCreditRetries.pending = append(taskCreditRetries.pending, a)
	if !taskCreditRetries.running {
		taskCreditRetries.running = true
		goBackgroundWork(retryTaskCredits)
	}
	// A process restart can discard this queue. Never acknowledge a credit
	// until the database has actually committed it.
	return pending
}

func retryTaskCredits() {
	taskCreditRetries.Lock()
	pending := taskCreditRetries.pending
	taskCreditRetries.pending = nil
	taskCreditRetries.Unlock()
	var failed []taskQuotaAdjustment
	for i, credit := range pending {
		pending[i] = taskQuotaAdjustment{}
		retry, err := credit.apply()
		if !retry {
			credit.slot.Release()
		}
		if err == nil {
			continue
		}
		if !retry {
			// An unknown COMMIT, missing row or wallet cap needs an
			// operator decision. Never replay or bypass the quota limit.
			common.SysError(fmt.Sprintf("task credit requires manual reconciliation (user=%d token=%d quota=%d): %v", credit.userID, credit.tokenID, credit.delta, err))
			continue
		}
		common.SysError(fmt.Sprintf("retrying task credit (user=%d token=%d quota=%d): %v", credit.userID, credit.tokenID, credit.delta, err))
		failed = append(failed, credit)
	}
	taskCreditRetries.Lock()
	defer taskCreditRetries.Unlock()
	taskCreditRetries.pending = append(taskCreditRetries.pending, failed...)
	taskCreditRetries.running = len(taskCreditRetries.pending) != 0
	if taskCreditRetries.running {
		time.AfterFunc(15*time.Second, retryTaskCredits)
	}
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	return model.PostConsumeUserSubscriptionDelta(s.subscriptionId, int64(delta))
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := 0; i < maxAttempts; i++ {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
