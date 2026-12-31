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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/astraflow"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayRetryRequiresNonExecution(t *testing.T) {
	err := types.NewOpenAIError(errors.New("failed"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	channelErr := types.NewError(errors.New("bad key"), types.ErrorCodeChannelInvalidKey)
	taskErr := &taskdto.TaskError{StatusCode: http.StatusBadGateway, LocalError: true}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	assert.False(t, shouldRetry(c, err, 2), "missing SDK evidence")
	service.BeginUpstreamAttempt(c, 21)
	service.MarkUpstreamAttempted(c)
	assert.False(t, shouldRetry(c, err, 2), "429 is inconclusive")
	assert.False(t, shouldRetry(c, channelErr, 2), "channel errors cannot bypass the cost gate")
	assert.False(t, shouldRetryTaskRelay(c, 21, taskErr, 2), "local parse failures can follow execution")
	service.ConfirmUpstreamRejection(c)
	assert.True(t, shouldRetry(c, err, 1))
	assert.False(t, shouldRetry(c, channelErr, 0))
	assert.False(t, shouldRetry(c, types.NewError(errors.New("no retry"), types.ErrorCodeChannelInvalidKey, types.ErrOptionWithSkipRetry()), 1))
	_, writeErr := io.WriteString(c.Writer, "data: partial\n\n")
	require.NoError(t, writeErr)
	assert.False(t, shouldRetry(c, err, 2))
	assert.False(t, shouldRetryTaskRelay(c, 21, taskErr, 2))
}

func TestRelayRetryRecordsCostOnProviderRejection(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	constant.ErrorLogEnabled = true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "provider-limit")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"limited"},"usage":{"prompt_tokens":9,"completion_tokens":4,"cost":0.25}}`)
	}))
	defer server.Close()
	c := newRelayUsageFailureContext("provider-limit-log")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	common.SetContextKey(c, constant.ContextKeyIsStream, false)
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: c.GetString("original_model")}, nil)
	require.NoError(t, err)
	service.BeginUpstreamAttempt(c, 30)
	relayErr := relayHandler(c, info)
	require.NotNil(t, relayErr)
	require.Equal(t, http.StatusTooManyRequests, relayErr.StatusCode)
	service.FailUpstreamAttempt(c, string(relayErr.GetErrorCode()))
	processChannelError(c, *types.NewChannelError(30, constant.ChannelTypeOpenAI, "test", false, "", false), relayErr, info)
	assert.False(t, shouldRetry(c, relayErr, 2))
	var log model.Log
	require.NoError(t, db.Where("request_id = ? AND type = ?", "provider-limit-log", model.LogTypeError).First(&log).Error)
	assert.Contains(t, log.Other, `"upstream_request_id":"provider-limit"`)
	assert.Contains(t, log.Other, `"provider_cost":0.25`)
	assert.Contains(t, log.Other, `"input_tokens":9,"output_tokens":4`)
	assert.Contains(t, log.Other, `"needs_review":true`)
}

func TestTaskRetryDoesNotReplayAcceptedMalformedResponse(t *testing.T) {
	db, events := setupTaskUsageFailureRun(t, true)
	previousLog, previousError := common.LogConsumeEnabled, constant.ErrorLogEnabled
	common.LogConsumeEnabled, constant.ErrorLogEnabled = true, false
	t.Cleanup(func() { common.LogConsumeEnabled, constant.ErrorLogEnabled = previousLog, previousError })
	common.RetryTimes = 2
	var submits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		submits.Add(1)
		w.Header().Set("X-Request-Id", "provider-accepted")
		_, _ = io.WriteString(w, `{"output":`)
	}))
	defer server.Close()
	c := taskSubmissionTestContext()
	c.Set(common.RequestIdKey, "accepted-once")
	c.Set("channel_id", 1)
	billing := &taskSubmissionTestBilling{events: events}
	info := taskSubmissionRelayInfo(billing)
	info.ChannelBaseUrl = server.URL
	adapter := &astraflow.TaskAdaptor{}
	adapter.Init(info)
	outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, ri *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
		resp, err := adapter.DoRequest(c, ri, strings.NewReader("{}"))
		require.NoError(t, err)
		defer resp.Body.Close()
		_, parseErr := adapter.ParseResponse(c, resp, ri)
		return nil, parseErr
	})
	require.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "unmarshal_response_body_failed", taskErr.Code)
	assert.EqualValues(t, 1, submits.Load())
	assert.Equal(t, 1, billing.refunds)
	var logs []model.Log
	require.NoError(t, db.Where("request_id = ?", "accepted-once").Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, model.LogTypeUsageFailure, logs[0].Type)
	assert.Equal(t, "provider-accepted", logs[0].UpstreamRequestId)
	assert.Contains(t, logs[0].Other, `"provider_cost":null`)
	assert.Contains(t, logs[0].Other, `"needs_review":true`)
	assert.Contains(t, logs[0].Other, `"upstream_status":200`)
}

func TestTaskRetrySharesOneSettlementAfterSafeFailover(t *testing.T) {
	db, events := setupTaskUsageFailureRun(t, true)
	previous := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previous })
	common.RetryTimes = 1
	c := taskSubmissionTestContext()
	c.Set(common.RequestIdKey, "safe-failover")
	billing := &taskSubmissionTestBilling{events: events}
	info := taskSubmissionRelayInfo(billing)
	count := 0
	outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
		count++
		if count == 1 {
			// A port outside the TCP range fails at dial without a network
			// round trip. Exercise the actual adapter and HTTP evidence.
			info.ChannelBaseUrl = "http://127.0.0.1:65536"
			adapter := &astraflow.TaskAdaptor{}
			adapter.Init(info)
			_, err := adapter.DoRequest(c, info, strings.NewReader("{}"))
			require.Error(t, err)
			return nil, service.TaskErrorWrapper(err, "do_request_failed", http.StatusInternalServerError)
		}
		service.MarkUpstreamAttempted(c)
		return &relay.TaskSubmitResult{UpstreamTaskID: "private", Platform: constant.TaskPlatform("plugin")}, nil
	})
	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	assert.Equal(t, 2, count)
	assert.Zero(t, billing.refunds)
	assert.Equal(t, 1, strings.Count(strings.Join(*events, ","), "settle"))
	var logs []model.Log
	require.NoError(t, db.Where("request_id = ? AND type = ?", "safe-failover", model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Other, `"evidence":"not_sent"`)
	assert.Contains(t, logs[0].Other, `"evidence":"accepted"`)
	assert.Contains(t, logs[0].Other, `"attempt":2`)
}
