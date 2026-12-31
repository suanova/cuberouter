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
package controller

import (
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func silenceRelayUsageFailureLogs(t *testing.T) {
	t.Helper()
	previousWriter, previousErrorWriter := gin.DefaultWriter, gin.DefaultErrorWriter
	previousLogOutput := log.Writer()
	gin.DefaultWriter, gin.DefaultErrorWriter = io.Discard, io.Discard
	log.SetOutput(io.Discard)
	t.Cleanup(func() {
		gin.DefaultWriter, gin.DefaultErrorWriter = previousWriter, previousErrorWriter
		log.SetOutput(previousLogOutput)
	})
}

func setupRelayUsageFailureTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	silenceRelayUsageFailureLogs(t)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	previousBatch := common.BatchUpdateEnabled
	previousDataExport := common.DataExportEnabled
	previousErrorLog := constant.ErrorLogEnabled

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/relay-usage-failure.db"), &gorm.Config{})
	require.NoError(t, err)
	db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.DataExportEnabled = false
	constant.ErrorLogEnabled = false
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedis
		common.BatchUpdateEnabled = previousBatch
		common.DataExportEnabled = previousDataExport
		constant.ErrorLogEnabled = previousErrorLog
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Organization{},
		&model.Token{},
		&model.Channel{},
		&model.Log{},
		&model.Task{},
		&model.Midjourney{},
	))
	return db
}

func newRelayUsageFailureContext(requestID string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("id", 42)
	c.Set("username", "frank")
	c.Set("token_name", "POC")
	c.Set("original_model", "gpt-6.1-terra-b")
	c.Set("token_id", 442)
	c.Set("group", "default")
	c.Set("channel_id", 30)
	c.Set("channel_name", "baidu-gpt")
	c.Set(common.RequestIdKey, requestID)
	common.SetContextKey(c, constant.ContextKeyIsStream, true)
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
	return c
}

func relayUsageFailureTestInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:                        42,
		TokenId:                       442,
		UsingGroup:                    "default",
		OriginModelName:               "gpt-6.1-terra-b",
		ScopeType:                     model.AccountContextTypeOrganization,
		ScopeId:                       2,
		BillingAccountType:            model.AccountContextTypeOrganization,
		BillingAccountId:              2,
		OrganizationId:                2,
		ActorUserId:                   42,
		CreatorUserId:                 10199,
		ResponsibleUserId:             10199,
		OrganizationBillingSessionId:  77,
		OrganizationBillingSessionKey: "billing-session-key",
		PriceData: hosttypes.PriceData{
			GroupRatioInfo: hosttypes.GroupRatioInfo{
				GroupRatio:        1.715,
				UserModelDiscount: 0.8575,
			},
		},
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 30},
	}
}

func countUsageFailureLogs(t *testing.T, db *gorm.DB, requestID string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&model.Log{}).
		Where("request_id = ? AND type = ?", requestID, model.LogTypeUsageFailure).
		Count(&count).Error)
	return count
}

type relayUsageFailureWSSAdaptor struct {
	relaychannel.Adaptor
	requestURL    string
	requestURLErr error
	headerErr     error
}

func (a relayUsageFailureWSSAdaptor) GetRequestURL(*relaycommon.RelayInfo) (string, error) {
	if a.requestURLErr != nil {
		return "", a.requestURLErr
	}
	return a.requestURL, nil
}

func (a relayUsageFailureWSSAdaptor) SetupRequestHeader(*gin.Context, *http.Header, *relaycommon.RelayInfo) error {
	return a.headerErr
}

func newRealtimeUsageFailureContext(requestID string, baseURL string) *gin.Context {
	c := newRelayUsageFailureContext(requestID)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	c.Set("original_model", "gpt-4o-realtime-preview")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-4o-realtime-preview")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, baseURL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-upstream")
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	return c
}

func newRealtimeUsageFailureInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          42,
		TokenId:         442,
		UsingGroup:      "default",
		OriginModelName: "gpt-4o-realtime-preview",
		RelayMode:       relayconstant.RelayModeRealtime,
		RelayFormat:     kittypes.RelayFormatOpenAIRealtime,
		RequestURLPath:  "/v1/realtime",
		ChannelMeta:     &relaycommon.ChannelMeta{},
		PriceData: hosttypes.PriceData{
			GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.715, UserModelDiscount: 0.8575},
		},
	}
}

