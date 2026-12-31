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
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	awsrelay "github.com/QuantumNous/new-api/relay/channel/aws"
	"github.com/QuantumNous/new-api/relay/channel/dify"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/QuantumNous/new-api/relay/channel/replicate"
	"github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

type rateTestRouter struct {
	*gin.Engine
	clock *miniredis.Miniredis
}

func rateLimitRouter(t *testing.T, policy string, handler gin.HandlerFunc) *rateTestRouter {
	t.Helper()
	model.WaitForQuotaCacheWorkers()
	options, redisEnabled, count, legacy := common.OptionMap, common.RedisEnabled, constant.CountToken, setting.ModelRequestRateLimitEnabled
	previousClient, timeout := common.RDB, constant.StreamingTimeout
	srv := miniredis.RunT(t)
	srv.SetTime(time.Unix(359, 0))
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() {
		model.WaitForQuotaCacheWorkers()
		client.Close()
		common.RDB, constant.StreamingTimeout = previousClient, timeout
		common.OptionMap, common.RedisEnabled, constant.CountToken, setting.ModelRequestRateLimitEnabled = options, redisEnabled, count, legacy
	})
	common.RDB, common.RedisEnabled = client, true
	constant.StreamingTimeout = 60
	constant.CountToken = false
	setting.ModelRequestRateLimitEnabled = true
	common.OptionMap = map[string]string{service.RateLimitOption: policy}
	r := gin.New()
	r.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Set("id", 7)
		if c.GetHeader("X-Organization") != "" {
			c.Set("id", 82)
		}
		common.SetContextKey(c, constant.ContextKeyActorUserId, 7)
		common.SetContextKey(c, constant.ContextKeyTokenGroup, c.GetHeader("X-Group"))
	}, middleware.RelayCapacity(), middleware.ModelRequestRateLimit(), func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
	}, handler)
	return &rateTestRouter{r, srv}
}

func limitRequest(r http.Handler, scenario string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"public","messages":[{"role":"user","content":"sample input"}],"max_tokens":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scenario", scenario)
	if scenario == "organization" {
		req.Header.Set("X-Organization", "1")
		req.Header.Set("X-Group", "vip")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestRelayRejectsBeforeBillingEvenWhenInputEstimationDisabled(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":100,"rules":[{"id":901,"model":"public","user_id":7,"metric":"tokens","window_seconds":60,"limit":2,"enabled":true}]}`, func(c *gin.Context) {
		Relay(c, types.RelayFormatOpenAI)
	})
	res := limitRequest(r, "organization")
	require.Equal(t, 429, res.Code, res.Body.String())
	assert.Contains(t, res.Body.String(), "user_model/TPM #901")
	assert.NotEmpty(t, res.Header().Get("Retry-After"))
}

func TestRateLimitHTTPFailureAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		charged    int
	}{
		{"reported", `{"error":{"message":"failure"},"usage":{"prompt_tokens":20,"completion_tokens":3}}`, 23},
		{"explicit zero", `{"error":{"message":"failure"},"usage":{"input_tokens":0,"output_tokens":0}}`, 0},
		{"partial", `{"error":{"message":"failure"},"usage":{"input_tokens":20}}`, 60},
		{"estimated", `{"error":{"message":"failure"}}`, 60},
		{"invalid", `{"usage":{"input_tokens":23,"output_tokens":-1}}`, 60},
		{"overage", `{"usage":{"total_tokens":75}}`, 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer upstream.Close()
			r := rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[{"id":1,"user_id":7,"metric":"requests","window_seconds":86400,"limit":2,"enabled":true},{"id":2,"model":"public","metric":"tokens","window_seconds":86400,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
				limits := middleware.RequestLimits(c, "public")
				scenario := c.GetHeader("X-Scenario")
				if scenario == "fill" || scenario == "excess" {
					size := 100 - tc.charged
					if scenario == "excess" {
						size = 1
					}
					if limits.Admit(c, nil, 0, size) {
						service.MarkRateLimitSent(c)
					}
					return
				}
				if !limits.Admit(c, nil, 20, 0) {
					return
				}
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				if scenario == "cancel" {
					cancel()
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstream.URL, nil)
				require.NoError(t, err)
				service.MarkUpstreamAttempted(c)
				resp, err := upstream.Client().Do(service.TraceRateLimitSend(c, req))
				if scenario == "cancel" {
					require.ErrorIs(t, err, context.Canceled)
					c.Status(http.StatusRequestTimeout)
					return
				}
				require.NoError(t, err)
				service.RelayErrorHandler(ctx, resp, false)
				if tc.name == "estimated" {
					common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
					service.ObserveRateUsage(c, &dto.Usage{PromptTokens: 2, CompletionTokens: 1}, true)
				}
				c.Status(resp.StatusCode)
			})
			require.Equal(t, 408, limitRequest(r, "cancel").Code)
			require.Equal(t, 502, limitRequest(r, "send").Code)
			require.Equal(t, 200, limitRequest(r, "fill").Code)
			blocked := limitRequest(r, "excess")
			require.Equal(t, 429, blocked.Code)
			assert.Contains(t, blocked.Body.String(), "user/RPM #1")
			assert.Contains(t, blocked.Body.String(), "model/TPM #2")
		})
	}
}

