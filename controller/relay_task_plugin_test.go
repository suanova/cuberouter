package controller

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type taskSubmissionTestBilling struct {
	events    *[]string
	settleErr error
	refundErr error
	onSettle  func()
	refunds   int
}

func (b *taskSubmissionTestBilling) Settle(int) error {
	*b.events = append(*b.events, "settle")
	if b.onSettle != nil {
		b.onSettle()
	}
	return b.settleErr
}

func (b *taskSubmissionTestBilling) Refund(*gin.Context) error {
	*b.events = append(*b.events, "refund")
	b.refunds++
	return b.refundErr
}

func (b *taskSubmissionTestBilling) NeedsRefund() bool        { return b.refunds == 0 }
func (b *taskSubmissionTestBilling) GetPreConsumedQuota() int { return 0 }
func (b *taskSubmissionTestBilling) Reserve(int) error {
	*b.events = append(*b.events, "reserve")
	return nil
}

func TestPresentTaskSubmissionUsesNativePresenterAfterPersistence(t *testing.T) {
	plugin, err := pluginruntime.CompilePlugin(`
export const meta = {apiVersion:1,key:"presenter-test",name:"Presenter",version:"1.0.0",author:{name:"Test"},models:["model"],fetchMode:"per_task",routes:[{method:"POST",path:"/vendor/jobs",type:"submit",decode:"decode",render:"created"}]};
export const native = {decode:function(ctx){return {kind:"submit",model:"model",requestBody:ctx.body.value};},created:function(ctx,task){return {data:{task_id:task.task_id},upstream:task.data};}};
export function buildSubmitRequest(){return {}} export function parseSubmitResponse(){return {taskId:"upstream"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`, pluginruntime.Options{})
	require.NoError(t, err)
	priceData := types.PriceData{}
	priceData.AddOtherRatio("seconds", 5)
	task := &model.Task{TaskID: "task_public", SubmitTime: 123}
	task.SetData(map[string]any{"task_id": "upstream_private"})
	outcome := &taskSubmissionOutcome{
		Result:    &relay.TaskSubmitResult{},
		Task:      task,
		RelayInfo: &relaycommon.RelayInfo{PriceData: priceData},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/vendor/jobs", strings.NewReader(`{"model":"model"}`))
	c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{Plugin: plugin, Route: plugin.Meta.Routes[0]})
	c.Set(pluginruntime.ContextKeyRouteRequest, pluginruntime.RouteRequestContext{Path: "/vendor/jobs", Method: http.MethodPost, Body: map[string]any{"kind": "json", "value": map[string]any{"model": "model"}}})

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{
		"data":{"task_id":"task_public"},
		"upstream":{"task_id":"upstream_private"}
	}`, recorder.Body.String())
	assert.JSONEq(t, `{"seconds":5}`, recorder.Header().Get("X-New-Api-Other-Ratios"))
}

func TestPresentTaskSubmissionFallbackUsesPersistedPublicID(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	outcome := &taskSubmissionOutcome{
		Result:    &relay.TaskSubmitResult{},
		Task:      &model.Task{TaskID: "task_persisted", SubmitTime: 456},
		RelayInfo: &relaycommon.RelayInfo{OriginModelName: "video-model"},
	}

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{
		"id":"task_persisted",
		"task_id":"task_persisted",
		"status":"queued",
		"model":"video-model",
		"created_at":456
	}`, recorder.Body.String())
}

