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
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"gorm.io/gorm"
)

type InviteView struct {
	model.OrganizationInvite
	InviterUsername    string `json:"inviter_username"`
	InviterDisplayName string `json:"inviter_display_name"`
}

type InviteCreateView struct {
	model.OrganizationInvite
	InviteURL string `json:"invite_url,omitempty"`
}

type RegeneratedInviteLink struct {
	InviteId    int    `json:"invite_id"`
	TargetEmail string `json:"target_email"`
	Role        string `json:"role"`
	InviteURL   string `json:"invite_url"`
	ExpiredAt   int64  `json:"expired_at"`
}

type CreateInviteRequest struct {
	Email          string
	Role           string
	ForceRotate    bool
	IdempotencyKey string
	Models         *[]string
	QuotaLimit     *int
	SendEmail      *bool
}

type normalizedOrganizationInviteRequest struct {
	TargetEmail    string
	Role           string
	IdempotencyKey string
	Models         *[]string
	QuotaLimit     *int
	SendEmail      bool
}

type OrganizationInviteListRequest struct {
	Offset int
	Limit  int
}

type InvitePublicView struct {
	Id                 int    `json:"id"`
	OrganizationId     int    `json:"organization_id"`
	OrganizationName   string `json:"organization_name"`
	OrganizationSlug   string `json:"organization_slug"`
	Role               string `json:"role"`
	TargetEmail        string `json:"target_email"`
	Status             string `json:"status"`
	InviterUserId      int    `json:"inviter_user_id"`
	InviterUsername    string `json:"inviter_username"`
	InviterDisplayName string `json:"inviter_display_name"`
	CurrentUserId      int    `json:"current_user_id"`
	CurrentUserEmail   string `json:"current_user_email"`
	EmailMatched       bool   `json:"email_matched"`
	ExpiredAt          int64  `json:"expired_at"`
}

var sendOrganizationInviteEmail = func(subject string, receiver string, content string) error {
	return common.SendEmailWithTimeout(subject, receiver, content, organizationInviteSMTPTimeout())
}

var (
	ErrOrganizationInviteDeliveryInProgress = errors.New("organization invite delivery in progress")
	ErrOrganizationInviteRecipientRejected  = errors.New("organization invite recipient rejected")
	ErrOrganizationInviteAlreadySent        = errors.New("pending invite already sent")
	ErrOrganizationInviteLinkReplay         = errors.New("invite link must be regenerated after an idempotent replay")
)

type OrganizationInviteDeliveryError struct {
	InviteID       int
	DeliveryStatus string
	InviteURL      string
	ExpiredAt      int64
	Cause          error
}

func (e *OrganizationInviteDeliveryError) Error() string {
	return "organization invite email delivery failed"
}

