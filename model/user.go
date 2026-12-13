package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const UserNameMaxLength = 20

var userSortColumns = map[string]string{
	"id":            "id",
	"username":      "username",
	"quota":         "quota",
	"group":         "group",
	"created_at":    "created_at",
	"last_login_at": "last_login_at",
}

type UserSortOptions struct {
	SortBy    string
	SortOrder string
}

func NewUserSortOptions(sortBy string, sortOrder string) UserSortOptions {
	normalizedSortBy := strings.ToLower(strings.TrimSpace(sortBy))
	normalizedSortOrder := strings.ToLower(strings.TrimSpace(sortOrder))
	if _, ok := userSortColumns[normalizedSortBy]; !ok {
		normalizedSortBy = "id"
		normalizedSortOrder = "desc"
	} else if normalizedSortOrder != "asc" {
		normalizedSortOrder = "desc"
	}

	return UserSortOptions{
		SortBy:    normalizedSortBy,
		SortOrder: normalizedSortOrder,
	}
}

func (options UserSortOptions) Apply(query *gorm.DB) *gorm.DB {
	columnName, ok := userSortColumns[options.SortBy]
	if !ok {
		columnName = "id"
	}
	q := query.Order(clause.OrderByColumn{
		Column: clause.Column{Name: columnName},
		Desc:   options.SortOrder != "asc",
	})
	if columnName != "id" {
		q = q.Order(clause.OrderByColumn{
			Column: clause.Column{Name: "id"},
			Desc:   true,
		})
	}
	return q
}

func resolveUserSortOptions(sortOptions []UserSortOptions) UserSortOptions {
	if len(sortOptions) == 0 {
		return NewUserSortOptions("", "")
	}
	return sortOptions[0]
}

// User if you add sensitive fields, don't forget to clean them in setupLogin function.
// Otherwise, the sensitive information will be saved on local storage in plain text!
type User struct {
	Id               int     `json:"id"`
	Username         string  `json:"username" gorm:"unique;index" validate:"max=50"`
	Password         string  `json:"password" gorm:"not null;" validate:"min=8,max=20,passwordStrength"`
	OriginalPassword string  `json:"original_password" gorm:"-:all"` // this field is only for Password change verification, don't save it to database!
	DisplayName      string  `json:"display_name" gorm:"index" validate:"max=20"`
	Role             int     `json:"role" gorm:"type:int;default:1"`   // admin, common
	Status           int     `json:"status" gorm:"type:int;default:1"` // enabled, disabled
	Email            string  `json:"email" gorm:"index" validate:"max=50"`
	GitHubId         string  `json:"github_id" gorm:"column:github_id;index"`
	DiscordId        string  `json:"discord_id" gorm:"column:discord_id;index"`
	OidcId           string  `json:"oidc_id" gorm:"column:oidc_id;index"`
	WeChatId         string  `json:"wechat_id" gorm:"column:wechat_id;index"`
	TelegramId       string  `json:"telegram_id" gorm:"column:telegram_id;index"`
	VerificationCode string  `json:"verification_code" gorm:"-:all"`                         // this field is only for Email verification, don't save it to database!
	AccessToken      *string `json:"-" gorm:"type:char(32);column:access_token;uniqueIndex"` // this token is for system management
	Quota            int     `json:"quota" gorm:"type:int;default:0"`
	UsedQuota        int     `json:"used_quota" gorm:"type:int;default:0;column:used_quota"` // used quota
	// ManualCashTopUpTotal 管理员按「现金账户」手动充值的累计额度（仅用于管理端
	// 现金/赠金拆分展示；历史手动充值没有该标记，默认 0，按赠金口径处理）。
	ManualCashTopUpTotal  int64          `json:"-" gorm:"type:bigint;default:0;column:manual_cash_topup_total"`
	RequestCount          int            `json:"request_count" gorm:"type:int;default:0;"` // request number
	TotalPromptTokens     int64          `json:"total_prompt_tokens" gorm:"type:bigint;default:0;column:total_prompt_tokens"`
	TotalCompletionTokens int64          `json:"total_completion_tokens" gorm:"type:bigint;default:0;column:total_completion_tokens"`
	TotalCacheTokens      int64          `json:"total_cache_tokens" gorm:"type:bigint;default:0;column:total_cache_tokens"`
	Group                 string         `json:"group" gorm:"type:varchar(64);default:'default'"`
	AffCode               string         `json:"aff_code" gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount              int            `json:"aff_count" gorm:"type:int;default:0;column:aff_count"`
	AffQuota              int            `json:"aff_quota" gorm:"type:int;default:0;column:aff_quota"`           // 邀请剩余额度
	AffHistoryQuota       int            `json:"aff_history_quota" gorm:"type:int;default:0;column:aff_history"` // 邀请历史额度
	InviterId             int            `json:"inviter_id" gorm:"type:int;column:inviter_id;index"`
	DeletedAt             gorm.DeletedAt `gorm:"index"`
	LinuxDOId             string         `json:"linux_do_id" gorm:"column:linux_do_id;index"`
	Setting               string         `json:"setting" gorm:"type:text;column:setting"`
	ModelDiscounts        string         `json:"-" gorm:"type:text;column:model_discounts"`
	Remark                string         `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	Phone                 string         `json:"phone" gorm:"type:varchar(32);index" validate:"max=32"`
	// PhoneVerifiedAt is set only after a code sent to that number was
	// redeemed. Rules that reward a filled phone number must key on this
	// rather than on Phone being non-empty: the profile form has always let
	// users store any string there.
	PhoneVerifiedAt int64 `json:"phone_verified_at" gorm:"type:bigint;not null;default:0;column:phone_verified_at"`
	// VerificationChannel is a request-only hint for registration: which
	// identifier the submitted code belongs to. It is never persisted.
	VerificationChannel string                     `json:"verification_channel,omitempty" gorm:"-:all"`
	StripeCustomer      string                     `json:"stripe_customer" gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt           int64                      `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	LastLoginAt         int64                      `json:"last_login_at" gorm:"default:0;column:last_login_at"`
	AuthVersion         int64                      `json:"-" gorm:"type:bigint;not null;default:1;column:auth_version"`
	AdminPermissions    map[string]map[string]bool `json:"admin_permissions,omitempty" gorm:"-:all"`

	// 以下为非持久化字段（port from develop 51b3f79/#86）：用户有效订阅
	//（status=active 且 end_time>now）的原生 token 额度统计，由 controller 层查询
	// user_subscriptions 聚合后填充。口径与数据看板「当前余额/历史消耗」保持一致：
	// 不做货币换算，直接展示订阅 token 数值。
	SubscriptionTotalQuota  int64 `json:"subscription_total_quota" gorm:"-"`  // 有效订阅 token 总和（仅有限订阅 amount_total>0）
	SubscriptionRemainQuota int64 `json:"subscription_remain_quota" gorm:"-"` // 剩余 token 总和（逐订阅 max(0, amount_total-amount_used) 后求和）
	SubscriptionUsedQuota   int64 `json:"subscription_used_quota" gorm:"-"`   // 有效订阅已使用 token 总和
	SubscriptionUnlimited   bool  `json:"subscription_unlimited" gorm:"-"`    // 存在 amount_total<=0 的有效订阅（不限量）
	// 订阅剩余价值（USD）：逐有限订阅按 套餐现价 × 剩余/总量 折算后求和，
	// 口径与数据看板「订阅余额」一致。
	SubscriptionRemainValue float64 `json:"subscription_remain_value" gorm:"-"`

	// 管理端展示口径（非持久化，由 FillUserTopUpBreakdown 在用户详情接口填充）：
	// 累计在线充值额度 / 累计赠送额度。指针用于区分「未计算」（列表接口）与真实的 0。
	CashTopUpTotal *int `json:"cash_topup_total,omitempty" gorm:"-"`
	GiftTopUpTotal *int `json:"gift_topup_total,omitempty" gorm:"-"`
}

