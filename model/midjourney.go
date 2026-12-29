package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"gorm.io/gorm"
)

// ApplyMidjourneyBillingScope 把请求上下文里的作用域与计费归属写进 Midjourney 任务行。
//
// 与 Task 一样，这些列是失败退款时唯一能还原「这笔钱扣的是谁」的依据：
// 退款发生在轮询阶段，那时 gin.Context 早就没了。
func ApplyMidjourneyBillingScope(task *Midjourney, relayInfo *commonRelay.RelayInfo) {
	if task == nil || relayInfo == nil {
		return
	}
	task.TokenId = relayInfo.TokenId
	task.TokenKey = relayInfo.TokenKey
	task.TokenUnlimited = relayInfo.TokenUnlimited
	task.RequestId = relayInfo.RequestId
	task.ScopeType = relayInfo.ScopeType
	task.ScopeId = relayInfo.ScopeId
	task.BillingAccountType = relayInfo.BillingAccountType
	task.BillingAccountId = relayInfo.BillingAccountId
	task.OrganizationId = relayInfo.OrganizationId
	task.ActorUserId = relayInfo.ActorUserId
	task.CreatorUserId = relayInfo.CreatorUserId
	task.ResponsibleUserId = relayInfo.ResponsibleUserId
	task.OrganizationBillingSessionId = relayInfo.OrganizationBillingSessionId
	task.OrganizationBillingSessionKey = relayInfo.OrganizationBillingSessionKey
	// 固化 Key/组织名字快照，供用量页展示历史归属。
	if relayInfo.TokenId > 0 {
		if token, err := GetTokenById(relayInfo.TokenId); err == nil {
			task.TokenName = token.Name
		}
	}
	if relayInfo.OrganizationId > 0 {
		var organization Organization
		if err := DB.Select("name").Where("id = ?", relayInfo.OrganizationId).First(&organization).Error; err == nil {
			task.OrganizationName = organization.Name
		}
	}
	NormalizeMidjourneyBillingScope(task)
}

type Midjourney struct {
	Id          int    `json:"id"`
	Code        int    `json:"code"`
	UserId      int    `json:"user_id" gorm:"index"`
	Action      string `json:"action" gorm:"type:varchar(40);index"`
	MjId        string `json:"mj_id" gorm:"index"`
	Prompt      string `json:"prompt"`
	PromptEn    string `json:"prompt_en"`
	Description string `json:"description"`
	State       string `json:"state"`
	SubmitTime  int64  `json:"submit_time" gorm:"index"`
	StartTime   int64  `json:"start_time" gorm:"index"`
	FinishTime  int64  `json:"finish_time" gorm:"index"`
	ImageUrl    string `json:"image_url"`
	VideoUrl    string `json:"video_url"`
	VideoUrls   string `json:"video_urls"`
	Status      string `json:"status" gorm:"type:varchar(20);index"`
	Progress    string `json:"progress" gorm:"type:varchar(30);index"`
	FailReason  string `json:"fail_reason"`
	ChannelId   int    `json:"channel_id"`
	Quota       int    `json:"quota"`
	// DiscountRatio 是提交时固化的用户×模型折扣率快照；0 表示未设置/待回填，
	// 读路径把 <=0 归一为 1。
	DiscountRatio float64 `json:"discount_ratio,omitempty" gorm:"default:0"`
	// RefundPending marks a failed task whose non-zero quota still needs a
	// refund attempt; ClaimRefundQuotaTx clears it with quota.
	RefundPending bool   `json:"-" gorm:"default:false"`
	Buttons       string `json:"buttons"`
	Properties    string `json:"properties"`

	TokenId          int    `json:"-" gorm:"default:0"`
	BillingChannelId int    `json:"-" gorm:"default:0"`
	TokenName        string `json:"token_name" gorm:"index;default:''"`
	TokenKey         string `json:"-" gorm:"type:varchar(128);default:''"`
	TokenUnlimited   bool   `json:"token_unlimited" gorm:"default:false"`
	Group            string `json:"group" gorm:"type:varchar(50);index;default:''"`
	RequestId        string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_midjourneys_request_id;default:''"`

	ScopeType                     string `json:"scope_type" gorm:"type:varchar(16);index;default:'personal'"`
	ScopeId                       int    `json:"scope_id" gorm:"index;default:0"`
	BillingAccountType            string `json:"billing_account_type" gorm:"type:varchar(16);index;default:'personal'"`
	BillingAccountId              int    `json:"billing_account_id" gorm:"index;default:0"`
	OrganizationId                int    `json:"organization_id" gorm:"index;default:0"`
	OrganizationName              string `json:"organization_name" gorm:"type:varchar(128);default:''"`
	ActorUserId                   int    `json:"actor_user_id" gorm:"index;default:0"`
	CreatorUserId                 int    `json:"creator_user_id" gorm:"index;default:0"`
	CreatorName                   string `json:"creator_name" gorm:"type:varchar(128);default:''"`
	ResponsibleUserId             int    `json:"responsible_user_id" gorm:"index;default:0"`
	ResponsibleName               string `json:"responsible_name" gorm:"type:varchar(128);default:''"`
	OrganizationBillingSessionId  int    `json:"organization_billing_session_id" gorm:"index;default:0"`
	OrganizationBillingSessionKey string `json:"organization_billing_session_key" gorm:"type:varchar(191);index;default:''"`
}

