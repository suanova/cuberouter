package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

type Token struct {
	Id     int    `json:"id"`
	UserId int    `json:"user_id" gorm:"index"`
	Key    string `json:"key" gorm:"type:varchar(128);uniqueIndex"`
	// KeyPreview 是脱敏后的 key，只用于展示，不落库。
	// 组织 Key 的完整 secret 会按操作者权限返回，前端列表需要同时拿到可展示的掩码。
	KeyPreview string `json:"key_preview,omitempty" gorm:"-"`
	// OriginalRemainQuota 是编辑表单载入时的额度，仅用于区分“没改额度”和“显式改额度”，
	// 不落库。额度会被用量持续扣减，直接回写表单快照会把已消耗的额度退回去。
	OriginalRemainQuota *int    `json:"-" gorm:"-"`
	Status              int     `json:"status" gorm:"default:1"`
	Name                string  `json:"name" gorm:"index" `
	CreatedTime         int64   `json:"created_time" gorm:"bigint"`
	AccessedTime        int64   `json:"accessed_time" gorm:"bigint"`
	ExpiredTime         int64   `json:"expired_time" gorm:"bigint;default:-1"` // -1 means never expired
	RemainQuota         int     `json:"remain_quota" gorm:"default:0"`
	UnlimitedQuota      bool    `json:"unlimited_quota"`
	ModelLimitsEnabled  bool    `json:"model_limits_enabled"`
	ModelLimits         string  `json:"model_limits" gorm:"type:text"`
	AllowIps            *string `json:"allow_ips" gorm:"default:''"`
	UsedQuota           int     `json:"used_quota" gorm:"default:0"` // used quota
	Group               string  `json:"group" gorm:"default:''"`
	CrossGroupRetry     bool    `json:"cross_group_retry"` // 跨分组重试，仅auto分组有效
	AutoGroups          string  `json:"-" gorm:"type:text"`

	ScopeType         string `json:"scope_type" gorm:"type:varchar(16);index;index:idx_tokens_org_scope_responsible,priority:1;default:'personal'"`
	ScopeId           int    `json:"scope_id" gorm:"index;default:0"`
	Visibility        string `json:"visibility" gorm:"type:varchar(16);index;default:'private'"`
	OrganizationId    int    `json:"organization_id" gorm:"index;index:idx_tokens_org_scope_responsible,priority:2;default:0"`
	CreatorUserId     int    `json:"creator_user_id" gorm:"index;default:0"`
	ResponsibleUserId int    `json:"responsible_user_id" gorm:"index;index:idx_tokens_org_scope_responsible,priority:3;default:0"`
	TransferReason    string `json:"transfer_reason" gorm:"type:varchar(255);default:''"`
	UpdatedAt         int64  `json:"updated_at" gorm:"bigint;default:0"`

	// 系统禁用态由组织停用/解散、成员停用等平台侧原因维护，
	// 与用户主动停用（Status）分开记录，见 service/organization_token_blocker.go。
	DisabledBySystems    bool   `json:"disabled_by_systems" gorm:"not null;default:false"`
	SystemDisabledReason string `json:"system_disabled_reason" gorm:"type:varchar(64);default:''"`
	SystemDisabledRefId  int    `json:"system_disabled_ref_id" gorm:"default:0"`
	SystemDisabledAt     int64  `json:"system_disabled_at" gorm:"bigint;default:0"`
	PreviousStatus       int    `json:"previous_status" gorm:"default:0"`

	CreatorUsername        string   `json:"creator_username,omitempty" gorm:"-"`
	CreatorDisplayName     string   `json:"creator_display_name,omitempty" gorm:"-"`
	OwnerUsername          string   `json:"owner_username,omitempty" gorm:"-"`
	OwnerDisplayName       string   `json:"owner_display_name,omitempty" gorm:"-"`
	ResponsibleUsername    string   `json:"responsible_username,omitempty" gorm:"-"`
	ResponsibleDisplayName string   `json:"responsible_display_name,omitempty" gorm:"-"`
	ResponsibleEmail       string   `json:"-" gorm:"-"`
	OrganizationName       string   `json:"organization_name,omitempty" gorm:"-"`
	UnavailableReasons     []string `json:"unavailable_reasons,omitempty" gorm:"-"`
	// CacheScopeVersion 只存在于 Redis 哈希里，不入库。作用域字段加入缓存之前写入的旧哈希
	// 读出来是零值，会让组织令牌看上去像个人令牌，因此带版本号的哈希才被接受，见 token_cache.go。
	CacheScopeVersion int `json:"-" gorm:"-"`

	DeletedAt gorm.DeletedAt `gorm:"index"`
}

