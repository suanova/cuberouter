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
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type OrganizationTokenRequest = model.Token

type OrganizationTokenListRequest struct {
	Offset            int
	Limit             int
	Keyword           string
	Status            int
	ResponsibleUserId int
	Visibility        string
	Group             string
}

type OrganizationTokenBatchCreateRequest struct {
	TokenCount     int
	IdempotencyKey string
	Token          OrganizationTokenRequest
}

type OrganizationTokenBatchCreateResult struct {
	Tokens          []*model.Token `json:"tokens"`
	TokenCount      int            `json:"token_count"`
	SecretAvailable bool           `json:"secret_available"`
}

type OrganizationTokenBatchDeleteRequest struct {
	Ids            []int
	IdempotencyKey string
}

type OrganizationTokenTransferRequest struct {
	ResponsibleUserId int
	Reason            string
}

type UpdateOrganizationTokenResponsibilityRequest struct {
	ResponsibleUserId int
	Reason            string
}

const (
	organizationTokenBatchCreateOperation = "organization_token_batch_create"
	organizationTokenBatchDeleteOperation = "organization_token_batch_delete"
)

var (
	errOrganizationTokenResponsibleUserInactive   = errors.New("responsible user must be active member")
	ErrOrganizationTokenResponsibleMemberDisabled = errors.New("organization token responsible member disabled")
	ErrOrganizationTokenResponsibleUserDisabled   = errors.New("organization token responsible user disabled")
	ErrOrganizationTokenEnableForbidden           = errors.New("organization token enable forbidden")
	ErrOrganizationMemberQuotaExhausted           = errors.New("organization member quota is exhausted")
	ErrOrganizationQuotaUnavailable               = errors.New("organization quota is unavailable")
)

func maxOrganizationTokenQuotaValue() int {
	return int(1000000000 * common.QuotaPerUnit)
}

// ensureOrganizationMemberTokenUsable 在创建前检查成员/组织余额，避免建出注定不可用的 Key。
// 检查顺序与运行期预扣一致：先组织、后成员。
func ensureOrganizationMemberTokenUsable(organization *model.Organization, member *model.OrganizationMember) error {
	if organization == nil || member == nil {
		return errors.New("invalid organization token request")
	}
	if organization.Quota <= 0 || organization.Quota-organization.UsedQuota <= 0 {
		return ErrOrganizationQuotaUnavailable
	}
	if member.QuotaLimit > 0 && member.UsedQuota >= member.QuotaLimit {
		return ErrOrganizationMemberQuotaExhausted
	}
	return nil
}

type organizationTokenBatchCreateIdempotencyResult struct {
	TokenIds   []int `json:"token_ids"`
	TokenCount int   `json:"token_count"`
}

type organizationTokenBatchDeleteIdempotencyResult struct {
	DeletedCount int `json:"deleted_count"`
}

