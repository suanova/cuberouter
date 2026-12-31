package model

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

type TaskStatus string

func (t TaskStatus) ToVideoStatus() string {
	var status string
	switch t {
	case TaskStatusNotStart, TaskStatusQueued, TaskStatusSubmitted:
		status = dto.VideoStatusQueued
	case TaskStatusInProgress:
		status = dto.VideoStatusInProgress
	case TaskStatusSuccess:
		status = dto.VideoStatusCompleted
	case TaskStatusFailure:
		status = dto.VideoStatusFailed
	default:
		status = dto.VideoStatusUnknown // Default fallback
	}
	return status
}

const (
	TaskStatusNotStart   TaskStatus = "NOT_START"
	TaskStatusSubmitted             = "SUBMITTED"
	TaskStatusQueued                = "QUEUED"
	TaskStatusInProgress            = "IN_PROGRESS"
	TaskStatusFailure               = "FAILURE"
	TaskStatusSuccess               = "SUCCESS"
	TaskStatusUnknown               = "UNKNOWN"
)

// TaskRefundLegacyCutoff separates tasks created before timeout refunds were
// introduced. Those legacy tasks are failed without an automatic refund.
const TaskRefundLegacyCutoff int64 = 1771718400 // 2026-02-22 00:00:00 UTC

type Task struct {
	ID        int64                 `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt int64                 `json:"created_at" gorm:"index"`
	UpdatedAt int64                 `json:"updated_at"`
	TaskID    string                `json:"task_id" gorm:"type:varchar(191);index"` // 第三方id，不一定有/ song id\ Task id
	Platform  constant.TaskPlatform `json:"platform" gorm:"type:varchar(30);index"` // 平台
	UserId    int                   `json:"user_id" gorm:"index"`
	Group     string                `json:"group" gorm:"type:varchar(50)"` // 修正计费用
	ChannelId int                   `json:"channel_id" gorm:"index"`
	Quota     int                   `json:"quota"`
	// DiscountRatio 是提交时固化的用户×模型折扣率快照；0 表示未设置/待回填，
	// 读路径把 <=0 归一为 1。
	DiscountRatio float64 `json:"discount_ratio,omitempty" gorm:"default:0"`
	// RefundPending marks a terminal FAILURE whose refund has been authorized
	// and still needs a refund attempt.
	RefundPending bool `json:"-" gorm:"default:false"`
	// SettlementPending marks a terminal task whose settlement decision has
	// not completed yet. The retry worker replays the persisted settlement
	// snapshot before any refund can be authorized.
	SettlementPending bool `json:"-" gorm:"default:false;index:idx_tasks_settlement_pending_status,priority:1"`
	// SettlementClaimedAt is the Unix timestamp when a settlement owner claimed
	// the pending row. A zero value means unclaimed; stale claims are reclaimable
	// after TaskSettlementClaimLeaseSeconds.
	SettlementClaimedAt int64 `json:"-" gorm:"default:0"`
	// OriginalQuota is the charge before the effective group ratio (which folds
	// in the user-model discount). It is populated by the organization task list
	// for display only; personal task endpoints leave it zero and omit it.
	OriginalQuota int `json:"original_quota,omitempty" gorm:"-"`

	TokenId        int    `json:"token_id" gorm:"index;default:0"`
	TokenName      string `json:"token_name" gorm:"index;default:''"`
	TokenKey       string `json:"-" gorm:"type:varchar(128);default:''"`
	TokenUnlimited bool   `json:"token_unlimited" gorm:"default:false"`
	RequestId      string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_tasks_request_id;default:''"`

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

	Action     string     `json:"action" gorm:"type:varchar(40);index"`                                                      // 任务类型, song, lyrics, description-mode
	Status     TaskStatus `json:"status" gorm:"type:varchar(20);index;index:idx_tasks_settlement_pending_status,priority:2"` // 任务状态
	FailReason string     `json:"fail_reason"`
	SubmitTime int64      `json:"submit_time" gorm:"index"`
	StartTime  int64      `json:"start_time" gorm:"index"`
	FinishTime int64      `json:"finish_time" gorm:"index"`
	Progress   string     `json:"progress" gorm:"type:varchar(20);index"`
	Properties Properties `json:"properties" gorm:"type:json"`
	Username   string     `json:"username,omitempty" gorm:"-"`
	// 禁止返回给用户，内部可能包含key等隐私信息
	PrivateData TaskPrivateData `json:"-" gorm:"column:private_data;type:json"`
	Data        json.RawMessage `json:"data" gorm:"type:json"`
}

// NormalizeTaskBillingScope 把旧行或未显式设置作用域的行归一到个人作用域，
// 保证组织计费只作用于显式带组织上下文的请求。
func NormalizeTaskBillingScope(task *Task) {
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

func (t *Task) SetData(data any) {
	b, _ := common.Marshal(data)
	t.Data = json.RawMessage(b)
}

func (t *Task) GetData(v any) error {
	return common.Unmarshal(t.Data, &v)
}

type Properties struct {
	Input             string `json:"input"`
	UpstreamModelName string `json:"upstream_model_name,omitempty"`
	OriginModelName   string `json:"origin_model_name,omitempty"`
}

func (m *Properties) Scan(val interface{}) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		*m = Properties{}
		return nil
	}
	return common.Unmarshal(bytesValue, m)
}