func (user *User) ToBaseUser() *UserBase {
	cache := &UserBase{
		Id:             user.Id,
		Group:          user.Group,
		Quota:          user.Quota,
		Status:         user.Status,
		Role:           user.Role,
		Username:       user.Username,
		Setting:        user.Setting,
		ModelDiscounts: user.ModelDiscounts,
		Email:          user.Email,
		AuthVersion:    user.AuthVersion,
		CacheSchema:    userCacheSchemaVersion,
	}
	return cache
}

func (user *User) GetAccessToken() string {
	if user.AccessToken == nil {
		return ""
	}
	return *user.AccessToken
}

func (user *User) SetAccessToken(token string) {
	user.AccessToken = &token
}

// UpdateUserAccessToken rotates a dashboard personal access token without
// writing a stale user snapshot back over concurrently updated fields.
func UpdateUserAccessToken(id int, token string) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	result := DB.Model(&User{}).Where("id = ?", id).Update("access_token", token)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (user *User) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

func (user *User) SetSetting(setting dto.UserSetting) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog("failed to marshal setting: " + err.Error())
		return
	}
	user.Setting = string(settingBytes)
}

func UpdateUserSetting(userId int, setting dto.UserSetting) error {
	if userId == 0 {
		return errors.New("id 为空！")
	}
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		return err
	}
	settingValue := string(settingBytes)
	if err = DB.Model(&User{}).Where("id = ?", userId).Update("setting", settingValue).Error; err != nil {
		return err
	}
	return updateUserSettingCache(userId, settingValue)
}

// userBindColumns 允许通过 UpdateUserBindColumn 更新的第三方账号绑定列白名单。
// 列名只可能来自代码内部的 provider 实现，白名单是防御纵深，不依赖调用方自律。
var userBindColumns = map[string]bool{
	"github_id":   true,
	"discord_id":  true,
	"oidc_id":     true,
	"linux_do_id": true,
	"wechat_id":   true,
}

// UpdateUserBindColumn 第三方账号绑定字段的专用更新。
// 绑定操作必须只写绑定列：若改为“读取完整用户 → 改一个字段 → 整体更新”，
// 读快照期间并发发生的封禁、降权或分组变更会被旧快照覆盖恢复。
// 角色、状态、分组只允许通过各自带锁/CAS 的专用方法修改。
func UpdateUserBindColumn(userId int, column string, value string) error {
	if userId <= 0 {
		return errors.New("id 为空！")
	}
	if !userBindColumns[column] {
		return fmt.Errorf("invalid user bind column: %s", column)
	}
	return DB.Model(&User{}).Where("id = ?", userId).Update(column, value).Error
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfigForRole(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":      true,
		"playground":   true,
		"media_studio": true,
		"chat":         true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

// CheckUserExistOrDeleted check if user exist or deleted, if not exist, return false, nil, if deleted or exist, return true, nil
func CheckUserExistOrDeleted(username string, email string) (bool, error) {
	var user User

	// err := DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	// check email if empty
	var err error
	email = NormalizeEmail(email)
	if email == "" {
		err = DB.Unscoped().First(&user, "username = ?", username).Error
	} else {
		err = DB.Unscoped().First(&user, "username = ? or LOWER(email) = ?", username, email).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// not exist, return false, nil
			return false, nil
		}
		// other error, return false, err
		return false, err
	}
	// exist, return true, nil
	return true, nil
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// NormalizePhone canonicalises a number to E.164 so that the same person
// cannot occupy two rows by typing the number differently.
func NormalizePhone(phone string) string {
	return common.NormalizePhone(phone)
}

// phoneQuery scopes a lookup to the canonical form. Rows written before the
// number was normalised keep their original spelling, so the comparison
// covers both sides.
func phoneQuery(tx *gorm.DB, phone string) *gorm.DB {
	if tx == nil {
		tx = DB
	}
	normalized := NormalizePhone(phone)
	return tx.Model(&User{}).Where("phone = ?", normalized)
}

func IsPhoneAvailable(phone string, excludeUserID int) (bool, error) {
	if NormalizePhone(phone) == "" {
		return true, nil
	}
	query := phoneQuery(nil, phone)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func IsPhoneAlreadyTaken(phone string) bool {
	available, err := IsPhoneAvailable(phone, 0)
	if err != nil {
		return false
	}
	return !available
}

func EnsurePhoneAvailable(phone string, excludeUserID int) error {
	available, err := IsPhoneAvailable(phone, excludeUserID)
	if err != nil {
		return err
	}
	if !available {
		return ErrPhoneAlreadyTaken
	}
	return nil
}

func ensurePhoneAvailableWithTx(tx *gorm.DB, phone string, excludeUserID int) error {
	if NormalizePhone(phone) == "" {
		return nil
	}
	query := phoneQuery(tx, phone)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrPhoneAlreadyTaken
	}
	return nil
}

// BindPhoneToUser attaches a verified number to an account.
//
// Unlike BindEmailToUser this does not take the per-value advisory lock. A
// phone collision is caught by the check inside the transaction and by
// EnsurePhoneAvailable at the call site; adding a second locking protocol
// for one column is not worth the complexity until it is shown to matter.
func BindPhoneToUser(user *User, phone string) error {
	phone = NormalizePhone(phone)
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := ensurePhoneAvailableWithTx(tx, phone, user.Id); err != nil {
			return err
		}
		user.Phone = phone
		user.PhoneVerifiedAt = common.GetTimestamp()
		return user.UpdateWithTx(tx, false)
	}); err != nil {
		return err
	}
	return updateUserCache(*user)
}

func emailQuery(tx *gorm.DB, email string) *gorm.DB {
	if tx == nil {
		tx = DB
	}
	return tx.Unscoped().Model(&User{}).Where("LOWER(email) = ?", NormalizeEmail(email))
}

func CountUsersByEmail(email string) (int64, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return 0, nil
	}
	var count int64
	err := emailQuery(DB, email).Count(&count).Error
	return count, err
}

func IsEmailAvailable(email string, excludeUserID int) (bool, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return true, nil
	}
	query := emailQuery(DB, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func EnsureEmailAvailable(email string, excludeUserID int) error {
	available, err := IsEmailAvailable(email, excludeUserID)
	if err != nil {
		return err
	}
	if !available {
		return ErrEmailAlreadyTaken
	}
	return nil
}

// withNormalizedEmailLock serializes concurrent writers that target the same
// normalized email inside tx, so a "check then write" sequence cannot be raced
// by two transactions. It must be called inside an active transaction; the lock
// is scoped to that transaction and released on commit/rollback.
//
//   - PostgreSQL: transaction-level advisory lock keyed by the normalized email.
//   - MySQL (default REPEATABLE READ): a locking read that takes a next-key/gap
//     lock on the email index, blocking concurrent inserts of the same value.
//   - SQLite: no explicit lock; the single-writer model already serializes the
//     write, so a racing second write fails instead of duplicating.
//
// An empty email is allowed to repeat and needs no serialization.
func withNormalizedEmailLock(tx *gorm.DB, email string, fn func(tx *gorm.DB) error) error {
	email = NormalizeEmail(email)
	if email == "" {
		return fn(tx)
	}
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", email).Error; err != nil {
			return err
		}
	case common.UsingMainDatabase(common.DatabaseTypeMySQL):
		var ids []int
		if err := tx.Raw("SELECT id FROM users WHERE email = ? FOR UPDATE", email).Scan(&ids).Error; err != nil {
			return err
		}
	}
	return fn(tx)
}

func GetMaxUserId() int {
	var user User
	DB.Unscoped().Last(&user)
	return user.Id
}

