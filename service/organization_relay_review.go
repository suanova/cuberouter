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
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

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