func (m Properties) Value() (driver.Value, error) {
	if m == (Properties{}) {
		return nil, nil
	}
	// 必须返回 string 而非 []byte:PG simple protocol 下 []byte 按 bytea 编码,
	// 写 json 列会触发 SQLSTATE 22P02。
	b, err := common.Marshal(m)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

type TaskPrivateData struct {
	Key            string `json:"key,omitempty"`
	UpstreamTaskID string `json:"upstream_task_id,omitempty"` // 上游真实 task ID
	ResultURL      string `json:"result_url,omitempty"`       // 任务成功后的结果 URL（视频地址等）
	// Execution records safe, immutable request provenance. It lives next to
	// other private task state so public task DTOs cannot expose it by accident.
	Execution *TaskExecutionSnapshot `json:"execution,omitempty"`
	// 计费上下文：用于异步退款/差额结算（轮询阶段读取）
	BillingSource  string              `json:"billing_source,omitempty"`  // "wallet" 或 "subscription"
	SubscriptionId int                 `json:"subscription_id,omitempty"` // 订阅 ID，用于订阅退款
	TokenId        int                 `json:"token_id,omitempty"`        // 令牌 ID，用于令牌额度退款
	NodeName       string              `json:"node_name,omitempty"`       // 发起任务的节点名，轮询结算阶段据此归属日志而非最后查询节点
	BillingContext *TaskBillingContext `json:"billing_context,omitempty"` // 计费参数快照（用于轮询阶段重新计算）
	// ResponsesBackground records that the openai_responses create request
	// asked for background:true. Every task is durable and survives client
	// disconnect regardless; this only echoes the protocol-level request
	// attribute back on retrieval snapshots.
	ResponsesBackground bool `json:"responses_background,omitempty"`
	// PluginState is plugin-owned cross-round data. Unlike Task.Data it is
	// only replaced when a hook explicitly returns state.
	PluginState json.RawMessage `json:"plugin_state,omitempty"`
	// PendingSettlement stores the terminal poll result needed to replay
	// billing settlement after a crash or when the retry worker owns the
	// unresolved task before the poller finishes settlement.
	PendingSettlement *TaskPendingSettlement `json:"pending_settlement,omitempty"`
	// PollFailures counts consecutive unrecognized or transient poll outcomes.
	PollFailures int `json:"poll_failures,omitempty"`
}

// TaskPendingSettlement is the minimal snapshot of a terminal task's billing
// inputs. Settlement recovery must produce the same retained usage charge as
// the poller without needing the original upstream response.
type TaskPendingSettlement struct {
	TotalTokens      int                        `json:"total_tokens,omitempty"`
	CompletionTokens int                        `json:"completion_tokens,omitempty"`
	UsageFacts       map[string]any             `json:"usage_facts,omitempty"`
	AdjustedQuota    int                        `json:"adjusted_quota,omitempty"`
	Plan             *TaskPendingSettlementPlan `json:"plan,omitempty"`
}

// TaskPendingSettlementPlan freezes the settlement decision computed
// before the terminal CAS so retries replay the same charge even if live model
// or group ratios change in the meantime.
type TaskPendingSettlementPlan struct {
	Settle           bool                        `json:"settle,omitempty"`
	Quota            int                         `json:"quota,omitempty"`
	ExactQuota       string                      `json:"exact_quota,omitempty"`
	ExactUnavailable bool                        `json:"exact_unavailable,omitempty"`
	Reason           string                      `json:"reason,omitempty"`
	MatchedTier      string                      `json:"matched_tier,omitempty"`
	Clamp            *TaskPendingSettlementClamp `json:"clamp,omitempty"`
}

// TaskPendingSettlementClamp stores quota saturation metadata in JSON-safe
// form so NaN/Inf clamp inputs do not make the task row unwritable. Original
// keeps the exact strconv.FormatFloat representation for replay.
type TaskPendingSettlementClamp struct {
	Op       string                `json:"op"`
	Kind     common.QuotaClampKind `json:"kind"`
	Original string                `json:"original,omitempty"`
	Clamped  int                   `json:"clamped"`
}

type TaskExecutionSnapshot struct {
	RequestID   string              `json:"request_id,omitempty"`
	RequestPath string              `json:"request_path,omitempty"`
	TaskPlugin  *TaskPluginSnapshot `json:"task_plugin,omitempty"`
}

// TaskPluginSnapshot contains credential-free identity only. Plugin source,
// request/response payloads, and channel secrets must never be added here.
type TaskPluginSnapshot struct {
	Key        string                    `json:"key"`
	Name       string                    `json:"name"`
	Version    string                    `json:"version"`
	Author     *TaskPluginAuthorSnapshot `json:"author,omitempty"`
	APIVersion int                       `json:"api_version"`
	Generation uint64                    `json:"generation"`
}

type TaskPluginAuthorSnapshot struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// TaskSubmitReconciliation is an operator review item, never a debit
// instruction. The provider quote alone is not verified final usage.
type TaskSubmitReconciliation struct {
	Reserved  int `json:"reserved"`
	Quoted    int `json:"quoted"`
	Shortfall int `json:"shortfall"`
}

// TaskBillingContext 记录任务提交时的计费参数，以便轮询阶段可以重新计算额度。
type TaskBillingContext struct {
	// A provider already accepted this job but the extra quote could not be funded.
	UnfundedSubmitQuote int                `json:"unfunded_submit_quote,omitempty"`
	ModelPrice          float64            `json:"model_price,omitempty"`         // 模型单价
	GroupRatio          float64            `json:"group_ratio,omitempty"`         // 分组倍率
	UserModelDiscount   float64            `json:"user_model_discount,omitempty"` // 用户×模型折扣（1=无折扣），已折叠进 GroupRatio；旧任务缺省 0 视为 1
	ModelRatio          float64            `json:"model_ratio,omitempty"`         // 模型倍率
	OtherRatios         map[string]float64 `json:"other_ratios,omitempty"`        // 附加倍率（时长、分辨率等）
	OriginModelName     string             `json:"origin_model_name,omitempty"`   // 模型名称，必须为OriginModelName
	PerCallBilling      bool               `json:"per_call_billing,omitempty"`    // 按次计费：跳过轮询阶段的差额结算
	// AutoDuration 标记请求使用了自动时长（Ark duration:-1）：提交时按兜底
	// 秒数预扣，完成时按上游实际时长等比例结算——按次计费不做差额结算的
	// 前提下，没有这个标记就会把自动时长请求变成系统性少收。
	AutoDuration   bool                         `json:"auto_duration,omitempty"`
	TieredSnapshot *billingexpr.BillingSnapshot `json:"tiered_snapshot,omitempty"`
	// ExactQuota 是任务提交/结算后的精确额度（取整前十进制字符串），任务对账
	// 以此为准；退款后清零。BillingRuleVersion 标记计费规则版本，新代码提交的
	// 任务写 "a1"，旧任务为空视为 legacy。ExactQuotaUnavailable 标记提交时
	// 精确值因钳制/非有限而不可用：此时不存在权威精确基线，任务不得从快照
	// 反推精确值，结算/退款日志也省略 exact_quota/billing_rule_version。
	ExactQuota            string `json:"exact_quota,omitempty"`
	BillingRuleVersion    string `json:"billing_rule_version,omitempty"`
	ExactQuotaUnavailable bool   `json:"exact_quota_unavailable,omitempty"`
	// A late success cannot reopen a refunded organization ledger. Keep the
	// discrepancy on the task for reconciliation even after retries stop.
	OrganizationSessionRefunded bool `json:"organization_session_refunded,omitempty"`
	// Only newer organization tasks post the channel baseline in the same
	// transaction as the task. A legacy precharge alone is not proof of posting.
	ChannelQuotaRecorded        bool                      `json:"channel_quota_recorded,omitempty"`
	PendingSubmitReconciliation *TaskSubmitReconciliation `json:"pending_submit_reconciliation,omitempty"`
}

// FlagUnfundedSubmitQuote freezes the discrepancy with the successful
// terminal state. An authoritative completion plan takes precedence.
func (t *Task) FlagUnfundedSubmitQuote() {
	bc := t.PrivateData.BillingContext
	if t.Status != TaskStatusSuccess || bc == nil || !bc.PerCallBilling || bc.TieredSnapshot != nil || bc.UnfundedSubmitQuote <= t.Quota || bc.PendingSubmitReconciliation != nil {
		return
	}
	if pending := t.PrivateData.PendingSettlement; pending != nil && pending.Plan != nil && pending.Plan.Settle {
		return
	}
	snapshot := *bc
	snapshot.PendingSubmitReconciliation = &TaskSubmitReconciliation{Reserved: t.Quota, Quoted: bc.UnfundedSubmitQuote, Shortfall: bc.UnfundedSubmitQuote - t.Quota}
	t.PrivateData.BillingContext = &snapshot
}

// GetUpstreamTaskID 获取上游真实 task ID（用于与 provider 通信）
// 旧数据没有 UpstreamTaskID 时，TaskID 本身就是上游 ID
func (t *Task) GetUpstreamTaskID() string {
	if t.PrivateData.UpstreamTaskID != "" {
		return t.PrivateData.UpstreamTaskID
	}
	return t.TaskID
}

// GetResultURL 获取任务结果 URL（视频地址等）
// 新数据存在 PrivateData.ResultURL 中；旧数据回退到 FailReason（历史兼容）
func (t *Task) GetResultURL() string {
	if t.PrivateData.ResultURL != "" {
		return t.PrivateData.ResultURL
	}
	return t.FailReason
}

// GenerateTaskID 生成对外暴露的 task_xxxx 格式 ID
func GenerateTaskID() string {
	key, _ := common.GenerateRandomCharsKey(32)
	return "task_" + key
}

func (p *TaskPrivateData) Scan(val interface{}) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		return nil
	}
	return common.Unmarshal(bytesValue, p)
}