func GetAllUsers(pageInfo *common.PageInfo, sortOptions ...UserSortOptions) (users []*User, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// Get total count within transaction
	err = tx.Unscoped().Model(&User{}).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated users within same transaction
	order := resolveUserSortOptions(sortOptions)
	err = order.Apply(tx.Unscoped()).Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Omit("password", "access_token").Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func SearchUsers(keyword string, group string, role *int, status *int, startIdx int, num int, sortOptions ...UserSortOptions) ([]*User, int64, error) {
	var users []*User
	var total int64
	var err error

	// 开始事务
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 构建基础查询
	query := tx.Unscoped().Model(&User{})

	// 构建搜索条件
	likeCondition := "username LIKE ? OR email LIKE ? OR display_name LIKE ?"
	likeArgs := []interface{}{"%" + keyword + "%", "%" + keyword + "%", "%" + keyword + "%"}

	// 尝试将关键字转换为整数ID
	keywordInt, err := strconv.Atoi(keyword)
	if err == nil {
		// 如果是数字，同时搜索ID和其他字段
		likeCondition = "id = ? OR " + likeCondition
		likeArgs = append([]interface{}{keywordInt}, likeArgs...)
	}

	query = query.Where("("+likeCondition+")", likeArgs...)
	if group != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	if role != nil {
		query = query.Where("role = ?", *role)
	}
	if status != nil {
		if *status == -1 {
			query = query.Where("deleted_at IS NOT NULL")
		} else {
			query = query.Where("deleted_at IS NULL").Where("status = ?", *status)
		}
	}

	// 获取总数
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 获取分页数据
	order := resolveUserSortOptions(sortOptions)
	err = order.Apply(query.Omit("password", "access_token")).Limit(num).Offset(startIdx).Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 提交事务
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func GetUserById(id int, selectAll bool) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(&user, "id = ?", id).Error
	} else {
		err = DB.Omit("password", "access_token").First(&user, "id = ?", id).Error
	}
	return &user, err
}

// GetUsersByIds returns a map of user id to user for the given ids, with
// passwords omitted. Missing ids are simply absent from the map.
func GetUsersByIds(ids []int) (map[int]*User, error) {
	byId := make(map[int]*User, len(ids))
	if len(ids) == 0 {
		return byId, nil
	}
	var users []*User
	if err := DB.Omit("password", "access_token").
		Where("id IN ?", ids).
		Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		byId[u.Id] = u
	}
	return byId, nil
}

func GetUserIdByAffCode(affCode string) (int, error) {
	if affCode == "" {
		return 0, errors.New("affCode 为空！")
	}
	var user User
	err := DB.Select("id").First(&user, "aff_code = ?", affCode).Error
	return user.Id, err
}

// HasInvitees 检查指定用户是否已经邀请过其他用户（即 users 表中是否存在 inviter_id == userId 的记录）
func HasInvitees(userId int) (bool, error) {
	return HasInviteesTx(DB, userId)
}

// HasInviteesTx 是 HasInvitees 的事务内变体：调用方在与行锁相同的事务中
// 检查邀请记录（见 UpdateUser 的分组修改守卫），避免检查与写入之间的竞态。
func HasInviteesTx(tx *gorm.DB, userId int) (bool, error) {
	var count int64
	if err := tx.Model(&User{}).Where("inviter_id = ?", userId).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ErrUserGroupModifyForbidden 用户已有邀请记录时禁止修改分组
var ErrUserGroupModifyForbidden = errors.New("user has invitees, group modification forbidden")

// UpdateUserGroupWithInviteesTx 更新用户分组，并在同一事务内同步其直接下级
// 的分组，保持"邀请人与下级同组"不变量（注册时下级继承邀请人分组，订阅驱动
// 的分组变更同样联动下级）。订阅的升级/降级/过期恢复路径使用本函数；管理员的
// UpdateUser 改分组仍由 ErrUserGroupModifyForbidden 守卫拒绝。
func UpdateUserGroupWithInviteesTx(tx *gorm.DB, userId int, group string) error {
	if err := tx.Model(&User{}).Where("id = ?", userId).Update("group", group).Error; err != nil {
		return err
	}
	return tx.Model(&User{}).Where("inviter_id = ?", userId).Update("group", group).Error
}

// GetUserGroupByIdTx 在事务内锁定用户行并读取其分组。锁在事务提交/回滚时
// 释放；调用方应把依赖该分组的一致性读取或写入放在同一事务中（注册继承
// 邀请人分组、UpdateUser 的分组修改守卫、订阅升降级等）。
func GetUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var user User
	if err := lockForUpdate(tx).First(&user, userId).Error; err != nil {
		return "", err
	}
	return user.Group, nil
}

func DeleteUserById(id int) (err error) {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.Delete()
}

// HardDeleteUserById 是 HardDelete 的按 id 入口，同样只清理账号自身：需要一并收口
// 组织成员关系的调用方必须走 service.DeleteUserAccount，直接调用本函数会让成员行
// 残留，被下一个复用该 user id 的账号继承。
func HardDeleteUserById(id int) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.HardDelete()
}

func inviteUser(inviterId int) error {
	result := DB.Model(&User{}).Where("id = ?", inviterId).Updates(map[string]interface{}{
		"aff_count":   gorm.Expr("aff_count + ?", 1),
		"aff_quota":   gorm.Expr("aff_quota + ?", common.QuotaForInviter),
		"aff_history": gorm.Expr("aff_history + ?", common.QuotaForInviter),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (user *User) TransferAffQuotaToQuota(quota int) error {
	// 检查quota是否小于最小额度
	if float64(quota) < common.QuotaPerUnit {
		return fmt.Errorf("转移额度最小为%s！", logger.LogQuota(common.QuotaFromFloat(common.QuotaPerUnit)))
	}

	// 开始数据库事务
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback() // 确保在函数退出时事务能回滚

	// 加锁查询用户以确保数据一致性
	err := lockForUpdate(tx).First(user, user.Id).Error
	if err != nil {
		return err
	}

	// 再次检查用户的AffQuota是否足够
	if user.AffQuota < quota {
		return errors.New("邀请额度不足！")
	}

	// 更新用户额度
	user.AffQuota -= quota
	user.Quota += quota

	// 保存用户状态
	if err := tx.Save(user).Error; err != nil {
		return err
	}

	// 提交事务
	return tx.Commit().Error
}

func (user *User) prepareForInsert(tx *gorm.DB) error {
	user.Email = NormalizeEmail(user.Email)
	if err := ensureEmailAvailableWithTx(tx, user.Email, 0); err != nil {
		return err
	}
	if user.Password == "" {
		return nil
	}
	var err error
	user.Password, err = common.Password2Hash(user.Password)
	return err
}

// BindEmailToUser atomically checks email availability and assigns it to the
// user, serializing concurrent binds of the same email so two accounts cannot
// end up sharing one address. The email is normalized before check and store.
func BindEmailToUser(user *User, email string) error {
	email = NormalizeEmail(email)
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			if err := ensureEmailAvailableWithTx(tx, email, user.Id); err != nil {
				return err
			}
			user.Email = email
			return user.UpdateWithTx(tx, false)
		})
	}); err != nil {
		return err
	}
	return updateUserCache(*user)
}

func ensureEmailAvailableWithTx(tx *gorm.DB, email string, excludeUserID int) error {
	email = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	query := emailQuery(tx, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrEmailAlreadyTaken
	}
	return nil
}

func (user *User) Insert(inviterId int) error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
			if err := user.prepareForInsert(tx); err != nil {
				return err
			}
			user.Quota = common.QuotaForNewUser
			user.AffCode = common.GetRandomString(4)

			// 初始化用户设置，包括默认的边栏配置
			if user.Setting == "" {
				defaultSetting := dto.UserSetting{}
				// 这里暂时不设置SidebarModules，因为需要在用户创建后根据角色设置
				user.SetSetting(defaultSetting)
			}

			return tx.Create(user).Error
		})
	}); err != nil {
		return err
	}

	user.finishInsert(inviterId)
	return nil
}

