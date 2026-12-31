package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func CovertMjpActionToModelName(mjAction string) string {
	modelName := "mj_" + strings.ToLower(mjAction)
	if mjAction == constant.MjActionSwapFace {
		modelName = "swap_face"
	}
	return modelName
}

// IsMidjourneyFailureStatus 判断上游任务状态是否已经终态失败。
//
// 与 controller 里各处零散的 `Status == "FAILURE"` 比较不同，这里把上游用过的
// 各种失败写法（FAILED / CANCELED / TIMEOUT / UNKNOWN 及英美拼写差异）都收进来：
// 漏掉一种就会把失败任务当成功计费，而计费是幂等的，事后没法自动纠正。
func IsMidjourneyFailureStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FAILURE", "FAILED", "FAIL", "CANCELED", "CANCELLED", "CANCEL", "TIMEOUT", "TIMED_OUT", "TIME_OUT", "UNKNOWN":
		return true
	default:
		return false
	}
}

// PreConsumeMidjourneyBilling keeps legacy personal tasks wallet-only.
// Their durable refund marker has no subscription identifier. Organization
// requests continue to use their existing ledger and session heartbeat.
func PreConsumeMidjourneyBilling(c *gin.Context, quota int, info *relaycommon.RelayInfo) error {
	if IsOrganizationBilling(info) {
		if err := PreConsumeBilling(c, quota, info); err != nil {
			return err
		}
		return nil
	}
	if quota == 0 {
		return nil
	}
	if info.BillingSource == BillingSourceSubscription || info.UserSetting.BillingPreference == "subscription_only" {
		return errors.New("legacy Midjourney billing does not support subscriptions")
	}
	session := &BillingSession{relayInfo: info, funding: &WalletFunding{userId: info.UserId, token: personalTokenForBilling(info)}}
	if err := session.preConsume(quota); err != nil {
		return err
	}
	info.Billing = session
	return nil
}

// PrepareMidjourneyTaskBilling sets the durable refund marker before the task is inserted.
func PrepareMidjourneyTaskBilling(relayInfo *relaycommon.RelayInfo, task *model.Midjourney, quota int, shouldBill bool) (bool, error) {
	if task == nil {
		return false, errors.New("Midjourney task is nil")
	}
	task.Quota = 0
	task.TokenId = 0
	task.BillingChannelId = 0
	if !shouldBill {
		return false, nil
	}
	if relayInfo == nil {
		return false, errors.New("relay info is nil")
	}
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if relayInfo.BillingSource == BillingSourceSubscription {
		return false, errors.New("legacy Midjourney billing does not support subscriptions")
	}

	if relayInfo.Billing != nil && !IsOrganizationBilling(relayInfo) && !relayInfo.IsPlayground {
		// A failure notification can arrive as soon as the insert commits.
		// Persist the charged key together with the wallet marker.
		task.TokenId = relayInfo.TokenId
	}
	task.Quota = quota
	task.BillingChannelId = task.ChannelId
	if relayInfo.ChannelMeta != nil && relayInfo.ChannelId > 0 {
		task.BillingChannelId = relayInfo.ChannelId
	}
	return true, nil
}