func (p TaskPrivateData) Value() (driver.Value, error) {
	if p.Key == "" && p.UpstreamTaskID == "" && p.ResultURL == "" &&
		p.Execution == nil && p.BillingSource == "" && p.SubscriptionId == 0 &&
		p.TokenId == 0 && p.NodeName == "" && p.BillingContext == nil &&
		p.PendingSettlement == nil && !p.ResponsesBackground &&
		len(p.PluginState) == 0 && p.PollFailures == 0 {
		return nil, nil
	}
	// 同 Properties.Value:string 避免 PG simple protocol 的 bytea 编码。
	b, err := common.Marshal(p)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// SyncTaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type SyncTaskQueryParams struct {
	Platform            constant.TaskPlatform
	ChannelID           string
	TaskID              string
	UserID              string
	UserIDs             []int
	Username            string
	Action              string
	Status              string
	StartTimestamp      int64
	EndTimestamp        int64
	IncludeOrganization bool
	BillingAccountType  string
	OrganizationID      int
	ModelName           string
	TokenName           string
	Group               string
	RequestID           string
}

func taskOriginModelNameExpr() string {
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		return "properties->>'origin_model_name'"
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		return "json_extract(properties, '$.origin_model_name')"
	default:
		return "JSON_UNQUOTE(JSON_EXTRACT(properties, '$.origin_model_name'))"
	}
}

// applyTaskTextFilter 与日志表的模型名称筛选语义保持一致：不含 % 时精确匹配，
// 含 % 时按 sanitizeLikePattern 的模式做 LIKE；非法模式退化为字面精确匹配。
// 目前只用于模型名 JSON 表达式；用户名走 applyTaskUsernameFilter，其余文本字段
// 按日志表语义精确匹配。model_name/username 的非法模式由控制器先行拒绝。
func applyTaskTextFilter(db *gorm.DB, expression string, value string) *gorm.DB {
	if value == "" {
		return db
	}
	if !strings.Contains(value, "%") {
		return db.Where(expression+" = ?", value)
	}
	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return db.Where(expression+" = ?", value)
	}
	return db.Where(expression+" LIKE ? ESCAPE '!'", pattern)
}

// applyTaskUsernameFilter 通过 users 子查询把用户名条件落到 user_id，任务表
// 没有冗余 username 列。Unscoped 保证已删除用户的历史任务仍可按用户名检索。
func applyTaskUsernameFilter(db *gorm.DB, username string) *gorm.DB {
	if username == "" {
		return db
	}
	users := DB.Unscoped().Model(&User{}).Select("id")
	if strings.Contains(username, "%") {
		pattern, err := sanitizeLikePattern(username)
		if err == nil {
			users = users.Where("username LIKE ? ESCAPE '!'", pattern)
		} else {
			users = users.Where("username = ?", username)
		}
	} else {
		users = users.Where("username = ?", username)
	}
	return db.Where("user_id IN (?)", users)
}

// applySyncTaskFilters 汇总任务列表与计数的共用筛选条件，避免两处 SQL 漂移。
func applySyncTaskFilters(db *gorm.DB, params SyncTaskQueryParams) *gorm.DB {
	if params.ChannelID != "" {
		db = db.Where("channel_id = ?", params.ChannelID)
	}
	if params.Platform != "" {
		db = db.Where("platform = ?", params.Platform)
	}
	if params.UserID != "" {
		db = db.Where("user_id = ?", params.UserID)
	}
	if len(params.UserIDs) != 0 {
		db = db.Where("user_id in (?)", params.UserIDs)
	}
	if params.TaskID != "" {
		db = db.Where("task_id = ?", params.TaskID)
	}
	if params.Action != "" {
		db = db.Where("action IN ?", constant.TaskActionQueryNames(params.Action))
	}
	if params.Status != "" {
		db = db.Where("status = ?", params.Status)
	}
	db = applyAsyncTaskBillingFilter(db, params.BillingAccountType, params.OrganizationID)
	if params.StartTimestamp != 0 {
		db = db.Where("submit_time >= ?", params.StartTimestamp)
	}
	if params.EndTimestamp != 0 {
		db = db.Where("submit_time <= ?", params.EndTimestamp)
	}
	db = applyTaskTextFilter(db, taskOriginModelNameExpr(), params.ModelName)
	if params.TokenName != "" {
		db = db.Where("token_name = ?", params.TokenName)
	}
	if params.Group != "" {
		db = db.Where(commonGroupCol+" = ?", params.Group)
	}
	if params.RequestID != "" {
		db = db.Where("request_id = ?", params.RequestID)
	}
	db = applyTaskUsernameFilter(db, params.Username)
	return db
}