// NormalizeMidjourneyBillingScope 与 NormalizeTaskBillingScope 同义，
// 归一未显式设置作用域的 Midjourney 行为个人作用域。
func NormalizeMidjourneyBillingScope(task *Midjourney) {
	if task == nil {
		return
	}
	if task.ScopeType == "" {
		task.ScopeType = AccountContextTypePersonal
	}
	if task.BillingAccountType == "" {
		task.BillingAccountType = AccountContextTypePersonal
	}
	if task.ScopeType == AccountContextTypePersonal {
		if task.ScopeId == 0 {
			task.ScopeId = task.UserId
		}
		if task.BillingAccountId == 0 {
			task.BillingAccountId = task.UserId
		}
		if task.ActorUserId == 0 {
			task.ActorUserId = task.UserId
		}
		if task.CreatorUserId == 0 {
			task.CreatorUserId = task.UserId
		}
		if task.ResponsibleUserId == 0 {
			task.ResponsibleUserId = task.UserId
		}
	}
	if task.ScopeType == AccountContextTypeOrganization {
		if task.ScopeId == 0 {
			task.ScopeId = task.OrganizationId
		}
		if task.BillingAccountId == 0 {
			task.BillingAccountId = task.OrganizationId
		}
		if task.OrganizationId == 0 {
			task.OrganizationId = task.ScopeId
		}
	}
}

// TaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type TaskQueryParams struct {
	ChannelID      string
	MjID           string
	StartTimestamp string
	EndTimestamp   string
}

func (params TaskQueryParams) ValidateTextFilters() error {
	return validateLikePattern(strings.TrimSpace(params.MjID))
}

func (params TaskQueryParams) ApplyTextFilters(db *gorm.DB) (*gorm.DB, error) {
	return applyTextFilters(db, common.MainDatabaseType(), textFilter{"mj_id", params.MjID})
}