func TestRateLimitHTTPPolicyLookupAndRedisUnavailable(t *testing.T) {
	const raw = `{"mode":"rules","rules":[{"id":1,"model":"public","metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`
	r := rateLimitRouter(t, raw, func(c *gin.Context) {
		middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0)
	})
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	previous, logs := model.DB, model.LOG_DB
	t.Cleanup(func() {
		model.WaitForQuotaCacheWorkers()
		model.DB, model.LOG_DB = previous, logs
		conn.Close()
	})
	model.DB, model.LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Log{}, &model.User{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "policy-admin", AuthVersion: 1}).Error)
	common.OptionMap = map[string]string{}
	fresh := httptest.NewRecorder()
	initial, _ := gin.CreateTestContext(fresh)
	initial.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(initial)
	require.True(t, gjson.Get(fresh.Body.String(), "supports_model_rate_limit_policy").Bool())
	assert.False(t, gjson.Get(fresh.Body.String(), `data.#(key=="ModelRateLimitPolicy")`).Exists())
	body, err := common.Marshal(OptionUpdateRequest{Key: service.RateLimitOption, Value: raw})
	require.NoError(t, err)
	saved := httptest.NewRecorder()
	admin, _ := gin.CreateTestContext(saved)
	admin.Set("id", 1)
	admin.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(string(body)))
	UpdateOption(admin)
	model.WaitForQuotaCacheWorkers()
	require.Equal(t, http.StatusOK, saved.Code)
	require.Contains(t, saved.Body.String(), `"success":true`)
	delete(common.OptionMap, service.RateLimitOption)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var result struct{ Data []model.Option }
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
	assert.Contains(t, result.Data, model.Option{Key: service.RateLimitOption, Value: raw})
	// A stale local snapshot must not opt a node out of shared accounting.
	r.clock.SetError("ERR unavailable")
	assert.Equal(t, 503, limitRequest(r, "stale").Code)
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
	assert.Contains(t, result.Data, model.Option{Key: service.RateLimitOption, Value: "null"})
	r.clock.SetError("")
	assert.Equal(t, 200, limitRequest(r, "recovered").Code)
	common.RDB = nil
	common.OptionMap[service.RateLimitOption] = raw
	assert.Equal(t, 503, limitRequest(r, "matched").Code)
	common.OptionMap[service.RateLimitOption] = `{"mode":"rules","rules":[]}`
	assert.Equal(t, 503, limitRequest(r, "unknown").Code)
	common.RedisEnabled = false
	assert.Equal(t, 200, limitRequest(r, "standalone").Code)
}

func TestRateLimitSharesActorAcrossGroupsAndReleasesUnsentFailures(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","rules":[{"id":902,"user_id":7,"metric":"requests","window_seconds":86400,"limit":1,"enabled":true}]}`, func(c *gin.Context) {
		if !middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0) {
			return
		}
		service.MarkUpstreamAttempted(c)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))
		if c.GetHeader("X-Scenario") == "sent" {
			service.RateLease(c).Sent()
		}
		c.Status(http.StatusBadGateway)
	})
	assert.Equal(t, 502, limitRequest(r, "unsent").Code)
	assert.Equal(t, 502, limitRequest(r, "sent").Code)
	blocked := limitRequest(r, "organization")
	require.Equal(t, 429, blocked.Code)
	assert.Contains(t, blocked.Body.String(), "user/RPM #902")
	common.OptionMap[service.RateLimitOption] = `{"mode":"legacy","rules":[]}`
	setting.ModelRequestRateLimitEnabled = false
	assert.Equal(t, 502, limitRequest(r, "organization").Code)
}

func TestRateLimitHTTPLegacyFallbackKeepsSeparateGroupCounters(t *testing.T) {
	groups, duration := setting.ModelRequestRateLimitGroup, setting.ModelRequestRateLimitDurationMinutes
	t.Cleanup(func() {
		setting.ModelRequestRateLimitGroup, setting.ModelRequestRateLimitDurationMinutes = groups, duration
	})
	setting.ModelRequestRateLimitDurationMinutes = 1
	setting.ModelRequestRateLimitGroup = map[string][2]int{"vip": {0, 1}}
	const rules = `{"mode":"rules","rules":[{"id":8,"user_id":7,"metric":"requests","window_seconds":60,"limit":2,"enabled":true}]}`
	const legacy = `{"mode":"legacy","rules":[]}`
	r := rateLimitRouter(t, rules, func(c *gin.Context) {
		if middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0) {
			service.MarkRateLimitSent(c)
			c.Status(http.StatusOK)
		}
	})
	require.Equal(t, 200, limitRequest(r, "organization").Code)
	common.OptionMap[service.RateLimitOption] = legacy
	require.Equal(t, 200, limitRequest(r, "organization").Code, "rule mode did not consume the group slot")
	require.Equal(t, 429, limitRequest(r, "organization").Code)
	common.OptionMap[service.RateLimitOption] = rules
	require.Equal(t, 200, limitRequest(r, "organization").Code, "legacy mode did not consume the user slot")
	require.Equal(t, 429, limitRequest(r, "personal").Code)
	common.OptionMap[service.RateLimitOption] = legacy
	assert.Equal(t, 429, limitRequest(r, "organization").Code, "the prior group window is still active")
}

func TestStreamCumulativeUsageAndFinalCorrection(t *testing.T) {
	var r *rateTestRouter
	r = rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[
		{"id":903,"model":"public","metric":"tokens","window_seconds":300,"limit":100,"enabled":true},
		{"id":904,"user_id":7,"metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
		limits := middleware.RequestLimits(c, "public")
		switch c.GetHeader("X-Scenario") {
		case "stream":
			if !limits.Admit(c, nil, 20, 0) {
				return
			}
			service.MarkRateLimitSent(c)
			resp := &http.Response{Body: io.NopCloser(strings.NewReader("data: {\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":41}}\n\ndata: {\ndata: \"usage\":{\ndata: \"prompt_tokens\":20,\"completion_tokens\":45}}\n\ndata: [DONE]\n"))}
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, DisablePing: true}
			helper.StreamScannerHandler(c, resp, info, func(_ string, _ *helper.StreamResult) {})
			probe, _ := gin.CreateTestContext(httptest.NewRecorder())
			probe.Request = httptest.NewRequest("POST", "/", nil)
			assert.False(t, limits.Admit(probe, nil, 0, 36), "in-flight usage must already occupy 65")
			r.clock.SetTime(time.Unix(361, 0))
			service.ObserveStreamRateUsage(c, `{"usage":{"prompt_tokens":20,"completion_tokens":55}}`)
			service.ObserveRateUsage(c, &dto.Usage{PromptTokens: 20, CompletionTokens: 12, TotalTokens: 32}, true)
		case "other":
			if middleware.RequestLimits(c, "other").Admit(c, nil, 0, 32) {
				service.MarkRateLimitSent(c)
			}
		case "exact":
			if limits.Admit(c, nil, 0, 68) {
				service.MarkRateLimitSent(c)
			}
		default:
			limits.Admit(c, nil, 0, 1)
		}
	})
	require.Equal(t, 200, limitRequest(r, "stream").Code)
	assert.Equal(t, 200, limitRequest(r, "exact").Code)
	overflow := limitRequest(r, "overflow")
	require.Equal(t, 429, overflow.Code)
	assert.Contains(t, overflow.Body.String(), "model/TPM #903")
	assert.NotContains(t, overflow.Body.String(), "user/TPM #904")
	assert.Equal(t, 200, limitRequest(r, "other").Code)
	both := limitRequest(r, "overflow")
	assert.Contains(t, both.Body.String(), "user/TPM #904")
	assert.Equal(t, "239", both.Header().Get("Retry-After"))
}