// TestRealtimeWSSUsageFailureRecording covers the realtime WSS outbound path:
// WssHelper -> DoWssRequest marks the upstream attempt only immediately before
// dialing. A failed dial reaches Relay's final error exit and writes one type=8
// row, while pre-dial failures (GetRequestURL / SetupRequestHeader) leave the
// marker unset and write nothing.
func TestRealtimeWSSUsageFailureRecording(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	previousLogConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

	t.Run("failed WSS dial writes one failure row", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		baseURL := upstream.URL
		upstream.Close()

		c := newRealtimeUsageFailureContext("req-wss-dial-failure", baseURL)
		info := newRealtimeUsageFailureInfo()

		apiErr := relay.WssHelper(c, info)
		require.NotNil(t, apiErr)
		require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))

		// Relay's final error exit uses the same helper after its retry loop.
		recordRelayFinalUsageFailure(c, info, apiErr)

		var logs []model.Log
		require.NoError(t, db.Where("request_id = ?", "req-wss-dial-failure").Find(&logs).Error)
		require.Len(t, logs, 1)
		got := logs[0]
		assert.Equal(t, model.LogTypeUsageFailure, got.Type)
		assert.Equal(t, model.LogUsageSourceText, got.UsageSource)
		assert.Equal(t, model.UsageOutcomeFailed, got.Outcome)
		assert.Zero(t, got.Quota)
		assert.Equal(t, 42, got.UserId)
		assert.Equal(t, 442, got.TokenId)
		assert.Equal(t, 30, got.ChannelId)
		assert.Equal(t, "gpt-4o-realtime-preview", got.ModelName)
		assert.Equal(t, "default", got.Group)
		assert.Equal(t, 0.8575, got.DiscountRatio)
		assert.Equal(t, model.AccountContextTypePersonal, got.ScopeType)
		assert.Equal(t, 42, got.ScopeId)
		assert.NotEmpty(t, got.Content)
	})

	t.Run("GetRequestURL failure writes nothing", func(t *testing.T) {
		c := newRealtimeUsageFailureContext("req-wss-url-failure", "http://127.0.0.1:9")
		info := newRealtimeUsageFailureInfo()
		adaptor := relayUsageFailureWSSAdaptor{requestURLErr: errors.New("invalid realtime url")}

		_, err := relaychannel.DoWssRequest(adaptor, c, info, nil)
		require.Error(t, err)
		assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))

		recordRelayFinalUsageFailure(c, info, kittypes.NewError(err, kittypes.ErrorCodeDoRequestFailed))
		assert.Zero(t, countUsageFailureLogs(t, db, "req-wss-url-failure"))
	})

	t.Run("SetupRequestHeader failure writes nothing", func(t *testing.T) {
		c := newRealtimeUsageFailureContext("req-wss-header-failure", "http://127.0.0.1:9")
		info := newRealtimeUsageFailureInfo()
		adaptor := relayUsageFailureWSSAdaptor{
			requestURL: "ws://127.0.0.1:9/v1/realtime",
			headerErr:  errors.New("invalid realtime header"),
		}

		_, err := relaychannel.DoWssRequest(adaptor, c, info, nil)
		require.Error(t, err)
		assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))

		recordRelayFinalUsageFailure(c, info, kittypes.NewError(err, kittypes.ErrorCodeDoRequestFailed))
		assert.Zero(t, countUsageFailureLogs(t, db, "req-wss-header-failure"))
	})
}

