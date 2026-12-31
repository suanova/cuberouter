/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// These markers describe the current attempt, unlike the request-wide
// upstream channel snapshot used by failure logs.
const (
	relayAttemptDispatched constant.ContextKey = "relay_attempt_dispatched"
	upstreamUsageMissing   constant.ContextKey = "upstream_usage_missing"
)

// MarkUpstreamUsageMissing records whether an adapter inspected a provider
// report and found its billable counters missing. An explicit false can
// establish a genuine zero, unlike an adapter that never inspected usage.
func MarkUpstreamUsageMissing(c *gin.Context, missing bool) {
	common.SetContextKey(c, upstreamUsageMissing, missing)
}

// ResponseText2Usage marks local counts on the context. A converted
// billing snapshot can independently carry an estimate. Neither is a
// provider report, even if another part of the response supplied usage.
func relayUsageEvidence(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) (reported, inspected bool) {
	missing, inspected := common.GetContextKeyType[bool](c, upstreamUsageMissing)
	if usage == nil || missing || common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) {
		return false, inspected
	}
	if !info.OrganizationSyncAttempt {
		return true, inspected
	}
	if usage.BillingUsage != nil && usage.BillingUsage.Estimated {
		return false, inspected
	}
	if inspected {
		return true, true
	}
	// Xinference rerank always substitutes the request-side prompt estimate.
	if info.RelayMode == relayconstant.RelayModeRerank && info.GetChannelType() == constant.ChannelTypeXinference {
		return false, false
	}
	// Native generation can synthesize a positive DTO. Provider counts
	// from Claude and Gemini retain their original billing snapshot.
	// Other endpoints (e.g. embeddings) may pass through raw counts.
	switch info.GetChannelType() {
	case constant.ChannelCloudflare, constant.ChannelTypeAnthropic, constant.ChannelTypeGemini:
		_, geminiChat := info.Request.(*dto.GeminiChatRequest)
		if geminiChat || info.RelayFormat == types.RelayFormatClaude ||
			info.RelayMode == relayconstant.RelayModeChatCompletions || info.RelayMode == relayconstant.RelayModeCompletions || info.RelayMode == relayconstant.RelayModeResponses {
			_, ok := usageFromBillingUsage(usage)
			return ok, false
		}
	}
	// Direct adapters pass through provider counters. A placeholder
	// object without a wire presence check can never establish zero.
	actual := effectiveBillingUsage(usage)
	return actual.PromptTokens > 0 || actual.CompletionTokens > 0 || actual.TotalTokens > 0, false
}

func resetRelayAttemptEvidence(c *gin.Context) {
	common.SetContextKey(c, relayAttemptDispatched, false)
	common.SetContextKey(c, upstreamUsageMissing, nil)
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, false)
}

const organizationReviewSeconds = int64(24 * time.Hour / time.Second)

var errOrganizationUsageUnknown = errors.New("organization usage pending review")

// BeginOrganizationRelay runs only in the synchronous controller, after group
// selection (which can create the first paid session). Mark dispatch before
// calling an adapter, including SDKs that bypass the shared HTTP transport.
func BeginOrganizationRelay(info *relaycommon.RelayInfo) *types.NewAPIError {
	// Realtime charges separate usage segments. Replaying the aggregate
	// as an ordinary synchronous settlement could charge those segments twice.
	if !IsOrganizationBilling(info) || info.Billing == nil || info.OrganizationBillingOperation != "" || info.RelayFormat == types.RelayFormatOpenAIRealtime {
		return nil
	}
	now := common.GetTimestamp()
	result := model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ? AND idempotency_key = ? AND organization_id = ? AND status = ?", info.OrganizationBillingSessionId, info.OrganizationBillingSessionKey, info.BillingAccountId, model.OrganizationBillingSessionStatusPreConsumed).
		UpdateColumns(map[string]any{
			"status": model.OrganizationBillingSessionStatusInFlight, "last_heartbeat_at": now,
			"expires_at": now + organizationBillingSessionTTLSeconds(), "updated_at": now,
		})
	if result.Error != nil {
		return organizationBillingAPIError(result.Error)
	}
	if result.RowsAffected != 1 {
		return organizationBillingAPIError(errOrganizationBillingSessionConflict)
	}
	info.OrganizationSyncAttempt = true
	return nil
}