func InitTask(platform constant.TaskPlatform, relayInfo *commonRelay.RelayInfo) *Task {
	properties := Properties{}
	privateData := TaskPrivateData{}
	if relayInfo != nil && relayInfo.ChannelMeta != nil {
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeGemini ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeVertexAi {
			privateData.Key = relayInfo.ChannelMeta.ApiKey
		}
		if relayInfo.UpstreamModelName != "" {
			properties.UpstreamModelName = relayInfo.UpstreamModelName
		}
		if relayInfo.OriginModelName != "" {
			properties.OriginModelName = relayInfo.OriginModelName
		}
	}

	// 使用预生成的公开 ID（如果有），否则新生成
	taskID := ""
	if relayInfo.TaskRelayInfo != nil && relayInfo.TaskRelayInfo.PublicTaskID != "" {
		taskID = relayInfo.TaskRelayInfo.PublicTaskID
	} else {
		taskID = GenerateTaskID()
	}

	t := &Task{
		TaskID:      taskID,
		UserId:      relayInfo.UserId,
		Group:       relayInfo.UsingGroup,
		SubmitTime:  time.Now().Unix(),
		Status:      TaskStatusNotStart,
		Progress:    "0%",
		ChannelId:   relayInfo.ChannelId,
		Platform:    platform,
		Properties:  properties,
		PrivateData: privateData,
	}
	if relayInfo != nil {
		// 作用域与计费归属必须随任务一起落库：异步任务的结算发生在轮询阶段，
		// 那时已经拿不到请求上下文，只能靠这几列还原出扣的是谁的钱。
		t.TokenId = relayInfo.TokenId
		t.TokenKey = relayInfo.TokenKey
		t.TokenUnlimited = relayInfo.TokenUnlimited
		t.RequestId = relayInfo.RequestId
		t.ScopeType = relayInfo.ScopeType
		t.ScopeId = relayInfo.ScopeId
		t.BillingAccountType = relayInfo.BillingAccountType
		t.BillingAccountId = relayInfo.BillingAccountId
		t.OrganizationId = relayInfo.OrganizationId
		t.ActorUserId = relayInfo.ActorUserId
		t.CreatorUserId = relayInfo.CreatorUserId
		t.ResponsibleUserId = relayInfo.ResponsibleUserId
		t.OrganizationBillingSessionId = relayInfo.OrganizationBillingSessionId
		t.OrganizationBillingSessionKey = relayInfo.OrganizationBillingSessionKey
		// 任务行会长期保留，用量页需要按 Key/组织展示；这里固化名字快照，
		// 避免之后改名或退组导致历史行只剩 id。
		if relayInfo.TokenId > 0 {
			if token, err := GetTokenById(relayInfo.TokenId); err == nil {
				t.TokenName = token.Name
			}
		}
		if relayInfo.OrganizationId > 0 {
			var organization Organization
			if err := DB.Select("name").Where("id = ?", relayInfo.OrganizationId).First(&organization).Error; err == nil {
				t.OrganizationName = organization.Name
			}
		}
	}
	NormalizeTaskBillingScope(t)
	return t
}