func TestRateLimitHTTPNativeTaskPolicy(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":10,"rules":[{"id":41,"model":"public","metric":"tokens","window_seconds":60,"limit":50,"enabled":true}]}`
	wrapped := rateLimitRouter(t, policy, RelayTask)
	require.Equal(t, http.StatusBadRequest, limitRequest(wrapped, "").Code)
	direct := gin.New()
	for _, path := range []string{"/v1/video/generations", "/v1/tasks/:key"} {
		direct.POST(path, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
		}, RelayTask)
	}
	for _, path := range []string{"/v1/video/generations", "/v1/tasks/plugin"} {
		rec := httptest.NewRecorder()
		direct.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "output limit")
	}
	direct.POST("/mj/submit/imagine", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
	}, RelayMidjourney)
	rec := httptest.NewRecorder()
	direct.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mj/submit/imagine", nil))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "output limit")
}

func TestRateLimitHTTPProviderTaskLookup(t *testing.T) {
	service.InitHttpClient()
	plugin, err := pluginruntime.NewRegistry().Register(`
export const meta = {apiVersion:1,key:"query-rpm",name:"Query RPM",version:"1.0.0",author:{name:"Test"},models:["public"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}}
export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/tasks/"+ctx.taskId,method:"GET"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
`, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := jsplugin.New(plugin)
	received := make(chan string, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.URL.Path
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	r := rateLimitRouter(t, `{"mode":"rules","rules":[{"id":42,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`, func(c *gin.Context) {
		if !middleware.RequestLimits(c, "public").AdmitCountOnly(c) {
			return
		}
		if c.GetHeader("X-Scenario") == "local" {
			return
		}
		task := &model.Task{PrivateData: model.TaskPrivateData{UpstreamTaskID: "job"}}
		resp, err := adaptor.FetchTaskForRequest(c, upstream.URL, "test", task, "")
		require.NoError(t, err)
		defer resp.Body.Close()
		c.Status(resp.StatusCode)
	})
	require.Equal(t, 200, limitRequest(r, "local").Code)
	require.Equal(t, 502, limitRequest(r, "live").Code)
	assert.Equal(t, 429, limitRequest(r, "live").Code)
	require.Len(t, received, 1)
	assert.Equal(t, "/tasks/job", <-received)
}

func TestRateLimitHTTPTaskFetchUsesOwnedPublicModel(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		require.NoError(t, conn.Close())
	})
	for _, item := range []struct {
		id, name string
		owner    int
	}{{"job", "public", 7}, {"other", "different", 7}, {"foreign", "public", 8}} {
		task := model.Task{TaskID: item.id, UserId: item.owner, ChannelId: 99,
			ScopeType: model.AccountContextTypePersonal, ScopeId: item.owner,
			BillingAccountType: model.AccountContextTypePersonal, BillingAccountId: item.owner,
			Properties:  model.Properties{OriginModelName: item.name, UpstreamModelName: "vendor"},
			PrivateData: model.TaskPrivateData{UpstreamTaskID: "remote-" + item.id}}
		require.NoError(t, db.Create(&task).Error)
	}
	const policy = `{"mode":"rules","output_budget":20,"rules":[
		{"id":11,"model":"public","metric":"requests","window_seconds":60,"limit":1,"enabled":true},
		{"id":12,"model":"public","user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true},
		{"id":13,"model":"public","metric":"tokens","window_seconds":60,"limit":1,"enabled":true},
		{"id":14,"user_id":7,"metric":"requests","window_seconds":60,"limit":2,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		if middleware.RequestLimits(c, "public").Admit(c, nil, 0, 1) {
			service.MarkRateLimitSent(c)
		}
	})
	r.GET("/v1/video/generations/:task_id", func(c *gin.Context) {
		c.Set("id", 7)
		common.SetContextKey(c, constant.ContextKeyActorUserId, 7)
		common.SetContextKey(c, constant.ContextKeyScopeType, model.AccountContextTypePersonal)
		common.SetContextKey(c, constant.ContextKeyBillingAccountType, model.AccountContextTypePersonal)
		common.SetContextKey(c, constant.ContextKeyScopeId, 7)
		common.SetContextKey(c, constant.ContextKeyBillingAccountId, 7)
		c.Set("relay_mode", relayconstant.RelayModeVideoFetchByID)
	}, RelayTaskFetch)
	poll := func(id string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/video/generations/"+id, nil))
		return rec
	}
	// Serving a local snapshot does not spend RPM or reserve generation tokens.
	require.Equal(t, http.StatusOK, poll("job").Code)
	require.Equal(t, http.StatusOK, limitRequest(r, "").Code)
	for _, id := range []string{"job", "remote-job"} {
		got := poll(id)
		assert.Equal(t, http.StatusTooManyRequests, got.Code, id)
		assert.Contains(t, got.Body.String(), "model/RPM #11")
		assert.Contains(t, got.Body.String(), "user_model/RPM #12")
		assert.NotContains(t, got.Body.String(), "TPM")
	}
	assert.Equal(t, http.StatusOK, poll("other").Code)
	for _, id := range []string{"foreign", "remote-foreign"} {
		got := poll(id)
		assert.Equal(t, http.StatusBadRequest, got.Code)
		assert.Contains(t, got.Body.String(), "task_not_exist")
	}
}

func TestRateLimitHTTPClaudeErrors(t *testing.T) {
	const policy = `{"mode":"rules","rules":[{"id":33,"model":"public","metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		if middleware.RequestLimits(c, "public").AdmitCountOnly(c) {
			service.MarkRateLimitSent(c)
		}
	})
	require.Equal(t, http.StatusOK, limitRequest(r, "").Code)
	openAI := limitRequest(r, "")
	require.Equal(t, http.StatusTooManyRequests, openAI.Code)
	assert.Equal(t, "rate_limit_exceeded", gjson.Get(openAI.Body.String(), "error.code").String())
	assert.False(t, gjson.Get(openAI.Body.String(), "type").Exists())
	group := r.Group("/v1", middleware.ModelRequestRateLimit(), func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
	})
	group.POST("/messages", func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		Relay(c, types.RelayFormatClaude)
	})
	group.POST("/messages/count_tokens", CountClaudeTokens)
	post := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"public","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		res := post(path)
		require.Equal(t, http.StatusTooManyRequests, res.Code, res.Body.String())
		assert.Equal(t, "1", res.Header().Get("Retry-After"))
		assert.Equal(t, "error", gjson.Get(res.Body.String(), "type").String())
		assert.Equal(t, "rate_limit_error", gjson.Get(res.Body.String(), "error.type").String())
		assert.Contains(t, gjson.Get(res.Body.String(), "error.message").String(), "model/RPM #33")
	}
	r.clock.SetError("ERR unavailable")
	failed := post("/v1/messages")
	require.Equal(t, http.StatusServiceUnavailable, failed.Code)
	assert.Equal(t, "error", gjson.Get(failed.Body.String(), "type").String())
	assert.Equal(t, "api_error", gjson.Get(failed.Body.String(), "error.type").String())
}

