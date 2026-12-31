package service

import (
	"errors"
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
var ErrInsufficientWalletQuota = model.ErrInsufficientWalletQuota

// personalTokenHold freezes the key identity for the lifetime of a hold. No
// goroutine needs to retain the mutable relay or HTTP context to release it.
type personalTokenHold struct {
	id        int
	key       string
	unlimited bool
}

func personalTokenForBilling(info *relaycommon.RelayInfo) personalTokenHold {
	if info.IsPlayground {
		return personalTokenHold{}
	}
	return personalTokenHold{id: info.TokenId, key: info.TokenKey, unlimited: info.TokenUnlimited}
}

// Positive deltas spend quota. Retain historical unlimited-key accounting
// (including remain_quota) so persisted task refunds still reverse both counters.
func (k personalTokenHold) applyTx(tx *gorm.DB, delta int) error {
	if (k.id == 0 && k.key == "") || delta == 0 {
		return nil
	}
	if k.id <= 0 || delta > common.MaxQuota || delta < -common.MaxQuota {
		return errors.New("invalid token reservation")
	}
	query := tx.Model(&model.Token{}).Where("id = ?", k.id)
	if delta > 0 {
		query = query.Where("unlimited_quota = ?", k.unlimited)
		if !k.unlimited {
			query = query.Where("remain_quota >= ?", delta)
		}
	} else {
		// A soft delete must not strand a wallet refund.
		query = query.Unscoped()
	}
	result := query.Updates(map[string]any{
		"remain_quota":  gorm.Expr("remain_quota - ?", delta),
		"used_quota":    gorm.Expr("used_quota + ?", delta),
		"accessed_time": common.GetTimestamp(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 && delta > 0 {
		return ErrInsufficientTokenQuota
	}
	return nil
}

func (k personalTokenHold) invalidate() {
	if err := model.InvalidateTokenCache(k.key); err != nil {
		common.SysError("failed to invalidate token after quota commit: " + err.Error())
	}
}

type WalletFunding struct {
	token    personalTokenHold
	userId   int
	consumed int // 实际预扣的用户额度
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if amount < 0 {
		return ErrInsufficientWalletQuota
	}
	if amount == 0 {
		return nil
	}
	if err := w.Settle(amount); err != nil {
		return err
	}
	w.consumed = amount
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta < -common.MaxQuota || delta > common.MaxQuota {
		return ErrInsufficientWalletQuota
	}
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := model.UpdateUserQuotaForSettlementTx(tx, w.userId, -delta); err != nil {
			return err
		}
		return w.token.applyTx(tx, delta)
	})
	if err == nil {
		model.InvalidatePrepaidWalletCache(w.userId)
		w.token.invalidate()
	}
	return err
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	// IncreaseUserQuota 是 quota += N 的非幂等操作，不能重试，否则会多退额度。
	// 订阅的 RefundSubscriptionPreConsume 有 requestId 幂等保护所以可以重试。
	return w.Settle(-w.consumed)
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	token          personalTokenHold
	extraReserved  int64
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
	res, err := model.PreConsumeSubscriptionWithToken(s.requestId, s.userId, s.amount, func(tx *gorm.DB) error {
		return s.token.applyTx(tx, int(s.amount))
	})
	if err != nil {
		return err
	}
	s.token.invalidate()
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
	if delta < -common.MaxQuota || delta > common.MaxQuota {
		return model.ErrInsufficientSubscriptionQuota
	}
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := model.PostConsumeUserSubscriptionDeltaTx(tx, s.subscriptionId, int64(delta)); err != nil {
			return err
		}
		return s.token.applyTx(tx, delta)
	})
	if err == nil {
		s.token.invalidate()
	}
	return err
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	err := refundWithRetry(func() error {
		return model.RefundSubscriptionWithToken(s.requestId, s.extraReserved, func(tx *gorm.DB) error {
			return s.token.applyTx(tx, -int(s.preConsumed+s.extraReserved))
		})
	})
	if err == nil {
		s.token.invalidate()
	}
	return err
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