// InsertMidjourneyTask makes a personal precharge refundable only when the
// task and both usage counters are durable. The session lock also fences a
// concurrent error refund. On rollback the original hold remains refundable.
func InsertMidjourneyTask(info *relaycommon.RelayInfo, task *model.Midjourney, prepared bool) error {
	if !prepared || IsOrganizationBilling(info) || info.Billing == nil {
		return task.Insert()
	}
	session, ok := info.Billing.(*BillingSession)
	if !ok {
		return errors.New("invalid Midjourney billing session")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.settled || session.refunded || session.settlementStarted || session.preConsumedQuota != task.Quota || task.UserId != info.UserId || session.funding.Source() != BillingSourceWallet {
		return errors.New("Midjourney task does not match its wallet reservation")
	}
	model.NormalizeMidjourneyBillingScope(task)
	readyToCommit := false
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(task).Error; err != nil {
			return err
		}
		user := tx.Model(&model.User{}).Where("id = ?", task.UserId).Updates(map[string]any{
			"used_quota":    gorm.Expr("used_quota + ?", task.Quota),
			"request_count": gorm.Expr("request_count + ?", 1),
		})
		if user.Error != nil {
			return user.Error
		}
		if user.RowsAffected != 1 {
			return errors.New("Midjourney billing user not found")
		}
		if channelID := task.GetBillingChannelId(); channelID > 0 {
			result := tx.Model(&model.Channel{}).Where("id = ?", channelID).Update("used_quota", gorm.Expr("used_quota + ?", task.Quota))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("Midjourney billing channel not found")
			}
		}
		readyToCommit = true
		return nil
	})
	if err != nil {
		if !readyToCommit {
			return err
		}
		// COMMIT may have succeeded despite a lost reply. Only a confirmed
		// rollback leaves the reservation available to the relay's refund.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var stored model.Midjourney
		lookupErr := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// The original transaction updated this user. Wait for it to
			// finish before treating an absent task as a rollback.
			var owner model.User
			if err := model.LockForUpdate(tx).Select("id").First(&owner, task.UserId).Error; err != nil {
				return err
			}
			return model.LockForUpdate(tx).Select("id", "user_id", "mj_id", "request_id", "token_id").Where("id = ?", task.Id).Limit(1).Find(&stored).Error
		})
		if lookupErr == nil && task.Id > 0 && stored.Id == 0 {
			return err
		}
		// The refund worker may already have cleared the quota. Match only
		// immutable identifiers, never the mutable refund marker.
		if lookupErr != nil || task.Id <= 0 || stored.UserId != task.UserId || stored.MjId != task.MjId || stored.RequestId != task.RequestId || stored.TokenId != task.TokenId {
			session.settlementStarted = true
			common.SysError(fmt.Sprintf("Midjourney commit requires reconciliation request=%s user=%d task=%d reserved=%d", info.RequestId, task.UserId, task.Id, task.Quota))
			return fmt.Errorf("Midjourney commit outcome unknown: %w", err)
		}
	}
	session.settled = true
	return nil
}

// SettleMidjourneyTaskBilling charges a persisted legacy task and records the applied stages.
func SettleMidjourneyTaskBilling(relayInfo *relaycommon.RelayInfo, task *model.Midjourney, prepared bool) (bool, error) {
	if !prepared {
		return false, nil
	}
	if relayInfo == nil {
		return false, errors.New("relay info is nil")
	}
	if task == nil || task.Id == 0 {
		return false, errors.New("Midjourney task must be persisted before billing")
	}

	// 组织计费在提交前就预扣过一笔账本会话（见 RelayMidjourneySubmit / RelaySwapFace），
	// 这里只能结算同一笔会话，不能再 post-consume 一次，否则组织被扣两遍。
	if IsOrganizationBilling(relayInfo) && task.OrganizationBillingSessionId > 0 {
		if settleErr := (&OrganizationFunding{relayInfo: relayInfo}).SettleWithTokenActual(task.Quota); settleErr != nil {
			return false, settleErr
		}
		task.TokenId = relayInfo.TokenId
		if updateErr := task.UpdateBillingState(); updateErr != nil {
			return true, fmt.Errorf("update Midjourney billing state: %w", updateErr)
		}
		return true, nil
	}

	if !IsOrganizationBilling(relayInfo) && relayInfo.Billing != nil {
		// The insert committed the exact hold. Only the durable task's
		// refund worker may change the charge from this point on.
		session, ok := relayInfo.Billing.(*BillingSession)
		if !ok {
			return false, errors.New("invalid Midjourney billing session")
		}
		session.mu.Lock()
		defer session.mu.Unlock()
		if !session.settled || session.preConsumedQuota != task.Quota {
			return false, errors.New("Midjourney task was not committed with its reservation")
		}
		return true, nil
	}

	result, billingErr := postConsumeQuotaWithResult(relayInfo, task.Quota, 0, true)
	if !result.FundingApplied {
		task.Quota = 0
		task.TokenId = 0
		task.BillingChannelId = 0
		if updateErr := task.UpdateBillingState(); updateErr != nil {
			return false, errors.Join(billingErr, fmt.Errorf("clear Midjourney billing state: %w", updateErr))
		}
		return false, billingErr
	}

	task.TokenId = 0
	if result.TokenApplied {
		task.TokenId = relayInfo.TokenId
	}
	if updateErr := task.UpdateBillingState(); updateErr != nil {
		return true, errors.Join(billingErr, fmt.Errorf("update Midjourney billing state: %w", updateErr))
	}
	return true, billingErr
}