func (e *OrganizationInviteDeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

const defaultOrganizationInviteTTLSeconds = 7 * 24 * 60 * 60

func organizationInviteExpiredAt(now int64) int64 {
	ttlSeconds := common.GetEnvOrDefault("ORGANIZATION_INVITE_TTL_SECONDS", defaultOrganizationInviteTTLSeconds)
	if ttlSeconds <= 0 {
		return 0
	}
	return now + int64(ttlSeconds)
}

func organizationInviteURL(token string) string {
	return strings.TrimRight(system_setting.ServerAddress, "/") + "/organization/invite/" + token
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

const organizationInviteForceRotateOperation = "organization_invite_force_rotate"
const organizationInviteDeliveryLeaseSeconds int64 = 5 * 60
const organizationInviteDeliveryProcessingTTLSeconds = organizationInviteDeliveryLeaseSeconds
const organizationInviteDeliveryErrorCode = "organization_invite_delivery_failed"

const (
	defaultOrganizationInviteSMTPTimeoutSeconds = 30
	minOrganizationInviteSMTPTimeoutSeconds     = 1
	maxOrganizationInviteSMTPTimeoutSeconds     = 240
)

func organizationInviteSMTPTimeout() time.Duration {
	seconds := common.GetEnvOrDefault("SMTP_TIMEOUT_SECONDS", defaultOrganizationInviteSMTPTimeoutSeconds)
	if seconds < minOrganizationInviteSMTPTimeoutSeconds || seconds > maxOrganizationInviteSMTPTimeoutSeconds {
		common.SysError(fmt.Sprintf("SMTP_TIMEOUT_SECONDS must be between %d and %d, using default value: %d", minOrganizationInviteSMTPTimeoutSeconds, maxOrganizationInviteSMTPTimeoutSeconds, defaultOrganizationInviteSMTPTimeoutSeconds))
		seconds = defaultOrganizationInviteSMTPTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

func organizationInviteDeliveryStatusForError(err error) string {
	var deliveryErr *common.EmailDeliveryError
	if !errors.As(err, &deliveryErr) {
		return model.OrganizationInviteDeliveryUnknown
	}
	if deliveryErr.Stage == common.EmailDeliveryStageRecipient && deliveryErr.SMTPCode >= 500 && deliveryErr.SMTPCode <= 599 {
		return model.OrganizationInviteDeliveryRejected
	}
	if deliveryErr.Stage == common.EmailDeliveryStageContent {
		return model.OrganizationInviteDeliveryUnknown
	}
	return model.OrganizationInviteDeliveryFailed
}

type organizationInviteIdempotencyResult struct {
	InviteId int `json:"invite_id"`
}

type organizationInviteIdempotencyState struct {
	Record         *model.OrganizationIdempotencyRecord
	ReplayInviteId int
	ResumeInviteId int
}

type persistedOrganizationEmailInvite struct {
	Invite              model.OrganizationInvite
	RawToken            string
	IdempotencyRecordId int
	SendEmail           bool
}

func organizationInviteForceRotateRequestHash(operatorUserId, organizationId int, targetEmail string, role string, sendEmail bool, models *[]string, quotaLimit *int) (string, error) {
	var normalizedModels any
	if models != nil {
		normalizedModels = model.MarshalMemberModelAccess(*models)
	}
	payload := map[string]any{
		"operation_type":   organizationInviteForceRotateOperation,
		"operator_user_id": operatorUserId,
		"organization_id":  organizationId,
		"target_email":     targetEmail,
		"role":             role,
		"models":           normalizedModels,
		"quota_limit":      quotaLimit,
	}
	if !sendEmail {
		payload["send_email"] = false
	}
	data, err := common.Marshal(payload)
	if err != nil {
		return "", err
	}
	return common.GenerateHMAC(string(data)), nil
}

func prepareOrganizationInviteForceRotateIdempotencyWithTx(tx *gorm.DB, operatorUserId, organizationId int, idempotencyKey string, requestHash string, now int64) (*organizationInviteIdempotencyState, error) {
	var existing model.OrganizationIdempotencyRecord
	err := model.LockForUpdate(tx).Where("idempotency_key = ?", idempotencyKey).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		record := &model.OrganizationIdempotencyRecord{
			OrganizationId: organizationId,
			OperationType:  organizationInviteForceRotateOperation,
			IdempotencyKey: idempotencyKey,
			RequestHash:    requestHash,
			Status:         model.OrganizationIdempotencyStatusProcessing,
			CreatedBy:      operatorUserId,
			ExpiresAt:      now + organizationInviteDeliveryProcessingTTLSeconds,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(record).Error; err != nil {
			return nil, err
		}
		return &organizationInviteIdempotencyState{Record: record}, nil
	}
	if err != nil {
		return nil, err
	}
	if existing.OrganizationId != organizationId || existing.CreatedBy != operatorUserId || existing.OperationType != organizationInviteForceRotateOperation || existing.RequestHash != requestHash {
		return nil, errors.New("organization idempotency conflict")
	}
	var result organizationInviteIdempotencyResult
	if err := common.Unmarshal([]byte(existing.ResultJson), &result); err != nil || result.InviteId <= 0 {
		return nil, errors.New("organization idempotency conflict")
	}
	if existing.Status == model.OrganizationIdempotencyStatusSucceeded {
		return &organizationInviteIdempotencyState{Record: &existing, ReplayInviteId: result.InviteId}, nil
	}
	if existing.Status == model.OrganizationIdempotencyStatusProcessing && existing.ExpiresAt > now {
		return nil, errors.New("organization idempotency conflict")
	}
	if existing.Status != model.OrganizationIdempotencyStatusProcessing && existing.Status != model.OrganizationIdempotencyStatusFailed {
		return nil, errors.New("organization idempotency conflict")
	}
	existing.Status = model.OrganizationIdempotencyStatusProcessing
	existing.ErrorCode = ""
	existing.ExpiresAt = now + organizationInviteDeliveryProcessingTTLSeconds
	existing.UpdatedAt = now
	if err := tx.Model(&existing).Select("status", "error_code", "expires_at", "updated_at").Updates(&existing).Error; err != nil {
		return nil, err
	}
	return &organizationInviteIdempotencyState{Record: &existing, ResumeInviteId: result.InviteId}, nil
}

func saveOrganizationInviteIdempotencyProgressWithTx(tx *gorm.DB, record *model.OrganizationIdempotencyRecord, inviteId int, now int64) error {
	if record == nil {
		return nil
	}
	resultJson, err := common.Marshal(organizationInviteIdempotencyResult{InviteId: inviteId})
	if err != nil {
		return err
	}
	record.Status = model.OrganizationIdempotencyStatusProcessing
	record.ResultJson = string(resultJson)
	record.ErrorCode = ""
	record.ExpiresAt = now + organizationInviteDeliveryProcessingTTLSeconds
	record.UpdatedAt = now
	return tx.Model(record).Select("status", "result_json", "error_code", "expires_at", "updated_at").Updates(record).Error
}

func ListOrganizationInvites(operatorUserId, organizationId int, accessMode string) ([]InviteView, error) {
	invites, _, err := ListOrganizationInvitesPaged(operatorUserId, organizationId, accessMode, OrganizationInviteListRequest{})
	return invites, err
}

func ListOrganizationInvitesPaged(operatorUserId, organizationId int, accessMode string, req OrganizationInviteListRequest) ([]InviteView, int64, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, 0, errors.New("invalid organization invite request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return nil, 0, err
	}
	if !actor.Capabilities.CanViewInvites {
		return nil, 0, errors.New("permission denied")
	}
	if actor.Organization.Status == model.OrganizationStatusDissolved && !actor.IsPlatformAdmin {
		return nil, 0, errors.New("organization dissolved")
	}
	now := common.GetTimestamp()
	if _, err := repairStaleOrganizationInviteDeliveries(model.DB, organizationId, now); err != nil {
		return nil, 0, err
	}
	if _, err := repairExpiredOrganizationInvites(model.DB, organizationId, now); err != nil {
		return nil, 0, err
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	inviteTable := model.OrganizationInvite{}.TableName()
	var invites []InviteView
	query := model.DB.Table(inviteTable).
		Select(inviteTable+".*, users.username AS inviter_username, users.display_name AS inviter_display_name").
		Joins("LEFT JOIN users ON users.id = "+inviteTable+".inviter_user_id").
		Where(inviteTable+".organization_id = ?", organizationId)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query = query.Order(inviteTable + ".id desc")
	if req.Limit > 0 {
		query = query.Limit(req.Limit).Offset(req.Offset)
	}
	err = query.Scan(&invites).Error
	return invites, total, err
}

func repairStaleOrganizationInviteDeliveries(tx *gorm.DB, organizationId int, now int64) (int64, error) {
	if tx == nil || organizationId <= 0 {
		return 0, nil
	}
	result := tx.Model(&model.OrganizationInvite{}).
		Where("organization_id = ? AND status IN ? AND delivery_status = ? AND updated_at <= ?", organizationId, []string{model.OrganizationInviteStatusPending, model.OrganizationInviteStatusExpired}, model.OrganizationInviteDeliveryPending, now-organizationInviteDeliveryLeaseSeconds).
		Updates(map[string]any{
			"delivery_status":     model.OrganizationInviteDeliveryUnknown,
			"last_delivery_error": "lease_expired:unknown",
			"updated_at":          now,
		})
	return result.RowsAffected, result.Error
}

func repairExpiredOrganizationInvites(tx *gorm.DB, organizationId int, now int64) (int64, error) {
	if tx == nil || organizationId <= 0 {
		return 0, nil
	}
	result := tx.Model(&model.OrganizationInvite{}).
		Where("organization_id = ? AND status = ? AND expired_at > 0 AND expired_at <= ?", organizationId, model.OrganizationInviteStatusPending, now).
		Updates(map[string]any{
			"status":     model.OrganizationInviteStatusExpired,
			"updated_at": now,
		})
	return result.RowsAffected, result.Error
}

func CreateEmailInvite(operatorUserId, organizationId int, accessMode string, req CreateInviteRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*InviteCreateView, error) {
	persisted, err := persistOrganizationEmailInvite(operatorUserId, organizationId, accessMode, req, auditMetadata...)
	if err != nil {
		return nil, err
	}
	if persisted.RawToken == "" {
		if !persisted.SendEmail {
			return nil, ErrOrganizationInviteLinkReplay
		}
		invite := persisted.Invite
		invite.Token = ""
		return &InviteCreateView{OrganizationInvite: invite}, nil
	}
	if persisted.SendEmail {
		if err := deliverOrganizationEmailInvite(persisted); err != nil {
			return nil, err
		}
	}
	invite := persisted.Invite
	invite.Token = persisted.RawToken
	return &InviteCreateView{OrganizationInvite: invite, InviteURL: organizationInviteURL(persisted.RawToken)}, nil
}

func normalizeOrganizationInviteRequest(req CreateInviteRequest) (normalizedOrganizationInviteRequest, error) {
	targetEmail := NormalizeEmail(req.Email)
	if targetEmail == "" || !strings.Contains(targetEmail, "@") {
		return normalizedOrganizationInviteRequest{}, errors.New("invalid invite email")
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = model.OrganizationRoleMember
	}
	if role != model.OrganizationRoleAdmin && role != model.OrganizationRoleMember {
		return normalizedOrganizationInviteRequest{}, errors.New("invalid organization member role")
	}
	if req.Models != nil {
		if err := model.ValidateMemberModelAccess(*req.Models); err != nil {
			return normalizedOrganizationInviteRequest{}, err
		}
	}
	if req.QuotaLimit != nil && *req.QuotaLimit < 0 {
		return normalizedOrganizationInviteRequest{}, errors.New("organization member quota limit must not be negative")
	}
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if req.ForceRotate {
		var err error
		idempotencyKey, err = requireOrganizationIdempotencyKey(idempotencyKey)
		if err != nil {
			return normalizedOrganizationInviteRequest{}, err
		}
	}
	return normalizedOrganizationInviteRequest{
		TargetEmail:    targetEmail,
		Role:           role,
		IdempotencyKey: idempotencyKey,
		Models:         req.Models,
		QuotaLimit:     req.QuotaLimit,
		SendEmail:      req.SendEmail == nil || *req.SendEmail,
	}, nil
}

func persistOrganizationEmailInvite(operatorUserId, organizationId int, accessMode string, req CreateInviteRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*persistedOrganizationEmailInvite, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization invite request")
	}
	normalized, err := normalizeOrganizationInviteRequest(req)
	if err != nil {
		return nil, err
	}
	targetEmail, role, idempotencyKey := normalized.TargetEmail, normalized.Role, normalized.IdempotencyKey
	var requestHash string
	if req.ForceRotate {
		requestHash, err = organizationInviteForceRotateRequestHash(operatorUserId, organizationId, targetEmail, role, normalized.SendEmail, normalized.Models, normalized.QuotaLimit)
		if err != nil {
			return nil, err
		}
	}
	now := common.GetTimestamp()
	var persisted *persistedOrganizationEmailInvite
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageInvitations)
		if err != nil {
			return err
		}
		if decision.Role == OrganizationPolicyRolePlatformAdmin || decision.Role == OrganizationPolicyRolePlatformRoot {
			return errors.New("permission denied")
		}
		if normalized.Models != nil && !decision.HasCapability(OrganizationCapabilityManageMemberModels) {
			return errors.New("permission denied")
		}
		if normalized.QuotaLimit != nil && !decision.HasCapability(OrganizationCapabilityManageMemberQuotas) {
			return errors.New("permission denied")
		}
		if _, err := repairStaleOrganizationInviteDeliveries(tx, organizationId, now); err != nil {
			return err
		}
		expiredAt := organizationInviteExpiredAt(now)
		var existingInvite model.OrganizationInvite
		hasExistingInvite := false
		existingPendingInvite := false
		auditAction := organizationAuditActionInviteCreate
		if !normalized.SendEmail {
			auditAction = organizationAuditActionInviteLinkCreate
		}
		auditReason := ""
		err = model.LockForUpdate(tx).Where("organization_id = ? AND target_email = ?", organizationId, targetEmail).First(&existingInvite).Error
		if err == nil {
			hasExistingInvite = true
			if NormalizeEmail(existingInvite.TargetEmail) != targetEmail {
				return errors.New("organization idempotency conflict")
			}
			if existingInvite.Status == model.OrganizationInviteStatusPending && (existingInvite.ExpiredAt == 0 || existingInvite.ExpiredAt > now) {
				existingPendingInvite = true
				switch existingInvite.DeliveryStatus {
				case model.OrganizationInviteDeliveryPending:
					return ErrOrganizationInviteDeliveryInProgress
				case model.OrganizationInviteDeliveryRejected:
					if normalized.SendEmail {
						return ErrOrganizationInviteRecipientRejected
					}
				case model.OrganizationInviteDeliverySent:
					if !req.ForceRotate {
						return ErrOrganizationInviteAlreadySent
					}
				}
				if normalized.SendEmail {
					auditAction = organizationAuditActionInviteResend
					if req.ForceRotate {
						auditReason = "resend"
					} else {
						auditReason = "retry delivery"
					}
				}
			} else {
				if normalized.SendEmail {
					auditAction = organizationAuditActionInviteReopen
				}
				auditReason = "reopen from " + existingInvite.Status
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var idempotencyState *organizationInviteIdempotencyState
		if req.ForceRotate {
			idempotencyState, err = prepareOrganizationInviteForceRotateIdempotencyWithTx(tx, operatorUserId, organizationId, idempotencyKey, requestHash, now)
			if err != nil {
				return err
			}
			if idempotencyState.ReplayInviteId > 0 {
				if !hasExistingInvite || existingInvite.Id != idempotencyState.ReplayInviteId {
					return errors.New("organization idempotency conflict")
				}
				existingInvite.Token = ""
				persisted = &persistedOrganizationEmailInvite{Invite: existingInvite, IdempotencyRecordId: idempotencyState.Record.Id, SendEmail: normalized.SendEmail}
				return nil
			}
			if idempotencyState.ResumeInviteId > 0 && (!hasExistingInvite || existingInvite.Id != idempotencyState.ResumeInviteId) {
				return errors.New("organization idempotency conflict")
			}
		}
		if normalized.QuotaLimit != nil && *normalized.QuotaLimit > 0 {
			needsBudgetCheck := true
			if existingPendingInvite && existingInvite.QuotaLimit != nil && *normalized.QuotaLimit <= *existingInvite.QuotaLimit {
				needsBudgetCheck = false
			}
			if needsBudgetCheck {
				allocated, err := sumOrganizationMemberQuotaLimits(tx, organization)
				if err != nil {
					return err
				}
				if err := validateMemberQuotaBudget(allocated, 0, *normalized.QuotaLimit, organization.Quota); err != nil {
					return err
				}
			}
		}
		var existingUser model.User
		if err := tx.Select("id").Where("LOWER(email) = ?", targetEmail).First(&existingUser).Error; err == nil {
			var existingMember model.OrganizationMember
			if err := tx.Where("organization_id = ? AND user_id = ? AND status IN ?", organizationId, existingUser.Id, []string{model.OrganizationMemberStatusActive, model.OrganizationMemberStatusDisabled}).First(&existingMember).Error; err == nil {
				return errors.New("user already joined organization")
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		token, err := generateOrganizationInviteToken()
		if err != nil {
			return err
		}
		if hasExistingInvite {
			before := existingInvite
			existingInvite.Type = model.OrganizationInviteTypeEmail
			existingInvite.Role = role
			existingInvite.Token = token
			existingInvite.TokenHash = model.HashOrganizationInviteToken(token)
			existingInvite.Status = model.OrganizationInviteStatusPending
			existingInvite.InviterUserId = operatorUserId
			existingInvite.AcceptedUserId = 0
			existingInvite.UpdatedAt = now
			existingInvite.ExpiredAt = expiredAt
			existingInvite.AcceptedAt = 0
			existingInvite.RevokedAt = 0
			existingInvite.Reason = ""
			if normalized.SendEmail {
				existingInvite.DeliveryStatus = model.OrganizationInviteDeliveryPending
				existingInvite.DeliveryAttempts++
			} else {
				existingInvite.DeliveryStatus = model.OrganizationInviteDeliveryLinkOnly
			}
			existingInvite.LastDeliveryError = ""
			existingInvite.DeliveredAt = 0
			updateColumns := []string{"type", "role", "token_hash", "status", "inviter_user_id", "accepted_user_id", "updated_at", "expired_at", "accepted_at", "revoked_at", "reason", "delivery_status", "delivery_attempts", "last_delivery_error", "delivered_at"}
			if normalized.Models != nil {
				raw := model.MarshalMemberModelAccess(*normalized.Models)
				existingInvite.ModelAccess = &raw
				updateColumns = append(updateColumns, "model_access")
			}
			if normalized.QuotaLimit != nil {
				existingInvite.QuotaLimit = normalized.QuotaLimit
				updateColumns = append(updateColumns, "quota_limit")
			}
			if err := tx.Model(&existingInvite).Select(updateColumns).Updates(&existingInvite).Error; err != nil {
				return err
			}
			if err := recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, auditAction, "invite", existingInvite.Id, before, existingInvite, auditReason, auditMetadata...); err != nil {
				return err
			}
			if idempotencyState != nil {
				if err := saveOrganizationInviteIdempotencyProgressWithTx(tx, idempotencyState.Record, existingInvite.Id, now); err != nil {
					return err
				}
				if !normalized.SendEmail {
					if err := completeOrganizationInviteDeliveryIdempotencyWithTx(tx, idempotencyState.Record.Id, existingInvite.Id, now); err != nil {
						return err
					}
				}
			}
			persisted = &persistedOrganizationEmailInvite{Invite: existingInvite, RawToken: token, SendEmail: normalized.SendEmail}
			if idempotencyState != nil {
				persisted.IdempotencyRecordId = idempotencyState.Record.Id
			}
			return nil
		}
		deliveryStatus := model.OrganizationInviteDeliveryPending
		deliveryAttempts := 1
		if !normalized.SendEmail {
			deliveryStatus = model.OrganizationInviteDeliveryLinkOnly
			deliveryAttempts = 0
		}
		candidate := &model.OrganizationInvite{OrganizationId: organizationId, Type: model.OrganizationInviteTypeEmail, TargetEmail: targetEmail, Role: role, Token: token, TokenHash: model.HashOrganizationInviteToken(token), Status: model.OrganizationInviteStatusPending, InviterUserId: operatorUserId, CreatedAt: now, UpdatedAt: now, ExpiredAt: expiredAt, DeliveryStatus: deliveryStatus, DeliveryAttempts: deliveryAttempts}
		if normalized.Models != nil {
			raw := model.MarshalMemberModelAccess(*normalized.Models)
			candidate.ModelAccess = &raw
		}
		if normalized.QuotaLimit != nil {
			candidate.QuotaLimit = normalized.QuotaLimit
		}
		if err := tx.Create(candidate).Error; err != nil {
			return err
		}
		if err := recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, auditAction, "invite", candidate.Id, nil, candidate, "", auditMetadata...); err != nil {
			return err
		}
		if idempotencyState != nil {
			if err := saveOrganizationInviteIdempotencyProgressWithTx(tx, idempotencyState.Record, candidate.Id, now); err != nil {
				return err
			}
			if !normalized.SendEmail {
				if err := completeOrganizationInviteDeliveryIdempotencyWithTx(tx, idempotencyState.Record.Id, candidate.Id, now); err != nil {
					return err
				}
			}
		}
		persisted = &persistedOrganizationEmailInvite{Invite: *candidate, RawToken: token, SendEmail: normalized.SendEmail}
		if idempotencyState != nil {
			persisted.IdempotencyRecordId = idempotencyState.Record.Id
		}
		return nil
	})
	return persisted, err
}

func deliverOrganizationEmailInvite(persisted *persistedOrganizationEmailInvite) error {
	if persisted == nil || persisted.Invite.Id <= 0 || persisted.RawToken == "" {
		return errors.New("invalid organization invite delivery")
	}
	var lifecycleErr error
	var subject string
	var receiver string
	var content string
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var organization model.Organization
		if err := model.LockForUpdate(tx).Where("id = ?", persisted.Invite.OrganizationId).First(&organization).Error; err != nil {
			return err
		}
		var invite model.OrganizationInvite
		if err := model.LockForUpdate(tx).Where("id = ? AND organization_id = ?", persisted.Invite.Id, organization.Id).First(&invite).Error; err != nil {
			return err
		}
		now := common.GetTimestamp()
		if organization.Status == model.OrganizationStatusDissolved {
			if invite.Status == model.OrganizationInviteStatusPending {
				invite.Status = model.OrganizationInviteStatusRevoked
				invite.RevokedAt = now
				invite.UpdatedAt = now
				if err := tx.Model(&invite).Select("status", "revoked_at", "updated_at").Updates(&invite).Error; err != nil {
					return err
				}
			}
			persisted.Invite = invite
			lifecycleErr = errors.New("organization dissolved")
			return nil
		}
		if organization.Status != model.OrganizationStatusActive {
			lifecycleErr = errors.New("organization disabled")
			return nil
		}
		if invite.Status != model.OrganizationInviteStatusPending {
			return errors.New("invite is not pending")
		}
		if invite.TokenHash != model.HashOrganizationInviteToken(persisted.RawToken) {
			return errors.New("organization idempotency conflict")
		}
		if invite.DeliveryStatus == model.OrganizationInviteDeliverySent {
			persisted.Invite = invite
			return nil
		}
		if invite.DeliveryStatus != model.OrganizationInviteDeliveryPending {
			return errors.New("organization invite delivery is not pending")
		}
		inviteURL := organizationInviteURL(persisted.RawToken)
		var inviter model.User
		_ = tx.Select("username", "display_name").Where("id = ?", invite.InviterUserId).First(&inviter).Error
		inviterName := strings.TrimSpace(inviter.DisplayName)
		if inviterName == "" {
			inviterName = strings.TrimSpace(inviter.Username)
		}
		subject = common.WrapBilingualSubject(
			fmt.Sprintf("You're invited to join %s on %s", organization.Name, common.SystemName),
			fmt.Sprintf("邀请您加入 %s", organization.Name),
		)
		receiver = invite.TargetEmail
		content = buildOrganizationInviteEmailContent(organizationInviteEmailData{
			SystemName:       common.SystemName,
			OrganizationName: organization.Name,
			Role:             invite.Role,
			InviterName:      inviterName,
			InviteURL:        inviteURL,
			SignupURL:        strings.TrimRight(system_setting.ServerAddress, "/") + "/sign-up",
			TargetEmail:      invite.TargetEmail,
			ExpiresAt:        invite.ExpiredAt,
		})
		persisted.Invite = invite
		return nil
	})
	if err != nil {
		return err
	}
	if lifecycleErr != nil || subject == "" {
		return lifecycleErr
	}
	if sendErr := sendOrganizationInviteEmail(subject, receiver, content); sendErr != nil {
		deliveryStatus := organizationInviteDeliveryStatusForError(sendErr)
		if err := finalizeOrganizationInviteDelivery(persisted, deliveryStatus, organizationInviteDeliveryErrorSummary(sendErr, deliveryStatus), 0); err != nil {
			return err
		}
		return &OrganizationInviteDeliveryError{
			InviteID:       persisted.Invite.Id,
			DeliveryStatus: deliveryStatus,
			InviteURL:      organizationInviteURL(persisted.RawToken),
			ExpiredAt:      persisted.Invite.ExpiredAt,
			Cause:          sendErr,
		}
	}
	return finalizeOrganizationInviteDelivery(persisted, model.OrganizationInviteDeliverySent, "", common.GetTimestamp())
}

func completeOrganizationInviteDeliveryIdempotencyWithTx(tx *gorm.DB, recordId, inviteId int, now int64) error {
	if recordId <= 0 {
		return nil
	}
	var record model.OrganizationIdempotencyRecord
	if err := model.LockForUpdate(tx).Where("id = ?", recordId).First(&record).Error; err != nil {
		return err
	}
	if record.Status == model.OrganizationIdempotencyStatusSucceeded {
		return nil
	}
	if record.OperationType != organizationInviteForceRotateOperation || record.Status != model.OrganizationIdempotencyStatusProcessing {
		return errors.New("organization idempotency conflict")
	}
	resultJson, err := common.Marshal(organizationInviteIdempotencyResult{InviteId: inviteId})
	if err != nil {
		return err
	}
	record.Status = model.OrganizationIdempotencyStatusSucceeded
	record.ResultJson = string(resultJson)
	record.ErrorCode = ""
	record.ExpiresAt = 0
	record.UpdatedAt = now
	return tx.Model(&record).Select("status", "result_json", "error_code", "expires_at", "updated_at").Updates(&record).Error
}

func finalizeOrganizationInviteDelivery(persisted *persistedOrganizationEmailInvite, deliveryStatus string, errorSummary string, deliveredAt int64) error {
	if persisted == nil || persisted.Invite.Id <= 0 || persisted.RawToken == "" {
		return errors.New("invalid organization invite delivery")
	}
	now := common.GetTimestamp()
	return model.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.OrganizationInvite{}).
			Where("id = ? AND organization_id = ? AND token_hash = ? AND delivery_status = ?", persisted.Invite.Id, persisted.Invite.OrganizationId, model.HashOrganizationInviteToken(persisted.RawToken), model.OrganizationInviteDeliveryPending).
			Updates(map[string]any{
				"delivery_status":     deliveryStatus,
				"last_delivery_error": errorSummary,
				"delivered_at":        deliveredAt,
				"updated_at":          now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("organization idempotency conflict")
		}
		persisted.Invite.DeliveryStatus = deliveryStatus
		persisted.Invite.LastDeliveryError = errorSummary
		persisted.Invite.DeliveredAt = deliveredAt
		persisted.Invite.UpdatedAt = now
		if deliveryStatus == model.OrganizationInviteDeliverySent {
			return completeOrganizationInviteDeliveryIdempotencyWithTx(tx, persisted.IdempotencyRecordId, persisted.Invite.Id, now)
		}
		return failOrganizationInviteDeliveryIdempotencyWithTx(tx, persisted.IdempotencyRecordId, now)
	})
}