func ListOrganizationTokens(operatorUserId, organizationId int, accessMode string, req OrganizationTokenListRequest) ([]*model.Token, int64, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, 0, errors.New("invalid organization token request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return nil, 0, err
	}
	if actor.Organization.Status == model.OrganizationStatusDissolved && !actor.IsPlatformAdmin {
		return nil, 0, errors.New("organization dissolved")
	}
	if req.Limit <= 0 {
		req.Limit = 20
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	query := model.DB.Model(&model.Token{}).Where("scope_type = ? AND organization_id = ?", model.TokenScopeOrganization, organizationId)
	if !actor.Capabilities.CanViewOrganizationWideData {
		// 控制权跟随使用者：普通成员只看自己负责的 private Key 与 public Key；
		// 创建者身份只做归属展示，不再给予可见性。
		query = query.Where("(visibility <> ? AND responsible_user_id = ?) OR visibility = ?", model.TokenVisibilityPublic, operatorUserId, model.TokenVisibilityPublic)
	} else if req.ResponsibleUserId > 0 {
		query = query.Where("responsible_user_id = ?", req.ResponsibleUserId)
	}
	query, err = applyOrganizationTokenListFilters(query, req, actor.Organization.Group)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var tokens []*model.Token
	if err := query.Order("id desc").Limit(req.Limit).Offset(req.Offset).Find(&tokens).Error; err != nil {
		return nil, 0, err
	}
	for _, token := range tokens {
		model.NormalizeTokenScope(token)
	}
	if err := hydrateOrganizationTokenUserNames(tokens); err != nil {
		return nil, 0, err
	}
	if err := hydrateOrganizationTokenAvailability(tokens); err != nil {
		return nil, 0, err
	}
	return tokens, total, nil
}

func applyOrganizationTokenListFilters(query *gorm.DB, req OrganizationTokenListRequest, organizationGroup string) (*gorm.DB, error) {
	keyword := strings.TrimSpace(req.Keyword)
	if keyword != "" {
		pattern, err := model.SanitizeLikePattern(keyword)
		if err != nil {
			return nil, err
		}
		query = query.Where("name LIKE ? ESCAPE '!'", pattern)
	}
	if req.Status > 0 {
		query = applyOrganizationTokenStatusFilter(query, req.Status)
	}
	visibility := strings.TrimSpace(req.Visibility)
	if visibility != "" {
		if visibility != model.TokenVisibilityPrivate && visibility != model.TokenVisibilityPublic {
			return nil, errors.New("invalid token visibility")
		}
		query = query.Where("visibility = ?", visibility)
	}
	group := strings.TrimSpace(req.Group)
	if group != "" {
		groupClause := clause.Eq{Column: clause.Column{Name: "group"}, Value: group}
		if group == normalizeOrganizationGroup(organizationGroup) {
			query = query.Where(model.DB.Where(groupClause).Or(clause.Eq{Column: clause.Column{Name: "group"}, Value: ""}))
		} else {
			query = query.Where(groupClause)
		}
	}
	return query, nil
}

// 列表的 status 筛选读的是数据库列，展示用的却是读时算出来的有效状态。两者不按同一
// 套规则翻译，就会出现「筛已过期一条都没有，徽标却写着 Expired」。这里把筛选条件按
// organizationTokenEffectiveStatus 的判定展开，让筛选结果和徽标一致。
func applyOrganizationTokenStatusFilter(query *gorm.DB, status int) *gorm.DB {
	now := common.GetTimestamp()
	switch status {
	case common.TokenStatusExpired:
		// 已落库的过期，或落库仍是启用但已过了期限。
		return query.Where(model.DB.Where("status = ?", common.TokenStatusExpired).
			Or("status = ? AND expired_time <> ? AND expired_time < ?", common.TokenStatusEnabled, -1, now))
	case common.TokenStatusEnabled:
		return query.Where("status = ?", common.TokenStatusEnabled).
			Where(model.DB.Where("expired_time = ?", -1).Or("expired_time >= ?", now))
	default:
		return query.Where("status = ?", status)
	}
}

// hydrateOrganizationTokenUserNames 用一次用户查询补全责任人与创建者的用户名/显示名，
// 两者常常是同一人。
func hydrateOrganizationTokenUserNames(tokens []*model.Token) error {
	if len(tokens) == 0 {
		return nil
	}
	userIds := make([]int, 0, len(tokens)*2)
	seen := map[int]bool{}
	for _, token := range tokens {
		if token == nil {
			continue
		}
		for _, userId := range []int{token.ResponsibleUserId, token.CreatorUserId} {
			if userId <= 0 || seen[userId] {
				continue
			}
			seen[userId] = true
			userIds = append(userIds, userId)
		}
	}
	if len(userIds) == 0 {
		return nil
	}
	var users []model.User
	if err := model.DB.Select("id", "username", "display_name").Where("id IN ?", userIds).Find(&users).Error; err != nil {
		return err
	}
	userById := make(map[int]model.User, len(users))
	for _, user := range users {
		userById[user.Id] = user
	}
	for _, token := range tokens {
		if user, ok := userById[token.ResponsibleUserId]; ok {
			token.ResponsibleUsername = user.Username
			token.ResponsibleDisplayName = user.DisplayName
		}
		if user, ok := userById[token.CreatorUserId]; ok {
			token.CreatorUsername = user.Username
			token.CreatorDisplayName = user.DisplayName
		}
	}
	return nil
}

func hydrateOrganizationTokenAvailability(tokens []*model.Token) error {
	if len(tokens) == 0 {
		return nil
	}
	tokenIds := make([]int, 0, len(tokens))
	for _, token := range tokens {
		if token != nil && token.Id > 0 {
			tokenIds = append(tokenIds, token.Id)
		}
	}
	if len(tokenIds) == 0 {
		return nil
	}
	var blockers []model.OrganizationTokenSystemBlocker
	if err := model.DB.Where("token_id IN ? AND status = ?", tokenIds, model.OrganizationTokenBlockerStatusActive).Order("id asc").Find(&blockers).Error; err != nil {
		return err
	}
	blockersByTokenId := make(map[int][]model.OrganizationTokenSystemBlocker, len(blockers))
	for _, blocker := range blockers {
		blockersByTokenId[blocker.TokenId] = append(blockersByTokenId[blocker.TokenId], blocker)
	}
	for _, token := range tokens {
		if token == nil {
			continue
		}
		applyOrganizationTokenAvailability(token, blockersByTokenId[token.Id])
		// 组织 Key 完整 secret 在列表和详情每次都返回，masked 预览仅用于展示。
		fillOrganizationTokenKeyPreview(token)
	}
	return nil
}

// organizationTokenEffectiveStatus 是组织 Key 对外的有效状态。
//
// token.status 落在库里，而 model.ValidateUserToken 只在未启用 Redis 时才把过期状态
// 写回数据库；开着 Redis 的部署里过期 Key 会一直停在 Enabled，列表于是把一把请求必然
// 401 的 Key 显示成可用。是否过期读时按 ValidateUserToken 的同一套判定算出来，落库的
// 那一列不动。停用是人的决定，优先于过期——管理员不该看到一个自己没设过的状态。
func organizationTokenEffectiveStatus(token *model.Token) int {
	if token == nil {
		return 0
	}
	if token.Status == common.TokenStatusEnabled && token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
		return common.TokenStatusExpired
	}
	return token.Status
}

func applyOrganizationTokenAvailability(token *model.Token, blockers []model.OrganizationTokenSystemBlocker) {
	if token == nil {
		return
	}
	token.UnavailableReasons = nil
	token.DisabledBySystems = false
	token.SystemDisabledReason = ""
	token.SystemDisabledRefId = 0
	token.SystemDisabledAt = 0
	token.Status = organizationTokenEffectiveStatus(token)
	if len(blockers) == 0 {
		return
	}
	for _, blocker := range blockers {
		token.UnavailableReasons = append(token.UnavailableReasons, blocker.Reason)
	}
	blocker := selectedOrganizationTokenSystemBlocker(blockers)
	if organizationTokenBlockerReasonIsSystem(blocker.Reason) {
		token.DisabledBySystems = true
		token.SystemDisabledReason = blocker.Reason
		token.SystemDisabledRefId = blocker.RefId
		token.SystemDisabledAt = blocker.DisabledAt
	}
}

func organizationTokenBatchCreateRequestHash(operatorUserId, organizationId int, req OrganizationTokenBatchCreateRequest) (string, error) {
	data, err := common.Marshal(map[string]any{
		"operation_type":       organizationTokenBatchCreateOperation,
		"operator_user_id":     operatorUserId,
		"organization_id":      organizationId,
		"token_count":          req.TokenCount,
		"name":                 strings.TrimSpace(req.Token.Name),
		"expired_time":         req.Token.ExpiredTime,
		"remain_quota":         req.Token.RemainQuota,
		"unlimited_quota":      req.Token.UnlimitedQuota,
		"model_limits_enabled": req.Token.ModelLimitsEnabled,
		"model_limits":         req.Token.ModelLimits,
		"allow_ips":            organizationTokenAllowIpsValue(req.Token.AllowIps),
		"group":                req.Token.Group,
		"cross_group_retry":    req.Token.CrossGroupRetry,
		"visibility":           normalizeOrganizationTokenVisibility(req.Token.Visibility),
		"responsible_user_id":  req.Token.ResponsibleUserId,
	})
	if err != nil {
		return "", err
	}
	return common.GenerateHMAC(string(data)), nil
}

func organizationTokenBatchDeleteRequestHash(operatorUserId, organizationId int, ids []int) (string, error) {
	data, err := common.Marshal(map[string]any{
		"operation_type":   organizationTokenBatchDeleteOperation,
		"operator_user_id": operatorUserId,
		"organization_id":  organizationId,
		"ids":              ids,
	})
	if err != nil {
		return "", err
	}
	return common.GenerateHMAC(string(data)), nil
}

func organizationTokenAllowIpsValue(allowIps *string) string {
	if allowIps == nil {
		return ""
	}
	return *allowIps
}