func TestRecordRelayFinalUsageFailure(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	previousLogConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

	require.NoError(t, db.Create(&model.Organization{
		Id: 2, Name: "Acme", Slug: "acme", CreatedBy: 10199, OwnerUserId: 10199,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id: 42, Username: "frank", Password: "password", DisplayName: "Frank",
		AffCode: "aff-42", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id: 10199, Username: "owner", Password: "password", DisplayName: "Owner",
		AffCode: "aff-10199", Status: common.UserStatusEnabled,
	}).Error)

	apiErr := kittypes.NewError(
		errors.New("upstream failed"),
		kittypes.ErrorCodeDoRequestFailed,
		kittypes.ErrOptionWithStatusCode(http.StatusBadGateway),
	)

	t.Run("no upstream attempt writes nothing", func(t *testing.T) {
		c := newRelayUsageFailureContext("req-no-upstream-attempt")
		recordRelayFinalUsageFailure(c, relayUsageFailureTestInfo(), apiErr)
		assert.Zero(t, countUsageFailureLogs(t, db, "req-no-upstream-attempt"))
	})

	t.Run("attempted final failure writes one type 8 row", func(t *testing.T) {
		c := newRelayUsageFailureContext("req-final-failure")
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)

		recordRelayFinalUsageFailure(c, relayUsageFailureTestInfo(), apiErr)

		var logs []model.Log
		require.NoError(t, db.Where("request_id = ?", "req-final-failure").Find(&logs).Error)
		require.Len(t, logs, 1)
		got := logs[0]
		assert.Equal(t, model.LogTypeUsageFailure, got.Type)
		assert.Equal(t, model.LogUsageSourceText, got.UsageSource)
		assert.Equal(t, model.UsageOutcomeFailed, got.Outcome)
		assert.Zero(t, got.Quota)
		assert.Zero(t, got.PromptTokens)
		assert.Zero(t, got.CompletionTokens)
		assert.Zero(t, got.CacheTokens)
		assert.Equal(t, 0.8575, got.DiscountRatio)
		assert.Equal(t, 42, got.UserId)
		assert.Equal(t, "frank", got.Username)
		assert.Equal(t, 30, got.ChannelId)
		assert.Equal(t, 442, got.TokenId)
		assert.Equal(t, "POC", got.TokenName)
		assert.Equal(t, "gpt-6.1-terra-b", got.ModelName)
		assert.Equal(t, "default", got.Group)
		assert.True(t, got.IsStream)
		assert.Equal(t, model.AccountContextTypeOrganization, got.ScopeType)
		assert.Equal(t, 2, got.ScopeId)
		assert.Equal(t, model.AccountContextTypeOrganization, got.BillingAccountType)
		assert.Equal(t, 2, got.BillingAccountId)
		assert.Equal(t, 2, got.OrganizationId)
		assert.Equal(t, "Acme", got.OrganizationName)
		assert.Equal(t, 42, got.ActorUserId)
		assert.Equal(t, 10199, got.CreatorUserId)
		assert.Equal(t, "Owner", got.CreatorName)
		assert.Equal(t, 10199, got.ResponsibleUserId)
		assert.Equal(t, "Owner", got.ResponsibleName)
		assert.Equal(t, 77, got.OrganizationBillingSessionId)
		assert.Equal(t, "billing-session-key", got.OrganizationBillingSessionKey)
		assert.Contains(t, got.Content, "upstream failed")

		other, err := common.StrToMap(got.Other)
		require.NoError(t, err)
		assert.Equal(t, string(kittypes.ErrorCodeDoRequestFailed), other["error_code"])
		assert.Equal(t, float64(http.StatusBadGateway), other["status_code"])
	})

	t.Run("attributes attempted channel after retry switches channel", func(t *testing.T) {
		c := newRelayUsageFailureContext("req-attempted-channel")
		c.Set("channel_id", 11)
		c.Set("channel_name", "attempted-channel")
		service.MarkUpstreamAttempted(c)
		c.Set("channel_id", 30)
		c.Set("channel_name", "later-setup-failed-channel")

		recordRelayFinalUsageFailure(c, relayUsageFailureTestInfo(), apiErr)

		var got model.Log
		require.NoError(t, db.Where("request_id = ?", "req-attempted-channel").First(&got).Error)
		assert.Equal(t, 11, got.ChannelId)
		other, err := common.StrToMap(got.Other)
		require.NoError(t, err)
		assert.Equal(t, float64(11), other["channel_id"])
		assert.Equal(t, "attempted-channel", other["channel_name"])
	})

	t.Run("abnormal stream settled already has failed consume", func(t *testing.T) {
		c := newRelayUsageFailureContext("req-abnormal-stream")
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)
		info := relayUsageFailureTestInfo()
		info.AbnormalStreamSettled = true

		recordRelayFinalUsageFailure(c, info, apiErr)

		assert.Zero(t, countUsageFailureLogs(t, db, "req-abnormal-stream"))
	})

	t.Run("nil final error writes nothing", func(t *testing.T) {
		c := newRelayUsageFailureContext("req-nil-error")
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)

		recordRelayFinalUsageFailure(c, relayUsageFailureTestInfo(), nil)

		assert.Zero(t, countUsageFailureLogs(t, db, "req-nil-error"))
	})
}