func TestRateLimitHTTPTaskFetchChecksExistingUserBucket(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","rules":[{"id":42,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`, func(c *gin.Context) {
		if middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0) {
			service.MarkRateLimitSent(c)
		}
	})
	require.Equal(t, http.StatusOK, limitRequest(r, "").Code)
	direct := gin.New()
	direct.GET("/v1/video/generations/:task_id", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyActorUserId, 7)
	}, RelayTaskFetch)
	rec := httptest.NewRecorder()
	direct.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/video/generations/task-1", nil))
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "user/RPM #42")
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))
}

func TestRateLimitHTTPPrivateBedrockFailure(t *testing.T) {
	for _, stream := range []bool{false, true} {
		mode := "invoke"
		if stream {
			mode = "invoke-with-response-stream"
		}
		t.Run(mode, func(t *testing.T) {
			received := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"message":"temporarily unavailable"}`)
			}))
			defer server.Close()
			client := bedrockruntime.New(bedrockruntime.Options{
				BaseEndpoint:     &server.URL,
				HTTPClient:       server.Client(),
				Region:           "us-east-1",
				Credentials:      credentials.NewStaticCredentialsProvider("test", "test", ""),
				RetryMaxAttempts: 2,
			})
			r := rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[{"id":1,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true},{"id":2,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
				if !middleware.RequestLimits(c, "public").Admit(c, nil, 20, 0) {
					return
				}
				c.Request = service.TraceRateLimitSend(c, c.Request)
				adaptor := &awsrelay.Adaptor{ClientMode: awsrelay.ClientModeAKSK, AwsClient: client}
				modelID := "test-model"
				adaptor.AwsReq = &bedrockruntime.InvokeModelInput{ModelId: &modelID, Body: []byte("{}")}
				if stream {
					adaptor.AwsReq = &bedrockruntime.InvokeModelWithResponseStreamInput{ModelId: &modelID, Body: []byte("{}")}
				}
				_, apiErr := adaptor.DoResponse(c, nil, &relaycommon.RelayInfo{IsStream: stream})
				require.NotNil(t, apiErr)
				require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
				deny, err := service.RateLease(c).Retry(c.Request.Context())
				require.NoError(t, err)
				require.NotNil(t, deny, "a second 60-token attempt must not fit")
				c.Status(apiErr.StatusCode)
			})
			require.Equal(t, 503, limitRequest(r, "invoke").Code)
			require.Len(t, received, 1)
			assert.Equal(t, "/model/test-model/"+mode, <-received)
			blocked := limitRequest(r, "probe")
			require.Equal(t, 429, blocked.Code)
			assert.Contains(t, blocked.Body.String(), "user/RPM #1")
			assert.Contains(t, blocked.Body.String(), "model/TPM #2")
		})
	}
}

func TestRateLimitHTTPPrivateUploadFailure(t *testing.T) {
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	for _, provider := range []string{"dify", "replicate"} {
		t.Run(provider, func(t *testing.T) {
			received := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.URL.Path
				_, _ = io.Copy(io.Discard, r.Body)
				if provider == "dify" {
					conn, _, err := w.(http.Hijacker).Hijack()
					if assert.NoError(t, err) {
						conn.Close()
					}
					return
				}
				w.WriteHeader(http.StatusBadGateway)
			}))
			defer server.Close()
			r := rateLimitRouter(t, `{"mode":"rules","rules":[{"id":1,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`, func(c *gin.Context) {
				if !middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0) || c.GetHeader("X-Scenario") == "probe" {
					return
				}
				if c.GetHeader("X-Scenario") == "cancel" {
					ctx, cancel := context.WithCancel(c.Request.Context())
					cancel()
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, nil)
					require.NoError(t, err)
					_, err = service.DoRelayAttachmentUpload(c, req)
					require.ErrorIs(t, err, context.Canceled)
					c.Status(http.StatusRequestTimeout)
					return
				}
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL}}
				if provider == "dify" {
					var chat dto.GeneralOpenAIRequest
					require.NoError(t, common.UnmarshalJsonStr(`{"user":"test","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,YQ=="}}]}]}`, &chat))
					_, err := (&dify.Adaptor{}).ConvertOpenAIRequest(c, info, &chat)
					require.NoError(t, err) // Dify skips failed attachments.
				} else {
					info.RelayMode = relayconstant.RelayModeImagesEdits
					var body bytes.Buffer
					form := multipart.NewWriter(&body)
					file, err := form.CreateFormFile("image", "sample.png")
					require.NoError(t, err)
					_, err = file.Write([]byte("image"))
					require.NoError(t, err)
					require.NoError(t, form.Close())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
					c.Request.Header.Set("Content-Type", form.FormDataContentType())
					_, err = (&replicate.Adaptor{}).ConvertImageRequest(c, info, dto.ImageRequest{Prompt: "edit"})
					require.ErrorContains(t, err, "502")
				}
				// Stop before generation. The upload itself already reached the provider.
				c.Status(http.StatusBadGateway)
			})
			require.Equal(t, 408, limitRequest(r, "cancel").Code)
			require.Empty(t, received)
			require.Equal(t, 502, limitRequest(r, "upload").Code)
			require.Len(t, received, 1)
			assert.Equal(t, map[string]string{"dify": "/v1/files/upload", "replicate": "/v1/files"}[provider], <-received)
			assert.Equal(t, 429, limitRequest(r, "probe").Code)
		})
	}
}

func TestRateLimitHTTPWebsocketWriteWithoutResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if assert.NoError(t, err) {
			conn.Close()
		}
	}))
	defer server.Close()
	r := rateLimitRouter(t, `{"mode":"rules","rules":[{"id":1,"model":"public","metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`, func(c *gin.Context) {
		if !middleware.RequestLimits(c, "public").Admit(c, nil, 0, 0) {
			return
		}
		if c.GetHeader("X-Scenario") == "cancel" {
			ctx, cancel := context.WithCancel(c.Request.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		_, resp, err := service.DialRateLimitedWebsocket(c, websocket.DefaultDialer, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		require.Error(t, err)
		require.Nil(t, resp)
		c.Status(http.StatusBadGateway)
	})
	require.Equal(t, 502, limitRequest(r, "cancel").Code)
	require.Equal(t, 502, limitRequest(r, "written").Code)
	require.Equal(t, 429, limitRequest(r, "blocked").Code)
}

func TestRateLimitHTTPUncappedGenerationRejectsBeforeDispatch(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true},{"id":2,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAIRealtime, types.RelayFormatOpenAIResponsesCompaction, types.RelayFormatOpenAIAudio} {
		t.Run(string(format), func(t *testing.T) {
			r := rateLimitRouter(t, policy, func(c *gin.Context) {
				defer common.CleanupBodyStorage(c)
				if c.GetHeader("X-Scenario") == "rpm" {
					if middleware.RequestLimits(c, "other").AdmitUncappedGeneration(c) {
						service.MarkRateLimitSent(c)
					}
					return
				}
				if format == types.RelayFormatOpenAIAudio {
					c.Request.URL.Path = "/v1/audio/speech"
				}
				Relay(c, format)
				assert.Nil(t, service.RateLease(c))
			})
			blocked := limitRequest(r, "")
			require.Equal(t, 400, blocked.Code, blocked.Body.String())
			assert.Contains(t, blocked.Body.String(), "output limit")
			assert.Empty(t, blocked.Header().Get("Upgrade"))
			assert.Equal(t, 200, limitRequest(r, "rpm").Code)
			assert.Equal(t, 429, limitRequest(r, "rpm").Code)
		})
	}
}

func TestRateLimitHTTPUncappedGenerationOnlyAppliesToMatchedTPM(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
		for _, request := range []dto.Request{&dto.ImageRequest{}, &dto.OpenAIResponsesCompactionRequest{}, &dto.AudioRequest{MaxNewTokens: []byte(" null ")}, &dto.BaseRequest{}} {
			require.ErrorContains(t, middleware.RequestLimits(c, "public").ApplyDefaultOutputLimit(c, request), "output limit")
			require.NoError(t, middleware.RequestLimits(c, "other").ApplyDefaultOutputLimit(c, request))
		}
		assert.True(t, middleware.RequestLimits(c, "other").AdmitUncappedGeneration(c))
		assert.Nil(t, service.RateLease(c))
	})
	assert.Equal(t, 200, limitRequest(r, "").Code)
}

func TestRateLimitHTTPRealtimeDeniesBeforeValidUpgrade(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {})
	r.GET("/v1/realtime", middleware.ModelRequestRateLimit(), func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
		Relay(c, types.RelayFormatOpenAIRealtime)
	})
	server := httptest.NewServer(r)
	defer server.Close()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/realtime", nil)
	if conn != nil {
		conn.Close()
	}
	require.ErrorIs(t, err, websocket.ErrBadHandshake)
	require.NotNil(t, resp)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "output limit")
}