func prepareOrganizationTokenBatchCreateIdempotencyWithTx(tx *gorm.DB, operatorUserId, organizationId int, idempotencyKey string, requestHash string) (*OrganizationTokenBatchCreateResult, *model.OrganizationIdempotencyRecord, error) {
	state, err := prepareOrganizationIdempotencyWithTx(tx, operatorUserId, organizationId, organizationTokenBatchCreateOperation, idempotencyKey, requestHash)
	if err != nil {
		return nil, nil, err
	}
	if state.Replayed {
		var result organizationTokenBatchCreateIdempotencyResult
		if err := common.Unmarshal([]byte(state.Record.ResultJson), &result); err != nil || result.TokenCount <= 0 {
			return nil, nil, errors.New("organization idempotency conflict")
		}
		tokens, err := loadOrganizationTokenIdempotencySummaryWithTx(tx, organizationId, result.TokenIds)
		if err != nil {
			return nil, nil, err
		}
		return &OrganizationTokenBatchCreateResult{Tokens: tokens, TokenCount: result.TokenCount, SecretAvailable: true}, nil, nil
	}
	return nil, state.Record, nil
}

func completeOrganizationTokenBatchCreateIdempotencyWithTx(tx *gorm.DB, record *model.OrganizationIdempotencyRecord, tokenIds []int, tokenCount int) error {
	if record == nil {
		return nil
	}
	return completeOrganizationIdempotencyWithTx(tx, &organizationIdempotencyState{Record: record}, organizationTokenBatchCreateIdempotencyResult{TokenIds: tokenIds, TokenCount: tokenCount})
}

func loadOrganizationTokenIdempotencySummaryWithTx(tx *gorm.DB, organizationId int, tokenIds []int) ([]*model.Token, error) {
	tokens := make([]*model.Token, 0, len(tokenIds))
	if len(tokenIds) == 0 {
		return tokens, nil
	}
	var stored []model.Token
	if err := tx.Unscoped().Where("scope_type = ? AND organization_id = ? AND id IN ?", model.TokenScopeOrganization, organizationId, tokenIds).Find(&stored).Error; err != nil {
		return nil, err
	}
	byId := make(map[int]*model.Token, len(stored))
	for i := range stored {
		model.NormalizeTokenScope(&stored[i])
		// 组织 Key 完整 secret 在列表和详情每次都返回，仅额外补全 masked 预览用于展示。
		fillOrganizationTokenKeyPreview(&stored[i])
		byId[stored[i].Id] = &stored[i]
	}
	for _, tokenId := range tokenIds {
		token, ok := byId[tokenId]
		if !ok {
			token = &model.Token{Id: tokenId, ScopeType: model.TokenScopeOrganization, ScopeId: organizationId, OrganizationId: organizationId, Visibility: model.TokenVisibilityPrivate}
		}
		tokens = append(tokens, token)
	}
	return tokens, nil
}

func ensureOrganizationTokenReplayViewAllowed(actor *OrganizationActorContext, tokens []*model.Token) error {
	for _, token := range tokens {
		if !organizationPolicyCanViewTokenResource(actor, token) {
			return errors.New("permission denied")
		}
	}
	return nil
}

func prepareOrganizationTokenBatchDeleteIdempotencyWithTx(tx *gorm.DB, operatorUserId, organizationId int, idempotencyKey string, requestHash string) (int, *model.OrganizationIdempotencyRecord, error) {
	state, err := prepareOrganizationIdempotencyWithTx(tx, operatorUserId, organizationId, organizationTokenBatchDeleteOperation, idempotencyKey, requestHash)
	if err != nil {
		return 0, nil, err
	}
	if state.Replayed {
		var result organizationTokenBatchDeleteIdempotencyResult
		if err := common.Unmarshal([]byte(state.Record.ResultJson), &result); err != nil || result.DeletedCount < 0 {
			return 0, nil, errors.New("organization idempotency conflict")
		}
		return result.DeletedCount, nil, nil
	}
	return 0, state.Record, nil
}

func completeOrganizationTokenBatchDeleteIdempotencyWithTx(tx *gorm.DB, record *model.OrganizationIdempotencyRecord, deletedCount int) error {
	if record == nil {
		return nil
	}
	return completeOrganizationIdempotencyWithTx(tx, &organizationIdempotencyState{Record: record}, organizationTokenBatchDeleteIdempotencyResult{DeletedCount: deletedCount})
}

