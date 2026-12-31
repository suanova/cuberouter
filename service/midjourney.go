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

// PrepareMidjourneyTaskBilling prepares the proposed charge for InsertMidjourneyTask.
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

	task.Quota = quota
	task.BillingChannelId = task.ChannelId
	if relayInfo.ChannelMeta != nil && relayInfo.ChannelId > 0 {
		task.BillingChannelId = relayInfo.ChannelId
	}
	return true, nil
}

// InsertMidjourneyTask distinguishes a persisted job with a billing error
// from an insert failure. A poller must never see a refundable personal
// charge before the corresponding wallet and token writes commit.
func InsertMidjourneyTask(info *relaycommon.RelayInfo, task *model.Midjourney, prepared bool) (billed bool, billingErr, insertErr error) {
	if task == nil || (prepared && info == nil) {
		return false, nil, errors.New("missing Midjourney submission")
	}
	if !prepared {
		return false, nil, task.Insert()
	}
	if task.Quota < 0 {
		return false, nil, errors.New("negative Midjourney quota")
	}
	model.NormalizeMidjourneyBillingScope(task)
	row := *task
	organization := IsOrganizationBilling(info)
	precharged := organization && row.OrganizationBillingSessionId > 0
	if precharged {
		// The session already owns the token debit. Publish the token with
		// the row so settlement cannot overwrite a concurrent refund.
		row.TokenId = info.TokenId
		if err := row.Insert(); err != nil {
			return false, nil, err
		}
		*task = row
		funding := &OrganizationFunding{relayInfo: info}
		err := funding.SettleWithTokenActualAndThen(row.Quota, func(tx *gorm.DB, replayed bool) error {
			if replayed {
				return nil
			}
			return recordSubmittedChannelUsageTx(tx, row.GetBillingChannelId(), row.Quota)
		})
		return err == nil, err, nil
	}
	// The provider has accepted this job. A client disconnect must not
	// stop the cache fence while the transaction can still commit.
	cacheCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var walletCache, tokenCache model.QuotaCacheChange
	var walletSlot, tokenSlot *relaycommon.TaskRetryBudget
	if !organization && row.Quota > 0 && common.RedisEnabled {
		walletSlot = info.TaskRetries.Take()
		if walletSlot == nil {
			return false, nil, relaycommon.ErrTaskBillingBusy
		}
		defer walletSlot.Release()
		if !info.IsPlayground && info.TokenId > 0 {
			tokenSlot = info.TaskRetries.Take()
			if tokenSlot == nil {
				return false, nil, relaycommon.ErrTaskBillingBusy
			}
			defer tokenSlot.Release()
		}
	}
	committingCharge := false
	insertErr = model.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		// Savepoints preserve the funding/partial-token failure contract
		// even on PostgreSQL, where a failed statement aborts the transaction.
		billingErr = tx.Transaction(func(tx *gorm.DB) error {
			if organization {
				return consumeOrganizationAndTokenQuotaTx(tx, info, row.Quota, row.Quota > 0, nil)
			}
			return recordSubmittedUserUsageTx(tx, row.UserId, row.Quota, true)
		})
		if billingErr != nil {
			row.Quota, row.BillingChannelId = 0, 0
			return tx.Model(&row).Select("quota", "billing_channel_id").Updates(&row).Error
		}
		if err := recordSubmittedChannelUsageTx(tx, row.GetBillingChannelId(), row.Quota); err != nil {
			return err
		}
		billed = true
		if !info.IsPlayground && info.TokenId > 0 && !(organization && info.TokenUnlimited) {
			if !organization {
				billingErr = tx.Transaction(func(tx *gorm.DB) error {
					return model.ApplyTokenQuotaDeltaTx(tx, info.TokenId, -row.Quota)
				})
			}
			if billingErr == nil {
				row.TokenId = info.TokenId
				if err := tx.Model(&row).Update("token_id", row.TokenId).Error; err != nil {
					return err
				}
			}
		}
		if organization || row.Quota == 0 {
			return nil
		}
		// Observe both hashes after the last SQL lock wait. If tracking
		// fails, roll back the job and its charges together.
		var err error
		walletCache, err = model.TrackUserQuotaCache(cacheCtx, row.UserId)
		if err != nil {
			return err
		}
		if row.TokenId > 0 {
			tokenCache, err = model.TrackTokenQuotaCache(cacheCtx, row.TokenId, info.TokenKey)
			if err != nil {
				return err
			}
		}
		committingCharge = true
		return nil
	})
	if committingCharge {
		// Publish possible debits once, even if the COMMIT reply was
		// lost. A failed token savepoint has no marker to publish.
		walletCache.Apply(-row.Quota, walletSlot)
		tokenCache.Apply(-row.Quota, tokenSlot)
		if insertErr != nil {
			return false, nil, fmt.Errorf("%w: insert Midjourney %s: %w", errTaskQuotaCommitUnknown, row.MjId, insertErr)
		}
	}
	if insertErr != nil {
		walletCache.Discard()
		tokenCache.Discard()
		return false, nil, insertErr
	}
	*task = row
	if !billed {
		return false, billingErr, nil
	}
	if organization {
		invalidateOrganizationTokenCaches(info.TokenKey)
		return true, nil, nil
	}
	if billingErr == nil && row.Quota > 0 {
		checkAndSendQuotaNotify(info, row.Quota, 0)
	}
	return true, billingErr, nil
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
			funding := &OrganizationFunding{relayInfo: relayInfo}
			err = funding.RefundWithTokenAndThen(func(tx *gorm.DB, alreadyRefunded bool) error {
				channelDeltasApplied = false
				claimed, err := task.ClaimRefundQuotaTx(tx, quota)
				if err != nil {
					return err
				}
				if !claimed && !alreadyRefunded {
					return fmt.Errorf("midjourney %s quota already cleared without organization refund", task.MjId)
				}
				// Session settlement posts the channel baseline atomically.
				// A refund or expiry repair can win before that happens.
				channelQuota := funding.session.SettledQuota
				if task.BillingChannelId == 0 {
					// Legacy channel charges belong to the task. Session repair
					// cannot reverse them, so only the task claim guards replay.
					channelQuota = quota
				} else if alreadyRefunded {
					channelQuota = 0
				}
				if claimed && channelQuota > 0 {
					if err := channelDeltas.ApplyTx(tx); err != nil {
						return err
					}
					channelDeltasApplied = true
					if billingChannelId > 0 {
						if err := tx.Model(&model.Channel{}).Where("id = ?", billingChannelId).Update("used_quota", gorm.Expr("used_quota + ?", -channelQuota)).Error; err != nil {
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
