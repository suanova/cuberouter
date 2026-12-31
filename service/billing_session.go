package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo         *relaycommon.RelayInfo
	funding           FundingSource
	preConsumedQuota  int // 实际预扣额度
	tokenConsumed     int // 令牌额度实际扣减量
	extraReserved     int // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	settlementStarted bool
	fundingSettled    bool // funding.Settle 已成功，资金来源已提交
	settled           bool // Settle 全部完成（资金 + 令牌）
	refunded          bool // Refund 已调用
	mu                sync.Mutex
}

// Settle 根据实际消耗额度进行结算。
// 资金与令牌在各自资金源的同一个事务中提交。
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if actualQuota < 0 || actualQuota > common.MaxQuota || s.refunded {
		return errors.New("invalid settlement")
	}
	// 组织计费把「资金」和「令牌」放在同一个事务里结算，而且 delta==0 时
	// 仍然要落账（请求数得记一次），所以不能走下面那条 delta==0 直接返回的捷径。
	if org, ok := s.funding.(*OrganizationFunding); ok {
		if s.settled {
			// 已结算后再来一次：按实际额度做幂等校验，金额一致就当作重放。
			return org.SettleWithTokenActual(actualQuota)
		}
		if err := org.SettleWithToken(actualQuota - s.preConsumedQuota); err != nil {
			return err
		}
		s.tokenConsumed = org.tokenConsumed
		s.fundingSettled = true
		s.settled = true
		return nil
	}
	if s.settled {
		return nil
	}
	if s.settlementStarted {
		// A failed commit may have succeeded at the database. Replaying a
		// wallet delta without a durable idempotency key could double charge.
		return errors.New("prepaid settlement already flagged for reconciliation")
	}
	delta := actualQuota - s.preConsumedQuota
	if delta == 0 {
		s.settled = true
		return nil
	}
	// Actual usage is known. A failed top-up must not let the relay's
	// error defer return the original reservation.
	s.settlementStarted = true
	if err := s.funding.Settle(delta); err != nil {
		// The normal consume log is optional and records usage, not the
		// amount collected. Keep a separate, request-correlated audit item.
		info := s.relayInfo
		common.SysError(fmt.Sprintf("prepaid settlement requires reconciliation request=%s user=%d source=%s reserved=%d actual=%d delta=%d", info.RequestId, info.UserId, s.funding.Source(), s.preConsumedQuota, actualQuota, delta))
		if model.LOG_DB != nil {
			model.RecordLogWithAdminInfo(info.UserId, info.ActorUserId, model.LogTypeSystem, "预付费结算待核对", map[string]any{
				"prepaid_settlement_pending": true,
				"request_id":                 info.RequestId,
				"funding_source":             s.funding.Source(),
				"subscription_id":            info.SubscriptionId,
				"token_id":                   info.TokenId,
				"reserved":                   s.preConsumedQuota,
				"actual":                     actualQuota,
				"delta":                      delta,
			})
		}
		return err
	}
	s.fundingSettled = true
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled = true
	return nil
}

// Refund 退还所有预扣费，幂等安全，异步执行。
func (s *BillingSession) Refund(c *gin.Context) {
	s.refund(c, false)
}

// RefundAndChargeViolationFee releases this request's hold before attempting
// a conditional fee debit. Ordinary errors still refund in the background.
func RefundAndChargeViolationFee(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) {
	if session, ok := info.Billing.(*BillingSession); ok && shouldChargeViolationFee(apiErr) {
		if !session.refund(c, true) {
			common.SysError(fmt.Sprintf("violation fee pending refund reconciliation request=%s user=%d", info.RequestId, info.UserId))
			return
		}
	} else if info.Billing != nil {
		info.Billing.Refund(c)
	}
	ChargeViolationFeeIfNeeded(c, info, apiErr)
}

// A synchronous caller may debit only after a successful refund or if the
// request had no hold. Never retry a prior, possibly in-flight refund.
func (s *BillingSession) refund(c *gin.Context, synchronous bool) bool {
	s.mu.Lock()
	if !s.needsRefundLocked() {
		available := !s.refunded && !s.settlementStarted
		s.mu.Unlock()
		return available
	}
	s.refunded = true
	s.mu.Unlock()

	logger.LogInfo(c, fmt.Sprintf("用户 %d 请求失败, 返还预扣费（token_quota=%s, funding=%s）",
		s.relayInfo.UserId,
		logger.FormatQuota(s.tokenConsumed),
		s.funding.Source(),
	))

	funding := s.funding
	// Funding uses the database directly, independent of client cancellation.
	refund := func() bool {
		if err := funding.Refund(); err != nil {
			common.SysError("error refunding billing source: " + err.Error())
			return false
		}
		return true
	}
	if synchronous {
		return refund()
	}
	goBackgroundWork(func() { refund() })
	return false
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.fundingSettled {
		// fundingSettled 时资金来源已提交结算，不能再退预扣费
		return false
	}
	// 已知实际用量但结算尚未成功时，保留原预扣供核对。
	if s.settlementStarted {
		return false
	}
	if s.tokenConsumed > 0 {
		return true
	}
	// 组织会话可能整笔都是组织额度（无限额令牌下 tokenConsumed 恒为 0），
	// 只要还预扣过就有一笔账挂在组织上等着退。
	if _, ok := s.funding.(*OrganizationFunding); ok && s.preConsumedQuota > 0 {
		return true
	}
	// 订阅可能在 tokenConsumed=0 时仍预扣了额度
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.preConsumed > 0 {
		return true
	}
	return false
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

func (s *BillingSession) Reserve(targetQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.settled || s.refunded || s.settlementStarted || targetQuota > common.MaxQuota || targetQuota < 0 {
		return errors.New("invalid reservation")
	}

	delta := targetQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}

	// 组织计费的资金与令牌在同一个事务里，由账本会话就地加码。
	if org, ok := s.funding.(*OrganizationFunding); ok {
		if err := org.ReserveMoreWithToken(delta); err != nil {
			return organizationBillingAPIError(err)
		}
		s.preConsumedQuota += delta
		s.tokenConsumed = org.tokenConsumed
		s.extraReserved += delta
		s.syncRelayInfo()
		return nil
	}

	if err := s.funding.Settle(delta); err != nil {
		return prepaidBillingError(err)
	}
	switch f := s.funding.(type) {
	case *WalletFunding:
		f.consumed += delta
	case *SubscriptionFunding:
		f.extraReserved += int64(delta)
	}
	s.preConsumedQuota += delta
	s.tokenConsumed += delta
	s.extraReserved += delta
	s.syncRelayInfo()
	return nil
}