func (user *User) finishInsert(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	// 需要重新获取用户以确保有正确的ID和Role
	var createdUser User
	if err := DB.Where("username = ?", user.Username).First(&createdUser).Error; err == nil {
		// 生成基于角色的默认边栏配置
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 {
		if common.QuotaForInvitee > 0 {
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
		if common.QuotaForInviter > 0 {
			//_ = IncreaseUserQuota(inviterId, common.QuotaForInviter)
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			_ = inviteUser(inviterId)
		}
	}
}

func (user *User) FinishInsert(inviterId int) {
	user.finishInsert(inviterId)
}

// InsertWithTx inserts a new user within an existing transaction.
// This is used for OAuth registration where user creation and binding need to be atomic.
// Post-creation tasks (sidebar config, logs, inviter rewards) are handled after the transaction commits.
func (user *User) InsertWithTx(tx *gorm.DB, inviterId int) error {
	return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
		if err := user.prepareForInsert(tx); err != nil {
			return err
		}
		user.Quota = common.QuotaForNewUser
		user.AffCode = common.GetRandomString(4)

		// 初始化用户设置
		if user.Setting == "" {
			defaultSetting := dto.UserSetting{}
			user.SetSetting(defaultSetting)
		}

		return tx.Create(user).Error
	})
}

// FinalizeOAuthUserCreation performs post-transaction tasks for OAuth user creation.
// This should be called after the transaction commits successfully.
func (user *User) FinalizeOAuthUserCreation(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	var createdUser User
	if err := DB.Where("id = ?", user.Id).First(&createdUser).Error; err == nil {
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 {
		if common.QuotaForInvitee > 0 {
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
		if common.QuotaForInviter > 0 {
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			_ = inviteUser(inviterId)
		}
	}
}

func (user *User) Update(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.UpdateWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if err := updateUserCache(*user); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

func (user *User) UpdateWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	newUser := *user
	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	// Updates(struct) ignores zero values. Match that behavior when deciding
	// whether this request actually changes authentication-sensitive state;
	// partial self-profile updates intentionally leave role/status/group empty.
	authChanged := (updatePassword && current.Password != newUser.Password) ||
		(newUser.Role != 0 && current.Role != newUser.Role) ||
		(newUser.Status != 0 && current.Status != newUser.Status) ||
		(newUser.Group != "" && current.Group != newUser.Group)
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}
	if err = tx.Model(&current).Omit(
		"access_token",
		"quota",
		"used_quota",
		"request_count",
		"aff_count",
		"aff_quota",
		"aff_history",
		"auth_version",
	).Updates(newUser).Error; err != nil {
		return err
	}
	return tx.First(user, user.Id).Error
}

func (user *User) Edit(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.EditWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if err := updateUserCache(*user); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

func (user *User) EditWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}

	newUser := *user
	updates := map[string]interface{}{
		"username":     newUser.Username,
		"display_name": newUser.DisplayName,
		"group":        newUser.Group,
		"remark":       newUser.Remark,
		"phone":        newUser.Phone,
	}
	if updatePassword {
		updates["password"] = newUser.Password
	}

	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	authChanged := (updatePassword && current.Password != newUser.Password) || current.Group != newUser.Group
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}
	if err = tx.Model(&current).Updates(updates).Error; err != nil {
		return err
	}
	return tx.First(user, user.Id).Error
}

func (user *User) ClearBinding(bindingType string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}

	bindingColumnMap := map[string]string{
		"email":    "email",
		"github":   "github_id",
		"discord":  "discord_id",
		"oidc":     "oidc_id",
		"wechat":   "wechat_id",
		"telegram": "telegram_id",
		"linuxdo":  "linux_do_id",
	}

	column, ok := bindingColumnMap[bindingType]
	if !ok {
		return errors.New("invalid binding type")
	}

	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", user.Id).Update(column, "").Error; err != nil {
			return err
		}
		if bindingType == ExternalIdentityProviderTelegram {
			return ReleaseExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, user.Id)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := DB.Where("id = ?", user.Id).First(user).Error; err != nil {
		return err
	}

	return updateUserCache(*user)
}

func (user *User) Delete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	var nextAuthVersion int64
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		nextAuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		return tx.Delete(user).Error
	}); err != nil {
		return err
	}
	if err := publishCommittedUserAuthVersion(user.Id, nextAuthVersion); err != nil {
		return err
	}
	if _, err := RevokeAllUserSessions(user.Id, "user_deleted"); err != nil {
		return err
	}
	return invalidateUserCache(user.Id)
}

// HardDeletedUser 携带硬删事务提交后仍需处理的数据。发布会话 tombstone 与失效缓存
// 都必须在提交之后进行：提交前发布会让并发请求读到尚未落库的状态。
type HardDeletedUser struct {
	Id          int
	AuthVersion int64
	Tokens      []Token
}

// Finalize 执行硬删提交后的收尾：发布 tombstone 并失效缓存。任一步失败只记日志，
// 与拆分前的行为一致（删除已经提交，不能因为收尾失败而把错误抛给调用方）。
func (deleted *HardDeletedUser) Finalize() error {
	if deleted == nil || deleted.Id <= 0 {
		return nil
	}
	if err := publishCommittedUserAuthVersion(deleted.Id, deleted.AuthVersion); err != nil {
		common.SysError(fmt.Sprintf("failed to publish auth tombstone after hard deleting user %d: %v", deleted.Id, err))
	}
	if err := invalidateTokensCache(deleted.Tokens); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate token cache after hard deleting user %d: %v", deleted.Id, err))
	}
	if err := invalidateUserCache(deleted.Id); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate user cache after hard deleting user %d: %v", deleted.Id, err))
	}
	if err := RefreshUserModelAllowListCache(deleted.Id); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate model allow list cache after hard deleting user %d: %v", deleted.Id, err))
	}
	return nil
}

// HardDeleteUserWithTx 在调用方的事务里硬删除一个账号，并收口与该账号生命周期绑定的
// 非认证数据。返回值的 Finalize 必须在事务提交后调用。
func HardDeleteUserWithTx(tx *gorm.DB, userId int) (*HardDeletedUser, error) {
	if tx == nil || userId <= 0 {
		return nil, errors.New("id 为空！")
	}
	deleted := &HardDeletedUser{Id: userId}
	var err error
	deleted.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, userId)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		if err := tx.Unscoped().Select("id", commonKeyCol).Where("user_id = ?", userId).Find(&deleted.Tokens).Error; err != nil {
			return nil, err
		}
	}
	// blocker 行按 token_id 关联，与缓存无关，因此单独取一次 id（不受 RedisEnabled 影响）。
	var tokenIds []int
	if err := tx.Model(&Token{}).Where("user_id = ?", userId).Pluck("id", &tokenIds).Error; err != nil {
		return nil, err
	}
	if len(tokenIds) > 0 {
		now := common.GetTimestamp()
		if err := tx.Model(&OrganizationTokenSystemBlocker{}).
			Where("token_id IN ? AND status = ?", tokenIds, OrganizationTokenBlockerStatusActive).
			Updates(map[string]any{
				"status":     OrganizationTokenBlockerStatusCleared,
				"cleared_at": now,
				"updated_at": now,
			}).Error; err != nil {
			return nil, err
		}
	}
	// 账号上下文属于账号级活状态，随账号一起消失。
	if err := tx.Where("user_id = ?", userId).Delete(&UserAccountContext{}).Error; err != nil {
		return nil, err
	}
	if err := deleteUserAuthenticationData(tx, userId); err != nil {
		return nil, err
	}
	if err := tx.Unscoped().Delete(&User{Id: userId}).Error; err != nil {
		return nil, err
	}
	return deleted, nil
}