func TestRateLimitHTTPGeminiBatchRequiresPerItemAccounting(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":20,"rules":[{"id":8,"model":"public","metric":"tokens","window_seconds":60,"limit":50,"enabled":true},{"id":9,"user_id":7,"metric":"requests","window_seconds":60,"limit":10,"enabled":true}]}`, func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		request, err := helper.GetAndValidateGeminiRequest(c)
		require.NoError(t, err)
		require.NoError(t, middleware.RequestLimits(c, "other").ApplyDefaultOutputLimit(c, request))
		Relay(c, types.RelayFormatGemini)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"requests":[{"contents":[{}]},{"contents":[{}]}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Gemini batch generation")
}

func TestRateLimitHTTPCountOnlyDoesNotReserveOutput(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":51,"rules":[{"id":905,"model":"public","metric":"tokens","window_seconds":60,"limit":50,"enabled":true},{"id":906,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`, CountClaudeTokens)
	res := limitRequest(r, "")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	assert.True(t, gjson.Get(res.Body.String(), "input_tokens").Exists())
	assert.Equal(t, http.StatusOK, limitRequest(r, "").Code, "local counting never dispatches an upstream request")
}

func TestRateLimitHTTPModerationInputOnly(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":10,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		c.Request.URL.Path = "/v1/moderations"
		limits := middleware.RequestLimits(c, "public")
		req := &dto.GeneralOpenAIRequest{}
		require.NoError(t, limits.ApplyDefaultOutputLimit(c, req))
		require.Nil(t, req.MaxTokens)
		if limits.Admit(c, req, 10, 0) {
			service.MarkRateLimitSent(c)
		}
	})
	assert.Equal(t, http.StatusOK, limitRequest(r, "").Code)
	assert.Equal(t, http.StatusTooManyRequests, limitRequest(r, "").Code)
}

func TestRateLimitHTTPStructuredModeration(t *testing.T) {
	upstream, bodies := setupRateLimitHTTPUpstream(t)
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":10,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		c.Request.URL.Path = "/v1/moderations"
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		Relay(c, types.RelayFormatOpenAI)
	})
	post := func(text string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"public","input":[{"type":"text","text":"`+text+`"}]}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	for _, enabled := range []bool{false, true} {
		constant.CountToken = enabled
		rec := post(strings.Repeat("moderation input ", 20))
		require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "model/TPM #1")
	}
	require.Empty(t, bodies)
	short := post("hi")
	require.Equal(t, http.StatusOK, short.Code, short.Body.String())
	require.Len(t, bodies, 1)
	body := <-bodies
	assert.Equal(t, "hi", gjson.GetBytes(body, "input.0.text").String())
	assert.False(t, gjson.GetBytes(body, "max_tokens").Exists())
}