func TaskGetAllUserTask(userId int, startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task

	query := userAsyncTaskScopeQuery(DB, userId, queryParams.IncludeOrganization)
	query = applySyncTaskFilters(query, queryParams)

	err := query.Omit("channel_id").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func TaskGetAllTasks(startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task

	query := applySyncTaskFilters(DB, queryParams)
	err := query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetTimedOutUnfinishedTasks(cutoffUnix int64, limit int) []*Task {
	var tasks []*Task
	err := DB.Where("progress != ?", "100%").
		Where("status NOT IN ?", []string{TaskStatusFailure, TaskStatusSuccess}).
		Where("submit_time < ?", cutoffUnix).
		Order("submit_time").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

func GetAllUnFinishSyncTasks(limit int) []*Task {
	var tasks []*Task
	if err := unfinishedSyncTasksQuery().Limit(limit).Order("id").Find(&tasks).Error; err != nil {
		return nil
	}
	return tasks
}

// failedTasksPendingRefundQuery finds terminal failed tasks explicitly marked
// for refund retry that still carry a non-zero quota.
func failedTasksPendingRefundQuery() *gorm.DB {
	return DB.Model(&Task{}).
		Where("status = ? AND quota <> 0 AND refund_pending = ?", TaskStatusFailure, true)
}

func GetFailedTasksPendingRefund(afterID int64, limit int) ([]*Task, error) {
	var tasks []*Task
	if limit <= 0 {
		return nil, nil
	}
	query := failedTasksPendingRefundQuery()
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	if err := query.Order("id").Limit(limit).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func HasFailedTasksPendingRefund() bool {
	if DB == nil {
		return false
	}
	var task Task
	err := failedTasksPendingRefundQuery().Select("id").Limit(1).Take(&task).Error
	return err == nil && task.ID != 0
}

// TaskSettlementClaimLeaseSeconds bounds how long a settlement claim blocks
// other workers before a crashed owner can be replaced.
const TaskSettlementClaimLeaseSeconds int64 = 60

// ErrSettlementOwnershipLost is returned when a settlement transaction no
// longer owns the row's lease and must roll back all of its adjustments.
var ErrSettlementOwnershipLost = errors.New("settlement ownership lost")

// The explicit marker is authoritative. A task with no precharge may still
// have a positive final usage charge.
func pendingTaskSettlementsQuery() *gorm.DB {
	return DB.Model(&Task{}).
		Where("status IN ? AND settlement_pending = ?", []TaskStatus{TaskStatusSuccess, TaskStatusFailure}, true)
}

func GetTasksPendingSettlement(afterID int64, limit int, staleBefore int64) ([]*Task, error) {
	var tasks []*Task
	if limit <= 0 {
		return nil, nil
	}
	query := pendingTaskSettlementsQuery().
		Where("(settlement_claimed_at = 0 OR settlement_claimed_at <= ?)", staleBefore)
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	if err := query.Order("id").Limit(limit).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func HasTasksPendingSettlement() bool {
	if DB == nil {
		return false
	}
	var task Task
	err := pendingTaskSettlementsQuery().
		Select("id").Limit(1).Take(&task).Error
	return err == nil && task.ID != 0
}

// unfinishedSyncTasksQuery is the shared predicate for async tasks that still
// need polling. Keeping it in one place prevents the per-platform query path
// from drifting away from the legacy global query.
func unfinishedSyncTasksQuery() *gorm.DB {
	return DB.Model(&Task{}).
		Where("progress != ?", "100%").
		Where("status NOT IN ?", []TaskStatus{TaskStatusFailure, TaskStatusSuccess})
}

// GetUnFinishSyncTaskPlatforms returns every platform that currently has an
// unfinished async task. The poller queries each platform separately so one
// platform's backlog can never push another platform's tasks out of a global
// LIMIT window.
func GetUnFinishSyncTaskPlatforms() ([]constant.TaskPlatform, error) {
	var platforms []string
	if err := unfinishedSyncTasksQuery().Distinct("platform").Pluck("platform", &platforms).Error; err != nil {
		return nil, err
	}
	result := make([]constant.TaskPlatform, 0, len(platforms))
	for _, platform := range platforms {
		result = append(result, constant.TaskPlatform(platform))
	}
	return result, nil
}

// GetUnFinishSyncTasksByPlatform returns up to limit unfinished tasks for one
// platform, oldest first. The limit is per platform; a single busy platform
// can still defer its own newest tasks, but it can no longer defer another
// platform's tasks.
func GetUnFinishSyncTasksByPlatform(platform constant.TaskPlatform, limit int) ([]*Task, error) {
	var tasks []*Task
	err := unfinishedSyncTasksQuery().
		Where("platform = ?", platform).
		Order("id").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

// HasUnfinishedSyncTasks reports whether at least one async (Suno/video) task is
// still in progress. It is a cheap existence check (LIMIT 1) used to decide
// whether the async_task_poll system task needs to run; when no task is pending
// the scheduler skips creating a row entirely.
func HasUnfinishedSyncTasks() bool {
	var id int64
	err := DB.Model(&Task{}).
		Where("progress != ?", "100%").
		Where("status != ?", TaskStatusFailure).
		Where("status != ?", TaskStatusSuccess).
		Limit(1).
		Pluck("id", &id).Error
	return err == nil && id != 0
}

func GetByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

// GetByTaskIdAndUser 按 task_id 与归属用户加载任务（无作用域过滤）。
// 仅供会话鉴权入口（游乐场视频轮询）在归属校验后还原任务作用域使用；
// task_id 历史上不保证全局唯一，因此必须同时限定 user_id。
func GetByTaskIdAndUser(taskId string, userId int) (*Task, bool, error) {
	if taskId == "" || userId <= 0 {
		return nil, false, nil
	}
	var task *Task
	err := DB.Where("task_id = ? AND user_id = ?", taskId, userId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

// GetUniqueByOnlyTaskId resolves a public task identifier only when exactly one
// row owns it. Historical task identifiers were not globally unique, so
// capability-based reads must fail closed instead of selecting an arbitrary
// tenant's row.
func GetUniqueByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var tasks []*Task
	if err := DB.Where("task_id = ?", taskId).Order("id").Limit(2).Find(&tasks).Error; err != nil {
		return nil, false, err
	}
	if len(tasks) != 1 {
		return nil, false, nil
	}
	return tasks[0], true, nil
}

func GetByTaskId(scope AsyncTaskScope, taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = scope.Apply(DB).Where("task_id = ?", taskId).
		First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskIds(scope AsyncTaskScope, taskIds []any) ([]*Task, error) {
	if len(taskIds) == 0 {
		return nil, nil
	}
	var tasks []*Task
	err := scope.Apply(DB).Where("task_id in (?)", taskIds).Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

// GetByUpstreamTaskId 按上游真实 task ID 查找本地任务。调用方（如视频任务
// 状态轮询）可能只持有上游返回的 task ID，
// 该 ID 保存在任务的 private_data（JSON）upstream_task_id 字段中。
func GetByUpstreamTaskId(scope AsyncTaskScope, upstreamTaskId string) (*Task, bool, error) {
	if upstreamTaskId == "" {
		return nil, false, nil
	}
	query := scope.Apply(DB)
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		query = query.Where("private_data->>'upstream_task_id' = ?", upstreamTaskId)
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		query = query.Where("json_extract(private_data, '$.upstream_task_id') = ?", upstreamTaskId)
	default: // MySQL and others
		query = query.Where("JSON_UNQUOTE(JSON_EXTRACT(private_data, '$.upstream_task_id')) = ?", upstreamTaskId)
	}
	var task *Task
	err := query.First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskIdsForPlatforms(scope AsyncTaskScope, platforms []constant.TaskPlatform, taskIDs []string) ([]*Task, error) {
	if len(platforms) == 0 || len(taskIDs) == 0 {
		return nil, nil
	}
	var tasks []*Task
	err := scope.Apply(DB).
		Where("platform IN ? AND task_id IN ?", platforms, taskIDs).
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

// GetTaskForProtocolObservation reloads one public task through the ownership
// boundary used by long-lived plugin protocol observers. A missing task,
// foreign user, and wrong plugin platform are deliberately indistinguishable.
func GetTaskForProtocolObservation(ctx context.Context, userID int, platform constant.TaskPlatform, taskID string) (*Task, bool, error) {
	if taskID == "" {
		return nil, false, nil
	}
	var task Task
	err := DB.WithContext(ctx).
		Where("user_id = ? AND platform = ? AND task_id = ?", userID, platform, taskID).
		First(&task).Error
	exists, err := RecordExist(err)
	if err != nil || !exists {
		return nil, exists, err
	}
	return &task, true, nil
}

func (Task *Task) Insert() error {
	return Task.InsertWithContext(context.Background())
}

func (Task *Task) InsertWithContext(ctx context.Context) error {
	NormalizeTaskBillingScope(Task)
	return DB.WithContext(ctx).Create(Task).Error
}

type taskSnapshot struct {
	Status       TaskStatus
	Progress     string
	StartTime    int64
	FinishTime   int64
	FailReason   string
	ResultURL    string
	Data         json.RawMessage
	PluginState  json.RawMessage
	PollFailures int
}

func (s taskSnapshot) Equal(other taskSnapshot) bool {
	return s.Status == other.Status &&
		s.Progress == other.Progress &&
		s.StartTime == other.StartTime &&
		s.FinishTime == other.FinishTime &&
		s.FailReason == other.FailReason &&
		s.ResultURL == other.ResultURL &&
		bytes.Equal(s.Data, other.Data) &&
		bytes.Equal(s.PluginState, other.PluginState) &&
		s.PollFailures == other.PollFailures
}

func (t *Task) Snapshot() taskSnapshot {
	return taskSnapshot{
		Status:       t.Status,
		Progress:     t.Progress,
		StartTime:    t.StartTime,
		FinishTime:   t.FinishTime,
		FailReason:   t.FailReason,
		ResultURL:    t.PrivateData.ResultURL,
		Data:         t.Data,
		PluginState:  t.PrivateData.PluginState,
		PollFailures: t.PrivateData.PollFailures,
	}
}

func (Task *Task) Update() error {
	var err error
	err = DB.Save(Task).Error
	return err
}

func (t *Task) UpdateQuota() error {
	return DB.Model(t).Update("quota", t.Quota).Error
}

// taskPrivateDataFieldSetExpr builds a dialect-specific atomic JSON update for
// one key in tasks.private_data. Field-level updates avoid read-modify-write
// transactions on SQLite, where a plain SQLITE_PATH lacks BEGIN IMMEDIATE and a
// concurrent writer can otherwise fail the transaction after funding moved.
func taskPrivateDataFieldSetExpr(key, rawJSON string) any {
	switch DB.Dialector.Name() {
	case "postgres":
		return gorm.Expr("jsonb_set(COALESCE(private_data::jsonb, '{}'::jsonb), '{"+key+"}', ?::jsonb, true)::json", rawJSON)
	case "mysql":
		return gorm.Expr("JSON_SET(COALESCE(private_data, JSON_OBJECT()), '$."+key+"', CAST(? AS JSON))", rawJSON)
	default:
		return gorm.Expr("json_set(COALESCE(NULLIF(private_data, ''), '{}'), '$."+key+"', json(?))", rawJSON)
	}
}

// UpdateQuotaAndPrivateData persists quota together with the caller's
// BillingContext (and clears RefundPending) in one UPDATE, atomically replacing
// only billing_context in private_data so concurrently written fields (such as
// ResponsesBackground) and status are preserved.
func (t *Task) UpdateQuotaAndPrivateData() error {
	return t.UpdateQuotaAndPrivateDataWithTx(DB)
}

// UpdateQuotaAndPrivateDataWithTx persists quota, billing context and the
// settlement marker columns inside the caller's transaction.
func (t *Task) UpdateQuotaAndPrivateDataWithTx(tx *gorm.DB) error {
	return t.updateQuotaAndPrivateDataWithTx(tx, false, 0, 0)
}

// UpdateQuotaAndPrivateDataWithClaimTx persists a claimed settlement result only
// while the row still carries the expected precharge quota and settlement lease.
// A concurrent refund authorization (or another settlement owner) clears the
// lease, so this CAS loses and the caller's transaction must roll back.
func (t *Task) UpdateQuotaAndPrivateDataWithClaimTx(tx *gorm.DB, expectedQuota int, claimedAt int64) error {
	return t.updateQuotaAndPrivateDataWithTx(tx, true, expectedQuota, claimedAt)
}

func (t *Task) updateQuotaAndPrivateDataWithTx(tx *gorm.DB, fenceOnClaim bool, expectedQuota int, claimedAt int64) error {
	if t.ID == 0 {
		return nil
	}
	if tx == nil {
		tx = DB
	}
	updates := map[string]any{
		"quota":                 t.Quota,
		"refund_pending":        t.RefundPending,
		"settlement_pending":    t.SettlementPending,
		"settlement_claimed_at": t.SettlementClaimedAt,
	}
	if t.PrivateData.BillingContext != nil {
		raw, err := common.Marshal(t.PrivateData.BillingContext)
		if err != nil {
			return err
		}
		updates["private_data"] = taskPrivateDataFieldSetExpr("billing_context", string(raw))
	}
	query := tx.Model(&Task{}).Where("id = ?", t.ID)
	if fenceOnClaim {
		if claimedAt == 0 || (t.Status != TaskStatusFailure && t.Status != TaskStatusSuccess) {
			return ErrSettlementOwnershipLost
		}
		query = query.Where(
			"status = ? AND quota = ? AND settlement_pending = ? AND settlement_claimed_at = ?",
			t.Status, expectedQuota, true, claimedAt,
		)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if fenceOnClaim && result.RowsAffected == 0 {
		return ErrSettlementOwnershipLost
	}
	return nil
}

// ClearRefundPending clears the explicit pending-refund marker without
// touching quota or private data.
func (t *Task) ClearRefundPending() error {
	if t == nil || t.ID == 0 || !t.RefundPending {
		return nil
	}
	t.RefundPending = false
	return DB.Model(&Task{}).Where("id = ?", t.ID).Update("refund_pending", false).Error
}

// ClaimRefundQuotaTx atomically clears the persisted quota (and the exact-quota
// snapshot) inside the caller's refund transaction. Coupling the claim with the
// funding refund makes an interrupted refund roll back as a whole, while a
// reloaded or concurrent retry sees quota=0 and skips the funding refund.
// The refund_pending predicate also rejects a stale retry after settlement has
// taken ownership of the same task. Returns (false, nil) when another caller
// already cleared the quota or settlement no longer leaves a refund pending.
func (t *Task) ClaimRefundQuotaTx(tx *gorm.DB, quota int) (bool, error) {
	if t == nil || t.ID == 0 {
		return true, nil
	}
	if tx == nil {
		tx = DB
	}
	updates := map[string]any{
		"quota":                 0,
		"refund_pending":        false,
		"settlement_pending":    false,
		"settlement_claimed_at": 0,
	}
	if t.PrivateData.BillingContext != nil {
		cleared := *t.PrivateData.BillingContext
		cleared.ExactQuota = ""
		cleared.ChannelQuotaRecorded = false
		raw, err := common.Marshal(&cleared)
		if err != nil {
			return false, err
		}
		updates["private_data"] = taskPrivateDataFieldSetExpr("billing_context", string(raw))
	}
	result := tx.Model(&Task{}).
		Where("id = ? AND quota = ? AND refund_pending = ?", t.ID, quota, true).
		Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		t.RefundPending = false
		t.SettlementPending = false
		t.SettlementClaimedAt = 0
		return true, nil
	}
	var persisted struct {
		Quota         int
		RefundPending bool
	}
	if err := tx.Model(&Task{}).Select("quota", "refund_pending").Where("id = ?", t.ID).Take(&persisted).Error; err != nil {
		return false, err
	}
	if persisted.Quota == 0 || !persisted.RefundPending {
		return false, nil
	}
	return false, fmt.Errorf("task %d quota changed before refund: expected %d, current %d", t.ID, quota, persisted.Quota)
}

// ClaimSettlementOwnership atomically claims ownership of a terminal task's
// pending settlement using a time-limited lease. The pending marker stays set
// until settlement commits, so a crashed owner's row becomes reclaimable after
// TaskSettlementClaimLeaseSeconds instead of disappearing.
func (t *Task) ClaimSettlementOwnership() (bool, error) {
	if t == nil {
		return false, nil
	}
	if !t.SettlementPending || (t.Status != TaskStatusFailure && t.Status != TaskStatusSuccess) {
		return false, nil
	}
	now := common.GetTimestamp()
	if t.ID == 0 {
		t.SettlementClaimedAt = now
		return true, nil
	}
	staleBefore := now - TaskSettlementClaimLeaseSeconds
	result := DB.Model(&Task{}).
		Where("id = ? AND status = ? AND quota = ? AND settlement_pending = ? AND (settlement_claimed_at = 0 OR settlement_claimed_at <= ?)",
			t.ID, t.Status, t.Quota, true, staleBefore).
		Updates(map[string]any{"settlement_claimed_at": now})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	t.SettlementClaimedAt = now
	return true, nil
}

// FreezeClaimedFailurePlan upgrades a legacy failure before any money moves.
// A worker may have loaded the task before another owner saved the plan and
// released its lease. Always reuse that decision, even if pricing has changed.
func (t *Task) FreezeClaimedFailurePlan(build func(*TaskPendingSettlement) (*TaskPendingSettlementPlan, error)) error {
	if t.Status != TaskStatusFailure || !t.SettlementPending || t.SettlementClaimedAt == 0 {
		return ErrSettlementOwnershipLost
	}
	snapshot := t.PrivateData.PendingSettlement
	var claim *gorm.DB
	if t.ID != 0 {
		claim = DB.Model(&Task{}).Where(
			"id = ? AND status = ? AND quota = ? AND settlement_pending = ? AND settlement_claimed_at = ?",
			t.ID, t.Status, t.Quota, true, t.SettlementClaimedAt,
		).Session(&gorm.Session{})
		var stored Task
		if err := claim.Select("private_data").Take(&stored).Error; err != nil {
			return err
		}
		snapshot = stored.PrivateData.PendingSettlement
	}
	if snapshot != nil && snapshot.Plan != nil {
		t.PrivateData.PendingSettlement = snapshot
		return nil
	}
	if snapshot == nil {
		snapshot = &TaskPendingSettlement{}
	}
	plan, err := build(snapshot)
	if err != nil {
		return err
	}
	snapshot.Plan = plan
	if claim != nil {
		raw, err := common.Marshal(snapshot)
		if err != nil {
			return err
		}
		result := claim.Update("private_data", taskPrivateDataFieldSetExpr("pending_settlement", string(raw)))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrSettlementOwnershipLost
		}
	}
	t.PrivateData.PendingSettlement = snapshot
	return nil
}

// SettlementStillPending reloads the task and reports whether a terminal task
// still awaits settlement after losing a claim race. It lets callers distinguish
// an active owner/lease from an already-completed settlement.
func (t *Task) SettlementStillPending() (bool, error) {
	if t == nil || t.ID == 0 {
		return false, nil
	}
	var row Task
	result := pendingTaskSettlementsQuery().Where("id = ? AND status = ?", t.ID, t.Status).Select("id").Limit(1).Find(&row)
	return result.RowsAffected != 0, result.Error
}

// VerifySettlementOwnershipTx re-validates the lease inside the settlement
// transaction under a row lock where supported. If another worker reclaimed or completed the row,
// every funding/task update in this transaction must roll back.
func (t *Task) VerifySettlementOwnershipTx(tx *gorm.DB) error {
	if t == nil || !t.SettlementPending || t.ID == 0 {
		return nil
	}
	if tx == nil {
		tx = DB
	}
	var persisted struct {
		Status              TaskStatus
		Quota               int
		SettlementPending   bool
		SettlementClaimedAt int64
	}
	if err := lockForUpdate(tx).Model(&Task{}).
		Select("status", "quota", "settlement_pending", "settlement_claimed_at").
		Where("id = ?", t.ID).
		Take(&persisted).Error; err != nil {
		return err
	}
	if t.SettlementClaimedAt == 0 || persisted.Status != t.Status || persisted.Quota != t.Quota ||
		!persisted.SettlementPending || persisted.SettlementClaimedAt != t.SettlementClaimedAt {
		return ErrSettlementOwnershipLost
	}
	return nil
}

// ReleaseSettlementClaim clears the lease timestamp after a retryable
// settlement failure while keeping settlement_pending set for immediate replay.
// It only releases the lease owned by this caller.
func (t *Task) ReleaseSettlementClaim() error {
	if t == nil {
		return nil
	}
	if t.ID == 0 {
		t.SettlementClaimedAt = 0
		return nil
	}
	result := DB.Model(&Task{}).
		Where("id = ? AND status = ? AND settlement_pending = ? AND settlement_claimed_at = ?", t.ID, t.Status, true, t.SettlementClaimedAt).
		Update("settlement_claimed_at", 0)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		t.SettlementClaimedAt = 0
	}
	return nil
}

// AuthorizeRefundFromSettlement atomically changes a pending settlement into
// an authorized refund. The refund claim later requires refund_pending=true, so
// an authorized row is recoverable by the refund retry worker, while a lost CAS
// means another owner already decided the row.
func (t *Task) AuthorizeRefundFromSettlement() (bool, error) {
	if t == nil || t.Status != TaskStatusFailure {
		return false, nil
	}
	if !t.SettlementPending {
		return true, nil
	}
	if t.ID == 0 {
		t.SettlementPending = false
		t.SettlementClaimedAt = 0
		t.RefundPending = true
		return true, nil
	}
	result := DB.Model(&Task{}).
		Where("id = ? AND status = ? AND quota = ? AND settlement_pending = ? AND settlement_claimed_at = ?",
			t.ID, TaskStatusFailure, t.Quota, true, t.SettlementClaimedAt).
		Updates(map[string]any{
			"settlement_pending":    false,
			"settlement_claimed_at": 0,
			"refund_pending":        true,
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	t.SettlementPending = false
	t.SettlementClaimedAt = 0
	t.RefundPending = true
	return true, nil
}

func (t *Task) fillRefundRetryDiscountRatio() {
	if t == nil || t.DiscountRatio > 0 {
		return
	}
	ratio := 1.0
	if bc := t.PrivateData.BillingContext; bc != nil {
		ratio = NormalizeDiscountRatio(bc.UserModelDiscount)
	}
	t.DiscountRatio = ratio
}

// EnsureRefundRetryMarker marks an old failed row for refund retry before its
// first refund attempt and fills its discount-ratio snapshot when missing. It
// never marks rows that are not actively being refunded, avoiding duplicate
// refunds of old history.
func (t *Task) EnsureRefundRetryMarker() error {
	if t == nil || t.ID == 0 {
		return nil
	}
	ratio := t.DiscountRatio
	ratioMissing := ratio <= 0
	if ratioMissing {
		ratio = 1.0
		if bc := t.PrivateData.BillingContext; bc != nil {
			ratio = NormalizeDiscountRatio(bc.UserModelDiscount)
		}
	}
	updates := map[string]any{}
	if !t.RefundPending {
		updates["refund_pending"] = true
	}
	if t.SettlementPending {
		updates["settlement_pending"] = false
		updates["settlement_claimed_at"] = 0
	}
	if ratioMissing {
		updates["discount_ratio"] = ratio
	}
	if len(updates) == 0 {
		return nil
	}
	query := DB.Model(&Task{}).
		Where("id = ? AND status <> ? AND quota = ? AND refund_pending = ? AND settlement_pending = ? AND settlement_claimed_at = ?",
			t.ID, TaskStatusSuccess, t.Quota, t.RefundPending, t.SettlementPending, t.SettlementClaimedAt)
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
		t.DiscountRatio = ratio
	}
	t.RefundPending = true
	t.SettlementPending = false
	t.SettlementClaimedAt = 0
	return nil
}

// IncreaseUserQuotaForRefundTx adds a wallet refund inside the caller's
// transaction with the same wallet-limit guards as IncreaseUserQuota.
func IncreaseUserQuotaForRefundTx(tx *gorm.DB, id int, quota int) error {
	if quota < 0 {
		return fmt.Errorf("quota 不能为负数！")
	}
	if err := common.ValidateWalletQuota(quota); err != nil {
		return err
	}
	if tx == nil {
		tx = DB
	}
	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", id, common.MaxWalletQuota-quota).
		Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	var count int64
	if err := tx.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrWalletQuotaLimitExceeded
}

var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

// UpdateUserQuotaForSettlementTx applies a signed wallet delta inside the
// settlement transaction, preserving the wallet upper-bound guard for credits.
func UpdateUserQuotaForSettlementTx(tx *gorm.DB, id int, delta int) error {
	if delta == 0 {
		return nil
	}
	if tx == nil {
		tx = DB
	}
	if delta > 0 {
		if err := common.ValidateWalletQuota(delta); err != nil {
			return err
		}
		result := tx.Model(&User{}).
			Where("id = ? AND quota <= ?", id, common.MaxWalletQuota-delta).
			Update("quota", gorm.Expr("quota + ?", delta))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			return nil
		}
		var count int64
		if err := tx.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
		return ErrWalletQuotaLimitExceeded
	}
	if delta < -common.MaxQuota {
		return ErrInsufficientWalletQuota
	}
	result := tx.Model(&User{}).Where("id = ? AND quota >= ?", id, -delta).
		Update("quota", gorm.Expr("quota + ?", delta))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrInsufficientWalletQuota
	}
	return nil
}

// InvalidatePrepaidWalletCache drops the cached projection after commit.
// Reapplying a delta to a concurrently hydrated balance would count it twice.
func InvalidatePrepaidWalletCache(userId int) {
	if err := invalidateUserCache(userId); err != nil {
		common.SysError("failed to invalidate prepaid wallet cache: " + err.Error())
	}
}

// SyncUserQuotaCacheForDelta applies the post-commit Redis delta for a wallet
// change performed inside a database transaction.
func SyncUserQuotaCacheForDelta(id int, delta int) {
	if delta == 0 {
		return
	}
	goQuotaCacheUpdate(func() {
		var err error
		if delta > 0 {
			err = cacheIncrUserQuota(id, int64(delta))
		} else {
			err = cacheDecrUserQuota(id, int64(-delta))
		}
		if err != nil {
			common.SysLog("failed to sync user quota cache: " + err.Error())
		}
	})
}

// SyncUserQuotaCacheForRefund applies the post-commit Redis delta for a wallet
// refund performed inside a database transaction.
func SyncUserQuotaCacheForRefund(id int, quota int) {
	SyncUserQuotaCacheForDelta(id, quota)
}

// SetTaskResponsesBackground marks a task's private_data.responses_background
// without overwriting concurrently updated BillingContext fields.
func SetTaskResponsesBackground(id int64) error {
	if id == 0 {
		return nil
	}
	return DB.Model(&Task{}).Where("id = ?", id).Update("private_data",
		taskPrivateDataFieldSetExpr("responses_background", "true")).Error
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus. MySQL commonly
// reports changed rows rather than matched rows, so a same-value no-op update
// can also return false even when the status predicate still matched.
//
// Uses Model().Select("*").Updates() instead of Save() because GORM's Save
// falls back to INSERT ON CONFLICT when the WHERE-guarded UPDATE matches
// zero rows, which silently bypasses the CAS guard.
func (t *Task) UpdateWithStatus(fromStatus TaskStatus) (bool, error) {
	return t.UpdateWithStatusTx(DB, fromStatus)
}

// UpdateWithStatusTx runs the same CAS while the caller holds the billing session lock.
func (t *Task) UpdateWithStatusTx(tx *gorm.DB, fromStatus TaskStatus) (bool, error) {
	sameStatus := t.Status == fromStatus
	loadedQuota := t.Quota
	loadedRefundPending := t.RefundPending
	loadedSettlementPending := t.SettlementPending
	loadedSettlementClaimedAt := t.SettlementClaimedAt
	if !sameStatus {
		// A delayed progress response must never reopen a settled or pending task.
		if fromStatus == TaskStatusSuccess || fromStatus == TaskStatusFailure {
			return false, nil
		}
		t.RefundPending = false
		t.SettlementClaimedAt = 0
		snapshot := t.PrivateData.PendingSettlement
		hasCharge := snapshot != nil && snapshot.Plan != nil && snapshot.Plan.Settle
		switch t.Status {
		case TaskStatusFailure:
			t.fillRefundRetryDiscountRatio()
			t.SettlementPending = t.Quota != 0 || (hasCharge && snapshot.Plan.Quota > 0)
		case TaskStatusSuccess:
			t.FlagUnfundedSubmitQuote()
			t.SettlementPending = hasCharge
		default:
			t.SettlementPending = false
		}
	}
	query := tx.Model(t).Where("status = ?", fromStatus)
	if sameStatus {
		// Fence same-status progress/result mirror writes on the billing state
		// that was loaded, so a stale poller/realtime fetch cannot restore quota
		// or markers already committed by settlement or refund.
		query = query.Where(
			"quota = ? AND refund_pending = ? AND settlement_pending = ? AND settlement_claimed_at = ?",
			loadedQuota, loadedRefundPending, loadedSettlementPending, loadedSettlementClaimedAt,
		)
	}
	result := query.Select("*").Updates(t)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// TaskBulkUpdateByID performs an unconditional bulk UPDATE by primary key IDs.
// WARNING: This function has NO CAS (Compare-And-Swap) guard — it will overwrite
// any concurrent status changes. DO NOT use in billing/quota lifecycle flows
// (e.g., timeout, success, failure transitions that trigger refunds or settlements).
// For status transitions that involve billing, use Task.UpdateWithStatus() instead.
func TaskBulkUpdateByID(ids []int64, params map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("id in (?)", ids).
		Updates(params).Error
}

type TaskQuotaUsage struct {
	Mode  string  `json:"mode"`
	Count float64 `json:"count"`
}

// TaskCountAllTasks returns total tasks that match the given query params (admin usage)
func TaskCountAllTasks(queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := applySyncTaskFilters(DB.Model(&Task{}), queryParams)
	_ = query.Count(&total).Error
	return total
}

// TaskCountAllUserTask returns total tasks for given user
func TaskCountAllUserTask(userId int, queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := userAsyncTaskScopeQuery(DB.Model(&Task{}), userId, queryParams.IncludeOrganization)
	query = applySyncTaskFilters(query, queryParams)
	_ = query.Count(&total).Error
	return total
}
func (t *Task) ToOpenAIVideo() *dto.OpenAIVideo {
	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = t.TaskID
	openAIVideo.Status = t.Status.ToVideoStatus()
	openAIVideo.Model = t.Properties.OriginModelName
	openAIVideo.SetProgressStr(t.Progress)
	openAIVideo.CreatedAt = t.CreatedAt
	if t.Status == TaskStatusSuccess {
		if t.FinishTime != 0 {
			openAIVideo.CompletedAt = t.FinishTime
		} else {
			openAIVideo.CompletedAt = t.UpdatedAt
		}
	}
	return openAIVideo
}