// HardDelete 在独立事务里硬删一个账号，只清理账号自身，不碰组织状态：需要一并收口
// 组织成员关系的调用方必须走 service.DeleteUserAccount，直接调用本函数会让成员行
// 残留，被下一个复用该 user id 的账号继承。
func (user *User) HardDelete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	var deleted *HardDeletedUser
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		deleted, err = HardDeleteUserWithTx(tx, user.Id)
		return err
	}); err != nil {
		return err
	}
	return deleted.Finalize()
}

func deleteUserAuthenticationData(tx *gorm.DB, userId int) error {
	if err := releaseAllExternalIdentitiesWithTx(tx, userId); err != nil {
		return err
	}
	for _, authenticationData := range []any{
		&TwoFABackupCode{},
		&TwoFA{},
		&UserSession{},
		&AuthFlow{},
		&PasskeyCredential{},
		&Token{},
	} {
		if err := tx.Unscoped().Where("user_id = ?", userId).Delete(authenticationData).Error; err != nil {
			return err
		}
	}
	return deleteUserOAuthBindingsByUserId(tx, userId)
}

// ValidateAndFill check password & user status
func (user *User) ValidateAndFill() (err error) {
	// When querying with struct, GORM will only query with non-zero fields,
	// that means if your field's value is 0, '', false or other zero values,
	// it won't be used to build query conditions
	password := user.Password
	username := strings.TrimSpace(user.Username)
	if username == "" || password == "" {
		return ErrUserEmptyCredentials
	}
	// find by username or email
	err = DB.Where("username = ? OR email = ?", username, username).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidCredentials
		}
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	if user.Password == "" {
		return ErrInvalidCredentials
	}
	okay := common.ValidatePasswordAndHash(password, user.Password)
	if !okay || user.Status != common.UserStatusEnabled {
		return ErrInvalidCredentials
	}
	return nil
}

func (user *User) FillUserById() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	DB.Where(User{Id: user.Id}).First(user)
	return nil
}

func (user *User) FillUserByEmail() error {
	if user.Email == "" {
		return errors.New("email 为空！")
	}
	DB.Where(User{Email: user.Email}).First(user)
	return nil
}

func (user *User) FillUserByGitHubId() error {
	if user.GitHubId == "" {
		return errors.New("GitHub id 为空！")
	}
	DB.Where(User{GitHubId: user.GitHubId}).First(user)
	return nil
}

// UpdateGitHubId updates the user's GitHub ID (used for migration from login to numeric ID)
func (user *User) UpdateGitHubId(newGitHubId string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	return DB.Model(user).Update("github_id", newGitHubId).Error
}

func (user *User) FillUserByDiscordId() error {
	if user.DiscordId == "" {
		return errors.New("discord id 为空！")
	}
	DB.Where(User{DiscordId: user.DiscordId}).First(user)
	return nil
}

func (user *User) FillUserByOidcId() error {
	if user.OidcId == "" {
		return errors.New("oidc id 为空！")
	}
	DB.Where(User{OidcId: user.OidcId}).First(user)
	return nil
}

func (user *User) FillUserByWeChatId() error {
	if user.WeChatId == "" {
		return errors.New("WeChat id 为空！")
	}
	DB.Where(User{WeChatId: user.WeChatId}).First(user)
	return nil
}

func (user *User) FillUserByTelegramId() error {
	if user.TelegramId == "" {
		return errors.New("Telegram id 为空！")
	}
	err := DB.Where(User{TelegramId: user.TelegramId}).First(user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("该 Telegram 账户未绑定")
	}
	return nil
}

func IsEmailAlreadyTaken(email string) bool {
	count, err := CountUsersByEmail(email)
	return err == nil && count > 0
}

func GetUniqueUserByEmail(email string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return nil, ErrEmailNotFound
	}
	var users []User
	if err := DB.Where("LOWER(email) = ?", email).Limit(2).Find(&users).Error; err != nil {
		return nil, err
	}
	switch len(users) {
	case 0:
		return nil, ErrEmailNotFound
	case 1:
		return &users[0], nil
	default:
		return nil, ErrEmailAmbiguous
	}
}

func IsWeChatIdAlreadyTaken(wechatId string) bool {
	return DB.Unscoped().Where("wechat_id = ?", wechatId).Find(&User{}).RowsAffected == 1
}

func IsGitHubIdAlreadyTaken(githubId string) bool {
	return DB.Unscoped().Where("github_id = ?", githubId).Find(&User{}).RowsAffected == 1
}

func IsDiscordIdAlreadyTaken(discordId string) bool {
	return DB.Unscoped().Where("discord_id = ?", discordId).Find(&User{}).RowsAffected == 1
}

func IsOidcIdAlreadyTaken(oidcId string) bool {
	return DB.Where("oidc_id = ?", oidcId).Find(&User{}).RowsAffected == 1
}

func IsTelegramIdAlreadyTaken(telegramId string) bool {
	return DB.Unscoped().Where("telegram_id = ?", telegramId).Find(&User{}).RowsAffected == 1
}

// ResetUserPasswordByEmail resets a user's password by email. The first
// return value reports whether the password update committed: the transaction
// may commit while a post-commit step (auth cache publish / session revoke)
// fails, in which case the caller must still treat the password as changed —
// e.g. consume the reset token, otherwise it can be replayed.
func ResetUserPasswordByEmail(email string, password string) (bool, error) {
	if email == "" || password == "" {
		return false, errors.New("邮箱地址或密码为空！")
	}
	user, err := GetUniqueUserByEmail(email)
	if err != nil {
		return false, err
	}
	hashedPassword, err := common.Password2Hash(password)
	if err != nil {
		return false, err
	}
	if err = DB.Transaction(func(tx *gorm.DB) error {
		if _, err := IncrementUserAuthVersionWithTx(tx, user.Id); err != nil {
			return err
		}
		return tx.Model(&User{}).Where("id = ?", user.Id).Update("password", hashedPassword).Error
	}); err != nil {
		return false, err
	}
	if err := PublishUserAuthCache(user.Id); err != nil {
		return true, err
	}
	_, err = RevokeAllUserSessions(user.Id, "password_reset")
	return true, err
}

func IsAdmin(userId int) bool {
	if userId == 0 {
		return false
	}
	var user User
	err := DB.Where("id = ?", userId).Select("role").Find(&user).Error
	if err != nil {
		common.SysLog("no such user " + err.Error())
		return false
	}
	return user.Role >= common.RoleAdminUser
}

func ValidateAccessToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	token = strings.Replace(token, "Bearer ", "", 1)
	user := &User{}
	err := DB.Where("access_token = ?", token).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return user, nil
}

// GetUserQuota gets quota from Redis first, falls back to DB if needed
func GetUserQuota(id int, fromDB bool) (quota int, err error) {
	if !fromDB && common.RedisEnabled {
		return getUserQuotaCache(id)
	}
	err = DB.Model(&User{}).Where("id = ?", id).Select("quota").Find(&quota).Error
	if err != nil {
		return 0, err
	}

	return quota, nil
}

func GetUserUsedQuota(id int) (quota int, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("used_quota").Find(&quota).Error
	return quota, err
}

func GetUserEmail(id int) (email string, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("email").Find(&email).Error
	return email, err
}