func normalizeOrganizationTokenBatchDeleteIds(rawIds []int) ([]int, error) {
	seen := map[int]bool{}
	ids := make([]int, 0, len(rawIds))
	for _, id := range rawIds {
		if id <= 0 {
			return nil, errors.New("invalid token id")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids, nil
}

func GetOrganizationToken(operatorUserId, organizationId int, accessMode string, tokenId int) (*model.Token, error) {
	if operatorUserId <= 0 || organizationId <= 0 || tokenId <= 0 {
		return nil, errors.New("invalid organization token request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return nil, err
	}
	if actor.Organization.Status == model.OrganizationStatusDissolved && !actor.IsPlatformAdmin {
		return nil, errors.New("organization dissolved")
	}
	token, err := getOrganizationTokenWithTx(model.DB, organizationId, tokenId)
	if err != nil {
		return nil, err
	}
	if err := hydrateOrganizationTokenAvailability([]*model.Token{token}); err != nil {
		return nil, err
	}
	if !organizationPolicyCanViewTokenResource(actor, token) {
		return nil, gorm.ErrRecordNotFound
	}
	return token, nil
}

func isRestrictedOrganizationTokenActor(actor *OrganizationActorContext) bool {
	return actor != nil && !actor.Capabilities.CanManageAllTokens && !actor.IsPlatformAdmin
}

// normalizeOrganizationMemberTokenRequest 把普通成员建 Key 的受控字段覆盖为安全默认值。
// 调用方必须传入锁定的责任成员行：额度取组织配置的默认值，0 表示不限额度。
func normalizeOrganizationMemberTokenRequest(req *OrganizationTokenRequest, organization *model.Organization, member *model.OrganizationMember) error {
	if err := ensureOrganizationMemberTokenUsable(organization, member); err != nil {
		return err
	}
	emptyAllowIps := ""
	req.ExpiredTime = -1
	req.RemainQuota = organization.DefaultMemberTokenQuota
	req.UnlimitedQuota = organization.DefaultMemberTokenQuota == 0
	req.ModelLimitsEnabled = false
	req.ModelLimits = ""
	req.AllowIps = &emptyAllowIps
	req.Group = ""
	req.CrossGroupRetry = false
	req.Visibility = model.TokenVisibilityPrivate
	req.ResponsibleUserId = member.UserId
	return nil
}

func CreateOrganizationToken(operatorUserId, organizationId int, accessMode string, req OrganizationTokenRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*model.Token, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization token request")
	}
	key, err := common.GenerateKey()
	if err != nil {
		return nil, errors.New("failed to generate token")
	}
	now := common.GetTimestamp()
	var created model.Token
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if organizationActorHasPlatformAuthority(actor) {
			return errors.New("permission denied")
		}
		if !actor.Capabilities.CanManageAllTokens && req.ResponsibleUserId != 0 && req.ResponsibleUserId != operatorUserId {
			return errors.New("permission denied")
		}
		if err := ensureOrganizationTokenVisibilityAllowed(actor.Capabilities.CanManageAllTokens, req.Visibility); err != nil {
			return err
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		responsibleUserId := req.ResponsibleUserId
		if responsibleUserId == 0 {
			if organizationActorHasPlatformAuthority(actor) {
				return errors.New("responsible user is required")
			}
			responsibleUserId = operatorUserId
		}
		responsibleMember, err := ensureOrganizationTokenResponsibleUserWithTx(tx, organization, normalizeOrganizationTokenVisibility(req.Visibility), responsibleUserId)
		if err != nil {
			return err
		}
		if isRestrictedOrganizationTokenActor(actor) {
			if err := normalizeOrganizationMemberTokenRequest(&req, organization, responsibleMember); err != nil {
				return err
			}
			responsibleUserId = responsibleMember.UserId
		}
		if err := validateOrganizationTokenRequest(req, false); err != nil {
			return err
		}
		if err := validateOrganizationTokenGroup(organization.Group, req.Group); err != nil {
			return err
		}
		if err := ensureOrganizationTokenModelLimitsWithinMemberAccess(responsibleUserId, req); err != nil {
			return err
		}
		count, err := countOrganizationTokensWithTx(tx, organizationId)
		if err != nil {
			return err
		}
		maxTokens := operation_setting.GetMaxUserTokens()
		if int(count) >= maxTokens {
			return errors.New("organization token limit reached")
		}
		created = model.Token{
			UserId:             responsibleUserId,
			Name:               strings.TrimSpace(req.Name),
			Key:                key,
			Status:             common.TokenStatusEnabled,
			CreatedTime:        now,
			AccessedTime:       now,
			ExpiredTime:        req.ExpiredTime,
			RemainQuota:        req.RemainQuota,
			UnlimitedQuota:     req.UnlimitedQuota,
			ModelLimitsEnabled: req.ModelLimitsEnabled,
			ModelLimits:        req.ModelLimits,
			AllowIps:           req.AllowIps,
			Group:              req.Group,
			CrossGroupRetry:    req.CrossGroupRetry,
			ScopeType:          model.TokenScopeOrganization,
			ScopeId:            organizationId,
			Visibility:         normalizeOrganizationTokenVisibility(req.Visibility),
			OrganizationId:     organizationId,
			CreatorUserId:      operatorUserId,
			ResponsibleUserId:  responsibleUserId,
			UpdatedAt:          now,
		}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenCreate, "token", created.Id, nil, created, "", auditMetadata...)
	})
	if err != nil {
		return nil, err
	}
	model.NormalizeTokenScope(&created)
	return &created, nil
}

func BatchCreateOrganizationTokens(operatorUserId, organizationId int, accessMode string, req OrganizationTokenBatchCreateRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*OrganizationTokenBatchCreateResult, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization token request")
	}
	var err error
	req.IdempotencyKey, err = requireOrganizationIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	if req.TokenCount <= 0 {
		req.TokenCount = 1
	}
	if req.TokenCount > 100 {
		return nil, errors.New("token count exceeds maximum")
	}
	requestHash, err := organizationTokenBatchCreateRequestHash(operatorUserId, organizationId, req)
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	created := make([]*model.Token, 0, req.TokenCount)
	var replayResult *OrganizationTokenBatchCreateResult
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if organizationActorHasPlatformAuthority(actor) {
			return errors.New("permission denied")
		}
		if !actor.Capabilities.CanManageAllTokens && req.Token.ResponsibleUserId != 0 && req.Token.ResponsibleUserId != operatorUserId {
			return errors.New("permission denied")
		}
		if err := ensureOrganizationTokenVisibilityAllowed(actor.Capabilities.CanManageAllTokens, req.Token.Visibility); err != nil {
			return err
		}
		if isRestrictedOrganizationTokenActor(actor) && req.TokenCount > 1 {
			return errors.New("member cannot create multiple keys at once")
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		var idempotencyRecord *model.OrganizationIdempotencyRecord
		if req.IdempotencyKey != "" {
			result, record, err := prepareOrganizationTokenBatchCreateIdempotencyWithTx(tx, operatorUserId, organizationId, req.IdempotencyKey, requestHash)
			if err != nil {
				return err
			}
			if result != nil {
				if err := ensureOrganizationTokenReplayViewAllowed(actor, result.Tokens); err != nil {
					return err
				}
				replayResult = result
				return nil
			}
			idempotencyRecord = record
		}
		responsibleUserId := req.Token.ResponsibleUserId
		if responsibleUserId == 0 {
			if organizationActorHasPlatformAuthority(actor) {
				return errors.New("responsible user is required")
			}
			responsibleUserId = operatorUserId
		}
		responsibleMember, err := ensureOrganizationTokenResponsibleUserWithTx(tx, organization, normalizeOrganizationTokenVisibility(req.Token.Visibility), responsibleUserId)
		if err != nil {
			return err
		}
		if isRestrictedOrganizationTokenActor(actor) {
			if err := normalizeOrganizationMemberTokenRequest(&req.Token, organization, responsibleMember); err != nil {
				return err
			}
			responsibleUserId = responsibleMember.UserId
		}
		if err := validateOrganizationTokenRequest(req.Token, false); err != nil {
			return err
		}
		if err := validateOrganizationTokenGroup(organization.Group, req.Token.Group); err != nil {
			return err
		}
		if err := ensureOrganizationTokenModelLimitsWithinMemberAccess(responsibleUserId, req.Token); err != nil {
			return err
		}
		count, err := countOrganizationTokensWithTx(tx, organizationId)
		if err != nil {
			return err
		}
		maxTokens := operation_setting.GetMaxUserTokens()
		if int(count)+req.TokenCount > maxTokens {
			return errors.New("organization token limit reached")
		}
		baseName := strings.TrimSpace(req.Token.Name)
		for i := 0; i < req.TokenCount; i++ {
			key, err := common.GenerateKey()
			if err != nil {
				return errors.New("failed to generate token")
			}
			name := baseName
			if req.TokenCount > 1 {
				name = baseName + "-" + common.GetRandomString(6)
			}
			token := model.Token{
				UserId:             responsibleUserId,
				Name:               name,
				Key:                key,
				Status:             common.TokenStatusEnabled,
				CreatedTime:        now,
				AccessedTime:       now,
				ExpiredTime:        req.Token.ExpiredTime,
				RemainQuota:        req.Token.RemainQuota,
				UnlimitedQuota:     req.Token.UnlimitedQuota,
				ModelLimitsEnabled: req.Token.ModelLimitsEnabled,
				ModelLimits:        req.Token.ModelLimits,
				AllowIps:           req.Token.AllowIps,
				Group:              req.Token.Group,
				CrossGroupRetry:    req.Token.CrossGroupRetry,
				ScopeType:          model.TokenScopeOrganization,
				ScopeId:            organizationId,
				Visibility:         normalizeOrganizationTokenVisibility(req.Token.Visibility),
				OrganizationId:     organizationId,
				CreatorUserId:      operatorUserId,
				ResponsibleUserId:  responsibleUserId,
				UpdatedAt:          now,
			}
			if err := tx.Create(&token).Error; err != nil {
				return err
			}
			if err := recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenCreate, "token", token.Id, nil, token, "", auditMetadata...); err != nil {
				return err
			}
			model.NormalizeTokenScope(&token)
			created = append(created, &token)
		}
		tokenIds := make([]int, 0, len(created))
		for _, token := range created {
			tokenIds = append(tokenIds, token.Id)
		}
		return completeOrganizationTokenBatchCreateIdempotencyWithTx(tx, idempotencyRecord, tokenIds, req.TokenCount)
	})
	if err != nil {
		return nil, err
	}
	if replayResult != nil {
		return replayResult, nil
	}
	return &OrganizationTokenBatchCreateResult{Tokens: created, TokenCount: len(created), SecretAvailable: true}, nil
}