func TestRateLimitHTTPCompletionCandidates(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		c.Request.URL.Path = "/v1/completions"
		limits := middleware.RequestLimits(c, "public")
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalBodyReusable(c, &req))
		if err := limits.ApplyDefaultOutputLimit(c, &req); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		if err := limits.ValidateOutputChannel(c, &req, constant.ChannelTypeOpenAI); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		limits.Admit(c, &req, 20, req.GetTokenCountMeta().MaxTokens)
	})
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"prompt":["one","two"],"max_tokens":40}`, 200},
		{`{"prompt":["a","b"],"max_tokens":41}`, 429},
		{`{"prompt":[[1],[2]],"n":2}`, 429},
		{`{"prompt":[1,2,3],"n":2}`, 200},
		{`{"prompt":"text","n":1,"best_of":10}`, 429},
		{`{"prompt":["a","b"],"best_of":2,"max_tokens":20}`, 200},
		{`{"prompt":["a","b"],"best_of":2,"max_tokens":21}`, 429},
		{`{"prompt":["a","b"],"n":2147483647,"max_tokens":1073741823}`, 400},
		{`{"prompt":"a","best_of":1.1}`, 400},
		{`{"prompt":"a","max_tokens":null,"MAX_TOKENS":10}`, 400},
		{`{"prompt":"a","max_tokens":1000,"max_tokens":10}`, 400},
		{`{"prompt":"a","max_completion_tokens":30,"MAX_COMPLETION_TOKENS":10}`, 400},
		{`{"prompt":"a","N":2}`, 400},
		{`{"prompt":"a","max_tokens":30,"max_completion_tokens":10}`, 400},
		{`{"prompt":"a","max_tokens":10,"max_completion_tokens":30}`, 400},
		{`{"prompt":"a","max_tokens":10,"max_completion_tokens":10}`, 200},
	} {
		rec := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, request)
		assert.Equal(t, tc.want, rec.Code, tc.body)
	}
}

func TestRateLimitHTTPFinalUsageEvidence(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":120,"enabled":true}]}`
	for _, tc := range []struct {
		name      string
		remaining int
	}{
		{"claude", 5}, {"claude normalized", 5}, {"claude stream", 5}, {"openai", 105}, {"responses estimate", 60}, {"responses reported", 105},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rateLimitRouter(t, policy, func(c *gin.Context) {
				limits := middleware.RequestLimits(c, "public")
				switch c.GetHeader("X-Scenario") {
				case "exact":
					limits.Admit(c, nil, 0, tc.remaining)
					return
				case "over":
					limits.Admit(c, nil, 0, tc.remaining+1)
					return
				}
				require.True(t, limits.Admit(c, nil, 20, 40))
				service.MarkRateLimitSent(c)
				usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 80, CachedCreationTokens: 20}}
				switch tc.name {
				case "claude", "claude normalized":
					usage.UsageSemantic = dto.BillingUsageSemanticAnthropic
					if tc.name == "claude normalized" {
						usage.InputTokens = 110
					}
				case "claude stream":
					service.ObserveStreamRateUsage(c, `{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":80,"cache_creation_input_tokens":20}}}`)
					service.ObserveStreamRateUsage(c, `{"type":"message_delta","usage":{"output_tokens":5}}`)
					return
				case "responses estimate", "responses reported":
					done := `{"type":"response.completed","response":{}}`
					if tc.name == "responses reported" {
						done = `{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`
					}
					body := "data: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\ndata: " + done + "\n\ndata: [DONE]\n\n"
					info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}, DisablePing: true}
					info.SetEstimatePromptTokens(10)
					resp := &http.Response{Body: io.NopCloser(strings.NewReader(body))}
					var apiErr *types.NewAPIError
					usage, apiErr = openai.OaiResponsesStreamHandler(c, info, resp)
					require.Nil(t, apiErr)
					require.Positive(t, usage.TotalTokens)
				}
				service.ObserveRateUsage(c, usage, true)
			})
			require.Equal(t, 200, limitRequest(r, "send").Code)
			assert.Equal(t, 429, limitRequest(r, "over").Code)
			assert.Equal(t, 200, limitRequest(r, "exact").Code)
		})
	}
}

func TestRateLimitHTTPReservesAllCandidatesAndGuardsOverflow(t *testing.T) {
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":10,"rules":[{"id":5,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
		n, input := 2, 20
		switch c.GetHeader("X-Scenario") {
		case "overflow":
			n = int(^uint(0) >> 1)
		case "over":
			input++
		}
		request := &dto.GeneralOpenAIRequest{N: &n, MaxCompletionTokens: common.GetPointer(uint(40))}
		if middleware.RequestLimits(c, "public").Admit(c, request, input, request.GetTokenCountMeta().MaxTokens) {
			service.MarkRateLimitSent(c)
		}
	})
	assert.Equal(t, 400, limitRequest(r, "overflow").Code)
	assert.Equal(t, 429, limitRequest(r, "over").Code)
	assert.Equal(t, 200, limitRequest(r, "exact").Code)
}