const (
	TokenScopePersonal     = "personal"
	TokenScopeOrganization = "organization"
	TokenVisibilityPrivate = "private"
	TokenVisibilityPublic  = "public"
)

func NormalizeTokenScope(token *Token) {
	if token == nil {
		return
	}
	if token.ScopeType == "" {
		token.ScopeType = TokenScopePersonal
	}
	if token.ScopeType == TokenScopePersonal {
		if token.ScopeId == 0 {
			token.ScopeId = token.UserId
		}
		if token.CreatorUserId == 0 {
			token.CreatorUserId = token.UserId
		}
		if token.ResponsibleUserId == 0 {
			token.ResponsibleUserId = token.UserId
		}
		if token.Visibility == "" {
			token.Visibility = TokenVisibilityPrivate
		}
	}
	if token.ScopeType == TokenScopeOrganization {
		if token.ScopeId == 0 {
			token.ScopeId = token.OrganizationId
		}
		if token.Visibility == "" {
			token.Visibility = TokenVisibilityPrivate
		}
	}
}

func normalizeTokenScopes(tokens []*Token) {
	for _, token := range tokens {
		NormalizeTokenScope(token)
	}
}

func personalTokenScopeQuery(db *gorm.DB) *gorm.DB {
	return db.Where("(scope_type = ? OR scope_type = '')", TokenScopePersonal)
}

func (token *Token) GetAutoGroups() ([]string, error) {
	if token.AutoGroups == "" {
		return nil, nil
	}
	var groups []string
	if err := common.UnmarshalJsonStr(token.AutoGroups, &groups); err != nil {
		return nil, err
	}
	return groups, nil
}

func (token *Token) SetAutoGroups(groups []string) error {
	if len(groups) == 0 {
		token.AutoGroups = ""
		return nil
	}
	data, err := common.Marshal(groups)
	if err != nil {
		return err
	}
	token.AutoGroups = string(data)
	return nil
}

func (token *Token) Clean() {
	token.Key = ""
}

// MaskTokenKeyPreview 生成形如 sk-abcd**********wxyz 的展示用掩码。
// 与 MaskTokenKey 不同，它保留 sk- 前缀和首尾各 4 位，便于用户核对是哪把 key。
func MaskTokenKeyPreview(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	rawKey := strings.TrimPrefix(key, "sk-")
	if len(rawKey) <= 8 {
		return "sk-" + rawKey
	}
	return fmt.Sprintf("sk-%s**********%s", rawKey[:4], rawKey[len(rawKey)-4:])
}

func MaskTokenKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return strings.Repeat("*", len(key))
	}
	if len(key) <= 8 {
		return key[:2] + "****" + key[len(key)-2:]
	}
	return key[:4] + "**********" + key[len(key)-4:]
}

func (token *Token) GetFullKey() string {
	return token.Key
}

func (token *Token) GetMaskedKey() string {
	return MaskTokenKey(token.Key)
}

func (token *Token) GetIpLimits() []string {
	// delete empty spaces
	//split with \n
	ipLimits := make([]string, 0)
	if token.AllowIps == nil {
		return ipLimits
	}
	cleanIps := strings.ReplaceAll(*token.AllowIps, " ", "")
	if cleanIps == "" {
		return ipLimits
	}
	ips := strings.Split(cleanIps, "\n")
	for _, ip := range ips {
		ip = strings.TrimSpace(ip)
		ip = strings.ReplaceAll(ip, ",", "")
		if ip != "" {
			ipLimits = append(ipLimits, ip)
		}
	}
	return ipLimits
}