func setupTaskUsageFailureRun(t *testing.T, migrateTask bool) (*gorm.DB, *[]string) {
	t.Helper()
	silenceRelayUsageFailureLogs(t)
	events := make([]string, 0, 3)
	db := setupTaskSubmissionDatabase(t, migrateTask, &events)
	db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	previousLogDB := model.LOG_DB
	previousRedis := common.RedisEnabled
	previousRetryTimes := common.RetryTimes
	model.LOG_DB = db
	common.RedisEnabled = false
	common.RetryTimes = 0
	t.Cleanup(func() {
		model.WaitForQuotaCacheWorkers()
		model.LOG_DB = previousLogDB
		common.RedisEnabled = previousRedis
		common.RetryTimes = previousRetryTimes
	})
	return db, &events
}

func TestTaskSubmissionUsageFailureRecording(t *testing.T) {
	t.Run("upstream failure before persistence writes one failure row", func(t *testing.T) {
		db, events := setupTaskUsageFailureRun(t, true)
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		billing := &taskSubmissionTestBilling{events: events}
		c := taskSubmissionTestContext()
		c.Set(common.RequestIdKey, "task-upstream-failure")
		c.Set("username", "task-user")
		info := taskSubmissionRelayInfo(billing)
		info.PriceData = hosttypes.PriceData{
			GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.715, UserModelDiscount: 0.8575},
		}

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
			common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)
			return nil, service.TaskErrorWrapperLocal(errors.New("upstream failed"), "do_request_failed", http.StatusBadGateway)
		})
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)

		var logs []model.Log
		require.NoError(t, db.Where("request_id = ?", "task-upstream-failure").Find(&logs).Error)
		require.Len(t, logs, 1)
		got := logs[0]
		assert.Equal(t, model.LogTypeUsageFailure, got.Type)
		assert.Equal(t, model.LogUsageSourceText, got.UsageSource)
		assert.Equal(t, model.UsageOutcomeFailed, got.Outcome)
		assert.Zero(t, got.Quota)
		assert.Equal(t, 1, got.UserId)
		assert.Equal(t, "task-user", got.Username)
		assert.Equal(t, "plugin-model", got.ModelName)
		assert.Equal(t, "default", got.Group)
		assert.Equal(t, 1, got.ChannelId)
		assert.Equal(t, 0.8575, got.DiscountRatio)
		assert.Equal(t, model.AccountContextTypePersonal, got.ScopeType)
		assert.Equal(t, 1, got.ScopeId)
		assert.Contains(t, got.Content, "upstream failed")
	})

	t.Run("insert failure after upstream success writes one failure row", func(t *testing.T) {
		db, events := setupTaskUsageFailureRun(t, false)
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		billing := &taskSubmissionTestBilling{events: events}
		c := taskSubmissionTestContext()
		c.Set(common.RequestIdKey, "task-insert-failure")
		info := taskSubmissionRelayInfo(billing)

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
			common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_private",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, "task_insert_failed", taskErr.Code)
		assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyTaskPersisted))
		assert.Equal(t, int64(1), countUsageFailureLogs(t, db, "task-insert-failure"))
	})

	t.Run("persisted task does not write failure row on settlement failure", func(t *testing.T) {
		db, events := setupTaskUsageFailureRun(t, true)
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		billing := &taskSubmissionTestBilling{events: events, settleErr: errors.New("settlement failed")}
		c := taskSubmissionTestContext()
		c.Set(common.RequestIdKey, "task-settlement-failure")
		info := taskSubmissionRelayInfo(billing)
		info.PriceData = hosttypes.PriceData{
			GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1, UserModelDiscount: 1},
		}

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
			common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_private",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, "task_billing_settlement_failed", taskErr.Code)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyTaskPersisted))
		assert.Zero(t, countUsageFailureLogs(t, db, "task-settlement-failure"))
	})
}