// ---------------------------------------------------------------------------
// PreConsume reserves the full amount even for high-balance accounts.
func (s *BillingSession) preConsume(quota int) *types.NewAPIError {
	if quota < 0 || quota > common.MaxQuota {
		return prepaidBillingError(ErrInsufficientWalletQuota)
	}
	if err := s.funding.PreConsume(quota); err != nil {
		if _, ok := s.funding.(*OrganizationFunding); ok {
			return organizationBillingAPIError(err)
		}
		return prepaidBillingError(err)
	}
	s.preConsumedQuota = quota
	s.tokenConsumed = quota
	if org, ok := s.funding.(*OrganizationFunding); ok {
		s.tokenConsumed = org.tokenConsumed
	}
	s.syncRelayInfo()
	return nil
}

func prepaidBillingError(err error) *types.NewAPIError {
	if errors.Is(err, ErrInsufficientTokenQuota) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if errors.Is(err, ErrInsufficientWalletQuota) || strings.Contains(err.Error(), "no active subscription") || strings.Contains(err.Error(), "subscription quota insufficient") {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
}

func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed + int64(s.extraReserved)
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
	if org, ok := s.funding.(*OrganizationFunding); ok {
		syncOrganizationBillingSessionToRelayInfo(info, org.session)
	}
}

// organizationBillingAPIError 把组织账本抛出的内部错误映射成对外的 API 错误。
//
// 账本里的错误是哨兵错误加可读文案的混合体：哨兵用来区分同键不同额的幂等冲突，
// 文案用来区分额度不足/令牌不足/组织被停用这三种业务拒绝。
// 三种拒绝都必须带上 NoRecordErrorLog——它们是被判定过的业务结果，
// 不是系统故障，不该被记进错误日志污染告警。
func organizationBillingAPIError(err error) *types.NewAPIError {
	if errors.Is(err, errOrganizationBillingSessionConflict) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeOrganizationBillingSessionConflict, http.StatusConflict, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	errMsg := err.Error()
	if strings.Contains(errMsg, "organization member quota is not enough") {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientOrganizationMemberQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if strings.Contains(errMsg, "organization quota is not enough") {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientOrganizationQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if strings.Contains(errMsg, "token quota is not enough") {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if strings.Contains(errMsg, "organization is not active") {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeOrganizationDisabled, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	if preConsumedQuota < 0 || preConsumedQuota > common.MaxQuota {
		return nil, prepaidBillingError(ErrInsufficientWalletQuota)
	}
	// 组织请求没有「计费偏好」可谈：钱只能从组织账户出，
	// 调用者的个人钱包与订阅一律不参与，所以直接短路掉下面整段回退逻辑。
	if IsOrganizationBilling(relayInfo) {
		session := &BillingSession{
			relayInfo: relayInfo,
			funding:   &OrganizationFunding{relayInfo: relayInfo},
		}
		if apiErr := session.preConsume(preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	// 钱包路径需要先检查用户额度
	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		userQuota, err := model.GetUserQuota(relayInfo.UserId, true)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if userQuota <= 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("用户额度不足, 剩余额度: %s", logger.FormatQuota(userQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if userQuota < preConsumedQuota {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("预扣费额度失败, 用户剩余额度: %s, 需要预扣费额度: %s", logger.FormatQuota(userQuota), logger.FormatQuota(preConsumedQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		relayInfo.UserQuota = userQuota

		session := &BillingSession{
			relayInfo: relayInfo,
			funding:   &WalletFunding{userId: relayInfo.UserId, token: personalTokenForBilling(relayInfo)},
		}
		if apiErr := session.preConsume(preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		subConsume := int64(preConsumedQuota)
		if subConsume <= 0 {
			subConsume = 1
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			funding: &SubscriptionFunding{
				requestId: relayInfo.RequestId,
				userId:    relayInfo.UserId,
				token:     personalTokenForBilling(relayInfo),
				amount:    subConsume,
			},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证 SubscriptionFunding.amount、
		// preConsume 参数和 FinalPreConsumedQuota 三者一致，避免订阅多扣费。
		if apiErr := session.preConsume(int(subConsume)); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, err := tryWallet()
		if err != nil {
			if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return trySubscription()
			}
			return nil, err
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			return tryWallet()
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				// 仅当用户的活跃订阅允许钱包回退时才回退到钱包，否则返回订阅额度不足错误
				allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflow(relayInfo.UserId)
				if overflowErr != nil {
					return nil, types.NewError(overflowErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
				}
				if allowOverflow {
					return tryWallet()
				}
				return nil, apiErr
			}
			return nil, apiErr
		}
		return session, nil
	}
}