// GetAllUserTokens 返回用户在「个人」作用域下的令牌。
// 组织令牌虽然也挂在某个用户名下（责任人），但归属和计费都在组织侧，
// 由组织令牌接口单独列出；混进个人列表会让用户在下线组织后仍然看到别人的 key。
func GetAllUserTokens(userId int, startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	var err error
	err = personalTokenScopeQuery(DB.Where("user_id = ?", userId)).Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	normalizeTokenScopes(tokens)
	return tokens, err
}

// SelfTokensQuery is the personal API Keys page's combined source: the caller's
// personal keys plus every organization key they may use. Both sets live in the
// same table, so a single query keeps pagination and counts correct.
func SelfTokensQuery(userId int) *gorm.DB {
	personalIds := personalTokenScopeQuery(DB.Model(&Token{}).Where("user_id = ?", userId)).Select("id")
	organizationIds := SelfOrganizationTokensQuery(userId).Select("id")
	return DB.Model(&Token{}).Where("id IN (?) OR id IN (?)", personalIds, organizationIds)
}

// AdminPersonalTokensQuery returns personal tokens visible to an operator:
// root sees every personal token; any other role sees tokens owned by a
// lower-role user or by the operator themselves.
func AdminPersonalTokensQuery(operatorId int, operatorRole int) *gorm.DB {
	query := personalTokenScopeQuery(DB.Model(&Token{}))
	if operatorRole == common.RoleRootUser {
		return query
	}
	visibleUserIds := DB.Model(&User{}).Select("id").Where("role < ?", operatorRole)
	return query.Where("user_id = ? OR user_id IN (?)", operatorId, visibleUserIds)
}

// ListSelfVisibleTokenIDs 返回 ids 中调用者可见的子集：自己的个人 Key，
// 以及可见组织里的 public / 本人担任使用者的组织 Key。创建者身份不授予
// 可见性（转交即转移控制）。
func ListSelfVisibleTokenIDs(userId int, ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var found []int
	err := SelfTokensQuery(userId).Where("id IN ?", ids).Pluck("id", &found).Error
	return found, err
}

// ListAdminVisibleTokenIDs 返回 ids 中该管理角色可见的个人 Key 子集。
func ListAdminVisibleTokenIDs(operatorId int, operatorRole int, ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var found []int
	err := AdminPersonalTokensQuery(operatorId, operatorRole).Where("id IN ?", ids).Pluck("id", &found).Error
	return found, err
}

// TokenKeyColumn is the dialect-quoted `key` column, which is a reserved word
// in MySQL. Callers that build a raw keyword search on the column need it.
func TokenKeyColumn() string {
	return commonKeyCol
}

// SelfOrganizationTokensQuery returns the organization keys the user may use:
// public keys and keys they are responsible for, across the active
// organizations they belong to. Control follows the responsible member; a key
// they created but handed to someone else is not theirs to see any more. This
// is the personal API Keys view; an organization owner/administrator is treated
// like any other member here and keeps the full organization key list in the
// organization detail page.
func SelfOrganizationTokensQuery(userId int) *gorm.DB {
	memberOrganizationIds := DB.Table("organization_members").
		Select("organization_members.organization_id").
		Joins("JOIN organizations ON organizations.id = organization_members.organization_id").
		Where("organization_members.user_id = ? AND organization_members.status = ? AND organizations.status <> ?",
			userId, OrganizationMemberStatusActive, OrganizationStatusDissolved)
	return DB.Model(&Token{}).
		Where("scope_type = ? AND organization_id IN (?)", TokenScopeOrganization, memberOrganizationIds).
		Where(DB.Where("visibility = ?", TokenVisibilityPublic).
			Or("responsible_user_id = ?", userId))
}