func failOrganizationInviteDeliveryIdempotencyWithTx(tx *gorm.DB, recordId int, now int64) error {
	if recordId <= 0 {
		return nil
	}
	var record model.OrganizationIdempotencyRecord
	if err := model.LockForUpdate(tx).Where("id = ?", recordId).First(&record).Error; err != nil {
		return err
	}
	if record.OperationType != organizationInviteForceRotateOperation || record.Status != model.OrganizationIdempotencyStatusProcessing {
		return errors.New("organization idempotency conflict")
	}
	record.Status = model.OrganizationIdempotencyStatusFailed
	record.ErrorCode = organizationInviteDeliveryErrorCode
	record.ExpiresAt = 0
	record.UpdatedAt = now
	return tx.Model(&record).Select("status", "error_code", "expires_at", "updated_at").Updates(&record).Error
}

func organizationInviteDeliveryErrorSummary(err error, deliveryStatus string) string {
	if err == nil {
		return ""
	}
	var deliveryErr *common.EmailDeliveryError
	if !errors.As(err, &deliveryErr) {
		return "unknown:" + deliveryStatus
	}
	stage := strings.TrimSpace(string(deliveryErr.Stage))
	if stage == "" {
		stage = "unknown"
	}
	if deliveryErr.SMTPCode > 0 {
		return fmt.Sprintf("%s:%d:%s", stage, deliveryErr.SMTPCode, deliveryStatus)
	}
	return stage + ":" + deliveryStatus
}

