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
package claude

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupClaudeStreamSettleDB(t *testing.T) {
	t.Helper()

	originalDB := model.DB
	originalLogDB := model.LOG_DB
	originalMainType := common.MainDatabaseType()
	originalLogType := common.LogDatabaseType()
	originalRedisEnabled := common.RedisEnabled
	originalSQLitePath := common.SQLitePath
	originalMasterNode := common.IsMasterNode
	originalBatchUpdate := common.BatchUpdateEnabled
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")

	common.IsMasterNode = false
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.SQLitePath = fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=busy_timeout(30000)", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))

	require.NoError(t, model.InitDB())
	model.LOG_DB = model.DB
	service.InitTokenEncoders()
	require.NoError(t, model.DB.AutoMigrate(
		&model.User{}, &model.Token{}, &model.Channel{}, &model.Log{}, &model.QuotaData{}, &model.PerfMetric{},
	))

	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		if model.DB != nil {
			if sqlDB, err := model.DB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
		model.DB, model.LOG_DB = originalDB, originalLogDB
		common.SetDatabaseTypes(originalMainType, originalLogType)
		common.RedisEnabled = originalRedisEnabled
		common.SQLitePath = originalSQLitePath
		common.IsMasterNode = originalMasterNode
		common.BatchUpdateEnabled = originalBatchUpdate
		if hadSQLDSN {
			_ = os.Setenv("SQL_DSN", originalSQLDSN)
		} else {
			_ = os.Unsetenv("SQL_DSN")
		}
	})
}

type claudeFailOnWriteWriter struct {
	gin.ResponseWriter
	failOn string
	err    error
}

func (w *claudeFailOnWriteWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.failOn) {
		return 0, w.err
	}
	return w.ResponseWriter.Write(p)
}

func (w *claudeFailOnWriteWriter) WriteString(s string) (int, error) {
	if strings.Contains(s, w.failOn) {
		return 0, w.err
	}
	return io.WriteString(w.ResponseWriter, s)
}

func TestClaudeResponsesStreamHandlerWriteFailureSettlesUsageAndRecordsClientCancel(t *testing.T) {
	setupClaudeStreamSettleDB(t)

	user := model.User{
		Username:    "claude_settle_" + common.GetUUID()[:8],
		Password:    "password",
		DisplayName: "settle",
		Status:      common.UserStatusEnabled,
		Quota:       1_000_000,
		AffCode:     common.GetUUID()[:8],
	}
	require.NoError(t, model.DB.Create(&user).Error)

	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-test","usage":{"input_tokens":10,"output_tokens":1}}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, t.Name())
	c.Writer = &claudeFailOnWriteWriter{ResponseWriter: c.Writer, failOn: "response.completed", err: errors.New("client write failed")}

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-test"},
		IsStream:    true,
		RelayFormat: types.RelayFormatOpenAIResponses,
		DisablePing: true,
		StartTime:   time.Now(),
	}
	info.UserId = user.Id
	info.ChannelId = 1
	info.FirstResponseTime = info.StartTime
	info.SetEstimatePromptTokens(100)
	info.PriceData = hosttypes.PriceData{
		ModelRatio:      1,
		CompletionRatio: 1,
		GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
	}

	usage, err := ClaudeResponsesStreamHandler(c, resp, info)

	require.NotNil(t, err)
	assert.Equal(t, types.ErrorCodeStreamClientClosed, err.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(err), "partial settlement must not be retried")
	assert.Zero(t, err.GetUpstreamStatus())
	assert.Nil(t, usage)
	assert.True(t, info.AbnormalStreamSettled)

	var entry model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id desc").First(&entry).Error)
	assert.Equal(t, 10, entry.PromptTokens)
	assert.Greater(t, entry.CompletionTokens, 0)
	assert.Greater(t, entry.Quota, 0)
	assert.Contains(t, entry.Other, "partial_settled")
}