// GetUserGroup gets group from Redis first, falls back to DB if needed
func GetUserGroup(id int, fromDB bool) (group string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			goQuotaCacheUpdate(func() {
				if err := RefreshUserGroupCache(id); err != nil {
					common.SysLog("failed to update user group cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		group, err := getUserGroupCache(id)
		if err == nil {
			return group, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select(commonGroupCol).Find(&group).Error
	if err != nil {
		return "", err
	}

	return group, nil
}

// GetUserSetting gets setting from Redis first, falls back to DB if needed
func GetUserSetting(id int, fromDB bool) (settingMap dto.UserSetting, err error) {
	var setting string
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			goQuotaCacheUpdate(func() {
				if err := updateUserSettingCache(id, setting); err != nil {
					common.SysLog("failed to update user setting cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		setting, err := getUserSettingCache(id)
		if err == nil {
			return setting, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil setting
	var safeSetting sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("setting").Find(&safeSetting).Error
	if err != nil {
		return settingMap, err
	}
	if safeSetting.Valid {
		setting = safeSetting.String
	} else {
		setting = ""
	}
	userBase := &UserBase{
		Setting: setting,
	}
	return userBase.GetSetting(), nil
}

// GetUserModelDiscounts gets the model discount table from Redis first, falls
// back to DB if needed
func GetUserModelDiscounts(id int, fromDB bool) (discounts map[string]float64, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			goQuotaCacheUpdate(func() {
				if err := RefreshUserModelDiscountsCache(id); err != nil {
					common.SysLog("failed to update user model discounts cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		userCache, cacheErr := cacheGetUserBase(id)
		if cacheErr == nil {
			return userCache.GetModelDiscounts(), nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil discounts (a row written before the column existed)
	var safeDiscounts sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("model_discounts").Find(&safeDiscounts).Error
	if err != nil {
		return nil, err
	}
	return ParseUserModelDiscounts(safeDiscounts.String), nil
}

func IncreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if err := common.ValidateWalletQuota(quota); err != nil {
		return err
	}
	if !db && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUserQuota, id, quota)
		goQuotaCacheUpdate(func() {
			if err := cacheIncrUserQuota(id, int64(quota)); err != nil {
				common.SysLog("failed to increase user quota: " + err.Error())
			}
		})
		return nil
	}
	if err := increaseUserQuota(id, quota); err != nil {
		return err
	}
	goQuotaCacheUpdate(func() {
		if err := cacheIncrUserQuota(id, int64(quota)); err != nil {
			common.SysLog("failed to increase user quota: " + err.Error())
		}
	})
	return nil
}

func increaseUserQuota(id int, quota int) (err error) {
	result := DB.Model(&User{}).
		Where("id = ? AND quota <= ?", id, common.MaxWalletQuota-quota).
		Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	var count int64
	if err := DB.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrWalletQuotaLimitExceeded
}

// IncreaseUserQuotaAndManualCash 管理员按「现金账户」充值：在同一 UPDATE 里
// 增加余额与累计现金充值，保留钱包上限守卫，供管理端现金/赠金拆分展示使用。
func IncreaseUserQuotaAndManualCash(id int, quota int) (err error) {
	if quota <= 0 {
		return errors.New("quota 不能为负数！")
	}
	if err := common.ValidateWalletQuota(quota); err != nil {
		return err
	}
	result := DB.Model(&User{}).
		Where("id = ? AND quota <= ?", id, common.MaxWalletQuota-quota).
		Updates(map[string]interface{}{
			"quota":                   gorm.Expr("quota + ?", quota),
			"manual_cash_topup_total": gorm.Expr("manual_cash_topup_total + ?", quota),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		var count int64
		if err := DB.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
		return ErrWalletQuotaLimitExceeded
	}
	goQuotaCacheUpdate(func() {
		if err := cacheIncrUserQuota(id, int64(quota)); err != nil {
			common.SysLog("failed to increase user quota: " + err.Error())
		}
	})
	return nil
}

func DecreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	goQuotaCacheUpdate(func() {
		err := cacheDecrUserQuota(id, int64(quota))
		if err != nil {
			common.SysLog("failed to decrease user quota: " + err.Error())
		}
	})
	if !db && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUserQuota, id, -quota)
		return nil
	}
	return decreaseUserQuota(id, quota)
}

func decreaseUserQuota(id int, quota int) (err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota - ?", quota)).Error
	if err != nil {
		return err
	}
	return err
}

func DeltaUpdateUserQuota(id int, delta int) (err error) {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return IncreaseUserQuota(id, delta, false)
	} else {
		return DecreaseUserQuota(id, -delta, false)
	}
}

//func GetRootUserEmail() (email string) {
//	DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Select("email").Find(&email)
//	return email
//}

func GetRootUser() (user *User) {
	DB.Where("role = ?", common.RoleRootUser).First(&user)
	return user
}

func UpdateUserLastLoginAt(id int) {
	if err := DB.Model(&User{}).Where("id = ?", id).Update("last_login_at", common.GetTimestamp()).Error; err != nil {
		common.SysLog("failed to update user last_login_at: " + err.Error())
	}
}

func UpdateUserUsedQuotaAndRequestCount(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		addNewRecord(BatchUpdateTypeRequestCount, id, 1)
		return
	}
	updateUserUsedQuotaAndRequestCount(id, quota, 1)
}

// UpdateUserUsedQuota adjusts accumulated usage without changing request count.
func UpdateUserUsedQuota(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		return
	}
	if err := DB.Model(&User{}).Where("id = ?", id).Update("used_quota", gorm.Expr("used_quota + ?", quota)).Error; err != nil {
		common.SysLog("failed to update user used quota: " + err.Error())
	}
}

func updateUserUsedQuotaAndRequestCount(id int, quota int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"request_count": gorm.Expr("request_count + ?", count),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota and request count: " + err.Error())
		return
	}

	//// 更新缓存
	//if err := invalidateUserCache(id); err != nil {
	//	common.SysError("failed to invalidate user cache: " + err.Error())
	//}
}

// updateUserQuotaUsedQuotaAndRequestCount 一次 UPDATE 提交用户余额 / 已用额度 /
// 请求数三件套。错误由调用方处理：批量路径据此回填缓冲重试（丢一轮即永久幻影）。
func updateUserQuotaUsedQuotaAndRequestCount(id int, quota int, usedQuota int, requestCount int) error {
	if quota == 0 && usedQuota == 0 && requestCount == 0 {
		return nil
	}

	return DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"quota":         gorm.Expr("quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", usedQuota),
			"request_count": gorm.Expr("request_count + ?", requestCount),
		},
	).Error
}

func updateUserUsedQuota(id int, quota int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota": gorm.Expr("used_quota + ?", quota),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota: " + err.Error())
	}
}

func updateUserRequestCount(id int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Update("request_count", gorm.Expr("request_count + ?", count)).Error
	if err != nil {
		common.SysLog("failed to update user request count: " + err.Error())
	}
}

// UpdateUserTokens 增量累加用户 Token 消耗统计（prompt/completion/cache），供 LLM 转发侧调用。
// 非 LLM 场景（如 MJ、Task、视频等）无 Token 数据，不需要调用此函数。
func UpdateUserTokens(id int, promptTokens int, completionTokens int, cacheTokens int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTotalPromptTokens, id, promptTokens)
		addNewRecord(BatchUpdateTypeTotalCompletionTokens, id, completionTokens)
		addNewRecord(BatchUpdateTypeTotalCacheTokens, id, cacheTokens)
		return
	}
	updateUserTotalPromptTokensErr := updateUserTotalPromptTokens(id, int64(promptTokens))
	updateUserTotalCompletionTokensErr := updateUserTotalCompletionTokens(id, int64(completionTokens))
	updateUserTotalCacheTokensErr := updateUserTotalCacheTokens(id, int64(cacheTokens))
	for _, err := range []error{updateUserTotalPromptTokensErr, updateUserTotalCompletionTokensErr, updateUserTotalCacheTokensErr} {
		if err != nil {
			common.SysLog("failed to update user token statistics: " + err.Error())
		}
	}
}

func updateUserTotalPromptTokens(id int, tokens int64) error {
	return DB.Model(&User{}).Where("id = ?", id).Update("total_prompt_tokens", gorm.Expr("total_prompt_tokens + ?", tokens)).Error
}