func TestTaskSubmissionPersistsDiscountRatio(t *testing.T) {
	tests := []struct {
		name     string
		discount float64
		want     float64
	}{
		{name: "user model discount preserved", discount: 0.8575, want: 0.8575},
		{name: "no discount is one", discount: 1, want: 1},
		{name: "unset normalizes to one", discount: 0, want: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, events := setupTaskUsageFailureRun(t, true)
			previousLogConsume := common.LogConsumeEnabled
			common.LogConsumeEnabled = false
			t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

			billing := &taskSubmissionTestBilling{events: events}
			c := taskSubmissionTestContext()
			info := taskSubmissionRelayInfo(billing)
			info.PriceData = hosttypes.PriceData{
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.715, UserModelDiscount: tc.discount},
			}

			outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
				return &relay.TaskSubmitResult{
					UpstreamTaskID: "upstream_private",
					Platform:       constant.TaskPlatform("plugin"),
				}, nil
			})
			require.Nil(t, taskErr)
			require.NotNil(t, outcome)

			var stored model.Task
			require.NoError(t, db.Where("task_id = ?", "task_public").First(&stored).Error)
			assert.Equal(t, tc.want, stored.DiscountRatio)
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyTaskPersisted))
		})
	}
}

func setupMJRelayTestEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupRelayUsageFailureTestDB(t)
	service.InitHttpClient()

	savedPrices := ratio_setting.ModelPrice2JSONString()
	savedGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(savedPrices))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(savedGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"swap_face":0.05,"mj_imagine":0.1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	require.NoError(t, db.Create(&model.User{
		Id: 501, Username: "mj-user", Password: "password", DisplayName: "MJ User",
		AffCode: "aff-mj", Quota: 100_000_000, Status: common.UserStatusEnabled, Group: "default",
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 601, UserId: 501, Key: "sk-mj-token", Name: "mj-token",
		Status: common.TokenStatusEnabled, RemainQuota: 100_000_000,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id: 701, Name: "mj-channel", Key: "sk-upstream", Type: constant.ChannelTypeMidjourney,
		Status: common.ChannelStatusEnabled, Group: "default",
	}).Error)
	return db
}

func newMJRelayTestContext(
	t *testing.T,
	method string,
	path string,
	body string,
	baseURL string,
	modelName string,
	relayMode int,
	discount float64,
	requestID string,
) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	var requestBody io.Reader
	if body != "" {
		requestBody = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, path, requestBody)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("relay_mode", relayMode)
	c.Set("id", 501)
	c.Set("username", "mj-user")
	c.Set("token_name", "mj-token")
	c.Set("token_id", 601)
	c.Set("group", "default")
	c.Set("channel_id", 701)
	c.Set("original_model", modelName)
	c.Set(common.RequestIdKey, requestID)
	common.SetContextKey(c, constant.ContextKeyUserId, 501)
	common.SetContextKey(c, constant.ContextKeyTokenId, 601)
	common.SetContextKey(c, constant.ContextKeyTokenKey, "sk-mj-token")
	common.SetContextKey(c, constant.ContextKeyChannelId, 701)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeMidjourney)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-upstream")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, baseURL)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, modelName)
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
	discounts := map[string]float64{}
	if discount != 0 {
		discounts[modelName] = discount
	}
	common.SetContextKey(c, constant.ContextKeyUserModelDiscounts, discounts)
	return c, recorder
}

