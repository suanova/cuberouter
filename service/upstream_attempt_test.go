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
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpstreamAttemptAutoGroupBudget(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	common.RetryTimes = 1
	createChannelSelectAutoGroupsChannel(t, db, 2101, "vip", "budget-model")
	createChannelSelectAutoGroupsChannel(t, db, 2102, "default", "budget-model")
	model.InitChannelCache()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})
	common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, true)
	first := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: "budget-model"}
	_, selected, err := CacheGetRandomSatisfiedChannel(first)
	require.NoError(t, err)
	require.Equal(t, "vip", selected)
	// The distributor and the relay use separate routing state.
	retry := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: "budget-model"}
	retry.AdvanceRelayRetry(1)
	ch, selected, err := CacheGetRandomSatisfiedChannel(retry)
	require.NoError(t, err)
	require.NotNil(t, ch)
	assert.Equal(t, "default", selected)
	assert.Equal(t, 2102, ch.Id)
}

func TestUpstreamAttemptAuditSQLite(t *testing.T) {
	setupServiceTestDB(t)
	checkUpstreamAttemptAudit(t)
}

func TestUpstreamAttemptAuditExternalDatabase(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	checkUpstreamAttemptAudit(t)
}

func checkUpstreamAttemptAudit(t *testing.T) {
	t.Helper()
	previous := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previous })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	id := common.NewRequestId()
	c.Set(common.RequestIdKey, id)
	t.Cleanup(func() { require.NoError(t, model.LOG_DB.Where("request_id = ?", id).Delete(&model.Log{}).Error) })
	BeginUpstreamAttempt(c, 12)
	MarkUpstreamAttempted(c)
	c.Set(common.UpstreamRequestIdKey, "req-a")
	ConfirmUpstreamRejection(c)
	FailUpstreamAttempt(c, "capacity")
	require.False(t, UpstreamAttemptMayHaveRun(c))

	BeginUpstreamAttempt(c, 45)
	assert.Empty(t, c.GetString(common.UpstreamRequestIdKey))
	MarkUpstreamAttempted(c)
	RecordUpstreamResponse(c, &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": {"req-b"}, "Authorization": {"secret"}}})
	FailUpstreamAttempt(c, "read_response_body_failed")
	require.True(t, UpstreamAttemptMayHaveRun(c))
	other := map[string]any{"admin_info": map[string]any{"existing": true}}
	AttachUpstreamAttempts(c, other)
	model.RecordUsageFailureLog(c, 71, model.RecordConsumeLogParams{ChannelId: 45, Other: other})
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", id).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Zero(t, logs[0].Quota)
	assert.Equal(t, "req-b", logs[0].UpstreamRequestId)
	assert.JSONEq(t, `{"admin_info":{"existing":true,"upstream_attempts":[
        {"attempt":1,"channel_id":12,"upstream_request_id":"req-a","evidence":"rejected_unbilled","cost_source":"no_execution","provider_cost":0,"usage":null,"reason":"capacity"},
        {"attempt":2,"channel_id":45,"upstream_status":200,"upstream_request_id":"req-b","evidence":"unknown","cost_source":"unknown","provider_cost":null,"usage":null,"reason":"read_response_body_failed","needs_review":true}
    ]}}`, logs[0].Other)
	assert.JSONEq(t, "{}", model.StripUserHiddenLogFields(logs[0].Other))
}

func TestUpstreamAttemptCostEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		cost any
		want string
	}{
		{"absent", nil, "null"}, {"reported zero", 0.0, "0"}, {"positive", 0.32, "0.32"},
		{"non-finite", math.Inf(1), "null"}, {"negative", -2.0, "null"}, {"untrusted object", map[string]string{"api_key": "secret"}, "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			BeginUpstreamAttempt(c, 1)
			MarkUpstreamAttempted(c)
			c.Set(common.UpstreamRequestIdKey, "sk-secret")
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
			recordUpstreamUsage(c, &dto.Usage{PromptTokens: 6, CompletionTokens: 2, Cost: tc.cost}, true)
			ConfirmUpstreamRejection(c)
			assert.True(t, UpstreamAttemptMayHaveRun(c))
			other := map[string]any{}
			AttachUpstreamAttempts(c, other)
			data, err := common.Marshal(other)
			require.NoError(t, err)
			assert.Contains(t, string(data), `"provider_cost":`+tc.want)
			assert.Contains(t, string(data), `"evidence":"partial"`)
			assert.Contains(t, string(data), `"needs_review":true`)
			assert.Contains(t, string(data), `"input_tokens":6,"output_tokens":2,"source":"estimated"`)
			assert.NotContains(t, string(data), "secret")
		})
	}
}

func TestUpstreamAttemptCostOnHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"failed"},"usage":{"prompt_tokens":7,"completion_tokens":3,"cost":0.25}}`))
	}))
	defer server.Close()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	BeginUpstreamAttempt(c, 31)
	client := UpstreamHTTPClient{Context: c, Client: server.Client()}
	req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{"usage":{"cost":100}}`))
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NotNil(t, RelayErrorHandler(context.Background(), resp, false))
	ConfirmUpstreamRejection(c)
	assert.True(t, UpstreamAttemptMayHaveRun(c))
	FailUpstreamAttempt(c, "bad_response_status_code")
	other := map[string]any{}
	AttachUpstreamAttempts(c, other)
	assert.JSONEq(t, `{"admin_info":{"upstream_attempts":[{"attempt":1,"channel_id":31,
        "upstream_status":502,"evidence":"unknown","cost_source":"usage.cost","provider_cost":0.25,
        "usage":{"input_tokens":7,"output_tokens":3,"source":"provider"},
        "reason":"bad_response_status_code","needs_review":true}]}}`, common.MapToJsonStr(other))
}

func TestUpstreamHTTPDoesNotReplayOnLostResponse(t *testing.T) {
	for _, tc := range []struct {
		method, key string
		body        io.Reader
	}{
		{http.MethodGet, "", nil},
		{http.MethodHead, "", http.NoBody},
		{http.MethodPost, "Idempotency-Key", nil},
		{http.MethodPost, "X-Idempotency-Key", http.NoBody},
		{http.MethodPost, "Idempotency-Key", strings.NewReader("payload")},
	} {
		t.Run(tc.method+tc.key, func(t *testing.T) {
			var received atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/prime" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				assert.Equal(t, tc.method, r.Method)
				if tc.key != "" {
					assert.Equal(t, "one", r.Header.Get(tc.key))
				}
				_, _ = io.Copy(io.Discard, r.Body)
				if received.Add(1) == 1 {
					// The provider accepted the work, then lost the connection.
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			client := server.Client()
			prime, err := client.Get(server.URL + "/prime")
			require.NoError(t, err)
			require.NoError(t, prime.Body.Close())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			BeginUpstreamAttempt(c, 1)
			req, err := http.NewRequest(tc.method, server.URL, tc.body)
			require.NoError(t, err)
			if tc.key != "" {
				req.Header.Set(tc.key, "one")
			}
			resp, err := (UpstreamHTTPClient{Context: c, Client: client}).Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			assert.Error(t, err)
			assert.EqualValues(t, 1, received.Load())
			assert.True(t, UpstreamAttemptMayHaveRun(c))
		})
	}
}

func TestUpstreamHTTPBodylessRequestPreservesShardedClient(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	var proxyLookups atomic.Int32
	client := newHTTPClientFromTransportFactory(HTTPTransportPolicy{Protocol: dto.HTTPProtocolAuto, Shards: 2}, func() *http.Transport {
		base := server.Client().Transport.(*http.Transport).Clone()
		base.Proxy = func(*http.Request) (*url.URL, error) {
			proxyLookups.Add(1)
			return nil, nil
		}
		return base
	})
	defer client.CloseIdleConnections()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	BeginUpstreamAttempt(c, 1)
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := (UpstreamHTTPClient{Context: c, Client: client}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, 1, resp.ProtoMajor)
	assert.True(t, resp.Close)
	assert.EqualValues(t, 1, proxyLookups.Load())

	// The same cached client must still negotiate HTTP/2 on both shards.
	for range 2 {
		resp, err = client.Get(server.URL)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, 2, resp.ProtoMajor)
	}
}

func TestUpstreamHTTPRetryEvidence(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	BeginUpstreamAttempt(c, 1)
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused")}
	}}
	defer transport.CloseIdleConnections()
	client := UpstreamHTTPClient{Context: c, Client: &http.Client{Transport: transport}}
	req, err := http.NewRequest(http.MethodPost, "http://upstream.test", strings.NewReader("{}"))
	require.NoError(t, err)
	_, err = client.Do(req)
	require.Error(t, err)
	assert.False(t, UpstreamAttemptMayHaveRun(c))

	BeginUpstreamAttempt(c, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/another")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	req, err = http.NewRequest(http.MethodPost, server.URL, strings.NewReader("{}"))
	require.NoError(t, err)
	client.Client = server.Client()
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
	assert.True(t, UpstreamAttemptMayHaveRun(c))
	MarkUpstreamNotSent(c)
	assert.True(t, UpstreamAttemptMayHaveRun(c), "a later local error cannot erase an earlier dispatch")
}