// A bare HTTP status (even 4xx) does not prove refusal before execution.
// Match structured provider errors, never messages or mapped client statuses.
func knownOrganizationRelayRefusal(failure *types.NewAPIError, status int, stream bool) bool {
	if status != failure.GetUpstreamStatus() {
		return false
	}
	if status == 200 {
		if stream {
			return false
		}
	} else if status < 400 || status >= 500 || status == 408 || status == 409 || status == 499 {
		return false
	}
	if failure.GetErrorType() != types.ErrorTypeOpenAIError && failure.GetErrorType() != types.ErrorTypeClaudeError {
		return false
	}
	for _, reason := range []string{string(failure.GetErrorCode()), failure.ToOpenAIError().Type} {
		switch reason {
		case "invalid_request", "invalid_request_error", "authentication_error", "invalid_api_key", "permission_error",
			"permission_denied", "model_not_found", "context_length_exceeded", "rate_limit_error", "rate_limit_exceeded", "insufficient_quota":
			return true
		}
	}
	return false
}

// FinishOrganizationRelayFailure returns true when neither retry nor an
// automatic refund is safe. Never infer delivery from a mapped HTTP status.
func FinishOrganizationRelayFailure(c *gin.Context, info *relaycommon.RelayInfo, failure *types.NewAPIError) bool {
	if !info.OrganizationSyncAttempt {
		// An initially free group may retry on a paid channel.
		if c != nil {
			resetRelayAttemptEvidence(c)
		}
		return false
	}
	if info.AbnormalStreamSettled {
		return true
	}
	status := failure.GetUpstreamStatus()
	if failure.Diagnostics != nil && failure.Diagnostics.StatusCode > 0 {
		status = failure.Diagnostics.StatusCode
	}
	rejected := knownOrganizationRelayRefusal(failure, status, info.IsStream)
	switch failure.GetErrorCode() {
	case types.ErrorCodeViolationFeeGrokCSAM, types.ErrorCodePromptBlocked, "studio_output_review", "studio_result_not_committed":
		rejected = true
	case types.ErrorCodeInvalidRequest, types.ErrorCodeReadRequestBodyFailed, types.ErrorCodeBadRequestBody,
		types.ErrorCodeConvertRequestFailed, types.ErrorCodeChannelModelMappedError, types.ErrorCodeInvalidApiType,
		types.ErrorCodeChannelParamOverrideInvalid, types.ErrorCodeChannelHeaderOverrideInvalid,
		types.ErrorCodeJsonMarshalFailed, types.ErrorCodeChannelAwsClientError, types.ErrorCodeInsufficientOrganizationMemberQuota:
		if status == 0 && !common.GetContextKeyBool(c, relayAttemptDispatched) {
			rejected = true
		}
	case types.ErrorCodeDoRequestFailed:
		var op *net.OpError
		if status == 0 && errors.As(failure, &op) && op.Op == "dial" {
			rejected = true
		}
	}
	if !rejected {
		if err := markOrganizationReview(info); err != nil {
			logger.LogError(c, fmt.Sprintf("organization review failed: session=%d: %v", info.OrganizationBillingSessionId, err))
		}
		return true
	}
	// Recovery may have moved a live attempt into review after a missed
	// heartbeat. Resolve only an unconfirmed hold, never an administrator's
	// decision (including zero), a pending debit, or a claimed refund.
	now := common.GetTimestamp()
	result := model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ? AND idempotency_key = ? AND organization_id = ? AND sync_actual_quota IS NULL",
			info.OrganizationBillingSessionId, info.OrganizationBillingSessionKey, info.BillingAccountId).
		Where("status = ? OR (status = ? AND expires_at > ?)", model.OrganizationBillingSessionStatusInFlight, model.OrganizationBillingSessionStatusReview, now).
		UpdateColumns(map[string]any{
			"status": model.OrganizationBillingSessionStatusPreConsumed, "error_message": "",
			"last_heartbeat_at": now, "expires_at": now + organizationBillingSessionTTLSeconds(), "updated_at": now,
		})
	if result.Error != nil || result.RowsAffected != 1 {
		logger.LogWarn(c, fmt.Sprintf("organization rejection could not reset session=%d: %v", info.OrganizationBillingSessionId, result.Error))
		return true
	}
	info.OrganizationSyncAttempt = false
	// Only a proven refusal permits another attempt. Preserve the request-wide
	// flag and last dispatched channel for final failure logs.
	resetRelayAttemptEvidence(c)
	return false
}

