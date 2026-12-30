package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// An interrupted submit must be recoverable at the accepted submit price,
// including fixed-price jobs and plugins that immediately return SUCCESS.
func taskSubmissionSettlement(task *model.Task) *model.TaskPendingSettlement {
	exact, ok := taskBillingStoredExact(task)
	charge := TaskQuotaCharge{Quota: task.Quota, Exact: exact, ExactUnavailable: !ok}
	snapshot := &model.TaskPendingSettlement{Plan: newTaskSettlementPlan(charge, "组织任务按提交额度结算", nil)}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
		snapshot.UsageFacts = bc.TieredSnapshot.UsageFacts
		snapshot.Plan.MatchedTier = bc.TieredSnapshot.EstimatedTier
	}
	return snapshot
}

// ErrTaskSessionInUse prevents a duplicate submission from refunding the
// session owned by an earlier durable task.
var ErrTaskSessionInUse = errors.New("organization billing session already used")

// InsertSubmittedTask transfers ownership of the precharge to the task while
// holding the same session lock as expiry repair. The channel baseline must
// be durable before a poller can apply a difference to it.
func InsertSubmittedTask(ctx context.Context, task *model.Task) error {
	model.NormalizeTaskBillingScope(task)
	if task.OrganizationBillingSessionId == 0 {
		// Personal precharges bypass the batch. Publish the matching usage
		// in the same commit as the refundable task, even on another node.
		if err := ctx.Err(); err != nil {
			return err
		}
		// Statements honor request cancellation up to the commit decision.
		// After that point database/sql must not race COMMIT with an
		// automatic rollback on disconnect.
		committing := false
		err := model.DB.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
			tx = tx.WithContext(ctx)
			if err := tx.Create(task).Error; err != nil {
				return err
			}
			if task.BillingAccountType != model.AccountContextTypeOrganization {
				if err := recordSubmittedUserUsageTx(tx, task.UserId, task.Quota, false); err != nil {
					return err
				}
			}
			if err := recordSubmittedChannelUsageTx(tx, task.ChannelId, task.Quota); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			committing = true
			return nil
		})
		if err != nil && committing && task.BillingAccountType != model.AccountContextTypeOrganization {
			return fmt.Errorf("%w: insert task %s: %w", errTaskQuotaCommitUnknown, task.TaskID, err)
		}
		return err
	}
	var inserted model.Task
	err := runOrganizationBillingTransaction(func(tx *gorm.DB) error {
		var session model.OrganizationBillingSession
		if err := model.LockForUpdate(tx).Where("id = ? AND idempotency_key = ?",
			task.OrganizationBillingSessionId, task.OrganizationBillingSessionKey).First(&session).Error; err != nil {
			return err
		}
		switch session.Status {
		case model.OrganizationBillingSessionStatusRefunded:
			return errOrganizationSessionRefunded
		case model.OrganizationBillingSessionStatusSettled:
			return ErrTaskSessionInUse
		}
		var existing model.Task
		found := model.LockForUpdate(tx).Select("id").
			Where("organization_billing_session_id = ? AND organization_billing_session_key = ?", session.Id, session.IdempotencyKey).
			Limit(1).Find(&existing)
		if found.Error != nil {
			return found.Error
		}
		if found.RowsAffected != 0 {
			return ErrTaskSessionInUse
		}
		if task.Quota > session.PreConsumedQuota {
			return errors.New("task cost exceeds reserved organization quota")
		}
		inserted = *task
		switch inserted.Status {
		case model.TaskStatusSuccess:
			inserted.PrivateData.PendingSettlement = taskSubmissionSettlement(task)
			inserted.SettlementPending = true
		case model.TaskStatusFailure:
			// The plugin reported failure without billable usage. A submit
			// price adjustment cannot replace the outstanding precharge.
			inserted.Quota = session.PreConsumedQuota
			if inserted.Quota > 0 {
				inserted.PrivateData.PendingSettlement = &model.TaskPendingSettlement{Plan: &model.TaskPendingSettlementPlan{}}
				inserted.SettlementPending = true
			}
		}
		postChannelQuota := inserted.ChannelId > 0 && inserted.Quota > 0
		if postChannelQuota {
			bc := model.TaskBillingContext{}
			if inserted.PrivateData.BillingContext != nil {
				bc = *inserted.PrivateData.BillingContext
			}
			bc.ChannelQuotaRecorded = true
			inserted.PrivateData.BillingContext = &bc
		}
		if err := tx.WithContext(ctx).Create(&inserted).Error; err != nil {
			return err
		}
		if postChannelQuota {
			return recordSubmittedChannelUsageTx(tx, inserted.ChannelId, inserted.Quota)
		}
		return nil
	})
	if err == nil {
		*task = inserted
	}
	return err
}