func TestRateLimitHTTPCrossGroupRetry(t *testing.T) {
	t.Cleanup(func() {
		if common.MemoryCacheEnabled && model.DB != nil && model.DB.Migrator().HasTable(&model.Channel{}) && model.DB.Migrator().HasTable(&model.Ability{}) {
			model.InitChannelCache()
		}
	})
	db := setupRelayUsageFailureTestDB(t)
	conn, err := db.DB()
	require.NoError(t, err)
	prevModel, prevGroups := ratio_setting.ModelRatio2JSONString(), ratio_setting.GroupRatio2JSONString()
	prevUsable, prevMax := setting.UserUsableGroups2JSONString(), setting.GetMaxTokenAutoGroups()
	prevRetry, prevCache := common.RetryTimes, common.MemoryCacheEnabled
	quota := operation_setting.GetQuotaSetting()
	prevPreconsume := quota.EnableFreeModelPreConsume
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		common.RetryTimes, common.MemoryCacheEnabled = prevRetry, prevCache
		quota.EnableFreeModelPreConsume = prevPreconsume
		require.NoError(t, conn.Close())
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(prevModel))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(prevGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(prevUsable))
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(strconv.Itoa(prevMax)))
	})
	quota.EnableFreeModelPreConsume = false
	common.RetryTimes, common.MemoryCacheEnabled = 1, true
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"public":0}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("2"))
	require.NoError(t, db.AutoMigrate(&model.Ability{}))
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"message":"unavailable"}}`)
	}))
	defer server.Close()
	for i, group := range []string{"vip", "default"} {
		id := 2101 + i
		channel := model.Channel{Id: id, Type: constant.ChannelTypeOpenAI, BaseURL: &server.URL, Key: "test", Status: common.ChannelStatusEnabled, Name: group, Models: "public", Group: group, Weight: common.GetPointer(uint(100)), Priority: common.GetPointer(int64(0))}
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, db.Create(&model.Ability{Group: group, Model: "public", ChannelId: id, Enabled: true, Priority: channel.Priority, Weight: 100}).Error)
	}
	model.InitChannelCache()
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":100,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":250,"enabled":true}]}`, func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
		common.SetContextKey(c, constant.ContextKeyTokenGroup, "auto")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})
		common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, true)
		Relay(c, types.RelayFormatOpenAI)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"public","messages":[{"role":"user","content":"hello"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	assert.Equal(t, 429, rec.Code, rec.Body.String())
	assert.Equal(t, int32(2), sent.Load())
}

func TestRateLimitHTTPPlaygroundSharesAPIQuota(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	conn, err := db.DB()
	require.NoError(t, err)
	previous := ratio_setting.ModelRatio2JSONString()
	quota := operation_setting.GetQuotaSetting()
	preconsume := quota.EnableFreeModelPreConsume
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		quota.EnableFreeModelPreConsume = preconsume
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previous))
		require.NoError(t, conn.Close())
	})
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "pg-rate", Group: "default", Status: common.UserStatusEnabled, Quota: 100000}).Error)
	quota.EnableFreeModelPreConsume = false
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"public":0}`))
	service.InitHttpClient()
	var sent atomic.Int32
	var capSeen atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		sent.Add(1)
		capSeen.Store(gjson.GetBytes(body, "max_tokens").Int())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"public","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	}))
	defer upstream.Close()
	const policy = `{"mode":"rules","output_budget":40,"rules":[
		{"id":41,"user_id":7,"model":"public","metric":"requests","window_seconds":60,"limit":1,"enabled":true},
		{"id":42,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`
	r := rateLimitRouter(t, policy, func(c *gin.Context) {
		middleware.RequestLimits(c, "public").Admit(c, nil, 0, 88)
	})
	// /pg uses session identity and distribution without the /v1 limiter.
	r.POST("/pg/chat/completions", func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		c.Set("id", 7)
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "public")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		Playground(c)
	})
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/pg/chat/completions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	const chat = `{"model":"public","messages":[{"role":"user","content":"hi"}]}`
	over := post(`{"model":"public","messages":[{"role":"user","content":"hi"}],"max_tokens":101}`)
	assert.Equal(t, http.StatusTooManyRequests, over.Code, over.Body.String())
	assert.Zero(t, sent.Load())
	first := post(chat)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	assert.Equal(t, int64(40), capSeen.Load())
	blocked := limitRequest(r, "probe")
	assert.Equal(t, http.StatusTooManyRequests, blocked.Code)
	assert.Contains(t, blocked.Body.String(), "user_model/RPM #41")
	assert.NotContains(t, blocked.Body.String(), "model/TPM #42", "actual usage should leave 88 tokens")
	assert.Equal(t, http.StatusTooManyRequests, post(chat).Code)
	assert.Equal(t, int32(1), sent.Load())
}

func setupRateLimitHTTPUpstream(t *testing.T) (*httptest.Server, <-chan []byte) {
	t.Helper()
	db := setupRelayUsageFailureTestDB(t)
	conn, err := db.DB()
	require.NoError(t, err)
	previous := ratio_setting.ModelRatio2JSONString()
	quotaSettings := operation_setting.GetQuotaSetting()
	previousPreconsume := quotaSettings.EnableFreeModelPreConsume
	quotaSettings.EnableFreeModelPreConsume = false
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		quotaSettings.EnableFreeModelPreConsume = previousPreconsume
		require.NoError(t, conn.Close())
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previous))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"public":0}`))
	bodies := make(chan []byte, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		bodies <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"public","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	}))
	t.Cleanup(upstream.Close)
	return upstream, bodies
}

func TestRateLimitHTTPUpstreamReceivesDefaultOutput(t *testing.T) {
	upstream, bodies := setupRateLimitHTTPUpstream(t)
	r := rateLimitRouter(t, `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true}]}`, func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: c.GetHeader("X-Raw") == "yes"})
		Relay(c, types.RelayFormatOpenAI)
	})
	// Three 40-token reservations cannot fit in a 100-token window unless
	// the real relay settlement releases unused capacity after each call.
	for _, raw := range []string{"no", "yes", "no"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"public","messages":[{"role":"user","content":"hi"}],"extra":42}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Raw", raw)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, bodies, 1)
		body := <-bodies
		assert.Equal(t, int64(40), gjson.GetBytes(body, "max_tokens").Int())
		if raw == "yes" {
			assert.Equal(t, int64(42), gjson.GetBytes(body, "extra").Int())
		}
	}
}