func newMJMockUpstream(t *testing.T, responseBody string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, responseBody)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAsyncChargeCapacityRejectsBeforeSubmission(t *testing.T) {
	db := setupMJRelayTestEnv(t)
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	old := common.RDB
	common.RedisEnabled, common.RDB = true, rdb
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		common.RedisEnabled, common.RDB = false, old
		require.NoError(t, rdb.Close())
	})

	full := relaycommon.ReserveTaskRetries(relaycommon.TaskRetryCapacity)
	require.NotNil(t, full)
	defer full.Release()
	var calls atomic.Int32
	info := taskSubmissionRelayInfo(nil)
	ctx := taskSubmissionTestContext()
	outcome, taskErr := executeTaskSubmissionWith(ctx, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
		calls.Add(1)
		return nil, nil
	})
	require.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
	assert.Equal(t, "task_billing_busy", taskErr.Code)
	assert.True(t, taskErr.LocalError)
	assert.Nil(t, info.Billing)
	want := errattribution.Attribution{Source: errattribution.SourceGateway, Category: "overload", Code: "task_billing_busy"}
	respondTaskSubmissionError(ctx, taskErr)
	assert.Equal(t, http.StatusServiceUnavailable, ctx.Writer.Status())
	assert.Equal(t, want, ctx.MustGet(string(constant.ContextKeyRequestErrorAttribution)))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()
	for _, tc := range []struct {
		path, body, name string
		mode             int
	}{
		{"/mj/submit/imagine", `{"prompt":"a cat"}`, "mj_imagine", relayconstant.RelayModeMidjourneyImagine},
		{"/mj/insight-face/swap", `{"sourceBase64":"c291cmNl","targetBase64":"dGFyZ2V0"}`, "swap_face", relayconstant.RelayModeSwapFace},
	} {
		c, recorder := newMJRelayTestContext(t, http.MethodPost, tc.path, tc.body, upstream.URL, tc.name, tc.mode, 0, "busy-"+tc.name)
		RelayMidjourney(c)
		assert.Equal(t, http.StatusServiceUnavailable, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "task_billing_busy")
		assert.Equal(t, want, c.MustGet(string(constant.ContextKeyRequestErrorAttribution)), tc.name)
	}
	assert.Zero(t, calls.Load())
	var user model.User
	var token model.Token
	require.NoError(t, db.First(&user, 501).Error)
	require.NoError(t, db.First(&token, 601).Error)
	assert.Equal(t, 100_000_000, user.Quota)
	assert.Equal(t, 100_000_000, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
	var tasks int64
	require.NoError(t, db.Model(&model.Midjourney{}).Count(&tasks).Error)
	assert.Zero(t, tasks)
}

func TestAsyncChargeRetryRequiresRoomForRollback(t *testing.T) {
	setupMJRelayTestEnv(t)
	oldRetries := common.RetryTimes
	common.RetryTimes = 1
	t.Cleanup(func() { common.RetryTimes = oldRetries })
	other := relaycommon.ReserveTaskRetries(relaycommon.TaskRetryCapacity - relaycommon.TaskRetrySlots)
	require.NotNil(t, other)
	defer other.Release()
	calls := 0
	_, taskErr := executeTaskSubmissionWith(taskSubmissionTestContext(), taskSubmissionRelayInfo(nil), func(_ *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
		calls++
		// An unsuccessful precharge left a cache correction in flight.
		correction := info.TaskRetries.Take().Queue()
		t.Cleanup(correction.Release)
		return nil, service.TaskErrorWrapperLocal(errors.New("precharge failed"), "precharge_failed", http.StatusInternalServerError)
	})
	require.NotNil(t, taskErr)
	assert.Equal(t, 1, calls)
	assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
	assert.Equal(t, "task_billing_busy", taskErr.Code)
}