func markOrganizationReview(info *relaycommon.RelayInfo) error {
	now := common.GetTimestamp()
	result := model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ? AND idempotency_key = ? AND status = ?", info.OrganizationBillingSessionId, info.OrganizationBillingSessionKey, model.OrganizationBillingSessionStatusInFlight).
		UpdateColumns(map[string]any{
			"status": model.OrganizationBillingSessionStatusReview, "expires_at": now + organizationReviewSeconds, "updated_at": now,
			"error_message": errOrganizationUsageUnknown.Error(),
		})
	if result.RowsAffected == 1 {
		logger.LogWarn(context.Background(), fmt.Sprintf("organization usage pending review: session=%d deadline=%d", info.OrganizationBillingSessionId, now+organizationReviewSeconds))
	}
	return result.Error
}

func settleRelayUsage(c *gin.Context, info *relaycommon.RelayInfo, actualQuota int, evidence bool) error {
	if info.OrganizationSyncAttempt && !evidence {
		if err := markOrganizationReview(info); err != nil {
			return err
		}
		return errOrganizationUsageUnknown
	}
	return SettleBilling(c, info, actualQuota)
}

// Commit the exact charge before trying to debit the difference. Storing
// both in one transaction would lose the intent on insufficient funds.
func recordOrganizationSettlementIntent(info *relaycommon.RelayInfo, actualQuota int) error {
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return errors.New("invalid organization settlement amount")
	}
	now := common.GetTimestamp()
	result := model.DB.Model(&model.OrganizationBillingSession{}).
		Where("id = ? AND idempotency_key = ? AND organization_id = ? AND status IN ?", info.OrganizationBillingSessionId, info.OrganizationBillingSessionKey, info.BillingAccountId,
			[]string{model.OrganizationBillingSessionStatusInFlight, model.OrganizationBillingSessionStatusReview}).
		UpdateColumns(map[string]any{
			"status": model.OrganizationBillingSessionStatusPending, "sync_actual_quota": actualQuota,
			"updated_at": now, "expires_at": now + OrganizationBillingRepairLeaseSeconds, "error_message": "",
		})
	if result.Error != nil || result.RowsAffected == 1 {
		return result.Error
	}
	var session model.OrganizationBillingSession
	if err := model.DB.Where("id = ? AND idempotency_key = ? AND organization_id = ?", info.OrganizationBillingSessionId, info.OrganizationBillingSessionKey, info.BillingAccountId).First(&session).Error; err != nil {
		return err
	}
	if session.SyncActualQuota == nil || *session.SyncActualQuota != actualQuota {
		return errOrganizationSettlementConflict
	}
	return nil
}