// recordSubmittedUserUsageTx posts the baseline that failure refunds reverse.
// Only personal Midjourney charges the wallet at insertion time.
func recordSubmittedUserUsageTx(tx *gorm.DB, userID, quota int, chargeWallet bool) error {
	if quota < 0 {
		return errors.New("negative submission quota")
	}
	updates := map[string]any{
		"used_quota":    gorm.Expr("used_quota + ?", quota),
		"request_count": gorm.Expr("request_count + 1"),
	}
	if chargeWallet {
		updates["quota"] = gorm.Expr("quota - ?", quota)
	}
	result := tx.Model(&model.User{}).Where("id = ?", userID).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func recordSubmittedChannelUsageTx(tx *gorm.DB, channelID, quota int) error {
	if channelID <= 0 || quota == 0 {
		return nil
	}
	result := tx.Model(&model.Channel{}).Where("id = ?", channelID).Update("used_quota", gorm.Expr("used_quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// SettleSubmittedTask preserves the submit barrier. An immediate SUCCESS
// keeps its plan on failure and uses normal lease fencing on success.
func SettleSubmittedTask(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) error {
	if task.Status == model.TaskStatusFailure && task.SettlementPending {
		if !recoverPendingTaskSettlement(c, task) {
			return errors.New("immediate task failure pending refund")
		}
		return nil
	}
	if err := SettleBilling(c, info, task.Quota); err != nil {
		return err
	}
	if task.SettlementPending {
		settleTaskFromSnapshot(c, task)
	}
	return nil
}

// LogTaskConsumption 记录任务消费日志（仅记录，不涉及实际扣费）。
// 实际扣费已由 BillingSession（PreConsumeBilling + SettleBilling）完成。
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) {
	if task.OrganizationBillingSessionId > 0 && task.Status == model.TaskStatusFailure {
		return
	}
	tokenName := c.GetString("token_name")
	logContent := fmt.Sprintf("操作 %s", info.Action)
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = fmt.Sprintf("%s，按次计费", logContent)
	} else {
		var contents []string
		if otherRatios := info.PriceData.OtherRatios(); len(otherRatios) > 0 {
			for key, ra := range otherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
		}
		if snap := info.TieredBillingSnapshot; snap != nil {
			for key, value := range snap.UsageFacts {
				contents = append(contents, fmt.Sprintf("%s: %v", key, value))
			}
		}
		if len(contents) > 0 {
			logContent = fmt.Sprintf("%s, 计算参数：%s", logContent, strings.Join(contents, ", "))
		}
	}
	other := make(map[string]interface{})
	other["is_task"] = true
	other["request_path"] = c.Request.URL.Path
	other["model_price"] = info.PriceData.ModelPrice
	if info.PriceData.ModelRatio > 0 {
		other["model_ratio"] = info.PriceData.ModelRatio
	}
	other["group_ratio"] = info.PriceData.GroupRatioInfo.GroupRatio
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = info.PriceData.GroupRatioInfo.GroupSpecialRatio
	}
	if info.PriceData.GroupRatioInfo.HasUserModelDiscount {
		other["user_model_discount"] = info.PriceData.GroupRatioInfo.UserModelDiscount
	}
	if info.QuotaClamp == nil && !info.PriceData.ExactQuota.IsNegative() &&
		(!info.PriceData.ExactQuota.IsZero() || info.PriceData.Quota == 0) {
		AttachBillingExact(other, info.PriceData.ExactQuota)
	}
	if info.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = info.UpstreamModelName
	}
	if snap := info.TieredBillingSnapshot; snap != nil {
		other["billing_mode"] = "tiered_expr"
		other["expr_b64"] = base64.StdEncoding.EncodeToString([]byte(snap.ExprString))
		other["matched_tier"] = snap.EstimatedTier
		if len(snap.UsageFacts) > 0 {
			other["usage_facts"] = snap.UsageFacts
		}
	}
	appendTaskLogInfo(task, other)
	attachQuotaSaturation(c, info, other)
	model.RecordConsumeLog(c, info.UserId, RelayConsumeLogParams(info, model.RecordConsumeLogParams{
		ChannelId:   info.ChannelId,
		ModelName:   info.OriginModelName,
		TokenName:   tokenName,
		Quota:       info.PriceData.Quota,
		Content:     logContent,
		TokenId:     info.TokenId,
		Group:       info.UsingGroup,
		Other:       other,
		UsageSource: model.LogUsageSourceTask,
	}))
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("获取令牌 key 失败 (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

// taskAdjustFunding 调整任务的资金来源（钱包或订阅），delta > 0 表示扣费，delta < 0 表示退还。
func taskAdjustFunding(task *model.Task, delta int) error {
	if taskIsSubscription(task) {
		return model.PostConsumeUserSubscriptionDelta(task.PrivateData.SubscriptionId, int64(delta))
	}
	if delta > 0 {
		return model.DecreaseUserQuota(task.UserId, delta, false)
	}
	return model.IncreaseUserQuota(task.UserId, -delta, false)
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int) {
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		return
	}
	var err error
	if delta > 0 {
		err = model.DecreaseTokenQuota(task.PrivateData.TokenId, tokenKey, delta)
	} else {
		err = model.IncreaseTokenQuota(task.PrivateData.TokenId, tokenKey, -delta)
	}
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
	}
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) map[string]interface{} {
	other := make(map[string]interface{})
	if taskBillingRuleVersion(task) == common.BillingRuleVersionLegacy {
		other[common.BillingQuotaRuleVersionKey] = common.BillingRuleVersionLegacy
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		other["model_price"] = bc.ModelPrice
		if bc.ModelRatio > 0 {
			other["model_ratio"] = bc.ModelRatio
		}
		other["group_ratio"] = bc.GroupRatio
		// 与消费日志（LogTaskConsumption）同型：只写真实折扣；旧任务的缺省 0 与
		// 被写坏的越界值一律不落日志（它们也不参与重算）。
		if bc.UserModelDiscount > 0 && bc.UserModelDiscount < 1 {
			other["user_model_discount"] = bc.UserModelDiscount
		}
		if priceData := taskBillingContextPriceData(bc); priceData != nil {
			for k, v := range priceData.OtherRatios() {
				other[k] = v
			}
		}
		if snap := bc.TieredSnapshot; snap != nil {
			other["billing_mode"] = "tiered_expr"
			other["expr_b64"] = base64.StdEncoding.EncodeToString([]byte(snap.ExprString))
			other["matched_tier"] = snap.EstimatedTier
			if len(snap.UsageFacts) > 0 {
				other["usage_facts"] = snap.UsageFacts
			}
		}
	}
	props := task.Properties
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = props.UpstreamModelName
	}
	appendTaskLogInfo(task, other)
	return other
}