func TestRelayMidjourneyUsageFailureAndDiscountRatio(t *testing.T) {
	db := setupMJRelayTestEnv(t)

	t.Run("swap face persists discount ratio and marks task persisted", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = false
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		upstream := newMJMockUpstream(t, `{"code":1,"description":"","result":"mj-swap-1"}`)
		c, recorder := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/insight-face/swap",
			`{"sourceBase64":"c291cmNl","targetBase64":"dGFyZ2V0"}`,
			upstream.URL,
			"swap_face",
			relayconstant.RelayModeSwapFace,
			0.8575,
			"req-mj-swap-success",
		)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusOK, recorder.Code)
		var stored model.Midjourney
		require.NoError(t, db.Where("mj_id = ?", "mj-swap-1").First(&stored).Error)
		assert.Equal(t, constant.MjActionSwapFace, stored.Action)
		assert.Equal(t, 501, stored.UserId)
		assert.Equal(t, 0.8575, stored.DiscountRatio)
		assert.Greater(t, stored.Quota, 0)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyMidjourneyTaskPersisted))
		assert.Zero(t, countUsageFailureLogs(t, db, "req-mj-swap-success"))
	})

	t.Run("submit without discount persists ratio one", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = false
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		upstream := newMJMockUpstream(t, `{"code":1,"description":"","result":"mj-imagine-1"}`)
		c, recorder := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/submit/imagine",
			`{"prompt":"a cat"}`,
			upstream.URL,
			"mj_imagine",
			relayconstant.RelayModeMidjourneyImagine,
			0,
			"req-mj-submit-success",
		)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusOK, recorder.Code)
		var stored model.Midjourney
		require.NoError(t, db.Where("mj_id = ?", "mj-imagine-1").First(&stored).Error)
		assert.Equal(t, constant.MjActionImagine, stored.Action)
		assert.Equal(t, 501, stored.UserId)
		assert.Equal(t, 1.0, stored.DiscountRatio)
		assert.Greater(t, stored.Quota, 0)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyMidjourneyTaskPersisted))
		assert.Zero(t, countUsageFailureLogs(t, db, "req-mj-submit-success"))
	})

	t.Run("submit upstream failure writes one failure row", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		baseURL := closedServer.URL
		closedServer.Close()

		c, recorder := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/submit/imagine",
			`{"prompt":"a cat"}`,
			baseURL,
			"mj_imagine",
			relayconstant.RelayModeMidjourneyImagine,
			0.8575,
			"req-mj-submit-failure",
		)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyMidjourneyTaskPersisted))
		var logs []model.Log
		require.NoError(t, db.Where("request_id = ?", "req-mj-submit-failure").Find(&logs).Error)
		require.Len(t, logs, 1)
		got := logs[0]
		assert.Equal(t, model.LogTypeUsageFailure, got.Type)
		assert.Equal(t, model.LogUsageSourceText, got.UsageSource)
		assert.Equal(t, model.UsageOutcomeFailed, got.Outcome)
		assert.Zero(t, got.Quota)
		assert.Equal(t, 0.8575, got.DiscountRatio)
		assert.Equal(t, 501, got.UserId)
		assert.Equal(t, 701, got.ChannelId)
		assert.Equal(t, 601, got.TokenId)
		assert.Equal(t, "mj_imagine", got.ModelName)
		assert.Equal(t, "default", got.Group)
		assert.Equal(t, model.AccountContextTypePersonal, got.ScopeType)
		assert.Equal(t, 501, got.ScopeId)
		assert.Contains(t, got.Content, "do_request_failed")
		var mjCount int64
		require.NoError(t, db.Model(&model.Midjourney{}).Where("request_id = ?", "req-mj-submit-failure").Count(&mjCount).Error)
		assert.Zero(t, mjCount)
	})

	t.Run("swap face upstream failure writes one failure row", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		baseURL := closedServer.URL
		closedServer.Close()

		c, recorder := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/insight-face/swap",
			`{"sourceBase64":"c291cmNl","targetBase64":"dGFyZ2V0"}`,
			baseURL,
			"swap_face",
			relayconstant.RelayModeSwapFace,
			0.8575,
			"req-mj-swap-failure",
		)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyMidjourneyTaskPersisted))
		assert.Equal(t, int64(1), countUsageFailureLogs(t, db, "req-mj-swap-failure"))
		var swapFailureLogs []model.Log
		require.NoError(t, db.Where("request_id = ?", "req-mj-swap-failure").Find(&swapFailureLogs).Error)
		require.Len(t, swapFailureLogs, 1)
		assert.Equal(t, 0.8575, swapFailureLogs[0].DiscountRatio)
	})

	t.Run("fetch mode does not write failure row", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		c, recorder := newMJRelayTestContext(
			t,
			http.MethodGet,
			"/mj/task/missing/fetch",
			"",
			"http://upstream.invalid",
			"mj_imagine",
			relayconstant.RelayModeMidjourneyTaskFetch,
			0,
			"req-mj-fetch",
		)
		c.Params = gin.Params{{Key: "id", Value: "missing"}}
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.Zero(t, countUsageFailureLogs(t, db, "req-mj-fetch"))
	})

	t.Run("notify mode does not write failure row", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		c, recorder := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/notify",
			`{}`,
			"http://upstream.invalid",
			"mj_imagine",
			relayconstant.RelayModeMidjourneyNotify,
			0,
			"req-mj-notify",
		)
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)

		RelayMidjourney(c)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.Zero(t, countUsageFailureLogs(t, db, "req-mj-notify"))
	})

	t.Run("persisted task marker suppresses failure row", func(t *testing.T) {
		previousLogConsume := common.LogConsumeEnabled
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })

		c, _ := newMJRelayTestContext(
			t,
			http.MethodPost,
			"/mj/insight-face/swap",
			`{}`,
			"http://upstream.invalid",
			"swap_face",
			relayconstant.RelayModeSwapFace,
			0.8575,
			"req-mj-persisted",
		)
		common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)
		common.SetContextKey(c, constant.ContextKeyMidjourneyTaskPersisted, true)

		recordMidjourneyUsageFailure(c, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeSwapFace, UserId: 501}, &taskdto.MidjourneyResponse{
			Code:        constant.MjRequestError,
			Description: "upstream failed",
		})

		assert.Zero(t, countUsageFailureLogs(t, db, "req-mj-persisted"))
	})
}