// RefundMidjourneyQuota reverses every accounting element recorded for a billed legacy task.
// 清理持久化 quota 与退款副作用在同一个数据库事务里提交：崩溃时整体回滚，
// 重试/并发拿到旧 quota 的 task 会因持久化 quota=0 跳过，不会重复退款。
func RefundMidjourneyQuota(ctx context.Context, task *model.Midjourney, reason string) bool {
	quota := task.Quota
	if quota == 0 {
		return true
	}
	if err := task.EnsureRefundRetryMarker(); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("设置 Midjourney 退款重试标记失败 task %s: %s", task.MjId, err.Error()))
		return false
	}
	relayInfo := MidjourneyBillingRelayInfo(task)

	if IsOrganizationBilling(relayInfo) {
		billingChannelId := task.GetBillingChannelId()
		if task.OrganizationBillingSessionId > 0 {
			channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, billingChannelId)
			if err != nil {
				logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.MjId, err.Error()))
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
					return fmt.Errorf("midjourney %s quota already cleared without organization refund", task.MjId)
				}
				if claimed {
					if err := channelDeltas.ApplyTx(tx); err != nil {
						return err
					}
					channelDeltasApplied = true
					if billingChannelId > 0 {
						if err := tx.Model(&model.Channel{}).Where("id = ?", billingChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error; err != nil {
							return err
						}
					}
				}
				return nil
			})
			if err != nil {
				model.RestoreRefundBatchDeltas(channelDeltas)
				logger.LogWarn(ctx, fmt.Sprintf("退还组织账本失败 task %s: %s", task.MjId, err.Error()))
				return false
			}
			if !channelDeltasApplied {
				model.RestoreRefundBatchDeltas(channelDeltas)
			}
			task.Quota = 0
			return true
		}

		channelDeltas, err := model.TakeRefundBatchDeltas(ctx, 0, 0, billingChannelId)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.MjId, err.Error()))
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
			if billingChannelId > 0 {
				return tx.Model(&model.Channel{}).Where("id = ?", billingChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error
			}
			return nil
		})
		if err != nil {
			model.RestoreRefundBatchDeltas(channelDeltas)
			logger.LogWarn(ctx, fmt.Sprintf("退还组织账本失败 task %s: %s", task.MjId, err.Error()))
			return false
		}
		if !claimed {
			model.RestoreRefundBatchDeltas(channelDeltas)
		}
		if claimed {
			invalidateOrganizationTokenCaches(relayInfo.TokenKey)
		}
		task.Quota = 0
		return true
	}

	tokenRelayInfo := *relayInfo
	tokenRelayInfo.TokenId = task.TokenId
	tokenRelayInfo.TokenKey = task.TokenKey
	tokenRelayInfo.TokenUnlimited = task.TokenUnlimited

	billingChannelId := task.GetBillingChannelId()
	batchDeltas, err := model.TakeRefundBatchDeltas(ctx, task.UserId, task.TokenId, billingChannelId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("等待批量增量落库失败 task %s: %s", task.MjId, err.Error()))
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
		if err := model.IncreaseUserQuotaForRefundTx(tx, task.UserId, quota); err != nil {
			return err
		}
		if task.TokenId > 0 {
			if _, err := increaseTokenQuotaForAsyncRefundWithSnapshotTx(tx, &tokenRelayInfo, quota, task.TokenUnlimited); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					logger.LogWarn(ctx, fmt.Sprintf("Midjourney 任务 %s 的令牌已不存在，跳过令牌额度退还", task.MjId))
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
		if billingChannelId > 0 {
			if err := tx.Model(&model.Channel{}).Where("id = ?", billingChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -quota)).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		model.RestoreRefundBatchDeltas(batchDeltas)
		logger.LogWarn(ctx, fmt.Sprintf("退还 Midjourney 用户额度失败 task %s: %s", task.MjId, err.Error()))
		return false
	}
	if !claimed {
		model.RestoreRefundBatchDeltas(batchDeltas)
		logger.LogInfo(ctx, fmt.Sprintf("Midjourney 任务 %s quota 已清理，跳过重复退款", task.MjId))
		task.Quota = 0
		return true
	}

	if tokenUpdated {
		invalidateOrganizationTokenCaches(tokenRelayInfo.TokenKey)
	}
	model.SyncUserQuotaCacheForRefund(task.UserId, quota)
	refundLogParams := model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: billingChannelId,
		ModelName: CovertMjpActionToModelName(task.Action),
		Quota:     quota,
		TokenId:   task.TokenId,
		Other: map[string]interface{}{
			"task_id": task.MjId,
			"reason":  reason,
		},
		UsageSource: model.LogUsageSourceMJ,
	}
	applyMidjourneyBillingScope(&refundLogParams, task)
	model.RecordTaskBillingLog(refundLogParams)

	task.Quota = 0
	return true
}