func appendTaskLogInfo(task *model.Task, other map[string]interface{}) {
	if task == nil || other == nil {
		return
	}
	if task.TaskID != "" {
		other["task_id"] = task.TaskID
	}
	if task.PrivateData.Execution != nil {
		AppendTaskPluginAuditInfo(other, task.PrivateData.Execution.TaskPlugin)
	}
	if task.PrivateData.UpstreamTaskID == "" && task.PrivateData.NodeName == "" {
		return
	}
	rootInfo, ok := other["root_info"].(map[string]interface{})
	if !ok || rootInfo == nil {
		rootInfo = map[string]interface{}{}
		other["root_info"] = rootInfo
	}
	if task.PrivateData.UpstreamTaskID != "" {
		rootInfo["upstream_task_id"] = task.PrivateData.UpstreamTaskID
	}
	if task.PrivateData.NodeName != "" {
		rootInfo["node_name"] = task.PrivateData.NodeName
	}
}

func taskBillingContextPriceData(bc *model.TaskBillingContext) *types.PriceData {
	if bc == nil || len(bc.OtherRatios) == 0 {
		return nil
	}
	priceData := &types.PriceData{}
	if !priceData.ReplaceOtherRatios(bc.OtherRatios) {
		return nil
	}
	return priceData
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，退还资金与令牌额度，并回减用户和渠道用量。
// 清理持久化 quota 与退款副作用在同一个数据库事务里提交：崩溃时整体回滚，
// 重试/并发拿到旧 quota 的 task 会因持久化 quota=0 跳过，不会重复退款。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) bool {
	quota := task.Quota
	if task.Status == model.TaskStatusSuccess {
		return false
	}
	if quota == 0 {
		return true
	}
	if err := task.EnsureRefundRetryMarker(); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("设置任务退款重试标记失败 task %s: %s", task.TaskID, err.Error()))
		return false
	}
	relayInfo := TaskBillingRelayInfo(task)

	if IsOrganizationBilling(relayInfo) {
		if task.OrganizationBillingSessionId > 0 {
			channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, task.ChannelId)
			if err != nil {
				logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
				return false
			}
			channelDeltasApplied := false
			err = (&OrganizationFunding{relayInfo: relayInfo}).RefundWithTokenAndThen(func(tx *gorm.DB, alreadyRefunded bool) error {
				channelDeltasApplied = false
				claimed, err := task.ClaimRefundQuotaTx(tx, quota)
				if err != nil {
					return err
				}
				if !claimed && !alreadyRefunded {
					return fmt.Errorf("task %s quota already cleared without organization refund", task.TaskID)
				}
				if claimed {
					if err := channelDeltas.ApplyTx(tx); err != nil {
						return err
					}
					channelDeltasApplied = true
					if task.ChannelId > 0 {
						if err := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error; err != nil {
							return err
						}
					}
				}
				return nil
			})
			if err != nil {
				model.RestoreRefundBatchDeltas(channelDeltas)
				logger.LogWarn(ctx, fmt.Sprintf("退还组织账本失败 task %s: %s", task.TaskID, err.Error()))
				return false
			}
			if !channelDeltasApplied {
				model.RestoreRefundBatchDeltas(channelDeltas)
			}
			task.Quota = 0
			if bc := task.PrivateData.BillingContext; bc != nil {
				bc.ExactQuota = ""
			}
			return true
		}

		channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, task.ChannelId)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
			return false
		}
		var claimed bool
		err = runOrganizationBillingTransaction(func(tx *gorm.DB) error {
			var err error
			claimed, err = task.ClaimRefundQuotaTx(tx, quota)
			if err != nil || !claimed {
				return err
			}
			if err := channelDeltas.ApplyTx(tx); err != nil {
				return err
			}
			if err := consumeOrganizationAndTokenQuotaTx(tx, relayInfo, -quota, false, &task.TokenUnlimited); err != nil {
				return err
			}
			if task.ChannelId > 0 {
				return tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error
			}
			return nil
		})
		if err != nil {
			model.RestoreRefundBatchDeltas(channelDeltas)
			logger.LogWarn(ctx, fmt.Sprintf("退还组织账本失败 task %s: %s", task.TaskID, err.Error()))
			return false
		}
		if !claimed {
			model.RestoreRefundBatchDeltas(channelDeltas)
		}
		if claimed {
			invalidateOrganizationTokenCaches(relayInfo.TokenKey)
		}
		task.Quota = 0
		if bc := task.PrivateData.BillingContext; bc != nil {
			bc.ExactQuota = ""
		}
		return true
	}

	isSubscription := taskIsSubscription(task)
	tokenId := task.PrivateData.TokenId
	tokenRelayInfo := *relayInfo
	tokenRelayInfo.TokenId = tokenId
	tokenRelayInfo.TokenKey = task.TokenKey
	tokenRelayInfo.TokenUnlimited = task.TokenUnlimited

	// Take this refund's own pending batch deltas so they are persisted
	// together with the refund instead of depending on an unrelated global
	// batch flush (which could strand the refund on another entry's failure).
	batchDeltas, err := model.TakeRefundBatchDeltas(ctx, task.UserId, tokenId, task.ChannelId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
		return false
	}

	var claimed bool
	tokenUpdated := false
	err = runOrganizationBillingTransaction(func(tx *gorm.DB) error {
		var err error
		claimed, err = task.ClaimRefundQuotaTx(tx, quota)
		if err != nil || !claimed {
			return err
		}
		if err := batchDeltas.ApplyTx(tx); err != nil {
			return err
		}
		if isSubscription {
			var sub model.UserSubscription
			if err := model.LockForUpdate(tx).Where("id = ?", task.PrivateData.SubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			newUsed := sub.AmountUsed - int64(quota)
			if newUsed < 0 {
				newUsed = 0
			}
			sub.AmountUsed = newUsed
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
		} else {
			if err := model.IncreaseUserQuotaForRefundTx(tx, task.UserId, quota); err != nil {
				return err
			}
		}
		if tokenId > 0 {
			if _, err := increaseTokenQuotaForAsyncRefundWithSnapshotTx(tx, &tokenRelayInfo, quota, task.TokenUnlimited); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					logger.LogWarn(ctx, fmt.Sprintf("任务 %s 的令牌已不存在，跳过令牌额度退还", task.TaskID))
				} else {
					return err
				}
			} else {
				tokenUpdated = true
			}
		}
		if err := tx.Model(&model.User{}).Where("id = ?", task.UserId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error; err != nil {
			return err
		}
		if task.ChannelId > 0 {
			if err := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		model.RestoreRefundBatchDeltas(batchDeltas)
		logger.LogWarn(ctx, fmt.Sprintf("退还资金来源失败 task %s: %s", task.TaskID, err.Error()))
		return false
	}
	if !claimed {
		model.RestoreRefundBatchDeltas(batchDeltas)
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s quota 已清理，跳过重复退款", task.TaskID))
		task.Quota = 0
		if bc := task.PrivateData.BillingContext; bc != nil {
			bc.ExactQuota = ""
		}
		return true
	}

	if tokenUpdated {
		invalidateOrganizationTokenCaches(tokenRelayInfo.TokenKey)
	}
	if !isSubscription {
		model.SyncUserQuotaCacheForRefund(task.UserId, quota)
	}
	recordTaskRefundLog(ctx, task, reason, quota)

	task.Quota = 0
	if bc := task.PrivateData.BillingContext; bc != nil {
		bc.ExactQuota = ""
	}
	return true
}

const asyncRefundRetryBatchSize = 100

type asyncRefundRetrySummary struct {
	SettlementsAttempted int `json:"settlements_attempted"`
	SettlementsResolved  int `json:"settlements_resolved"`
	TasksAttempted       int `json:"tasks_attempted"`
	TasksRefunded        int `json:"tasks_refunded"`
	MidjourneysAttempted int `json:"midjourneys_attempted"`
	MidjourneysRefunded  int `json:"midjourneys_refunded"`
	Failed               int `json:"failed"`
}

// asyncRefundRetryHandler recovers pending terminal settlements before it
// processes authorized failure refunds, including Midjourney refunds.
type asyncRefundRetryHandler struct{}

func (asyncRefundRetryHandler) Type() string { return "async_refund_retry" }

func (asyncRefundRetryHandler) Enabled() bool { return model.HasPendingAsyncRefundRetries() }

func (asyncRefundRetryHandler) Interval() time.Duration { return 15 * time.Second }

func (asyncRefundRetryHandler) NewPayload() any { return nil }

func (asyncRefundRetryHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	summary, err := retryPendingAsyncRefunds(ctx)
	status := model.SystemTaskStatusSucceeded
	errMsg := ""
	if err != nil {
		status = model.SystemTaskStatusFailed
		errMsg = err.Error()
	}
	if summary.Failed > 0 {
		status = model.SystemTaskStatusFailed
		if errMsg != "" {
			errMsg += "; "
		}
		errMsg += fmt.Sprintf("%d async settlement(s) or refund(s) failed; will retry", summary.Failed)
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, status, summary, errMsg); finishErr != nil {
		logger.LogWarn(ctx, fmt.Sprintf("async refund retry system task %s failed to finish: %s", task.TaskID, finishErr.Error()))
	}
}

func retryPendingAsyncRefunds(ctx context.Context) (asyncRefundRetrySummary, error) {
	summary := asyncRefundRetrySummary{}
	if ctx == nil {
		ctx = context.Background()
	}
	settlementStaleBefore := common.GetTimestamp() - model.TaskSettlementClaimLeaseSeconds
	var settlementCursor int64
	for {
		tasks, err := model.GetTasksPendingSettlement(settlementCursor, asyncRefundRetryBatchSize, settlementStaleBefore)
		if err != nil {
			return summary, fmt.Errorf("query pending task settlements: %w", err)
		}
		if len(tasks) == 0 {
			break
		}
		for _, task := range tasks {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			settlementCursor = task.ID
			summary.SettlementsAttempted++
			if recoverPendingTaskSettlement(ctx, task) {
				summary.SettlementsResolved++
			} else {
				summary.Failed++
			}
		}
		if len(tasks) < asyncRefundRetryBatchSize {
			break
		}
	}
	var taskCursor int64
	for {
		tasks, err := model.GetFailedTasksPendingRefund(taskCursor, asyncRefundRetryBatchSize)
		if err != nil {
			return summary, fmt.Errorf("query pending task refunds: %w", err)
		}
		if len(tasks) == 0 {
			break
		}
		for _, task := range tasks {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			taskCursor = task.ID
			summary.TasksAttempted++
			if RefundTaskQuota(ctx, task, "refund retry") {
				summary.TasksRefunded++
			} else {
				summary.Failed++
			}
		}
		if len(tasks) < asyncRefundRetryBatchSize {
			break
		}
	}
	var midjourneyCursor int
	for {
		tasks, err := model.GetFailedMidjourneysPendingRefund(midjourneyCursor, asyncRefundRetryBatchSize)
		if err != nil {
			return summary, fmt.Errorf("query pending midjourney refunds: %w", err)
		}
		if len(tasks) == 0 {
			break
		}
		for _, task := range tasks {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			midjourneyCursor = task.Id
			summary.MidjourneysAttempted++
			if RefundMidjourneyQuota(ctx, task, "refund retry") {
				summary.MidjourneysRefunded++
			} else {
				summary.Failed++
			}
		}
		if len(tasks) < asyncRefundRetryBatchSize {
			break
		}
	}
	return summary, nil
}

// recoverPendingTaskSettlement replays settlement from the persisted snapshot
// when the poller did not finish it. If settlement does not retain usage, the
// failure is authorized for refund in the same pass.
func recoverPendingTaskSettlement(ctx context.Context, task *model.Task) bool {
	if task == nil {
		return true
	}
	handled, resolved := settleTaskFromSnapshotResult(ctx, task)
	if !handled {
		if task.Status == model.TaskStatusFailure && task.Quota != 0 {
			return RefundTaskQuota(ctx, task, task.FailReason)
		}
		return true
	}
	return resolved
}

func init() {
	RegisterSystemTaskHandler(asyncRefundRetryHandler{})
}

// recordTaskRefundLog 记录一条异步任务退款日志。
func recordTaskRefundLog(ctx context.Context, task *model.Task, reason string, quota int) {
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	other["reason"] = reason
	if exact, ok := taskBillingPrechargeExact(task); ok {
		AttachBillingExact(other, exact)
	} else {
		logger.LogWarn(ctx, fmt.Sprintf("任务 %s 无法重建精确退款额度，退款日志省略 exact_quota", task.TaskID))
	}
	params := model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     quota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
	}
	// 退款日志必须继承任务的作用域：组织任务的退款在个人的日志列表里
	// 会显示成一条来路不明的进账。
	applyTaskBillingScope(&params, task)
	model.RecordTaskBillingLog(params)
}