func GetInviteByToken(token string, currentUserId int) (*InvitePublicView, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("invalid invite token")
	}
	var invite model.OrganizationInvite
	if err := model.DB.Where("token_hash IN ?", model.OrganizationInviteTokenHashes(token)).First(&invite).Error; err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	if invite.Status != model.OrganizationInviteStatusPending {
		return nil, errors.New("invite is not pending")
	}
	if invite.ExpiredAt > 0 && invite.ExpiredAt <= now {
		invite.Status = model.OrganizationInviteStatusExpired
		invite.UpdatedAt = now
		if err := model.DB.Model(&invite).Select("status", "updated_at").Updates(&invite).Error; err != nil {
			return nil, err
		}
		return nil, errors.New("invite expired")
	}
	var organization model.Organization
	if err := model.DB.Where("id = ?", invite.OrganizationId).First(&organization).Error; err != nil {
		return nil, err
	}
	var inviter model.User
	_ = model.DB.Select("id", "username", "display_name").Where("id = ?", invite.InviterUserId).First(&inviter).Error
	view := &InvitePublicView{Id: invite.Id, OrganizationId: invite.OrganizationId, OrganizationName: organization.Name, OrganizationSlug: organization.Slug, Role: invite.Role, TargetEmail: invite.TargetEmail, Status: invite.Status, InviterUserId: invite.InviterUserId, InviterUsername: inviter.Username, InviterDisplayName: inviter.DisplayName, CurrentUserId: currentUserId, ExpiredAt: invite.ExpiredAt}
	if currentUserId > 0 {
		var user model.User
		if err := model.DB.Select("id", "email").Where("id = ?", currentUserId).First(&user).Error; err == nil {
			view.CurrentUserEmail = user.Email
			view.EmailMatched = NormalizeEmail(user.Email) == NormalizeEmail(invite.TargetEmail)
		}
	}
	return view, nil
}