func UpdateOrganizationToken(operatorUserId, organizationId int, accessMode string, tokenId int, req OrganizationTokenRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*model.Token, error) {
	if operatorUserId <= 0 || organizationId <= 0 || tokenId <= 0 {
		return nil, errors.New("invalid organization token request")
	}
	now := common.GetTimestamp()
	var updated model.Token
	var affectedKey string
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		if !actor.Capabilities.CanManageAllTokens {
			if err := ensureActiveOrganizationMemberLockedWithTx(tx, organizationId, operatorUserId); err != nil {
				return err
			}
		}
		token, err := getOrganizationTokenWithTx(tx, organizationId, tokenId)
		if err != nil {
			return err
		}
		affectedKey = token.Key
		if !actor.Capabilities.CanManageAllTokens {
			if !organizationPolicyCanManageTokenResource(actor, token) {
				return errors.New("permission denied")
			}
			if req.ResponsibleUserId != 0 && req.ResponsibleUserId != token.ResponsibleUserId {
				return errors.New("permission denied")
			}
		}
		if err := ensureOrganizationTokenVisibilityAllowed(actor.Capabilities.CanManageAllTokens, req.Visibility); err != nil {
			return err
		}
		// 用量会在编辑对话框打开后继续扣减 remain_quota。提交值等于表单载入值
		// （original_remain_quota）说明用户没改额度，保留库中当前值，避免改名/
		// 启停把已消耗的额度退回去。没有快照的旧请求只有在提交值与库中一致时
		// 才允许；不同则拒绝，避免旧客户端用陈旧行值静默退回额度。unlimited
		// 请求忽略额度，同样保留库中余量，防止再次开启上限时退回。
		if req.UnlimitedQuota {
			req.RemainQuota = token.RemainQuota
		} else if req.OriginalRemainQuota != nil {
			if *req.OriginalRemainQuota == req.RemainQuota {
				req.RemainQuota = token.RemainQuota
			}
		} else if req.RemainQuota != token.RemainQuota {
			return errors.New("original_remain_quota is required when changing the token quota")
		}
		if err := validateOrganizationTokenRequest(req, true); err != nil {
			return err
		}
		if err := validateOrganizationTokenGroup(organization.Group, req.Group); err != nil {
			return err
		}
		before := *token
		if req.Status == common.TokenStatusEnabled {
			if err := clearOrganizationTokenManualBlockersForActorWithTx(tx, token.Id, organizationTokenBlockerClearanceForActor(actor), now); err != nil {
				return err
			}
			token.Status = common.TokenStatusEnabled
		}
		responsibleUserId := req.ResponsibleUserId
		if responsibleUserId == 0 {
			responsibleUserId = token.ResponsibleUserId
		}
		if responsibleUserId == 0 {
			responsibleUserId = token.UserId
		}
		visibility := strings.TrimSpace(req.Visibility)
		if visibility == "" {
			visibility = token.Visibility
		}
		visibility = normalizeOrganizationTokenVisibility(visibility)
		if actor.Capabilities.CanManageAllTokens {
			if _, err := ensureOrganizationTokenResponsibleUserWithTx(tx, organization, visibility, responsibleUserId); err != nil {
				return err
			}
		} else if responsibleUserId != token.ResponsibleUserId {
			return errors.New("permission denied")
		}
		// 只有本次请求实际改动了 model limits 或责任成员才按白名单校验：白名单可能
		// 在 Key 建好之后收窄，存量 limits 原样回传（状态切换/改名/改额度）不该因此
		// 被拒，否则这把 Key 会永久无法禁用或修复。换责任成员则必须重查——限制来自
		// 新成员的允许集，而不是请求里的 limits。
		if responsibleUserId != token.ResponsibleUserId || organizationTokenModelLimitsChanged(token, req) {
			if err := ensureOrganizationTokenModelLimitsWithinMemberAccess(responsibleUserId, req); err != nil {
				return err
			}
		}
		if req.Status == common.TokenStatusDisabled {
			if err := ensureOrganizationTokenSystemBlockerWithTx(tx, token, organizationTokenBlockerReasonManualDisabled, organizationTokenBlockerRefTypeOperator, operatorUserId, operatorUserId, organizationTokenBlockerClearanceForActor(actor), now); err != nil {
				return err
			}
		}
		token.Name = strings.TrimSpace(req.Name)
		token.ExpiredTime = req.ExpiredTime
		token.RemainQuota = req.RemainQuota
		token.UnlimitedQuota = req.UnlimitedQuota
		token.ModelLimitsEnabled = req.ModelLimitsEnabled
		token.ModelLimits = req.ModelLimits
		token.AllowIps = req.AllowIps
		token.Group = req.Group
		token.CrossGroupRetry = req.CrossGroupRetry
		token.Visibility = visibility
		token.UserId = responsibleUserId
		token.ResponsibleUserId = responsibleUserId
		token.UpdatedAt = now
		updateFields := []string{"name", "expired_time", "remain_quota", "unlimited_quota", "model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "visibility", "user_id", "responsible_user_id", "updated_at"}
		if req.Status == common.TokenStatusEnabled {
			updateFields = append(updateFields, "status")
		}
		if err := tx.Model(token).Select(updateFields).Updates(token).Error; err != nil {
			return err
		}
		if err := reconcileOrganizationTokenSystemBlockerWithTx(tx, token, now); err != nil {
			return err
		}
		if err := tx.First(&updated, token.Id).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenUpdate, "token", token.Id, before, updated, "", auditMetadata...)
	})
	if err != nil {
		return nil, err
	}
	invalidateOrganizationTokenCaches(affectedKey)
	model.NormalizeTokenScope(&updated)
	if err := hydrateOrganizationTokenAvailability([]*model.Token{&updated}); err != nil {
		return nil, err
	}
	// 组织 Key 完整 secret 在列表和详情每次都返回，仅额外补全 masked 预览用于展示。
	fillOrganizationTokenKeyPreview(&updated)
	return &updated, nil
}