// sanitizeLikePattern 校验并清洗用户输入的 LIKE 搜索模式。
// 规则：
//  1. 转义 ! 和 _（使用 ! 作为 ESCAPE 字符，兼容 MySQL/PostgreSQL/SQLite）
//  2. 连续的 % 合并为单个 %
//  3. 最多允许 2 个 %
//  4. 含 % 时（模糊搜索），去掉 % 后关键词长度必须 >= 2
//  5. 不含 % 时按精确匹配
func sanitizeLikePattern(input string) (string, error) {
	// 1. 先转义 ESCAPE 字符 ! 自身，再转义 _
	//    使用 ! 而非 \ 作为 ESCAPE 字符，避免 MySQL 中反斜杠的字符串转义问题
	input = strings.ReplaceAll(input, "!", "!!")
	input = strings.ReplaceAll(input, `_`, `!_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}

	// 5. 无 % 时，精确全匹配
	return input, nil
}

func validateLikePattern(input string) error {
	// 1. 连续的 % 直接拒绝
	if strings.Contains(input, "%%") {
		return errors.New("搜索模式中不允许包含连续的 % 通配符")
	}

	// 2. 统计 % 数量，不得超过 2
	count := strings.Count(input, "%")
	if count > 2 {
		return errors.New("搜索模式中最多允许包含 2 个 % 通配符")
	}

	// 3. 含 % 时，去掉 % 后关键词长度必须 >= 2
	if count > 0 {
		stripped := strings.ReplaceAll(input, "%", "")
		if len(stripped) < 2 {
			return errors.New("使用模糊搜索时，关键词长度至少为 2 个字符")
		}
	}

	return nil
}

// SanitizeLikePattern 是 sanitizeLikePattern 的导出形式，供 model 包外的调用方
// （组织关键字搜索）复用同一套校验，避免各处自己拼 LIKE 模式而绕过转义。
func SanitizeLikePattern(input string) (string, error) {
	return sanitizeLikePattern(input)
}

const searchHardLimit = 100

func SearchUserTokens(userId int, keyword string, token string, offset int, limit int) (tokens []*Token, total int64, err error) {
	// model 层强制截断
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	if token != "" {
		token = strings.TrimPrefix(token, "sk-")
	}

	// 超量用户（令牌数超过上限）只允许精确搜索，禁止模糊搜索
	maxTokens := operation_setting.GetMaxUserTokens()
	hasFuzzy := strings.Contains(keyword, "%") || strings.Contains(token, "%")
	if hasFuzzy {
		count, err := CountUserTokens(userId)
		if err != nil {
			common.SysLog("failed to count user tokens: " + err.Error())
			return nil, 0, errors.New("获取令牌数量失败")
		}
		if int(count) > maxTokens {
			return nil, 0, errors.New("令牌数量超过上限，仅允许精确搜索，请勿使用 % 通配符")
		}
	}

	baseQuery := personalTokenScopeQuery(DB.Model(&Token{}).Where("user_id = ?", userId))

	// 非空才加 LIKE 条件，空则跳过（不过滤该字段）
	if keyword != "" {
		keywordPattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}
	if token != "" {
		tokenPattern, err := sanitizeLikePattern(token)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where(commonKeyCol+" LIKE ? ESCAPE '!'", tokenPattern)
	}

	// 先查匹配总数（用于分页，受 maxTokens 上限保护，避免全表 COUNT）
	err = baseQuery.Limit(maxTokens).Count(&total).Error
	if err != nil {
		common.SysError("failed to count search tokens: " + err.Error())
		return nil, 0, errors.New("搜索令牌失败")
	}

	// 再分页查数据
	err = baseQuery.Order("id desc").Offset(offset).Limit(limit).Find(&tokens).Error
	if err != nil {
		common.SysError("failed to search tokens: " + err.Error())
		return nil, 0, errors.New("搜索令牌失败")
	}
	return tokens, total, nil
}

func ValidateUserToken(key string) (token *Token, err error) {
	if key == "" {
		return nil, ErrTokenNotProvided
	}
	token, err = GetTokenByKey(key, false)
	if err == nil {
		if token.Status == common.TokenStatusExhausted ||
			token.Status == common.TokenStatusExpired ||
			token.Status != common.TokenStatusEnabled {
			return token, ErrTokenInvalid
		}
		if token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
			if !common.RedisEnabled {
				token.Status = common.TokenStatusExpired
				err := token.SelectUpdate()
				if err != nil {
					common.SysLog("failed to update token status" + err.Error())
				}
			}
			return token, ErrTokenInvalid
		}
		if !token.UnlimitedQuota && token.RemainQuota <= 0 {
			if !common.RedisEnabled {
				token.Status = common.TokenStatusExhausted
				err := token.SelectUpdate()
				if err != nil {
					common.SysLog("failed to update token status" + err.Error())
				}
			}
			return token, ErrTokenInvalid
		}
		return token, nil
	}
	common.SysLog("ValidateUserToken: failed to get token: " + err.Error())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
}

func GetTokenByIds(id int, userId int) (*Token, error) {
	if id == 0 || userId == 0 {
		return nil, errors.New("id 或 userId 为空！")
	}
	token := Token{Id: id, UserId: userId}
	var err error = nil
	err = personalTokenScopeQuery(DB).First(&token, "id = ? and user_id = ?", id, userId).Error
	NormalizeTokenScope(&token)
	return &token, err
}

func GetTokenById(id int) (*Token, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	token := Token{Id: id}
	var err error = nil
	err = DB.First(&token, "id = ?", id).Error
	NormalizeTokenScope(&token)
	return &token, err
}

func GetTokenByKey(key string, fromDB bool) (token *Token, err error) {
	if !fromDB && common.RedisEnabled {
		// Try Redis first
		token, err := cacheGetTokenByKey(key)
		if err == nil {
			return token, nil
		}
		// Don't return error - fall through to DB
	}
	token = &Token{}
	if err = DB.Where(commonKeyCol+" = ?", key).First(token).Error; err != nil {
		return nil, err
	}
	NormalizeTokenScope(token)
	if common.RedisEnabled {
		// 冷缓存时用数据库快照初始化；已存在的哈希只刷新 TTL，
		// 避免快照覆盖 Redis 中已被原子预扣的余额。初始化失败不影响本次读取。
		if _, cacheErr := cacheInitToken(*token); cacheErr != nil {
			common.SysLog("failed to init token cache: " + cacheErr.Error())
		}
	}
	return token, nil
}

func (token *Token) Insert() error {
	NormalizeTokenScope(token)
	return DB.Create(token).Error
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (token *Token) Update() (err error) {
	// 写库前失效缓存并设置 fence，防止并发读者把过期快照重新写回缓存。
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog("failed to invalidate token cache before update: " + cacheErr.Error())
	}
	return DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "auto_groups",
		"user_id", "scope_type", "scope_id", "visibility", "organization_id", "creator_user_id",
		"responsible_user_id", "transfer_reason", "disabled_by_systems", "system_disabled_reason",
		"system_disabled_ref_id", "system_disabled_at", "previous_status", "updated_at").Updates(token).Error
}

func (token *Token) SelectUpdate() (err error) {
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog("failed to invalidate token cache before status update: " + cacheErr.Error())
	}
	// This can update zero values
	return DB.Model(token).Select("accessed_time", "status").Updates(token).Error
}

func (token *Token) Delete() (err error) {
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog("failed to invalidate token cache before delete: " + cacheErr.Error())
	}
	return DB.Delete(token).Error
}

func (token *Token) IsModelLimitsEnabled() bool {
	return token.ModelLimitsEnabled
}

func (token *Token) GetModelLimits() []string {
	if token.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(token.ModelLimits, ",")
}

func (token *Token) GetModelLimitsMap() map[string]bool {
	limits := token.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func DisableModelLimits(tokenId int) error {
	token, err := GetTokenById(tokenId)
	if err != nil {
		return err
	}
	token.ModelLimitsEnabled = false
	token.ModelLimits = ""
	return token.Update()
}

func DeleteTokenById(id int, userId int) (err error) {
	// Why we need userId here? In case user want to delete other's token.
	if id == 0 || userId == 0 {
		return errors.New("id 或 userId 为空！")
	}
	token := Token{Id: id, UserId: userId}
	err = personalTokenScopeQuery(DB.Where(token)).First(&token).Error
	if err != nil {
		return err
	}
	return token.Delete()
}

func IncreaseTokenQuota(tokenId int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if common.RedisEnabled {
		goQuotaCacheUpdate(func() {
			// 守卫式增量：哈希不存在时跳过，由下次读取从数据库水合，
			// 绝不创建只有配额字段的残缺哈希。
			if _, err := cacheApplyTokenQuotaDelta(tokenId, key, int64(quota)); err != nil {
				common.SysLog("failed to increase token quota: " + err.Error())
			}
		})
	}
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTokenQuota, tokenId, quota)
		return nil
	}
	return increaseTokenQuota(tokenId, quota)
}

func increaseTokenQuota(id int, quota int) (err error) {
	err = DB.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota - ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	).Error
	return err
}

func DecreaseTokenQuota(id int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if common.RedisEnabled {
		goQuotaCacheUpdate(func() {
			if _, err := cacheApplyTokenQuotaDelta(id, key, int64(-quota)); err != nil {
				common.SysLog("failed to decrease token quota: " + err.Error())
			}
		})
	}
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTokenQuota, id, -quota)
		return nil
	}
	return decreaseTokenQuota(id, quota)
}

func decreaseTokenQuota(id int, quota int) (err error) {
	err = DB.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	).Error
	return err
}

// CountUserTokens returns total number of tokens for the given user, used for pagination
func CountUserTokens(userId int) (int64, error) {
	var total int64
	err := personalTokenScopeQuery(DB.Model(&Token{}).Where("user_id = ?", userId)).Count(&total).Error
	return total, err
}

// BatchDeleteTokens 删除指定用户的一组令牌，返回成功删除数量
func BatchDeleteTokens(ids []int, userId int) (int, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids 不能为空！")
	}

	tx := DB.Begin()

	var tokens []Token
	if err := personalTokenScopeQuery(tx.Where("user_id = ? AND id IN (?)", userId, ids)).Find(&tokens).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if err := invalidateTokensCache(tokens); err != nil {
		common.SysLog("failed to invalidate token cache before batch delete: " + err.Error())
	}

	if err := personalTokenScopeQuery(tx.Where("user_id = ? AND id IN (?)", userId, ids)).Delete(&Token{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}

	if err := tx.Commit().Error; err != nil {
		return 0, err
	}

	return len(tokens), nil
}

func GetTokenKeysByIds(ids []int, userId int) ([]Token, error) {
	var tokens []Token
	err := DB.Select("id", commonKeyCol).
		Where("user_id = ? AND id IN (?)", userId, ids).
		Find(&tokens).Error
	return tokens, err
}

// InvalidateUserTokensCache 清理指定用户所有令牌在 Redis 中的缓存，
// 配合 InvalidateUserCache 使用，可在用户被禁用/删除时立即阻断其令牌的请求。
// 下一次请求将从数据库重新加载令牌及用户状态，从而立即识别出被禁用的用户。
func InvalidateUserTokensCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	if userId <= 0 {
		return errors.New("userId 无效")
	}
	var tokens []Token
	if err := DB.Unscoped().
		Select("id", commonKeyCol).
		Where("user_id = ?", userId).
		Find(&tokens).Error; err != nil {
		return err
	}
	return invalidateTokensCache(tokens)
}

func invalidateTokensCache(tokens []Token) error {
	if !common.RedisEnabled {
		return nil
	}
	var firstErr error
	for _, t := range tokens {
		if t.Key == "" {
			continue
		}
		if err := invalidateTokenCacheForMutation(t.Key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