func updateUserTotalCompletionTokens(id int, tokens int64) error {
	return DB.Model(&User{}).Where("id = ?", id).Update("total_completion_tokens", gorm.Expr("total_completion_tokens + ?", tokens)).Error
}

func updateUserTotalCacheTokens(id int, tokens int64) error {
	return DB.Model(&User{}).Where("id = ?", id).Update("total_cache_tokens", gorm.Expr("total_cache_tokens + ?", tokens)).Error
}

// GetUsernameById gets username from Redis first, falls back to DB if needed
func GetUsernameById(id int, fromDB bool) (username string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			goQuotaCacheUpdate(func() {
				if err := updateUserNameCache(id, username); err != nil {
					common.SysLog("failed to update user name cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		username, err := getUserNameCache(id)
		if err == nil {
			return username, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("username").Find(&username).Error
	if err != nil {
		return "", err
	}

	return username, nil
}

func IsLinuxDOIdAlreadyTaken(linuxDOId string) bool {
	var user User
	err := DB.Unscoped().Where("linux_do_id = ?", linuxDOId).First(&user).Error
	return !errors.Is(err, gorm.ErrRecordNotFound)
}

func (user *User) FillUserByLinuxDOId() error {
	if user.LinuxDOId == "" {
		return errors.New("linux do id is empty")
	}
	err := DB.Where("linux_do_id = ?", user.LinuxDOId).First(user).Error
	return err
}

func RootUserExists() bool {
	var user User
	err := DB.Where("role = ?", common.RoleRootUser).First(&user).Error
	if err != nil {
		return false
	}
	return true
}

// ============================================================
// Ops (运营角色) Invitee Queries — scoped to inviter_id = caller
// ============================================================

// GetOpsInvitees returns a paged list of users invited by the given inviter.
func GetOpsInvitees(inviterId int, pageInfo *common.PageInfo) ([]*User, int64, error) {
	var users []*User
	var total int64

	if err := DB.Model(&User{}).Where("inviter_id = ?", inviterId).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if total > 0 {
		if err := DB.Omit("password", "access_token").
			Where("inviter_id = ?", inviterId).
			Order("created_at DESC, id DESC").
			Offset(pageInfo.GetStartIdx()).
			Limit(pageInfo.GetPageSize()).
			Find(&users).Error; err != nil {
			return nil, 0, err
		}
	}

	return users, total, nil
}

// SearchOpsInvitees searches the inviter's invitees by keyword across
// id (numeric keywords only), username, email, display_name and phone.
func SearchOpsInvitees(inviterId int, keyword string, startIdx int, num int) ([]*User, int64, error) {
	var users []*User
	var total int64

	query := DB.Model(&User{}).Where("inviter_id = ?", inviterId)

	if keyword != "" {
		likeCondition := "username LIKE ? OR email LIKE ? OR display_name LIKE ? OR phone LIKE ?"
		if keywordInt, atoiErr := strconv.Atoi(keyword); atoiErr == nil {
			query = query.Where(
				"id = ? OR "+likeCondition,
				keywordInt,
				"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%",
			)
		} else {
			query = query.Where(likeCondition,
				"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%")
		}
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Omit("password", "access_token").Order("created_at DESC, id DESC").Limit(num).Offset(startIdx).Find(&users).Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// opsExportBatchSize is the batch size for ops invitee CSV exports.
const opsExportBatchSize = 200

// opsExportMaxIds caps how many ids one ops export request may select, so a
// request cannot trigger unbounded database work.
const opsExportMaxIds = 1000

// opsExportMaxRows caps how many invitees a keyword ops export may return
// before it is refused, so the in-memory accumulation stays bounded.
const opsExportMaxRows = 10000

// ExportOpsInviteesByIds exports invitees by id list, filtering out ids that
// do not belong to the given inviter. Errors on a batch are logged and the
// batch is skipped.
func ExportOpsInviteesByIds(inviterId int, ids []int) ([]*User, error) {
	if len(ids) > opsExportMaxIds {
		return nil, fmt.Errorf("ops export: too many ids selected (%d), maximum is %d", len(ids), opsExportMaxIds)
	}
	var users []*User
	for i := 0; i < len(ids); i += opsExportBatchSize {
		end := i + opsExportBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		var batch []*User
		if err := DB.Omit("password", "access_token").
			Where("id IN ? AND inviter_id = ?", ids[i:end], inviterId).
			Find(&batch).Error; err != nil {
			return nil, err
		}
		users = append(users, batch...)
	}
	return users, nil
}

// ExportOpsInviteesByKeyword exports all invitees matching the keyword,
// paging through SearchOpsInvitees until a short page is returned.
func ExportOpsInviteesByKeyword(inviterId int, keyword string) ([]*User, error) {
	var allUsers []*User
	page := 1
	for {
		startIdx := (page - 1) * opsExportBatchSize
		users, _, err := SearchOpsInvitees(inviterId, keyword, startIdx, opsExportBatchSize)
		if err != nil {
			return nil, err
		}
		if len(users) == 0 {
			break
		}
		allUsers = append(allUsers, users...)
		if len(allUsers) > opsExportMaxRows {
			return nil, fmt.Errorf("ops export: too many invitees match the keyword (more than %d), narrow the keyword or export by ids", opsExportMaxRows)
		}
		if len(users) < opsExportBatchSize {
			break
		}
		page++
	}
	return allUsers, nil
}

// GetUserInvitees returns a paged list of users invited by the given inviter,
// newest-first. The controller projects the rows into dto.InviteeBrief.
func GetUserInvitees(inviterId int, pageInfo *common.PageInfo) ([]*User, int64, error) {
	var users []*User
	var total int64

	if err := DB.Model(&User{}).Where("inviter_id = ?", inviterId).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if total > 0 {
		if err := DB.Omit("password", "access_token").
			Where("inviter_id = ?", inviterId).
			Order("created_at DESC, id DESC").
			Offset(pageInfo.GetStartIdx()).
			Limit(pageInfo.GetPageSize()).
			Find(&users).Error; err != nil {
			return nil, 0, err
		}
	} else {
		users = make([]*User, 0)
	}

	return users, total, nil
}

// userExportBatchSize is the batch size for admin user CSV exports.
const userExportBatchSize = 200

// ErrExportRowsExceeded reports that a filter export matched more than the
// caller-allowed maximum; the caller surfaces a localized batch_too_many error.
var ErrExportRowsExceeded = errors.New("export row limit exceeded")

// ExportUsersByIds exports users by id list, batched at userExportBatchSize.
// Unscoped like ExportUsersByFilter: a soft-deleted user selected by id is
// still exported (the admin table shows those rows). A batch error is logged
// via common.SysLog and returned so the caller fails the request instead of
// emitting a truncated CSV.
func ExportUsersByIds(ids []int) ([]*User, error) {
	var users []*User
	for i := 0; i < len(ids); i += userExportBatchSize {
		end := i + userExportBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		var batch []*User
		if err := DB.Unscoped().Omit("password", "access_token").
			Where("id IN ?", ids[i:end]).
			Find(&batch).Error; err != nil {
			common.SysLog(fmt.Sprintf("ExportUsers ids batch err: %v", err))
			return nil, err
		}
		users = append(users, batch...)
	}
	return users, nil
}

// ExportUsersByFilter exports users matching the keyword/group filter, paging
// through GetAllUsers (empty filter) or SearchUsers until a short page is
// returned. maxRows bounds the export: when the first page reports a total
// above it, ErrExportRowsExceeded is returned before further rows are fetched
// (0 means no limit). A batch error is logged via common.SysLog and returned.
func ExportUsersByFilter(keyword, group string, maxRows int) ([]*User, error) {
	var allUsers []*User
	page := 1
	for {
		var users []*User
		var total int64
		var err error
		if keyword == "" && group == "" {
			pi := &common.PageInfo{Page: page, PageSize: userExportBatchSize}
			users, total, err = GetAllUsers(pi)
		} else {
			startIdx := (page - 1) * userExportBatchSize
			users, total, err = SearchUsers(keyword, group, nil, nil, startIdx, userExportBatchSize)
		}
		if err != nil {
			common.SysLog(fmt.Sprintf("ExportUsers filter batch err: %v", err))
			return nil, err
		}
		if maxRows > 0 && total > int64(maxRows) {
			return nil, ErrExportRowsExceeded
		}
		if len(users) == 0 {
			break
		}
		allUsers = append(allUsers, users...)
		if len(users) < userExportBatchSize {
			break
		}
		page++
	}
	return allUsers, nil
}

// ============================================================
// 用户有效订阅 token 额度统计（port from develop 51b3f79/#86, 2c55d2e, f951584）
// ============================================================

// FillUserTopUpBreakdown 填充管理端展示用的累计充值拆分（非持久化字段）：
// 现金 = 该用户所有成功在线充值订单按订单快照汇率折算的额度；
// 赠金 = 当前余额 + 历史已消费 - 现金（小于 0 按 0）。
//
// 消费同时减少余额、增加已消费，两者之和不变；任何非在线充值的入账都会推高
// 两者之和，所以管理员手动充值、兑换码、签到等历史与新增数据都能用同一公式
// 推算，无需额外记账。站点未启用订阅计费；若启用，订阅用量会计入 used_quota
// 却不扣钱包余额，届时需要再减去订阅已用额度。
func FillUserTopUpBreakdown(user *User) {
	if user == nil {
		return
	}
	var topUps []TopUp
	if err := DB.Select("amount", "rate", "money", "payment_method", "payment_provider", "net_quota").
		Where("user_id = ? AND status = ?", user.Id, common.TopUpStatusSuccess).
		Find(&topUps).Error; err != nil {
		common.SysLog("failed to load user top-ups for breakdown: " + err.Error())
		return
	}
	cash := int64(0)
	for i := range topUps {
		if topUps[i].PaymentMethod == PaymentMethodAdminRecharge ||
			topUps[i].PaymentMethod == PaymentMethodBalance {
			continue
		}
		cash += int64(topUpCreditedQuota(&topUps[i]))
	}
	cash += user.ManualCashTopUpTotal
	gift := int64(user.Quota) + int64(user.UsedQuota) - cash
	if gift < 0 {
		gift = 0
	}
	cashValue, giftValue := int(cash), int(gift)
	user.CashTopUpTotal = &cashValue
	user.GiftTopUpTotal = &giftValue
}

// userSubQuotaStat 单用户单套餐有效订阅额度聚合结果
type userSubQuotaStat struct {
	UserId      int     `json:"user_id"`
	PlanId      int     `json:"plan_id"`
	TotalSum    int64   `json:"total_sum"`  // 有限订阅 amount_total 之和
	UsedSum     int64   `json:"used_sum"`   // 全部有效订阅 amount_used 之和
	RemainSum   int64   `json:"remain_sum"` // 有限订阅 max(0, amount_total-amount_used) 之和
	Unlimited   int64   `json:"unlimited"`  // amount_total<=0 的有效订阅条数
	RemainValue float64 `json:"remain_value"`
}

// FillUsersSubscriptionQuotaStats 为一批用户填充有效订阅 token 额度统计字段
// （SubscriptionTotalQuota/SubscriptionRemainQuota/SubscriptionUsedQuota/
// SubscriptionUnlimited/SubscriptionRemainValue，均为非持久化字段）。
//
// 口径与数据看板「当前余额/历史消耗/订阅余额」保持一致：有效订阅 =
// user_subscriptions.status='active' AND end_time > now；
// - 剩余（当前余额）= Σ max(0, amount_total - amount_used)，仅统计 amount_total>0 的订阅
// - 已使用 = Σ amount_used（含不限量订阅的使用量，与看板一致）
// - 总额度 = Σ amount_total，仅统计 amount_total>0 的订阅
// - 存在 amount_total<=0 的有效订阅时 Unlimited=true（前端显示「不限」）
// - 剩余价值（USD）= Σ 套餐现价 × 剩余/总量，仅统计 amount_total>0 且套餐价>0 的订阅
//
// 使用一条 GROUP BY (user_id, plan_id) 聚合查询批量获取，避免逐用户 N+1；
// 剩余额度的 max(0, ...) 截断通过标准 SQL CASE WHEN 实现。
// 剩余/总量的除法用 * 1.0 强制非整除，SQLite/MySQL/PostgreSQL 三库均可移植
// （避免 CAST(... AS FLOAT8/DOUBLE) 之类的方言类型）。
// 套餐价格经 getSubscriptionPlanByIdTx 的缓存层批量预取，与订阅汇总下发的
// plan_price_amount 同源。
func FillUsersSubscriptionQuotaStats(users []*User) {
	if len(users) == 0 {
		return
	}

	ids := make([]int, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.Id)
	}

	now := common.GetTimestamp()
	var stats []userSubQuotaStat
	err := DB.Model(&UserSubscription{}).
		Select(
			"user_id, plan_id, "+
				"SUM(CASE WHEN amount_total > 0 THEN amount_total ELSE 0 END) AS total_sum, "+
				"SUM(amount_used) AS used_sum, "+
				"SUM(CASE WHEN amount_total > 0 AND amount_total - amount_used > 0 THEN amount_total - amount_used ELSE 0 END) AS remain_sum, "+
				"SUM(CASE WHEN amount_total <= 0 THEN 1 ELSE 0 END) AS unlimited, "+
				"SUM(CASE WHEN amount_total > 0 AND amount_total - amount_used > 0 THEN (amount_total - amount_used) * 1.0 / amount_total ELSE 0 END) AS remain_value").
		Where("user_id IN ? AND status = ? AND end_time > ?", ids, "active", now).
		Group("user_id, plan_id").
		Find(&stats).Error
	if err != nil {
		common.SysError(fmt.Sprintf("FillUsersSubscriptionQuotaStats query err: %v", err))
		return
	}

	// 批量预取涉及的套餐价格（带缓存）
	planIds := make(map[int]struct{}, len(stats))
	for i := range stats {
		if stats[i].PlanId > 0 {
			planIds[stats[i].PlanId] = struct{}{}
		}
	}
	planPrices := make(map[int]float64, len(planIds))
	for planId := range planIds {
		if plan, err := getSubscriptionPlanByIdTx(nil, planId); err == nil && plan != nil {
			planPrices[planId] = plan.PriceAmount
		}
	}

	type accStat struct {
		totalSum    int64
		usedSum     int64
		remainSum   int64
		unlimited   bool
		remainValue float64
	}
	accMap := make(map[int]*accStat, len(stats))
	for i := range stats {
		s := &stats[i]
		acc, ok := accMap[s.UserId]
		if !ok {
			acc = &accStat{}
			accMap[s.UserId] = acc
		}
		acc.totalSum += s.TotalSum
		acc.usedSum += s.UsedSum
		acc.remainSum += s.RemainSum
		if s.Unlimited > 0 {
			acc.unlimited = true
		}
		acc.remainValue += planPrices[s.PlanId] * s.RemainValue
	}

	for _, u := range users {
		if acc, ok := accMap[u.Id]; ok {
			u.SubscriptionTotalQuota = acc.totalSum
			u.SubscriptionRemainQuota = acc.remainSum
			u.SubscriptionUsedQuota = acc.usedSum
			u.SubscriptionUnlimited = acc.unlimited
			u.SubscriptionRemainValue = acc.remainValue
		}
		// 无有效订阅的用户保持零值（前端显示 0）
	}
}