func TestPresentTaskSubmissionUsesHostOpenAIVideoCreateReceipt(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{
		Protocol:  "openai_video",
		Operation: pluginruntime.HostProtocolOperation{Name: "create"},
	})
	task := &model.Task{
		TaskID:     "task_public",
		Status:     model.TaskStatusSubmitted,
		Progress:   "0%",
		CreatedAt:  456,
		Properties: model.Properties{OriginModelName: "video-model"},
	}
	outcome := &taskSubmissionOutcome{Result: &relay.TaskSubmitResult{}, Task: task, RelayInfo: &relaycommon.RelayInfo{}}

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{"id":"task_public","object":"video","model":"video-model","status":"queued","progress":0,"created_at":456}`, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "task_id")
}

type taskInsertAckPool struct {
	*sql.DB
}

func (p taskInsertAckPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &taskInsertAckTx{tx}, nil
}

type taskInsertAckTx struct{ *sql.Tx }

func (tx taskInsertAckTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("lost task insert acknowledgement")
}

func TestExecuteTaskSubmissionInsertCommitBoundary(t *testing.T) {
	for _, scenario := range []string{"lost-ack", "cancel-before-commit"} {
		t.Run(scenario, func(t *testing.T) {
			var events []string
			db := setupTaskSubmissionDatabase(t, true, &events)
			billing := &taskSubmissionTestBilling{events: &events}
			c := taskSubmissionTestContext()
			if scenario == "lost-ack" {
				pool, err := db.DB()
				require.NoError(t, err)
				model.DB = db.Session(&gorm.Session{Context: context.Background()})
				model.DB.Statement.ConnPool = &taskInsertAckPool{pool}
			} else {
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				c.Request = c.Request.WithContext(ctx)
				require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:cancel-channel", func(tx *gorm.DB) {
					if tx.Statement.Table == "channels" {
						cancel()
					}
				}))
			}
			outcome, taskErr := executeTaskSubmissionWith(c, taskSubmissionRelayInfo(billing), func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				return &relay.TaskSubmitResult{UpstreamTaskID: "upstream_private", Platform: constant.TaskPlatform("plugin"), Quota: 100}, nil
			})
			require.Nil(t, outcome)
			require.NotNil(t, taskErr)
			var count int64
			require.NoError(t, db.Model(&model.Task{}).Where("task_id = ? AND quota = ?", "task_public", 100).Count(&count).Error)
			if scenario == "lost-ack" {
				assert.Equal(t, "task_billing_reconciliation_required", taskErr.Code)
				assert.Equal(t, int64(1), count)
				assert.Zero(t, billing.refunds)
			} else {
				assert.Zero(t, count)
				assert.Equal(t, 1, billing.refunds)
			}
		})
	}
}

func TestExecuteTaskSubmissionRefundsPrincipalOnLostTopUpReply(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id: 1, Username: "topup-user", AffCode: "topup", Quota: 1000, Status: common.UserStatusEnabled,
	}).Error)
	token := model.Token{UserId: 1, Key: "topup-token", RemainQuota: 600, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(&token).Error)
	pool, err := db.DB()
	require.NoError(t, err)
	info := taskSubmissionRelayInfo(nil)
	info.ForcePreConsume = true
	info.TokenId, info.TokenKey = token.Id, token.Key
	info.UserSetting.BillingPreference = "wallet_only"
	c := taskSubmissionTestContext()
	outcome, taskErr := executeTaskSubmissionWith(c, info, func(ctx *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		require.Nil(t, service.PreConsumeBilling(ctx, 80, info))
		// Lose the replies for the wallet top-up and both principal
		// credits. None of those committed writes may be replayed.
		model.DB = db.Session(&gorm.Session{Context: context.Background()})
		model.DB.Statement.ConnPool = &taskInsertAckPool{pool}
		return &relay.TaskSubmitResult{UpstreamTaskID: "accepted", Quota: 100}, nil
	})
	require.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusInternalServerError, taskErr.StatusCode)
	assert.Equal(t, "task_billing_reconciliation_required", taskErr.Code)
	assert.ErrorIs(t, info.Billing.Refund(c), service.ErrTaskBillingReconciliation)
	service.WaitForBackgroundWork()
	var count int64
	require.NoError(t, db.Model(&model.Task{}).Count(&count).Error)
	assert.Zero(t, count)
	var user model.User
	require.NoError(t, db.First(&user, 1).Error)
	require.NoError(t, db.First(&token, token.Id).Error)
	assert.Equal(t, 980, user.Quota)
	assert.Equal(t, 600, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
}

func TestExecuteTaskSubmissionRefundsWhenInsertFails(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, false, &events)
	_ = database
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task_insert_failed", taskErr.Code)
	assert.Equal(t, []string{"reserve", "insert", "refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionSettlementFailureStaysDurableAndWritesNothing(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events, settleErr: errors.New("settlement failed")}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task_billing_settlement_failed", taskErr.Code)
	assert.Equal(t, []string{"reserve", "insert", "settle"}, events)
	assert.Zero(t, billing.refunds)
	var count int64
	require.NoError(t, database.Model(&model.Task{}).Where("task_id = ?", "task_public").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionReportsUnconfirmedCredit(t *testing.T) {
	for _, stage := range []string{"precharge", "refund", "settle"} {
		t.Run(stage, func(t *testing.T) {
			var events []string
			db := setupTaskSubmissionDatabase(t, stage != "refund", &events)
			billing := &taskSubmissionTestBilling{events: &events}
			info := taskSubmissionRelayInfo(billing)
			internal := errors.Join(service.ErrTaskBillingReconciliation, errors.New("private DB failure"))
			switch stage {
			case "precharge":
				info.Billing = nil
			case "refund":
				billing.refundErr = internal
			case "settle":
				billing.settleErr = internal
			}
			c := taskSubmissionTestContext()
			outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				events = append(events, "submit")
				if stage == "precharge" {
					return nil, service.TaskErrorWrapper(internal, "update_data_error", http.StatusInternalServerError)
				}
				return &relay.TaskSubmitResult{UpstreamTaskID: "private", Platform: constant.TaskPlatform("plugin")}, nil
			})
			assert.Nil(t, outcome)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusInternalServerError, taskErr.StatusCode)
			assert.Equal(t, "task_billing_reconciliation_required", taskErr.Code)
			assert.True(t, taskErr.LocalError)
			assert.NotContains(t, taskErr.Message, "private")
			assert.False(t, c.Writer.Written())
			switch stage {
			case "precharge":
				assert.Equal(t, []string{"submit"}, events)
			case "refund":
				assert.Equal(t, []string{"submit", "reserve", "insert", "refund"}, events)
			case "settle":
				assert.Equal(t, []string{"submit", "reserve", "insert", "settle"}, events)
				var count int64
				require.NoError(t, db.Model(&model.Task{}).Where("task_id = ?", "task_public").Count(&count).Error)
				assert.EqualValues(t, 1, count)
			}
		})
	}
}

func TestExecuteTaskSubmissionPersistsPinnedPluginProvenance(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })

	c := taskSubmissionTestContext()
	c.Set(common.RequestIdKey, "request-public")
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{
		Generation: &pluginruntime.RoutingGeneration{Number: 42},
		Plugin: &pluginruntime.LoadedPlugin{Meta: pluginruntime.Meta{
			Key:        "document-parser",
			Name:       "Document Parser",
			Version:    "1.2.3",
			APIVersion: 1,
			Author: pluginruntime.AuthorMeta{
				Name: "Community Author",
				URL:  "https://plugins.example/author",
			},
		}},
	})
	billing := &taskSubmissionTestBilling{events: &events}
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream-private",
			Platform:       constant.TaskPlatform("document-parser"),
		}, nil
	})

	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	require.NotNil(t, outcome.Task.PrivateData.Execution)
	require.NotNil(t, outcome.Task.PrivateData.Execution.TaskPlugin)
	assert.Equal(t, "request-public", outcome.Task.PrivateData.Execution.RequestID)
	assert.Equal(t, "/plugin/submit", outcome.Task.PrivateData.Execution.RequestPath)
	assert.Equal(t, "1.2.3", outcome.Task.PrivateData.Execution.TaskPlugin.Version)
	assert.Equal(t, uint64(42), outcome.Task.PrivateData.Execution.TaskPlugin.Generation)
	require.NotNil(t, outcome.Task.PrivateData.Execution.TaskPlugin.Author)
	assert.Equal(t, "Community Author", outcome.Task.PrivateData.Execution.TaskPlugin.Author.Name)
	assert.Equal(t, "https://plugins.example/author", outcome.Task.PrivateData.Execution.TaskPlugin.Author.URL)

	var stored model.Task
	require.NoError(t, database.Where("task_id = ?", "task_public").First(&stored).Error)
	require.NotNil(t, stored.PrivateData.Execution)
	require.NotNil(t, stored.PrivateData.Execution.TaskPlugin)
	assert.Equal(t, "document-parser", stored.PrivateData.Execution.TaskPlugin.Key)
	require.NotNil(t, stored.PrivateData.Execution.TaskPlugin.Author)
	assert.Equal(t, "Community Author", stored.PrivateData.Execution.TaskPlugin.Author.Name)
	assert.Equal(t, "upstream-private", stored.PrivateData.UpstreamTaskID)
}

func TestExecuteTaskSubmissionRefundsCancellationBeforeDurableBarrier(t *testing.T) {
	events := make([]string, 0, 2)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		cancel()
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionDisconnectBeforeUpstreamAcceptanceSkipsSubmitAndRefunds(t *testing.T) {
	events := make([]string, 0, 1)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)
	submitted := false

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		submitted = true
		return nil, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.False(t, submitted)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionCallerCancellationDuringSubmitRefundsBeforeDurableBarrier(t *testing.T) {
	events := make([]string, 0, 1)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)
	submitStarted := make(chan struct{})
	done := make(chan struct{})
	var outcome *taskSubmissionOutcome
	var taskErr *dto.TaskError

	go func() {
		defer close(done)
		outcome, taskErr = executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			close(submitStarted)
			<-c.Request.Context().Done()
			return nil, service.TaskErrorWrapperLocal(c.Request.Context().Err(), "do_request_failed", http.StatusInternalServerError)
		})
	}()
	select {
	case <-submitStarted:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "submission did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "submission did not stop after disconnect")
	}

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionDisconnectAfterDurableInsertDoesNotRefund(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	billing := &taskSubmissionTestBilling{
		events:   &events,
		onSettle: cancel,
	}
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	assert.Equal(t, "task_public", outcome.Task.TaskID)
	assert.Equal(t, []string{"reserve", "insert", "settle"}, events)
	assert.Zero(t, billing.refunds)
	var count int64
	require.NoError(t, database.Model(&model.Task{}).Where("task_id = ?", "task_public").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionPersistsLosslessExactQuotaState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })

	c := taskSubmissionTestContext()
	billing := &taskSubmissionTestBilling{events: &events}
	info := taskSubmissionRelayInfo(billing)
	info.PriceData = types.PriceData{
		ModelPrice:     0.02,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
		ExactQuota:     decimal.RequireFromString("0.4999999999996"),
	}

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_exact_state",
			Platform:       constant.TaskPlatform("plugin"),
			Quota:          1,
		}, nil
	})

	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	var stored model.Task
	require.NoError(t, database.Where("task_id = ?", "task_public").First(&stored).Error)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "0.4999999999996", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, common.BillingRuleVersionA1, stored.PrivateData.BillingContext.BillingRuleVersion)
}

func TestExecuteTaskSubmissionClampedSubmitPersistsNoExactAndRefundsWithoutExact(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousLogConsume := common.LogConsumeEnabled
	previousBatchUpdate := common.BatchUpdateEnabled
	previousRedis := common.RedisEnabled
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Channel{}, &model.Task{}, &model.Log{}))
	model.DB, model.LOG_DB = database, database
	common.LogConsumeEnabled = true
	common.BatchUpdateEnabled = false
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.WaitForQuotaCacheWorkers()
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.LogConsumeEnabled = previousLogConsume
		common.BatchUpdateEnabled = previousBatchUpdate
		common.RedisEnabled = previousRedis
	})
	require.NoError(t, database.Create(&model.User{
		Id: 1, Username: "clamped-submit-user", Group: "default",
		Quota: 1_000_000, Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, database.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeTaskPlugin, Name: "plugin",
		Key: "sk-test", Status: common.ChannelStatusEnabled, Group: "default",
	}).Error)

	events := make([]string, 0, 3)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)
	clamp := &common.QuotaClamp{
		Op:       "QuotaFromDecimal",
		Kind:     common.QuotaClampOverflow,
		Original: 6_000_000_000,
		Clamped:  common.MaxQuota,
	}

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(_ *gin.Context, ri *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		expression := `tier("base", u("seconds") * 1000000000000)`
		ri.QuotaClamp = clamp
		ri.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
			BillingMode:      "tiered_expr",
			ExprString:       expression,
			ExprHash:         billingexpr.ExprHashString(expression),
			GroupRatio:       1,
			QuotaPerUnit:     common.QuotaPerUnit,
			EstimatedTier:    "base",
			TaskUsageBilling: true,
			UsageFacts:       map[string]any{"seconds": float64(5)},
		}
		ri.PriceData = types.PriceData{
			ModelPrice:     10000,
			Quota:          common.MaxQuota,
			BaseQuotaExact: decimal.RequireFromString("6000000000"),
			ExactQuota:     decimal.RequireFromString("6000000000"),
			GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
		}
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_clamped",
			Platform:       constant.TaskPlatform("plugin"),
			Quota:          common.MaxQuota,
		}, nil
	})
	require.Nil(t, taskErr)
	require.NotNil(t, outcome)

	var stored model.Task
	require.NoError(t, database.Where("task_id = ?", "task_public").First(&stored).Error)
	assert.Equal(t, common.MaxQuota, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
	assert.Equal(t, common.BillingRuleVersionA1, stored.PrivateData.BillingContext.BillingRuleVersion)
	require.NotNil(t, stored.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, "base", stored.PrivateData.BillingContext.TieredSnapshot.EstimatedTier)

	var submitLog model.Log
	require.NoError(t, database.Where("type = ?", model.LogTypeConsume).Order("id desc").First(&submitLog).Error)
	var submitOther map[string]any
	require.NoError(t, common.UnmarshalJsonStr(submitLog.Other, &submitOther))
	assert.NotContains(t, submitOther, common.BillingExactQuotaKey)
	assert.NotContains(t, submitOther, common.BillingRuleVersionKey)
	assert.Equal(t, "tiered_expr", submitOther["billing_mode"])
	adminInfo, ok := submitOther["admin_info"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, adminInfo, "quota_saturation")

	require.NoError(t, database.Model(&stored).Update("status", model.TaskStatusFailure).Error)
	assert.True(t, service.RefundTaskQuota(context.Background(), &stored, "upstream failed"))

	var refundLog model.Log
	require.NoError(t, database.Where("type = ?", model.LogTypeRefund).Order("id desc").First(&refundLog).Error)
	var refundOther map[string]any
	require.NoError(t, common.UnmarshalJsonStr(refundLog.Other, &refundOther))
	assert.NotContains(t, refundOther, common.BillingExactQuotaKey)
	assert.NotContains(t, refundOther, common.BillingRuleVersionKey)
	assert.NotContains(t, refundOther, common.BillingQuotaRuleVersionKey)

	var refunded model.Task
	require.NoError(t, database.First(&refunded, stored.ID).Error)
	assert.Zero(t, refunded.Quota)
	require.NotNil(t, refunded.PrivateData.BillingContext)
	assert.Equal(t, "", refunded.PrivateData.BillingContext.ExactQuota)
	assert.True(t, refunded.PrivateData.BillingContext.ExactQuotaUnavailable)
}

func setupTaskSubmissionDatabase(t *testing.T, migrate bool, events *[]string) *gorm.DB {
	t.Helper()
	previousDB := model.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Channel{}))
	require.NoError(t, database.Create(&model.User{
		Id: 1, Username: "task-user", Password: "password", AffCode: "aff-task",
		Quota: 1_000_000, Status: common.UserStatusEnabled, Group: "default",
	}).Error)
	require.NoError(t, database.Create(&model.Channel{
		Id: 1, Name: "plugin", Key: "sk-test", Status: common.ChannelStatusEnabled, Group: "default",
	}).Error)
	require.NoError(t, database.Callback().Create().Before("gorm:create").Register("test:task-submit-order", func(*gorm.DB) {
		*events = append(*events, "insert")
	}))
	if migrate {
		require.NoError(t, database.AutoMigrate(&model.Task{}))
	}
	model.DB = database
	t.Cleanup(func() { model.DB = previousDB })
	return database
}

func taskSubmissionTestContext() *gin.Context {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/plugin/submit", strings.NewReader(`{}`))
	return c
}

func taskSubmissionRelayInfo(billing relaycommon.BillingSettler) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          1,
		UsingGroup:      "default",
		OriginModelName: "plugin-model",
		Billing:         billing,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			PublicTaskID:  "task_public",
			LockedChannel: &model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Name: "plugin"},
		},
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1, ChannelType: constant.ChannelTypeTaskPlugin},
	}
}