func AcceptInvite(token string, userId int, auditMetadata ...OrganizationAuditRequestMetadata) error {
	token = strings.TrimSpace(token)
	if token == "" || userId <= 0 {
		return errors.New("invalid invite acceptance request")
	}
	var lookup struct {
		OrganizationId int
	}
	if err := model.DB.Model(&model.OrganizationInvite{}).Select("organization_id").Where("token_hash IN ?", model.OrganizationInviteTokenHashes(token)).First(&lookup).Error; err != nil {
		return err
	}
	now := common.GetTimestamp()
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var organization model.Organization
		if err := model.LockForUpdate(tx).Where("id = ?", lookup.OrganizationId).First(&organization).Error; err != nil {
			return err
		}
		var invite model.OrganizationInvite
		if err := model.LockForUpdate(tx).Where("organization_id = ? AND token_hash IN ?", organization.Id, model.OrganizationInviteTokenHashes(token)).First(&invite).Error; err != nil {
			return err
		}
		if invite.Status != model.OrganizationInviteStatusPending {
			return errors.New("invite is not pending")
		}
		if invite.ExpiredAt > 0 && invite.ExpiredAt <= now {
			invite.Status = model.OrganizationInviteStatusExpired
			invite.UpdatedAt = now
			if err := tx.Model(&invite).Select("status", "updated_at").Updates(&invite).Error; err != nil {
				return err
			}
			return errors.New("invite expired")
		}
		if organization.Status == model.OrganizationStatusDisabled {
			return errors.New("organization disabled")
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		var user model.User
		if err := tx.Select("id", "email").Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if NormalizeEmail(user.Email) != NormalizeEmail(invite.TargetEmail) {
			return errors.New("invite email mismatch")
		}
		before := invite
		result := tx.Model(&model.OrganizationInvite{}).
			Where("id = ? AND status = ?", invite.Id, model.OrganizationInviteStatusPending).
			Updates(map[string]any{"status": model.OrganizationInviteStatusAccepted, "accepted_user_id": userId, "accepted_at": now, "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("invite is not pending")
		}
		invite.Status = model.OrganizationInviteStatusAccepted
		invite.AcceptedUserId = userId
		invite.AcceptedAt = now
		invite.UpdatedAt = now
		if err := ReactivateOrganizationMember(tx, invite.OrganizationId, userId, invite.Role, invite.InviterUserId, invite.ModelAccess, invite.QuotaLimit); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, userId, organization.Id, OrganizationAccessModeWorkspace, true)
		if err != nil {
			return err
		}
		return recordOrganizationAudit(tx, &organization, userId, actor.OperatorRoleForAudit, organizationAuditActionInviteAccept, "invite", invite.Id, before, invite, "", auditMetadata...)
	})
	if err != nil {
		return err
	}
	// 提交后再失效：事务内删除会被并发读者用提交前的快照回填，而提交后没有第二次
	// 机会；这里与成员增删、组织启停等路径保持同一口径。
	invalidateUserModelAllowListCaches(userId)
	return nil
}

