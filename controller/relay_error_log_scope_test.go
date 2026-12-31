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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupErrorLogScopeTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/error-log-scope.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)

	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldRedisEnabled := common.RedisEnabled
	oldErrorLogEnabled := constant.ErrorLogEnabled
	common.RedisEnabled = false
	constant.ErrorLogEnabled = true
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.RedisEnabled = oldRedisEnabled
		constant.ErrorLogEnabled = oldErrorLogEnabled
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Organization{}, &model.Log{}))
}

// TestProcessChannelErrorRecordsRelayScopeOnErrorLog 锁定失败日志的作用域归属：
// 组织 Key 的失败日志必须带上 RelayInfo 上的组织计费字段。漏掉这一步时
// NormalizeRecordConsumeLogParams 会把空作用域默认成个人，组织的失败请求在
// 组织日志里就看不到了。
func TestProcessChannelErrorRecordsRelayScopeOnErrorLog(t *testing.T) {
	setupErrorLogScopeTestDB(t)

	tests := []struct {
		name      string
		relayInfo *relaycommon.RelayInfo
		assertLog func(t *testing.T, log model.Log)
	}{
		{
			name: "organization token keeps organization scope",
			relayInfo: &relaycommon.RelayInfo{
				UserId:                        42,
				TokenId:                       442,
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
			},
			assertLog: func(t *testing.T, log model.Log) {
				require.Equal(t, model.LogTypeError, log.Type)
				require.Zero(t, log.Quota)
				require.Equal(t, model.AccountContextTypeOrganization, log.ScopeType)
				require.Equal(t, 2, log.ScopeId)
				require.Equal(t, model.AccountContextTypeOrganization, log.BillingAccountType)
				require.Equal(t, 2, log.BillingAccountId)
				require.Equal(t, 2, log.OrganizationId)
				require.Equal(t, 42, log.ActorUserId)
				require.Equal(t, 10199, log.CreatorUserId)
				require.Equal(t, 10199, log.ResponsibleUserId)
				require.Equal(t, 77, log.OrganizationBillingSessionId)
				require.Equal(t, "billing-session-key", log.OrganizationBillingSessionKey)
			},
		},
		{
			name:      "missing relay info falls back to personal",
			relayInfo: nil,
			assertLog: func(t *testing.T, log model.Log) {
				require.Equal(t, model.AccountContextTypePersonal, log.ScopeType)
				require.Equal(t, 42, log.ScopeId)
				require.Equal(t, model.AccountContextTypePersonal, log.BillingAccountType)
				require.Equal(t, 42, log.BillingAccountId)
				require.Zero(t, log.OrganizationId)
			},
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requestId := fmt.Sprintf("req-error-log-scope-%d", i)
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
			c.Set("channel_type", 1)
			c.Set(common.RequestIdKey, requestId)
			common.SetContextKey(c, constant.ContextKeyIsStream, true)
			common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())

			channelError := types.NewChannelError(30, 1, "baidu-gpt", false, "", false)
			apiErr := types.NewOpenAIError(
				errors.New("context canceled"),
				types.ErrorCodeStreamClientClosed,
				499,
				types.ErrOptionWithSkipRetry(),
			)

			processChannelError(c, *channelError, apiErr, tt.relayInfo)

			var log model.Log
			require.NoError(t, model.LOG_DB.Where("request_id = ?", requestId).First(&log).Error)
			tt.assertLog(t, log)
		})
	}
}

func TestProcessChannelErrorRecordsAttributionFields(t *testing.T) {
	setupErrorLogScopeTestDB(t)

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
	c.Set("channel_type", 1)
	c.Set(common.RequestIdKey, "req-error-attribution")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())

	apiErr := types.NewError(errors.New("dial tcp: lookup api.example.com: i/o timeout"), types.ErrorCodeDoRequestFailed,
		types.ErrOptionWithTransportCause("dns"))
	channelError := types.NewChannelError(30, 1, "baidu-gpt", false, "", false)
	processChannelError(c, *channelError, apiErr, nil)

	var log model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-error-attribution").First(&log).Error)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	require.Equal(t, "gateway", other["error_source"])
	require.Equal(t, "transport", other["error_category"])
	require.Equal(t, "dns", other["failure_cause"])
}

func TestProcessChannelErrorRecordsStructuredErrorDetail(t *testing.T) {
	setupErrorLogScopeTestDB(t)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("id", 42)
	c.Set("username", "frank")
	c.Set("token_name", "POC")
	c.Set("original_model", "gpt-4o")
	c.Set("token_id", 442)
	c.Set("group", "default")
	c.Set("channel_id", 30)
	c.Set("channel_name", "baidu-gpt")
	c.Set("channel_type", 1)
	c.Set(common.RequestIdKey, "req-error-detail")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())

	apiErr := types.WithOpenAIError(types.OpenAIError{
		Message: "Invalid 'temperature': decimal above maximum value",
		Type:    "invalid_request_error",
		Param:   "temperature",
		Code:    "decimal_above_max_value",
	}, http.StatusBadRequest)
	apiErr.Diagnostics = &types.UpstreamErrorDiagnostics{
		StatusCode:  http.StatusBadRequest,
		BodyPreview: `{"error":{"message":"Invalid 'temperature'","param":"temperature"}}`,
	}
	channelError := types.NewChannelError(30, 1, "baidu-gpt", false, "", false)
	processChannelError(c, *channelError, apiErr, nil)

	var log model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-error-detail").First(&log).Error)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	detail, ok := other["error_detail"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "invalid_request_error", detail["type"])
	require.Equal(t, "decimal_above_max_value", detail["code"])
	require.Equal(t, "temperature", detail["param"])
	require.Equal(t, "Invalid 'temperature': decimal above maximum value", detail["message"])
	upstream, ok := other["upstream_error"].(map[string]interface{})
	require.True(t, ok)
	require.Contains(t, upstream["body_preview"], "Invalid 'temperature'")
}