// applyTaskBillingScope 把任务在提交阶段落库的作用域与账单归属补进日志参数。
//
// 结算和退款都发生在轮询阶段，那时请求上下文已经没了，只有任务记录能说明
// 这笔钱原本记在谁头上。漏掉这一步，日志会以空作用域落库、被当成个人记录。
func applyTaskBillingScope(params *model.RecordTaskBillingLogParams, task *model.Task) {
	model.NormalizeTaskBillingScope(task)
	params.ScopeType = task.ScopeType
	params.ScopeId = task.ScopeId
	params.BillingAccountType = task.BillingAccountType
	params.BillingAccountId = task.BillingAccountId
	params.OrganizationId = task.OrganizationId
	params.ResponsibleUserId = task.ResponsibleUserId
}

// applyMidjourneyBillingScope 与 applyTaskBillingScope 同理，作用在 Midjourney 任务上。
func applyMidjourneyBillingScope(params *model.RecordTaskBillingLogParams, task *model.Midjourney) {
	if task == nil {
		return
	}
	model.NormalizeMidjourneyBillingScope(task)
	params.ScopeType = task.ScopeType
	params.ScopeId = task.ScopeId
	params.BillingAccountType = task.BillingAccountType
	params.BillingAccountId = task.BillingAccountId
	params.OrganizationId = task.OrganizationId
	params.ResponsibleUserId = task.ResponsibleUserId
}