func RegenerateInviteLink(operatorUserId, organizationId int, accessMode string, inviteId int, auditMetadata ...OrganizationAuditRequestMetadata) (*RegeneratedInviteLink, error) {
	if operatorUserId <= 0 || organizationId <= 0 || inviteId <= 0 {
		return nil, errors.New("invalid organization invite request")
	}
	now := common.GetTimestamp()
	var link *RegeneratedInviteLink
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageInvitations)
		if err != nil {
			return err
		}
		if decision.Role == OrganizationPolicyRolePlatformAdmin || decision.Role == OrganizationPolicyRolePlatformRoot {
			return errors.New("permission denied")
		}
		if _, err := repairStaleOrganizationInviteDeliveries(tx, organizationId, now); err != nil {
			return err
		}
		var invite model.OrganizationInvite
		if err := model.LockForUpdate(tx).Where("id = ? AND organization_id = ?", inviteId, organizationId).First(&invite).Error; err != nil {
			return err
		}
		if invite.Status != model.OrganizationInviteStatusPending && invite.Status != model.OrganizationInviteStatusExpired {
			return errors.New("invite is not pending")
		}
		if invite.DeliveryStatus == model.OrganizationInviteDeliveryPending {
			return ErrOrganizationInviteDeliveryInProgress
		}
		token, err := generateOrganizationInviteToken()
		if err != nil {
			return err
		}
		before := invite
		invite.TokenHash = model.HashOrganizationInviteToken(token)
		invite.Status = model.OrganizationInviteStatusPending
		invite.DeliveryStatus = model.OrganizationInviteDeliveryLinkOnly
		invite.LastDeliveryError = ""
		invite.DeliveredAt = 0
		invite.ExpiredAt = organizationInviteExpiredAt(now)
		invite.UpdatedAt = now
		if err := tx.Model(&invite).Select("token_hash", "status", "delivery_status", "last_delivery_error", "delivered_at", "expired_at", "updated_at").Updates(&invite).Error; err != nil {
			return err
		}
		if err := recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionInviteRegenerateLink, "invite", invite.Id, before, invite, "regenerated link", auditMetadata...); err != nil {
			return err
		}
		link = &RegeneratedInviteLink{
			InviteId:    invite.Id,
			TargetEmail: invite.TargetEmail,
			Role:        invite.Role,
			InviteURL:   organizationInviteURL(token),
			ExpiredAt:   invite.ExpiredAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return link, nil
}