// Recover abandoned attempts separately from orphan refunds. A failed debit
// remains pending regardless of age. A worker crash only costs a lease.
func recoverOrganizationRelays(limit int, now int64) error {
	if limit <= 0 {
		limit = organizationBillingRepairBatchSize
	}
	var due []model.OrganizationBillingSession
	if err := model.DB.Where("status IN ? AND expires_at > 0 AND expires_at <= ?", []string{model.OrganizationBillingSessionStatusInFlight, model.OrganizationBillingSessionStatusPending}, now).
		Order("expires_at asc, id asc").Limit(limit).Find(&due).Error; err != nil {
		return err
	}
	for i := range due {
		session := &due[i]
		query := model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ? AND status = ? AND expires_at = ?", session.Id, session.Status, session.ExpiresAt)
		if session.Status == model.OrganizationBillingSessionStatusInFlight {
			// A delayed worker must still leave a full window for reconciliation.
			deadline := now + organizationReviewSeconds
			result := query.UpdateColumns(map[string]any{
				"status": model.OrganizationBillingSessionStatusReview, "expires_at": deadline,
				"error_message": errOrganizationUsageUnknown.Error(), "updated_at": now,
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 1 {
				logger.LogWarn(context.Background(), fmt.Sprintf("abandoned organization attempt: session=%d review deadline=%d", session.Id, deadline))
			}
			continue
		}
		delay := OrganizationBillingRepairLeaseSeconds << min(max(session.RepairAttempts, 0), 6)
		result := query.UpdateColumns(map[string]any{
			"expires_at": now + delay, "repair_attempts": gorm.Expr("repair_attempts + ?", 1), "updated_at": now,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		funding := &OrganizationFunding{relayInfo: organizationBillingRelayInfoFromSession(session), session: session}
		if session.SyncActualQuota == nil {
			common.SysError(fmt.Sprintf("missing organization settlement amount: session=%d", session.Id))
			continue
		}
		if err := funding.SettleWithTokenActual(*session.SyncActualQuota); err != nil {
			logger.LogWarn(context.Background(), fmt.Sprintf("organization settlement retry failed: session=%d: %v", session.Id, err))
			if dbErr := model.DB.Model(&model.OrganizationBillingSession{}).Where("id = ? AND status = ? AND expires_at = ?", session.Id, session.Status, now+delay).
				UpdateColumn("last_repair_error", err.Error()).Error; dbErr != nil {
				return dbErr
			}
		}
	}
	return nil
}

// Only return the fields used for reconciliation. In particular, omit
// raw database errors, token names and the session idempotency key.
type OrganizationRelayReview struct {
	Id               int    `json:"id"`
	RequestId        string `json:"request_id"`
	ModelName        string `json:"model_name"`
	Status           string `json:"status"`
	PreConsumedQuota int    `json:"pre_consumed_quota"`
	SyncActualQuota  *int   `json:"sync_actual_quota"`
	SettledQuota     int    `json:"settled_quota"`
	RefundedQuota    int    `json:"refunded_quota"`
	RepairAttempts   int    `json:"repair_attempts"`
	ExpiresAt        int64  `json:"expires_at"`
}

func ListOrganizationRelayReviews(operatorId, organizationId int, requestId string, offset, limit int) ([]OrganizationRelayReview, int64, error) {
	if err := requireOrganizationPolicyCapabilityWithTx(model.DB, operatorId, organizationId, OrganizationAccessModeAdmin, OrganizationCapabilityViewOrganizationUsage); err != nil {
		return nil, 0, err
	}
	query := model.DB.Model(&model.OrganizationBillingSession{}).Where("organization_id = ?", organizationId)
	if requestId == "" {
		query = query.Where("status IN ?", []string{model.OrganizationBillingSessionStatusReview, model.OrganizationBillingSessionStatusPending})
	} else {
		query = query.Where("request_id = ? AND idempotency_key = ?", requestId, "request:"+requestId)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return nil, 0, err
	}
	var rows []OrganizationRelayReview
	err := query.Order("id desc").Limit(min(max(limit, 1), 100)).Offset(max(offset, 0)).Find(&rows).Error
	return rows, count, err
}

type OrganizationReviewDecision struct {
	ActualQuota *int   `json:"actual_quota"`
	Evidence    string `json:"evidence"`
}

// ConfirmOrganizationRelay records a reviewed total, never a delta. The
// existing recovery worker performs the debit after this transaction commits.
func ConfirmOrganizationRelay(operatorId, organizationId, sessionId int, review OrganizationReviewDecision, metadata OrganizationAuditRequestMetadata) error {
	evidence := strings.TrimSpace(review.Evidence)
	if sessionId <= 0 || review.ActualQuota == nil || *review.ActualQuota < 0 || *review.ActualQuota > common.MaxQuota || evidence == "" || utf8.RuneCountInString(evidence) > 255 {
		return errors.New("an explicit valid quota and evidence reference are required")
	}
	const action = "billing_review_confirm"
	return runOrganizationBillingTransaction(func(tx *gorm.DB) error {
		var session model.OrganizationBillingSession
		if err := model.LockForUpdate(tx).Where("id = ? AND organization_id = ?", sessionId, organizationId).First(&session).Error; err != nil {
			return err
		}
		org, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorId, organizationId, OrganizationAccessModeAdmin, OrganizationCapabilityAdjustOrganizationQuota)
		if err != nil {
			return err
		}
		if session.SyncActualQuota != nil {
			if *session.SyncActualQuota != *review.ActualQuota {
				return errOrganizationSettlementConflict
			}
			var prior model.OrganizationAuditLog
			err = tx.Where("organization_id = ? AND target_id = ? AND action_type = ? AND operator_user_id = ?", organizationId, sessionId, action, operatorId).First(&prior).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && prior.Reason != sanitizeOrganizationAuditText(evidence) {
				return errOrganizationSettlementConflict
			}
			return err
		}
		now := common.GetTimestamp()
		if session.Status != model.OrganizationBillingSessionStatusReview || session.ExpiresAt <= now {
			return errors.New("organization session is not awaiting review")
		}
		if err := tx.Model(&session).UpdateColumns(map[string]any{
			"status": model.OrganizationBillingSessionStatusPending, "sync_actual_quota": *review.ActualQuota,
			"expires_at": now, "updated_at": now, "error_message": "",
		}).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, org, operatorId, decision.Role, action, "billing_session", sessionId,
			map[string]any{"request_id": session.RequestId, "pre_consumed_quota": session.PreConsumedQuota},
			map[string]any{"actual_quota": *review.ActualQuota}, evidence, metadata)
	})
}