func TestProcessChannelErrorRecordsErrorDetailForClaudeError(t *testing.T) {
	setupErrorLogScopeTestDB(t)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set("id", 42)
	c.Set("username", "frank")
	c.Set("token_name", "POC")
	c.Set("original_model", "claude-sonnet-5")
	c.Set("token_id", 442)
	c.Set("group", "default")
	c.Set("channel_id", 30)
	c.Set("channel_name", "jd-claude")
	c.Set("channel_type", 14)
	c.Set(common.RequestIdKey, "req-error-claude-detail")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())

	apiErr := types.WithClaudeError(types.ClaudeError{
		Type:    "invalid_request_error",
		Message: "max_tokens: must be greater than 0",
	}, http.StatusBadRequest)
	channelError := types.NewChannelError(30, 14, "jd-claude", false, "", false)
	processChannelError(c, *channelError, apiErr, nil)

	var log model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-error-claude-detail").First(&log).Error)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	detail, ok := other["error_detail"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "invalid_request_error", detail["type"])
	require.Equal(t, "max_tokens: must be greater than 0", detail["message"])
	require.NotContains(t, detail, "param")
}

func TestAppendErrorDetailMasksAndTruncatesLongMessage(t *testing.T) {
	other := map[string]interface{}{}
	longMessage := strings.Repeat("x", common.LocalLogContentLimit+32)
	appendErrorDetail(other, &types.NewAPIError{
		RelayError: types.OpenAIError{
			Message: longMessage,
			Type:    "invalid_request_error",
		},
	})

	detail, ok := other["error_detail"].(map[string]string)
	require.True(t, ok)
	require.Contains(t, detail["message"], "[truncated")
	require.NotEqual(t, longMessage, detail["message"])
}

func TestAppendErrorDetailBoundsMessageWhenDebugEnabled(t *testing.T) {
	oldDebug := common.DebugEnabled
	common.DebugEnabled = true
	t.Cleanup(func() { common.DebugEnabled = oldDebug })

	longMessage := strings.Repeat("x", common.LocalLogContentLimit+32)
	other := map[string]interface{}{}
	appendErrorDetail(other, &types.NewAPIError{
		RelayError: types.OpenAIError{
			Message: longMessage,
		},
	})

	detail, ok := other["error_detail"].(map[string]string)
	require.True(t, ok)
	assert.Contains(t, detail["message"], "[truncated")
	assert.NotEqual(t, longMessage, detail["message"])
}

func TestAppendErrorDetailTruncatesOnRuneBoundary(t *testing.T) {
	message := strings.Repeat("a", common.LocalLogContentLimit-1) + "温度"
	param := strings.Repeat("a", maxErrorDetailFieldLength-1) + "温度"
	other := map[string]interface{}{}
	appendErrorDetail(other, &types.NewAPIError{
		RelayError: types.OpenAIError{
			Message: message,
			Param:   param,
		},
	})

	detail, ok := other["error_detail"].(map[string]string)
	require.True(t, ok)
	assert.True(t, utf8.ValidString(detail["message"]))
	assert.True(t, utf8.ValidString(detail["param"]))
	assert.LessOrEqual(t, len(detail["param"]), maxErrorDetailFieldLength)
	assert.Contains(t, detail["message"], "[truncated")
}

func TestAppendErrorDetailMasksStructuredFields(t *testing.T) {
	other := map[string]interface{}{}
	appendErrorDetail(other, &types.NewAPIError{
		RelayError: types.OpenAIError{
			Message: "upstream https://internal.example.com/v1 rejected",
			Type:    "invalid_request_error",
			Code:    "http://10.0.0.1/debug",
			Param:   "response.format https://internal.example.com/secret",
		},
	})

	detail, ok := other["error_detail"].(map[string]string)
	require.True(t, ok)
	assert.NotContains(t, detail["message"], "internal.example.com")
	assert.NotContains(t, detail["code"], "10.0.0.1")
	assert.Contains(t, detail["param"], "response.format")
	assert.NotContains(t, detail["param"], "internal.example.com")
}

func TestAppendErrorDetailMasksMalformedURLAndIPv6(t *testing.T) {
	malformedURL := "https://internal.example.com/%zz/secret?token=abc"
	other := map[string]interface{}{}
	appendErrorDetail(other, &types.NewAPIError{
		RelayError: types.OpenAIError{
			Message: "bad addr 2001:db8::1 ip:2001:db8::1 url " + malformedURL,
			Code:    malformedURL,
			Param:   "host:2001:db8::1",
		},
	})

	detail, ok := other["error_detail"].(map[string]string)
	require.True(t, ok)
	assert.NotContains(t, detail["message"], "token=abc")
	assert.NotContains(t, detail["message"], "2001:db8::1")
	assert.Equal(t, "***", detail["code"])
	assert.NotContains(t, detail["param"], "2001:db8::1")
}