func RevokeInvite(operatorUserId, organizationId int, accessMode string, inviteId int, reason string, auditMetadata ...OrganizationAuditRequestMetadata) error {
	if operatorUserId <= 0 || organizationId <= 0 || inviteId <= 0 {
		return errors.New("invalid organization invite request")
	}
	now := common.GetTimestamp()
	return model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageInvitations)
		if err != nil {
			return err
		}
		var invite model.OrganizationInvite
		if err := model.LockForUpdate(tx).Where("id = ? AND organization_id = ?", inviteId, organizationId).First(&invite).Error; err != nil {
			return err
		}
		if invite.Status != model.OrganizationInviteStatusPending {
			return errors.New("only pending invite can be revoked")
		}
		before := invite
		invite.Status = model.OrganizationInviteStatusRevoked
		invite.RevokedAt = now
		invite.UpdatedAt = now
		invite.Reason = strings.TrimSpace(reason)
		if err := tx.Model(&invite).Select("status", "revoked_at", "updated_at", "reason").Updates(&invite).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionInviteRevoke, "invite", invite.Id, before, invite, invite.Reason, auditMetadata...)
	})
}

func generateOrganizationInviteToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

type organizationInviteEmailData struct {
	SystemName       string
	OrganizationName string
	Role             string
	InviterName      string
	InviteURL        string
	SignupURL        string
	TargetEmail      string
	ExpiresAt        int64
}