func GetMjRequestModel(relayMode int, midjRequest *dto.MidjourneyRequest) (string, *dto.MidjourneyResponse, bool) {
	action := ""
	if relayMode == relayconstant.RelayModeMidjourneyAction {
		// plus request
		err := CoverPlusActionToNormalAction(midjRequest)
		if err != nil {
			return "", err, false
		}
		action = midjRequest.Action
	} else {
		switch relayMode {
		case relayconstant.RelayModeMidjourneyImagine:
			action = constant.MjActionImagine
		case relayconstant.RelayModeMidjourneyVideo:
			action = constant.MjActionVideo
		case relayconstant.RelayModeMidjourneyEdits:
			action = constant.MjActionEdits
		case relayconstant.RelayModeMidjourneyDescribe:
			action = constant.MjActionDescribe
		case relayconstant.RelayModeMidjourneyBlend:
			action = constant.MjActionBlend
		case relayconstant.RelayModeMidjourneyShorten:
			action = constant.MjActionShorten
		case relayconstant.RelayModeMidjourneyChange:
			action = midjRequest.Action
		case relayconstant.RelayModeMidjourneyModal:
			action = constant.MjActionModal
		case relayconstant.RelayModeSwapFace:
			action = constant.MjActionSwapFace
		case relayconstant.RelayModeMidjourneyUpload:
			action = constant.MjActionUpload
		case relayconstant.RelayModeMidjourneySimpleChange:
			params := ConvertSimpleChangeParams(midjRequest.Content)
			if params == nil {
				return "", MidjourneyErrorWrapper(constant.MjRequestError, "invalid_request"), false
			}
			action = params.Action
		case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition, relayconstant.RelayModeMidjourneyNotify:
			return "", nil, true
		default:
			return "", MidjourneyErrorWrapper(constant.MjRequestError, "unknown_relay_action"), false
		}
	}
	modelName := CovertMjpActionToModelName(action)
	return modelName, nil, true
}