func DeleteOrganizationToken(operatorUserId, organizationId int, accessMode string, tokenId int, auditMetadata ...OrganizationAuditRequestMetadata) error {
	if operatorUserId <= 0 || organizationId <= 0 || tokenId <= 0 {
		return errors.New("invalid organization token request")
	}
	var affectedKey string
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		if !actor.Capabilities.CanManageAllTokens {
			if err := ensureActiveOrganizationMemberLockedWithTx(tx, organizationId, operatorUserId); err != nil {
				return err
			}
		}
		token, err := getOrganizationTokenWithTx(tx, organizationId, tokenId)
		if err != nil {
			return err
		}
		if !organizationPolicyCanManageTokenResource(actor, token) {
			return errors.New("permission denied")
		}
		affectedKey = token.Key
		token.UpdatedAt = common.GetTimestamp()
		if err := tx.Model(token).Select("updated_at").Updates(token).Error; err != nil {
			return err
		}
		before := *token
		if err := tx.Delete(token).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenDelete, "token", token.Id, before, nil, "", auditMetadata...)
	})
	if err != nil {
		return err
	}
	invalidateOrganizationTokenCaches(affectedKey)
	return nil
}

func BatchDeleteOrganizationTokens(operatorUserId, organizationId int, accessMode string, req OrganizationTokenBatchDeleteRequest, auditMetadata ...OrganizationAuditRequestMetadata) (int, error) {
	if operatorUserId <= 0 || organizationId <= 0 || len(req.Ids) == 0 {
		return 0, errors.New("invalid organization token batch delete request")
	}
	var err error
	req.IdempotencyKey, err = requireOrganizationIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return 0, err
	}
	ids, err := normalizeOrganizationTokenBatchDeleteIds(req.Ids)
	if err != nil {
		return 0, err
	}
	requestHash, err := organizationTokenBatchDeleteRequestHash(operatorUserId, organizationId, ids)
	if err != nil {
		return 0, err
	}
	deletedCount := len(ids)
	var affectedKeys []string
	replayDelete := false
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		var idempotencyRecord *model.OrganizationIdempotencyRecord
		if req.IdempotencyKey != "" {
			replayCount, record, err := prepareOrganizationTokenBatchDeleteIdempotencyWithTx(tx, operatorUserId, organizationId, req.IdempotencyKey, requestHash)
			if err != nil {
				return err
			}
			if record == nil {
				deletedCount = replayCount
				replayDelete = true
			} else {
				idempotencyRecord = record
			}
		}
		if !actor.Capabilities.CanManageAllTokens {
			if err := ensureActiveOrganizationMemberLockedWithTx(tx, organizationId, operatorUserId); err != nil {
				return err
			}
		}
		// 同 service/quota.go loadTokenForQuotaTx：读取必须走独立 statement，否则这些作用域
		// 条件会留在 tx 上，下面那次 Updates 在 PostgreSQL 上会渲染出重复表名的 UPDATE。
		query := tx.Session(&gorm.Session{NewDB: true})
		if replayDelete {
			query = query.Unscoped()
		}
		query = query.Where("scope_type = ? AND organization_id = ? AND id IN ?", model.TokenScopeOrganization, organizationId, ids)
		if !actor.Capabilities.CanManageAllTokens {
			// 批量删除与单删同权：使用者可删除自己负责的 private Key。
			query = query.Where("responsible_user_id = ? AND visibility = ?", operatorUserId, model.TokenVisibilityPrivate)
		}
		var tokens []model.Token
		if err := query.Find(&tokens).Error; err != nil {
			return err
		}
		if len(tokens) != len(ids) {
			return errors.New("permission denied")
		}
		if replayDelete {
			return nil
		}
		now := common.GetTimestamp()
		affectedKeys = make([]string, 0, len(tokens))
		for i := range tokens {
			tokens[i].UpdatedAt = now
			if err := tx.Model(&tokens[i]).Select("updated_at").Updates(&tokens[i]).Error; err != nil {
				return err
			}
			before := tokens[i]
			affectedKeys = append(affectedKeys, tokens[i].Key)
			if err := tx.Delete(&tokens[i]).Error; err != nil {
				return err
			}
			if err := recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenDelete, "token", tokens[i].Id, before, nil, "", auditMetadata...); err != nil {
				return err
			}
		}
		return completeOrganizationTokenBatchDeleteIdempotencyWithTx(tx, idempotencyRecord, len(ids))
	})
	if err != nil {
		return 0, err
	}
	invalidateOrganizationTokenCaches(affectedKeys...)
	return deletedCount, nil
}