func TestGetUserLogsControllerExcludesUsageFailureRowsEvenWhenExplicitlyFiltered(t *testing.T) {
	db := newSelfUsageControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7"}).Error)
	now := time.Now().Unix()
	base := model.Log{
		UserId:             7,
		ActorUserId:        7,
		CreatedAt:          now,
		UsageSource:        model.LogUsageSourceText,
		ModelName:          "gpt-4o",
		TokenId:            1,
		TokenName:          "k",
		ScopeType:          model.AccountContextTypePersonal,
		ScopeId:            7,
		BillingAccountType: model.AccountContextTypePersonal,
		BillingAccountId:   7,
		CreatorUserId:      7,
		ResponsibleUserId:  7,
	}
	consume := base
	consume.Type = model.LogTypeConsume
	consume.Content = "consume"
	consume.RequestId = "ctrl-consume"
	errorLog := base
	errorLog.Type = model.LogTypeError
	errorLog.Content = "error"
	errorLog.RequestId = "ctrl-error"
	usageFailure := base
	usageFailure.Type = model.LogTypeUsageFailure
	usageFailure.Outcome = model.UsageOutcomeFailed
	usageFailure.Content = "usage-failure"
	usageFailure.RequestId = "ctrl-failure"
	require.NoError(t, db.Create(&[]model.Log{consume, errorLog, usageFailure}).Error)

	run := func(query string) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/log/self"+query, nil)
		c.Set("id", 7)
		GetUserLogs(c)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec.Body.String()
	}

	body := run("")
	assert.Contains(t, body, `"total":2`)
	assert.Contains(t, body, "ctrl-consume")
	assert.Contains(t, body, "ctrl-error")
	assert.NotContains(t, body, "ctrl-failure")

	explicit := run("?type=8")
	assert.Contains(t, explicit, `"total":0`)
	assert.NotContains(t, explicit, "ctrl-failure")
}

func TestMidjourneyUsageFailureModeExcludesReadOnlyLookups(t *testing.T) {
	for _, mode := range []int{
		relayconstant.RelayModeMidjourneyNotify,
		relayconstant.RelayModeMidjourneyTaskFetch,
		relayconstant.RelayModeMidjourneyTaskFetchByCondition,
		relayconstant.RelayModeMidjourneyTaskImageSeed,
	} {
		assert.False(t, midjourneyUsageFailureMode(mode), "read-only Midjourney mode %d must not record usage failures", mode)
	}
	for _, mode := range []int{
		relayconstant.RelayModeMidjourneyImagine,
		relayconstant.RelayModeSwapFace,
		relayconstant.RelayModeMidjourneyAction,
	} {
		assert.True(t, midjourneyUsageFailureMode(mode), "Midjourney submit/action mode %d should record usage failures", mode)
	}
}