func buildOrganizationInviteEmailContent(data organizationInviteEmailData) string {
	roleEn, roleZh := "member", "成员"
	if data.Role == model.OrganizationRoleAdmin {
		roleEn, roleZh = "administrator", "管理员"
	}
	inviterEn := strings.TrimSpace(data.InviterName)
	inviterZh := inviterEn
	if inviterEn == "" {
		inviterEn, inviterZh = "An organization administrator", "组织管理员"
	}
	expires := ""
	if data.ExpiresAt > 0 {
		expires = time.Unix(data.ExpiresAt, 0).UTC().Format("2006-01-02 15:04 UTC")
	}
	organization := html.EscapeString(data.OrganizationName)
	system := html.EscapeString(data.SystemName)
	inviterEn = html.EscapeString(inviterEn)
	inviterZh = html.EscapeString(inviterZh)
	targetEmail := html.EscapeString(data.TargetEmail)
	inviteURL := html.EscapeString(data.InviteURL)
	signupURL := html.EscapeString(data.SignupURL)
	expires = html.EscapeString(expires)
	if expires == "" {
		expires = "—"
	}

	enContent := fmt.Sprintf(`<p>Hello, <strong>%s</strong> has invited you to join <strong>%s</strong> on %s as a <strong>%s</strong>.</p>
<p><a href="%s" style="display:inline-block;padding:10px 18px;background:#f97316;color:#ffffff;text-decoration:none;border-radius:6px;font-weight:600;">Accept invitation</a></p>
<p>If you do not have a %s account yet, please <a href="%s">register</a> with this email address (%s) first, then open the invitation link.</p>
<p>This invitation expires on %s. If you were not expecting this invitation, you can safely ignore this email.</p>`,
		inviterEn, organization, system, roleEn, inviteURL, system, signupURL, targetEmail, expires)

	zhContent := fmt.Sprintf(`<p>您好，<strong>%s</strong> 邀请您以 <strong>%s</strong> 身份加入 <strong>%s</strong>（%s）。</p>
<p><a href="%s" style="display:inline-block;padding:10px 18px;background:#f97316;color:#ffffff;text-decoration:none;border-radius:6px;font-weight:600;">接受邀请</a></p>
<p>如果您还没有 %s 账号，请先使用该邮箱（%s）<a href="%s">注册</a>，再打开邀请链接。</p>
<p>邀请有效期至：%s。如果这不是您预期的邀请，请忽略此邮件。</p>`,
		inviterZh, roleZh, organization, system, inviteURL, system, targetEmail, signupURL, expires)

	return common.WrapBilingualContent(enContent, zhContent)
}