func TransferOrganizationTokenResponsibility(operatorUserId, organizationId int, accessMode string, tokenId, targetUserId int, reason string, auditMetadata ...OrganizationAuditRequestMetadata) (*model.Token, error) {
	return UpdateOrganizationTokenResponsibility(operatorUserId, organizationId, accessMode, tokenId, UpdateOrganizationTokenResponsibilityRequest{ResponsibleUserId: targetUserId, Reason: reason}, auditMetadata...)
}

func UpdateOrganizationTokenResponsibility(operatorUserId, organizationId int, accessMode string, tokenId int, req UpdateOrganizationTokenResponsibilityRequest, auditMetadata ...OrganizationAuditRequestMetadata) (*model.Token, error) {
	if operatorUserId <= 0 || organizationId <= 0 || tokenId <= 0 || req.ResponsibleUserId <= 0 {
		return nil, errors.New("invalid organization token responsibility request")
	}
	reason := strings.TrimSpace(req.Reason)
	now := common.GetTimestamp()
	var updated model.Token
	var affectedKey string
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockOrganizationTokenWriteWithTx(tx, organizationId); err != nil {
			return err
		}
		actor, err := getOrganizationActorContextWithTxForAccessMode(tx, operatorUserId, organizationId, accessMode, true)
		if err != nil {
			return err
		}
		organization := actor.Organization
		if actor.ReadOnly {
			return organizationActorWriteDeniedError(actor)
		}
		if !actor.Capabilities.CanManageAllTokens {
			return errors.New("permission denied")
		}
		if organization.Status == model.OrganizationStatusDissolved {
			return errors.New("organization dissolved")
		}
		token, err := getOrganizationTokenWithTx(tx, organizationId, tokenId)
		if err != nil {
			return err
		}
		if _, err := ensureOrganizationTokenResponsibleUserWithTx(tx, organization, token.Visibility, req.ResponsibleUserId); err != nil {
			return err
		}
		affectedKey = token.Key
		before := *token
		token.UserId = req.ResponsibleUserId
		token.ResponsibleUserId = req.ResponsibleUserId
		token.TransferReason = reason
		token.UpdatedAt = now
		if err := tx.Model(token).Select("user_id", "responsible_user_id", "transfer_reason", "updated_at").Updates(token).Error; err != nil {
			return err
		}
		if err := reconcileOrganizationTokenSystemBlockerWithTx(tx, token, now); err != nil {
			return err
		}
		if err := tx.First(token, token.Id).Error; err != nil {
			return err
		}
		updated = *token
		return recordOrganizationAudit(tx, organization, operatorUserId, actor.OperatorRoleForAudit, organizationAuditActionTokenResponsibilityUpdate, "token", token.Id, before, updated, reason, auditMetadata...)
	})
	if err != nil {
		return nil, err
	}
	invalidateOrganizationTokenCaches(affectedKey)
	model.NormalizeTokenScope(&updated)
	// 组织 Key 完整 secret 在列表和详情每次都返回，仅额外补全 masked 预览用于展示。
	fillOrganizationTokenKeyPreview(&updated)
	return &updated, nil
}

func validateOrganizationTokenRequest(req OrganizationTokenRequest, requireStatus bool) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return errors.New("token name is required")
	}
	if len(name) > 50 {
		return errors.New("token name too long")
	}
	// 列表返回的是有效状态：过期 Key 是 3，耗尽 Key 是 4。编辑表单会把行上的
	// 状态原样回传，更新时接受它们但视为“不改变启停”——只有 1/2 触发动作。
	if requireStatus &&
		req.Status != common.TokenStatusEnabled && req.Status != common.TokenStatusDisabled &&
		req.Status != common.TokenStatusExpired && req.Status != common.TokenStatusExhausted {
		return errors.New("invalid token status")
	}
	if !req.UnlimitedQuota {
		if req.RemainQuota < 0 {
			return errors.New("token quota cannot be negative")
		}
		maxQuotaValue := maxOrganizationTokenQuotaValue()
		if req.RemainQuota > maxQuotaValue {
			return errors.New("token quota exceeds maximum")
		}
	}
	visibility := strings.TrimSpace(req.Visibility)
	if visibility != "" && visibility != model.TokenVisibilityPrivate && visibility != model.TokenVisibilityPublic {
		return errors.New("invalid token visibility")
	}
	return nil
}

func normalizeOrganizationTokenVisibility(visibility string) string {
	visibility = strings.TrimSpace(visibility)
	if visibility == "" {
		return model.TokenVisibilityPrivate
	}
	return visibility
}

func ensureOrganizationTokenVisibilityAllowed(canManageAllTokens bool, visibility string) error {
	if normalizeOrganizationTokenVisibility(visibility) == model.TokenVisibilityPublic && !canManageAllTokens {
		return errors.New("permission denied")
	}
	return nil
}

// ensureOrganizationTokenModelLimitsWithinMemberAccess 拒绝把组织 Key 的 model limits 设到
// 责任成员的有效模型白名单之外：不启用或为空的 limits 按「未设置」放行，白名单为 nil
// （成员不受限）一律放行。错误经控制器既有的 writeOrganizationError 通道以 400 返回；
// 运行时 distributor 的成员白名单交集仍是最终闸门，这里只是把越界提前到建/改 key 时反馈。
func ensureOrganizationTokenModelLimitsWithinMemberAccess(responsibleUserId int, req OrganizationTokenRequest) error {
	if !req.ModelLimitsEnabled {
		return nil
	}
	allow := model.GetUserModelAllowList(responsibleUserId)
	if allow == nil {
		return nil
	}
	for _, entry := range req.GetModelLimits() {
		if !model.IsModelAllowedByMemberAccess(allow, entry) {
			return fmt.Errorf("model %s is not in the organization's allowed list for the responsible member's account", entry)
		}
	}
	return nil
}

// organizationTokenModelLimitsChanged reports whether an update would change the
// token's stored model limits. Updates that leave them untouched (status
// toggles, renames, quota edits) must not be revalidated: a member allow list
// narrowed after the key was created already restricts the key at runtime, and
// rejecting every other edit would make the key impossible to disable or
// repair.
func organizationTokenModelLimitsChanged(token *model.Token, req OrganizationTokenRequest) bool {
	if token.ModelLimitsEnabled != req.ModelLimitsEnabled {
		return true
	}
	return !sameModelLimitNames(token.GetModelLimits(), req.GetModelLimits())
}