// A refunded session is final. Report the net charge of zero without
// issuing another refund or silently charging a completed request again.
func reconcileRefundedOrganizationTask(task *model.Task) {
	bc := model.TaskBillingContext{}
	if task.PrivateData.BillingContext != nil {
		bc = *task.PrivateData.BillingContext
	}
	bc.OrganizationSessionRefunded = true
	bc.ChannelQuotaRecorded = false
	bc.ExactQuota = ""
	bc.ExactQuotaUnavailable = true
	task.PrivateData.BillingContext = &bc
	task.Quota = 0
}

// Call only after winning the terminal or settlement CAS, using the original
// task. The enclosing transaction rolls back the CAS if the reversal fails.
func reverseRefundedTaskChannelTx(tx *gorm.DB, task *model.Task) error {
	bc := task.PrivateData.BillingContext
	if bc == nil || !bc.ChannelQuotaRecorded || task.Quota <= 0 || task.ChannelId <= 0 {
		return nil
	}
	result := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).
		Update("used_quota", gorm.Expr("used_quota - ?", task.Quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("refunded task billing channel not found")
	}
	return nil
}

func applyTaskSettlementExactQuota(task *model.Task, charge TaskQuotaCharge, exactUsable bool) {
	bc := task.PrivateData.BillingContext
	if bc == nil {
		return
	}
	switch {
	case bc.ExactQuotaUnavailable:
		// 提交时精确基线不可用：保持标记与空精确值，避免写入无法与
		// 提交日志对账的精确值，也避免退款日志复用陈旧基线。
	case exactUsable:
		bc.ExactQuota = common.FormatExactQuotaState(charge.Exact)
	default:
		// 结算精确值不可用（钳制/缺失）：旧的 ExactQuota 已与新 quota
		// 不匹配，清空并标记不可用。
		bc.ExactQuota = ""
		bc.ExactQuotaUnavailable = true
	}
}