func GetAllUserTask(userId int, startIdx int, num int, queryParams TaskQueryParams) []*Midjourney {
	var tasks []*Midjourney
	var err error

	// 初始化查询构建器
	query := applyPersonalAsyncTaskScope(DB).Where("user_id = ?", userId)

	query, err = queryParams.ApplyTextFilters(query)
	if err != nil {
		return nil
	}
	if queryParams.StartTimestamp != "" {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetAllTasks(startIdx int, num int, queryParams TaskQueryParams) []*Midjourney {
	var tasks []*Midjourney
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	query, err = queryParams.ApplyTextFilters(query)
	if err != nil {
		return nil
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetAllUnFinishTasks() []*Midjourney {
	var tasks []*Midjourney
	var err error
	// get all tasks progress is not 100%
	err = DB.Where("progress != ?", "100%").Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// HasUnfinishedMidjourneyTasks reports whether at least one Midjourney task is
// still in progress. It is a cheap existence check (LIMIT 1) used to decide
// whether the midjourney_poll system task needs to run; when no task is pending
// the scheduler skips creating a row entirely.
func HasUnfinishedMidjourneyTasks() bool {
	var id int
	err := DB.Model(&Midjourney{}).
		Where("progress != ?", "100%").
		Limit(1).
		Pluck("id", &id).Error
	return err == nil && id != 0
}

var midjourneyFailedStatuses = []string{
	"FAILURE", "FAILED", "FAIL", "CANCELED", "CANCELLED", "CANCEL",
	"TIMEOUT", "TIMED_OUT", "TIME_OUT", "UNKNOWN",
}

// failedMidjourneysPendingRefundQuery finds terminal failed Midjourney rows
// explicitly marked for refund retry that still carry a non-zero quota so the
// scheduled retry worker can finish the refund. Terminal means a known failure
// status, or progress 100% (the poller persists that progress when it treats a
// non-empty fail_reason as a failure, including non-canonical upstream statuses).
func failedMidjourneysPendingRefundQuery() *gorm.DB {
	return DB.Model(&Midjourney{}).
		Where("quota <> 0 AND refund_pending = ?", true).
		Where("(UPPER(TRIM(COALESCE(status, ''))) IN ? OR progress = ?)", midjourneyFailedStatuses, "100%")
}

func GetFailedMidjourneysPendingRefund(afterID int, limit int) ([]*Midjourney, error) {
	var tasks []*Midjourney
	if limit <= 0 {
		return nil, nil
	}
	query := failedMidjourneysPendingRefundQuery()
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	if err := query.Order("id").Limit(limit).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func HasFailedMidjourneysPendingRefund() bool {
	if DB == nil {
		return false
	}
	var task Midjourney
	err := failedMidjourneysPendingRefundQuery().Select("id").Limit(1).Take(&task).Error
	return err == nil && task.Id != 0
}

func HasPendingAsyncRefundRetries() bool {
	return HasTasksPendingSettlement() || HasFailedTasksPendingRefund() || HasFailedMidjourneysPendingRefund()
}

func GetByOnlyMJId(mjId string) *Midjourney {
	var mj *Midjourney
	var err error
	err = DB.Where("mj_id = ?", mjId).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetByMJId(scope AsyncTaskScope, mjId string) *Midjourney {
	var mj *Midjourney
	var err error
	err = scope.Apply(DB).Where("mj_id = ?", mjId).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetByMJIds(scope AsyncTaskScope, mjIds []string) []*Midjourney {
	var mj []*Midjourney
	var err error
	err = scope.Apply(DB).Where("mj_id in (?)", mjIds).Find(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetMjByuId(id int) *Midjourney {
	var mj *Midjourney
	var err error
	err = DB.Where("id = ?", id).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func UpdateProgress(id int, progress string) error {
	return DB.Model(&Midjourney{}).Where("id = ?", id).Update("progress", progress).Error
}

func (midjourney *Midjourney) Insert() error {
	var err error
	NormalizeMidjourneyBillingScope(midjourney)
	err = DB.Create(midjourney).Error
	return err
}

func (midjourney *Midjourney) Update() error {
	var err error
	err = DB.Save(midjourney).Error
	return err
}

func (midjourney *Midjourney) UpdateBillingState() error {
	return DB.Model(midjourney).
		Select("quota", "token_id", "billing_channel_id").
		Updates(midjourney).Error
}

func (midjourney *Midjourney) fillRefundRetryDiscountRatio() {
	if midjourney != nil && midjourney.DiscountRatio <= 0 {
		midjourney.DiscountRatio = 1.0
	}
}

func isMidjourneyFailureStatus(status string) bool {
	status = strings.ToUpper(strings.TrimSpace(status))
	for _, failed := range midjourneyFailedStatuses {
		if status == failed {
			return true
		}
	}
	return false
}

// EnsureRefundRetryMarker marks an old failed row for refund retry before its
// first refund attempt and fills its discount-ratio snapshot when missing.
func (midjourney *Midjourney) EnsureRefundRetryMarker() error {
	if midjourney == nil || midjourney.Id == 0 {
		return nil
	}
	ratioMissing := midjourney.DiscountRatio <= 0
	updates := map[string]any{}
	if !midjourney.RefundPending {
		updates["refund_pending"] = true
	}
	if ratioMissing {
		updates["discount_ratio"] = 1.0
	}
	if len(updates) == 0 {
		return nil
	}
	query := DB.Model(&Midjourney{}).
		Where("id = ? AND quota = ? AND refund_pending = ?", midjourney.Id, midjourney.Quota, midjourney.RefundPending)
	if ratioMissing {
		query = query.Where("discount_ratio <= 0")
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return nil
	}
	if ratioMissing {
		midjourney.DiscountRatio = 1.0
	}
	midjourney.RefundPending = true
	return nil
}

// ClaimRefundQuotaTx atomically clears the persisted quota inside the caller's
// refund transaction. Coupling the claim with the funding refund makes an
// interrupted refund roll back as a whole, while a reloaded or concurrent retry
// skips the funding refund. Returns (false, nil) when quota is already cleared
// or the pending-refund marker was consumed by another owner.
func (midjourney *Midjourney) ClaimRefundQuotaTx(tx *gorm.DB, quota int) (bool, error) {
	if midjourney == nil || midjourney.Id == 0 {
		return true, nil
	}
	if tx == nil {
		tx = DB
	}
	result := tx.Model(&Midjourney{}).
		Where("id = ? AND quota = ? AND refund_pending = ?", midjourney.Id, quota, true).
		Updates(map[string]any{"quota": 0, "refund_pending": false})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		midjourney.RefundPending = false
		return true, nil
	}
	var persisted struct {
		Quota         int
		RefundPending bool
	}
	if err := tx.Model(&Midjourney{}).Select("quota", "refund_pending").Where("id = ?", midjourney.Id).Take(&persisted).Error; err != nil {
		return false, err
	}
	if persisted.Quota == 0 || !persisted.RefundPending {
		return false, nil
	}
	return false, fmt.Errorf("midjourney %d quota changed before refund: expected %d, current %d", midjourney.Id, quota, persisted.Quota)
}

func (midjourney *Midjourney) GetBillingChannelId() int {
	if midjourney.BillingChannelId > 0 {
		return midjourney.BillingChannelId
	}
	return midjourney.ChannelId
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus.
// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Uses Model().Select("*").Updates() to avoid GORM Save()'s INSERT fallback.
func (midjourney *Midjourney) UpdateWithStatus(fromStatus string) (bool, error) {
	loadedQuota := midjourney.Quota
	loadedRefundPending := midjourney.RefundPending
	if midjourney.Status != fromStatus || !isMidjourneyFailureStatus(fromStatus) {
		terminalFailure := isMidjourneyFailureStatus(midjourney.Status) ||
			(midjourney.FailReason != "" && midjourney.Progress == "100%")
		if terminalFailure {
			midjourney.fillRefundRetryDiscountRatio()
			midjourney.RefundPending = midjourney.Quota != 0
		} else {
			midjourney.RefundPending = false
		}
	}
	// Fence every poll write on the loaded billing state so a stale response
	// cannot move FAILURE to another failure status or restore quota/refund
	// markers already cleared by the retry worker.
	query := DB.Model(midjourney).
		Where("status = ? AND quota = ? AND refund_pending = ?", fromStatus, loadedQuota, loadedRefundPending)
	result := query.Select("*").Updates(midjourney)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func midjourneyFailureBulkUpdates(params map[string]any) map[string]any {
	if len(params) == 0 {
		return params
	}
	status, hasStatus := params["status"]
	terminalFailure := hasStatus && isMidjourneyFailureStatus(fmt.Sprint(status))
	if !hasStatus {
		if failReason, ok := params["fail_reason"]; ok && failReason != nil && fmt.Sprint(failReason) != "" &&
			fmt.Sprint(params["progress"]) == "100%" {
			terminalFailure = true
		}
	}
	if !terminalFailure {
		return params
	}
	updates := make(map[string]any, len(params)+1)
	for key, value := range params {
		updates[key] = value
	}
	updates["refund_pending"] = true
	return updates
}

func MjBulkUpdate(mjIds []string, params map[string]any) error {
	return DB.Model(&Midjourney{}).
		Where("mj_id in (?)", mjIds).
		Updates(midjourneyFailureBulkUpdates(params)).Error
}

func MjBulkUpdateByTaskIds(taskIDs []int, params map[string]any) error {
	return DB.Model(&Midjourney{}).
		Where("id in (?)", taskIDs).
		Updates(midjourneyFailureBulkUpdates(params)).Error
}

// CountAllTasks returns total midjourney tasks for admin query
func CountAllTasks(queryParams TaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Midjourney{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	query, err := queryParams.ApplyTextFilters(query)
	if err != nil {
		return 0
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// CountAllUserTask returns total midjourney tasks for user
func CountAllUserTask(userId int, queryParams TaskQueryParams) int64 {
	var total int64
	query := applyPersonalAsyncTaskScope(DB.Model(&Midjourney{})).Where("user_id = ?", userId)
	query, err := queryParams.ApplyTextFilters(query)
	if err != nil {
		return 0
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