// sameModelLimitNames compares two model limit lists as sets of trimmed,
// non-empty names, so reordering or surrounding whitespace alone is not a
// change.
func sameModelLimitNames(a, b []string) bool {
	toSet := func(models []string) map[string]struct{} {
		set := make(map[string]struct{}, len(models))
		for _, name := range models {
			if name = strings.TrimSpace(name); name != "" {
				set[name] = struct{}{}
			}
		}
		return set
	}
	setA, setB := toSet(a), toSet(b)
	if len(setA) != len(setB) {
		return false
	}
	for name := range setA {
		if _, ok := setB[name]; !ok {
			return false
		}
	}
	return true
}

func ensureOrganizationTokenResponsibleUserWithTx(tx *gorm.DB, organization *model.Organization, visibility string, targetUserId int) (*model.OrganizationMember, error) {
	if organization == nil || targetUserId <= 0 {
		return nil, errOrganizationTokenResponsibleUserInactive
	}
	var member model.OrganizationMember
	if err := model.LockForUpdate(activeOrganizationMemberWithEnabledUserQuery(tx)).
		Where("organization_members.organization_id = ? AND organization_members.user_id = ? AND organization_members.status = ?", organization.Id, targetUserId, model.OrganizationMemberStatusActive).
		First(&member).Error; err != nil {
		return nil, errOrganizationTokenResponsibleUserInactive
	}
	if normalizeOrganizationTokenVisibility(visibility) == model.TokenVisibilityPublic && organization.OwnerUserId != targetUserId && member.Role != model.OrganizationRoleAdmin {
		return nil, errors.New("public token responsible user must be organization owner or admin")
	}
	return &member, nil
}

func lockOrganizationTokenWriteWithTx(tx *gorm.DB, organizationId int) error {
	var organization model.Organization
	return model.LockForUpdate(tx).Select("id").Where("id = ?", organizationId).First(&organization).Error
}

func organizationTokenBlockerClearanceForActor(actor *OrganizationActorContext) int {
	if actor == nil {
		return 0
	}
	if organizationActorHasPlatformAuthority(actor) {
		return organizationTokenBlockerClearancePlatform
	}
	if actor.Capabilities.CanManageAllTokens {
		return organizationTokenBlockerClearanceOrganizationAdmin
	}
	return organizationTokenBlockerClearanceMember
}

func clearOrganizationTokenManualBlockersForActorWithTx(tx *gorm.DB, tokenId int, actorClearance int, now int64) error {
	var blockers []model.OrganizationTokenSystemBlocker
	if err := tx.Where("token_id = ? AND status = ?", tokenId, model.OrganizationTokenBlockerStatusActive).Order("id asc").Find(&blockers).Error; err != nil {
		return err
	}
	if len(blockers) == 0 {
		return nil
	}
	selected := selectedOrganizationTokenSystemBlocker(blockers)
	switch selected.Reason {
	case organizationTokenBlockerReasonMemberDisabled:
		return ErrOrganizationTokenResponsibleMemberDisabled
	case organizationTokenBlockerReasonUserPlatformDisabled:
		return ErrOrganizationTokenResponsibleUserDisabled
	}
	for _, blocker := range blockers {
		if blocker.Reason != organizationTokenBlockerReasonManualDisabled {
			return errors.New("permission denied")
		}
		clearance := blocker.ClearanceLevel
		if clearance == 0 {
			clearance = organizationTokenBlockerClearanceOrganizationAdmin
		}
		if clearance > actorClearance || clearance >= organizationTokenBlockerClearanceTerminal {
			return ErrOrganizationTokenEnableForbidden
		}
	}
	return tx.Model(&model.OrganizationTokenSystemBlocker{}).
		Where("token_id = ? AND reason = ? AND status = ?", tokenId, organizationTokenBlockerReasonManualDisabled, model.OrganizationTokenBlockerStatusActive).
		Updates(map[string]any{"status": model.OrganizationTokenBlockerStatusCleared, "cleared_at": now, "updated_at": now}).Error
}

func getOrganizationTokenWithTx(tx *gorm.DB, organizationId, tokenId int) (*model.Token, error) {
	var token model.Token
	if err := tx.Where("id = ? AND scope_type = ? AND organization_id = ?", tokenId, model.TokenScopeOrganization, organizationId).First(&token).Error; err != nil {
		return nil, err
	}
	model.NormalizeTokenScope(&token)
	return &token, nil
}

// fillOrganizationTokenKeyPreview 补全 masked key 预览，但不清空完整 key。
// 组织 Key 完整 secret 在列表、详情、更新、转交、批量幂等重试每次都按操作者权限返回，
// masked 预览仅用于前端展示，保留完整 key 供客户端按需取用。
func fillOrganizationTokenKeyPreview(token *model.Token) {
	if token == nil || token.KeyPreview != "" {
		return
	}
	token.KeyPreview = model.MaskTokenKeyPreview(token.Key)
}

func ensureActiveOrganizationMemberWithTx(tx *gorm.DB, organizationId, userId int) error {
	return ensureActiveOrganizationMemberWithLockingTx(tx, organizationId, userId, false)
}

func ensureActiveOrganizationMemberLockedWithTx(tx *gorm.DB, organizationId, userId int) error {
	return ensureActiveOrganizationMemberWithLockingTx(tx, organizationId, userId, true)
}

func ensureActiveOrganizationMemberWithLockingTx(tx *gorm.DB, organizationId, userId int, lock bool) error {
	var member model.OrganizationMember
	query := activeOrganizationMemberWithEnabledUserQuery(tx)
	if lock {
		query = model.LockForUpdate(query)
	}
	if err := query.Where("organization_members.organization_id = ? AND organization_members.user_id = ? AND organization_members.status = ?", organizationId, userId, model.OrganizationMemberStatusActive).
		First(&member).Error; err != nil {
		return errOrganizationTokenResponsibleUserInactive
	}
	return nil
}

func countOrganizationTokensWithTx(tx *gorm.DB, organizationId int) (int64, error) {
	var count int64
	err := tx.Model(&model.Token{}).Where("scope_type = ? AND organization_id = ?", model.TokenScopeOrganization, organizationId).Count(&count).Error
	return count, err
}

func invalidateOrganizationTokenCaches(keys ...string) {
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if err := model.InvalidateTokenCache(key); err != nil {
			common.SysError("failed to invalidate organization token cache: " + err.Error())
		}
	}
}