func CoverPlusActionToNormalAction(midjRequest *dto.MidjourneyRequest) *dto.MidjourneyResponse {
	// "customId": "MJ::JOB::upsample::2::3dbbd469-36af-4a0f-8f02-df6c579e7011"
	customId := midjRequest.CustomId
	if customId == "" {
		return MidjourneyErrorWrapper(constant.MjRequestError, "custom_id_is_required")
	}
	splits := strings.Split(customId, "::")
	var action string
	if splits[1] == "JOB" {
		action = splits[2]
	} else {
		action = splits[1]
	}

	if action == "" {
		return MidjourneyErrorWrapper(constant.MjRequestError, "unknown_action")
	}
	if strings.Contains(action, "upsample") {
		index, err := strconv.Atoi(splits[3])
		if err != nil {
			return MidjourneyErrorWrapper(constant.MjRequestError, "index_parse_failed")
		}
		midjRequest.Index = index
		midjRequest.Action = constant.MjActionUpscale
	} else if strings.Contains(action, "variation") {
		midjRequest.Index = 1
		if action == "variation" {
			index, err := strconv.Atoi(splits[3])
			if err != nil {
				return MidjourneyErrorWrapper(constant.MjRequestError, "index_parse_failed")
			}
			midjRequest.Index = index
			midjRequest.Action = constant.MjActionVariation
		} else if action == "low_variation" {
			midjRequest.Action = constant.MjActionLowVariation
		} else if action == "high_variation" {
			midjRequest.Action = constant.MjActionHighVariation
		}
	} else if strings.Contains(action, "pan") {
		midjRequest.Action = constant.MjActionPan
		midjRequest.Index = 1
	} else if strings.Contains(action, "reroll") {
		midjRequest.Action = constant.MjActionReRoll
		midjRequest.Index = 1
	} else if action == "Outpaint" {
		midjRequest.Action = constant.MjActionZoom
		midjRequest.Index = 1
	} else if action == "CustomZoom" {
		midjRequest.Action = constant.MjActionCustomZoom
		midjRequest.Index = 1
	} else if action == "Inpaint" {
		midjRequest.Action = constant.MjActionInPaint
		midjRequest.Index = 1
	} else {
		return MidjourneyErrorWrapper(constant.MjRequestError, "unknown_action:"+customId)
	}
	return nil
}

func ConvertSimpleChangeParams(content string) *dto.MidjourneyRequest {
	split := strings.Split(content, " ")
	if len(split) != 2 {
		return nil
	}

	action := strings.ToLower(split[1])
	changeParams := &dto.MidjourneyRequest{}
	changeParams.TaskId = split[0]

	if action[0] == 'u' {
		changeParams.Action = "UPSCALE"
	} else if action[0] == 'v' {
		changeParams.Action = "VARIATION"
	} else if action == "r" {
		changeParams.Action = "REROLL"
		return changeParams
	} else {
		return nil
	}

	index, err := strconv.Atoi(action[1:2])
	if err != nil || index < 1 || index > 4 {
		return nil
	}
	changeParams.Index = index
	return changeParams
}