// RecalculateTaskQuota 通用的异步差额结算。
// charge.Quota 是任务完成后的实际应扣整数额度，与预扣额度 (task.Quota) 做差额结算；
// charge.Exact 是对应的取整前精确额度，写入任务快照与差额日志的 exact_quota。
// reason 用于日志记录（例如 "token重算" 或 "adaptor调整"）。
// clamps 可选：若计算 actualQuota 时发生额度饱和，将其记入日志 admin_info（仅管理员可见）。
// 返回 (settled, retryable)：失败且 DB 事务已回滚时为 (false, true)，调用方释放结算 lease 后可重放。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, charge TaskQuotaCharge, reason string, clamps ...*common.QuotaClamp) (bool, bool) {
	actualQuota := charge.Quota
	if actualQuota < 0 {
		return false, true
	}
	exactUsable := taskQuotaChargeExactUsable(charge, clamps)
	relayInfo := TaskBillingRelayInfo(task)
	preConsumedQuota := task.Quota
	// Keep the precharge and lease immutable across rollbacks, including
	// SQLite's internal transaction retries. Publish the new state after commit.
	final := *task
	final.Quota = actualQuota
	final.RefundPending = false
	final.SettlementPending = false
	final.SettlementClaimedAt = 0
	if bc := task.PrivateData.BillingContext; bc != nil {
		settledContext := *bc
		if pending := task.PrivateData.PendingSettlement; task.SettlementPending && task.Status == model.TaskStatusSuccess &&
			bc.TieredSnapshot != nil && pending != nil && pending.Plan != nil {
			tiered := *bc.TieredSnapshot
			tiered.UsageFacts = pending.UsageFacts
			tiered.EstimatedTier = pending.Plan.MatchedTier
			settledContext.TieredSnapshot = &tiered
		}
		final.PrivateData.BillingContext = &settledContext
		applyTaskSettlementExactQuota(&final, charge, exactUsable)
	}
	persistTaskTx := func(tx *gorm.DB) error {
		if task.SettlementPending {
			return final.UpdateQuotaAndPrivateDataWithClaimTx(tx, preConsumedQuota, task.SettlementClaimedAt)
		}
		return final.UpdateQuotaAndPrivateDataWithTx(tx)
	}

	// 组织账本会话：账本更新、channel 差异与任务 quota/标记落库在同一事务提交。
	if task.OrganizationBillingSessionId > 0 && IsOrganizationBilling(relayInfo) {
		channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, task.ChannelId)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		channelDeltasApplied := false
		delta := actualQuota - preConsumedQuota
		err = (&OrganizationFunding{relayInfo: relayInfo}).SettleWithTokenActualAndThen(actualQuota, func(tx *gorm.DB, replayed bool) error {
			channelDeltasApplied = false
			if err := task.VerifySettlementOwnershipTx(tx); err != nil {
				return err
			}
			if !replayed {
				if err := channelDeltas.ApplyTx(tx); err != nil {
					return err
				}
				channelDeltasApplied = true
				if task.ChannelId > 0 {
					if err := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).
						Update("used_quota", gorm.Expr("used_quota + ?", delta)).Error; err != nil {
						return err
					}
				}
			}
			return persistTaskTx(tx)
		})
		if err != nil {
			model.RestoreRefundBatchDeltas(channelDeltas)
			if task.Status == model.TaskStatusSuccess && task.SettlementPending &&
				(errors.Is(err, errOrganizationSettlementConflict) || errors.Is(err, errOrganizationSessionRefunded)) {
				// A legacy pending task may have been refunded before this
				// worker claimed it. Fence reconciliation on the same lease.
				final = *task
				if errors.Is(err, errOrganizationSessionRefunded) {
					reconcileRefundedOrganizationTask(&final)
					logger.LogError(ctx, fmt.Sprintf("成功任务 %s 的组织会话已退款，终止自动结算，请核对账目", task.TaskID))
				} else {
					logger.LogWarn(ctx, fmt.Sprintf("组织任务 %s 保留原账本结算: %s", task.TaskID, err))
				}
				final.SettlementPending = false
				final.SettlementClaimedAt = 0
				persistErr := runOrganizationBillingTransaction(func(tx *gorm.DB) error {
					if saveErr := persistTaskTx(tx); saveErr != nil {
						return saveErr
					}
					if errors.Is(err, errOrganizationSessionRefunded) {
						return reverseRefundedTaskChannelTx(tx, task)
					}
					return nil
				})
				if persistErr != nil {
					logger.LogError(ctx, fmt.Sprintf("组织任务 %s 回写结算状态失败: %s", task.TaskID, persistErr))
					return false, true
				}
				*task = final
				return true, false
			}
			logger.LogError(ctx, fmt.Sprintf("组织账本差额结算失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		if !channelDeltasApplied {
			model.RestoreRefundBatchDeltas(channelDeltas)
		}
		*task = final
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 组织账本结算：%s（%s）", task.TaskID, logger.LogQuota(actualQuota), reason))
		return true, false
	}

	quotaDelta := actualQuota - preConsumedQuota
	if quotaDelta == 0 {
		// Even a zero delta can change the exact amount or the matched tier.
		if task.SettlementPending || task.RefundPending || task.SettlementClaimedAt != 0 || final.PrivateData.BillingContext != nil {
			if err := persistTaskTx(model.DB); err != nil {
				logger.LogError(ctx, fmt.Sprintf("回写任务结算状态失败 task %s: %s", task.TaskID, err))
				return false, true
			}
		}
		*task = final
		return true, false
	}

	logger.LogInfo(ctx, fmt.Sprintf("任务 %s 差额结算：delta=%s（实际：%s，预扣：%s，%s）",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason,
	))

	preExact, preExactOK := taskBillingPrechargeExact(task)
	var logType int
	var logQuota int
	if quotaDelta > 0 {
		logType = model.LogTypeConsume
		logQuota = quotaDelta
	} else {
		logType = model.LogTypeRefund
		logQuota = -quotaDelta
	}
	other := taskBillingOther(&final)
	other["task_id"] = task.TaskID
	other["pre_consumed_quota"] = preConsumedQuota
	other["actual_quota"] = actualQuota
	if exactUsable && preExactOK {
		exactDelta := charge.Exact.Sub(preExact).Abs()
		AttachBillingExact(other, exactDelta)
	} else if exactUsable {
		logger.LogWarn(ctx, fmt.Sprintf("任务 %s 无法重建预扣精确额度，结算日志省略 exact_quota（%s）", task.TaskID, reason))
	} else {
		logger.LogWarn(ctx, fmt.Sprintf("任务 %s 精确额度不可用（钳制或缺失），结算日志省略 exact_quota（%s）", task.TaskID, reason))
	}
	for _, clamp := range clamps {
		attachQuotaSaturationToOther(other, clamp)
	}
	billingLogParams := model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   reason,
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
		NodeName:  task.PrivateData.NodeName,
	}
	applyTaskBillingScope(&billingLogParams, task)
	sameDatabase := model.LOG_DB == model.DB
	var committedLog *model.Log
	persistAdjustmentTx := func(tx *gorm.DB) error {
		if err := persistTaskTx(tx); err != nil {
			return err
		}
		if !sameDatabase {
			return nil
		}
		var err error
		committedLog, err = model.RecordTaskBillingLogTx(tx, billingLogParams)
		return err
	}

	if IsOrganizationBilling(relayInfo) {
		channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, task.ChannelId)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		err = runOrganizationBillingTransaction(func(tx *gorm.DB) error {
			if err := task.VerifySettlementOwnershipTx(tx); err != nil {
				return err
			}
			if err := channelDeltas.ApplyTx(tx); err != nil {
				return err
			}
			if err := consumeOrganizationAndTokenQuotaTx(tx, relayInfo, quotaDelta, false, nil); err != nil {
				return err
			}
			if task.ChannelId > 0 {
				if err := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).
					Update("used_quota", gorm.Expr("used_quota + ?", quotaDelta)).Error; err != nil {
					return err
				}
			}
			return persistAdjustmentTx(tx)
		})
		if err != nil {
			model.RestoreRefundBatchDeltas(channelDeltas)
			logger.LogError(ctx, fmt.Sprintf("组织差额结算失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		invalidateOrganizationTokenCaches(relayInfo.TokenKey)
	} else {
		tokenId := task.PrivateData.TokenId
		tokenRelayInfo := *relayInfo
		tokenRelayInfo.TokenId = tokenId
		tokenRelayInfo.TokenKey = task.TokenKey
		tokenRelayInfo.TokenUnlimited = task.TokenUnlimited
		isSubscription := taskIsSubscription(task)

		batchDeltas, err := model.TakeRefundBatchDeltas(ctx, task.UserId, tokenId, task.ChannelId)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		tokenUpdated := false
		err = runOrganizationBillingTransaction(func(tx *gorm.DB) error {
			if err := task.VerifySettlementOwnershipTx(tx); err != nil {
				return err
			}
			if err := batchDeltas.ApplyTx(tx); err != nil {
				return err
			}
			if isSubscription {
				var sub model.UserSubscription
				if err := model.LockForUpdate(tx).Where("id = ?", task.PrivateData.SubscriptionId).First(&sub).Error; err != nil {
					return err
				}
				newUsed := sub.AmountUsed + int64(quotaDelta)
				if newUsed < 0 {
					newUsed = 0
				}
				sub.AmountUsed = newUsed
				if err := tx.Save(&sub).Error; err != nil {
					return err
				}
			} else {
				if err := model.UpdateUserQuotaForSettlementTx(tx, task.UserId, -quotaDelta); err != nil {
					return err
				}
			}
			if tokenId > 0 {
				var token model.Token
				err := tx.Where("id = ?", tokenId).First(&token).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					logger.LogWarn(ctx, fmt.Sprintf("任务 %s 的令牌已不存在，跳过令牌额度调整", task.TaskID))
				} else if err != nil {
					return err
				} else {
					updates := map[string]interface{}{"accessed_time": common.GetTimestamp()}
					if quotaDelta > 0 {
						updates["remain_quota"] = gorm.Expr("remain_quota - ?", quotaDelta)
						updates["used_quota"] = gorm.Expr("used_quota + ?", quotaDelta)
					} else {
						refundQuota := -quotaDelta
						updates["remain_quota"] = gorm.Expr("remain_quota + ?", refundQuota)
						updates["used_quota"] = gorm.Expr("used_quota - ?", refundQuota)
					}
					if err := tx.Model(&model.Token{}).Where("id = ?", tokenId).Updates(updates).Error; err != nil {
						return err
					}
					tokenUpdated = true
					tokenRelayInfo.TokenKey = token.Key
				}
			}
			if err := tx.Model(&model.User{}).Where("id = ?", task.UserId).
				Update("used_quota", gorm.Expr("used_quota + ?", quotaDelta)).Error; err != nil {
				return err
			}
			if task.ChannelId > 0 {
				if err := tx.Model(&model.Channel{}).Where("id = ?", task.ChannelId).
					Update("used_quota", gorm.Expr("used_quota + ?", quotaDelta)).Error; err != nil {
					return err
				}
			}
			return persistAdjustmentTx(tx)
		})
		if err != nil {
			model.RestoreRefundBatchDeltas(batchDeltas)
			logger.LogError(ctx, fmt.Sprintf("差额结算回写 quota/private_data 失败 task %s: %s", task.TaskID, err.Error()))
			return false, true
		}
		if !isSubscription {
			model.SyncUserQuotaCacheForDelta(task.UserId, -quotaDelta)
		}
		if tokenUpdated {
			invalidateOrganizationTokenCaches(tokenRelayInfo.TokenKey)
		}
	}

	*task = final
	if sameDatabase {
		model.ExportTaskBillingLog(committedLog, billingLogParams.NodeName)
	} else {
		model.RecordTaskBillingLog(billingLogParams)
	}
	return true, false
}