func TestRateLimitHTTPRejectsLostOutputCap(t *testing.T) {
	db := setupRelayUsageFailureTestDB(t)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		require.NoError(t, conn.Close())
	})
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true},{"id":2,"user_id":7,"metric":"requests","window_seconds":60,"limit":1,"enabled":true}]}`
	for _, tc := range []struct {
		name    string
		channel int
		format  types.RelayFormat
		body    string
	}{
		{"responses default", constant.ChannelTypeCodex, types.RelayFormatOpenAIResponses, `{"model":"public","input":"hi"}`},
		{"responses explicit", constant.ChannelTypeCodex, types.RelayFormatOpenAIResponses, `{"model":"public","input":"hi","max_output_tokens":15}`},
		{"claude zero", constant.ChannelTypeAnthropic, types.RelayFormatClaude, `{"model":"public","messages":[{}],"max_tokens":0}`},
		{"claude legacy zero", constant.ChannelTypeAnthropic, types.RelayFormatClaude, `{"model":"public","messages":[{}],"max_tokens_to_sample":0}`},
		{"conflicting caps", constant.ChannelTypeOpenAI, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":2,"max_completion_tokens":3}`},
		{"cohere zero", constant.ChannelTypeCohere, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":0}`},
		{"baidu zero", constant.ChannelTypeBaidu, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":0}`},
		{"baidu rounds up", constant.ChannelTypeBaidu, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":1}`},
		{"ollama zero", constant.ChannelTypeOllama, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":0}`},
		{"dify strips cap", constant.ChannelTypeDify, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":40}`},
		{"nova ignores completion cap", constant.ChannelTypeAws, types.RelayFormatOpenAI, `{"model":"nova-lite","messages":[{}],"max_completion_tokens":23}`},
		{"converted zero", constant.ChannelTypeAnthropic, types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_completion_tokens":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rateLimitRouter(t, policy, func(c *gin.Context) {
				defer common.CleanupBodyStorage(c)
				if c.GetHeader("X-Scenario") == "probe" {
					middleware.RequestLimits(c, "public").Admit(c, nil, 0, 100)
					return
				}
				common.SetContextKey(c, constant.ContextKeyChannelType, tc.channel)
				Relay(c, tc.format)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), "TPM output limit")
			assert.Equal(t, http.StatusOK, limitRequest(r, "probe").Code)
		})
	}
}

func TestRateLimitHTTPDefaultOutputOnConvertedAndReplayBodies(t *testing.T) {
	const policy = `{"mode":"rules","output_budget":40,"rules":[{"id":1,"model":"public","metric":"tokens","window_seconds":60,"limit":100,"enabled":true},{"id":2,"user_id":7,"metric":"requests","window_seconds":60,"limit":20,"enabled":true}]}`
	for _, tc := range []struct {
		name       string
		format     types.RelayFormat
		body, path string
		want       int64
	}{
		{"chat", types.RelayFormatOpenAI, `{"model":"public","messages":[{"role":"user","content":"hi"}],"stream":true,"n":2,"extra":42}`, "max_tokens", 40},
		{"reasoning", types.RelayFormatOpenAI, `{"model":"gpt-5","messages":[{}]}`, "max_completion_tokens", 40},
		{"responses", types.RelayFormatOpenAIResponses, `{"model":"public","input":"hi"}`, "max_output_tokens", 40},
		{"claude", types.RelayFormatClaude, `{"model":"public","messages":[{}]}`, "max_tokens", 40},
		{"claude alias", types.RelayFormatClaude, `{"model":"public","messages":[{}],"max_tokens_to_sample":23}`, "max_tokens", 23},
		{"gemini", types.RelayFormatGemini, `{"contents":[{}],"generationConfig":{"temperature":0}}`, "generationConfig.maxOutputTokens", 40},
		{"explicit", types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_tokens":73}`, "max_tokens", 73},
		{"explicit zero", types.RelayFormatOpenAI, `{"model":"public","messages":[{}],"max_completion_tokens":0}`, "max_completion_tokens", 0},
		{"RPM only", types.RelayFormatOpenAI, `{"model":"other","messages":[{}]}`, "", 0},
		{"embedding", types.RelayFormatEmbedding, `{"model":"public","input":"hi"}`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rateLimitRouter(t, policy, func(c *gin.Context) {
				defer common.CleanupBodyStorage(c)
				request, err := helper.GetAndValidateRequest(c, tc.format)
				require.NoError(t, err)
				modelName := "public"
				if tc.name == "RPM only" {
					modelName = "other"
					chat := &dto.GeneralOpenAIRequest{MaxTokens: common.GetPointer(uint(2)), MaxCompletionTokens: common.GetPointer(uint(3))}
					require.NoError(t, middleware.RequestLimits(c, modelName).ValidateOutputChannel(c, chat, constant.ChannelTypeOpenAI))
				}
				limits := middleware.RequestLimits(c, modelName)
				require.NoError(t, limits.ApplyDefaultOutputLimit(c, request))
				if tc.name == "responses" {
					require.NoError(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeOpenAI))
					require.ErrorContains(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeCodex), "TPM output limit")
					require.NoError(t, middleware.RequestLimits(c, "other").ValidateOutputChannel(c, request, constant.ChannelTypeCodex))
				}
				if tc.name == "claude" || tc.name == "claude alias" {
					require.NoError(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeAnthropic))
				}
				if tc.name == "explicit zero" {
					require.ErrorContains(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeCohere), "TPM output limit")
					require.NoError(t, middleware.RequestLimits(c, "other").ValidateOutputChannel(c, request, constant.ChannelTypeCohere))
				}
				if tc.name == "explicit" {
					require.NoError(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeCohere))
					require.NoError(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeBaidu))
					require.NoError(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeAws))
					common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})
					require.ErrorContains(t, limits.ValidateOutputChannel(c, request, constant.ChannelTypeAws), "TPM output limit")
					require.NoError(t, middleware.RequestLimits(c, "other").ValidateOutputChannel(c, request, constant.ChannelTypeAws))
				}
				converted, err := common.Marshal(request)
				require.NoError(t, err)
				for attempt := 0; attempt < 2; attempt++ {
					storage, err := common.GetBodyStorage(c)
					require.NoError(t, err)
					raw, err := io.ReadAll(storage)
					require.NoError(t, err)
					assert.Equal(t, int64(len(raw)), c.Request.ContentLength)
					if tc.path == "" {
						assert.Equal(t, tc.body, string(raw))
						continue
					}
					for _, body := range [][]byte{converted, raw} {
						value := gjson.GetBytes(body, tc.path)
						require.True(t, value.Exists(), "%s", body)
						assert.Equal(t, tc.want, value.Int())
						if tc.path == "max_completion_tokens" {
							assert.False(t, gjson.GetBytes(body, "max_tokens").Exists())
						}
					}
					if tc.name == "chat" {
						assert.Equal(t, int64(42), gjson.GetBytes(raw, "extra").Int())
					}
				}
				if tc.name == "chat" {
					assert.False(t, limits.Admit(c, request, 21, request.GetTokenCountMeta().MaxTokens))
				}
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if tc.name == "chat" {
				assert.Equal(t, 429, rec.Code)
			} else {
				assert.Equal(t, 200, rec.Code)
			}
		})
	}
}