func DoMidjourneyHttpRequest(c *gin.Context, timeout time.Duration, fullRequestURL string) (*dto.MidjourneyResponseWithStatusCode, []byte, error) {
	var nullBytes []byte
	//var requestBody io.Reader
	//requestBody = c.Request.Body
	// read request body to json, delete accountFilter and notifyHook
	var mapResult map[string]interface{}
	// if get request, no need to read request body
	if c.Request.Method != "GET" {
		err := json.NewDecoder(c.Request.Body).Decode(&mapResult)
		if err != nil {
			return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "read_request_body_failed", http.StatusInternalServerError), nullBytes, err
		}
		if !setting.MjAccountFilterEnabled {
			delete(mapResult, "accountFilter")
		}
		if !setting.MjNotifyEnabled {
			delete(mapResult, "notifyHook")
		}
		//req, err := http.NewRequest(c.Request.Method, fullRequestURL, requestBody)
		// make new request with mapResult
	}
	if setting.MjModeClearEnabled {
		if prompt, ok := mapResult["prompt"].(string); ok {
			prompt = strings.Replace(prompt, "--fast", "", -1)
			prompt = strings.Replace(prompt, "--relax", "", -1)
			prompt = strings.Replace(prompt, "--turbo", "", -1)

			mapResult["prompt"] = prompt
		}
	}
	reqBody, err := json.Marshal(mapResult)
	if err != nil {
		return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "marshal_request_body_failed", http.StatusInternalServerError), nullBytes, err
	}
	req, err := http.NewRequest(c.Request.Method, fullRequestURL, strings.NewReader(string(reqBody)))
	if err != nil {
		return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "create_request_failed", http.StatusInternalServerError), nullBytes, err
	}
	// Keep outbound submit/swap-face calls independent of client disconnects so
	// a provider-accepted task can still be persisted and settled; the cause is
	// classified from the outbound request context.
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	// 使用带有超时的 context 创建新的请求
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", c.Request.Header.Get("Content-Type"))
	req.Header.Set("Accept", c.Request.Header.Get("Accept"))
	auth := common.GetContextKeyString(c, constant.ContextKeyChannelKey)
	if auth != "" {
		auth = strings.TrimPrefix(auth, "Bearer ")
		req.Header.Set("mj-api-secret", auth)
	}
	defer cancel()
	MarkUpstreamAttempted(c)
	resp, err := GetHttpClient().Do(req)
	if err != nil {
		common.SysLog("do request failed: " + err.Error())
		respErr := MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "do_request_failed", http.StatusInternalServerError)
		respErr.Response.TransportCause = errattribution.ClassifyTransportError(err, req.Context().Err())
		return respErr, nullBytes, err
	}
	statusCode := resp.StatusCode
	//if statusCode != 200  {
	//	return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "bad_response_status_code", statusCode), nullBytes, nil
	//}
	err = req.Body.Close()
	if err != nil {
		return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "close_request_body_failed", statusCode), nullBytes, err
	}
	err = c.Request.Body.Close()
	if err != nil {
		return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "close_request_body_failed", statusCode), nullBytes, err
	}
	var midjResponse dto.MidjourneyResponse
	var midjourneyUploadsResponse dto.MidjourneyUploadResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		respErr := MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "read_response_body_failed", statusCode)
		respErr.Response.FromUpstream = true
		respErr.Response.UpstreamStatusCode = statusCode
		respErr.Response.TransportCause = errattribution.ClassifyTransportError(err, req.Context().Err())
		return respErr, nullBytes, err
	}
	CloseResponseBodyGracefully(resp)
	logger.LogDebug(c, "midjourney response body: %s", responseBody)
	if len(responseBody) == 0 {
		return MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "empty_response_body", statusCode), responseBody, nil
	} else {
		err = json.Unmarshal(responseBody, &midjResponse)
		if err != nil {
			err2 := json.Unmarshal(responseBody, &midjourneyUploadsResponse)
			if err2 != nil {
				errResp := MidjourneyErrorWithStatusCodeWrapper(constant.MjErrorUnknown, "unmarshal_response_body_failed", statusCode)
				errResp.Response.FromUpstream = true
				errResp.Response.UpstreamStatusCode = statusCode
				return errResp, responseBody, err
			}
		}
	}
	//for k, v := range resp.Header {
	//	c.Writer.Header().Set(k, v[0])
	//}
	midjResponse.FromUpstream = true
	midjResponse.UpstreamStatusCode = statusCode
	return &dto.MidjourneyResponseWithStatusCode{
		StatusCode: statusCode,
		Response:   midjResponse,
	}, responseBody, nil
}