func planTaskQuotaByTokens(task *model.Task, totalTokens int) (*model.TaskPendingSettlementPlan, error) {
	if totalTokens <= 0 {
		return &model.TaskPendingSettlementPlan{}, nil
	}

	modelName := taskModelName(task)

	// 获取模型价格和倍率
	modelRatio, hasRatioSetting, _ := ratio_setting.GetModelRatio(modelName)
	// 只有配置了倍率(非固定价格)时才按 token 重新计费
	if !hasRatioSetting || modelRatio <= 0 {
		return &model.TaskPendingSettlementPlan{}, nil
	}

	// 获取用户和组的倍率信息
	group := task.Group
	if group == "" && task.UserId > 0 {
		user, err := model.GetUserById(task.UserId, false)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			// A transient lookup failure must not turn a billable task into
			// a final decision to keep or refund its precharge.
			return nil, fmt.Errorf("load billing group for task %s: %w", task.TaskID, err)
		}
		if err == nil {
			group = user.Group
		}
	}
	if group == "" {
		return &model.TaskPendingSettlementPlan{}, nil
	}

	groupRatio := ratio_setting.GetGroupRatio(group)
	userGroupRatio, hasUserGroupRatio := ratio_setting.GetGroupGroupRatio(group, group)

	var finalGroupRatio float64
	if hasUserGroupRatio {
		finalGroupRatio = userGroupRatio
	} else {
		finalGroupRatio = groupRatio
	}

	// 计算 OtherRatios 乘积（视频折扣、时长等）
	priceData := taskBillingContextPriceData(task.PrivateData.BillingContext)
	otherMultiplier := 1.0
	if priceData != nil {
		otherMultiplier = priceData.OtherRatioMultiplier()
	}

	// 用户×模型折扣在提交时已折叠进分组倍率并快照进 BillingContext，重算沿用快照；
	// 旧任务没有该字段（缺省 0）与越界值一律按 1.0，绝不出现 0 折或溢价。
	discount := 1.0
	if bc := task.PrivateData.BillingContext; bc != nil {
		discount = bc.UserModelDiscount
	}
	if discount <= 0 || discount > 1 {
		discount = 1
	}

	// 计算实际应扣费额度: totalTokens * modelRatio * groupRatio * discount * otherMultiplier
	// 用十进制算精确值后单次 round（不再 truncate），饱和转换防止溢出成负数。
	// 注意：最终实际额度的单次 round 对 legacy 任务同样生效（设计 A 覆盖全部
	// token 重算路径）；legacy 仅表示预扣来自旧规则，日志由 taskBillingOther
	// 标 quota_rule_version=legacy。
	var actualQuota int
	var clamp *common.QuotaClamp
	var exact decimal.Decimal
	if math.IsNaN(modelRatio) || math.IsInf(modelRatio, 0) ||
		math.IsNaN(finalGroupRatio) || math.IsInf(finalGroupRatio, 0) ||
		math.IsNaN(discount) || math.IsInf(discount, 0) ||
		math.IsNaN(otherMultiplier) || math.IsInf(otherMultiplier, 0) {
		actualQuota, clamp = common.QuotaFromFloatChecked(float64(totalTokens) * modelRatio * finalGroupRatio * discount * otherMultiplier)
	} else {
		exact = decimal.NewFromInt(int64(totalTokens)).
			Mul(decimal.NewFromFloat(modelRatio)).
			Mul(decimal.NewFromFloat(finalGroupRatio)).
			Mul(decimal.NewFromFloat(discount))
		if priceData != nil {
			exact = priceData.ApplyOtherRatiosToDecimal(exact)
		} else if otherMultiplier != 1.0 {
			exact = exact.Mul(decimal.NewFromFloat(otherMultiplier))
		}
		actualQuota, clamp = common.QuotaFromDecimalChecked(exact)
	}

	reason := fmt.Sprintf("token重算：tokens=%d, modelRatio=%.2f, groupRatio=%.2f, discount=%.4f, otherMultiplier=%.4f", totalTokens, modelRatio, finalGroupRatio, discount, otherMultiplier)
	return newTaskSettlementPlan(TaskQuotaCharge{Quota: actualQuota, Exact: exact}, reason, clamp), nil
}

func RecalculateTaskQuotaByTokens(ctx context.Context, task *model.Task, totalTokens int) bool {
	plan, err := planTaskQuotaByTokens(task, totalTokens)
	if err != nil {
		logger.LogError(ctx, err.Error())
		return false
	}
	if !plan.Settle {
		return false
	}
	charge, clamp := taskSettlementPlanCharge(plan)
	settled, _ := RecalculateTaskQuota(ctx, task, charge, plan.Reason, clamp)
	return settled
}
