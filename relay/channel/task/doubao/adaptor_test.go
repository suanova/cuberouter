package doubao

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConvertToRequestPayloadMetadataContentPreservesText 是回归测试：
// metadata.content 提供的 text 项是客户端提示词，即使顶层 content 与
// prompt 均为空，也必须原样保留，不得被旧式分支改写为空 text 项。
func TestConvertToRequestPayloadMetadataContentPreservesText(t *testing.T) {
	adaptor := &TaskAdaptor{}
	req := relaycommon.TaskSubmitReq{
		Model: "doubao-seedance-2-0-260128",
		Metadata: map[string]interface{}{
			"content": []interface{}{
				map[string]interface{}{"type": "text", "text": "metadata prompt"},
				map[string]interface{}{
					"type":      "image_url",
					"image_url": map[string]interface{}{"url": "https://example.com/first.png"},
					"role":      "first_frame",
				},
			},
		},
	}

	r, err := adaptor.convertToRequestPayload(&req)
	require.NoError(t, err)

	require.Len(t, r.Content, 2)
	assert.Equal(t, "text", r.Content[0].Type)
	assert.Equal(t, "metadata prompt", *r.Content[0].Text)
	assert.Equal(t, "image_url", r.Content[1].Type)
	assert.Equal(t, "first_frame", *r.Content[1].Role)
}

// TestConvertToRequestPayloadContentPassthrough 锁定直传契约：客户端给定的
// content 数组原样透传（含 role 标注），不追加额外 text 项；顶层
// duration/resolution 直接落到载荷顶层字段。
func TestConvertToRequestPayloadContentPassthrough(t *testing.T) {
	adaptor := &TaskAdaptor{}
	req := relaycommon.TaskSubmitReq{
		Model:      "doubao-seedance-2-0-260128",
		Resolution: "720p",
		Duration:   10,
		Content: []relaycommon.TaskContentItem{
			{Type: "text", Text: lo.ToPtr("跟随参考风格的舞蹈表演")},
			{Type: "video_url", VideoURL: &relaycommon.TaskMediaURL{URL: lo.ToPtr("https://example.com/motion_ref.mp4")}, Role: lo.ToPtr("reference_video")},
		},
	}

	r, err := adaptor.convertToRequestPayload(&req)
	require.NoError(t, err)

	assert.Equal(t, req.Content, r.Content)
	require.NotNil(t, r.Duration)
	assert.Equal(t, 10, int(*r.Duration))
	assert.Equal(t, "720p", r.Resolution)
}

// TestConvertToRequestPayloadLegacyPromptOwnsText 锁定旧式契约：无客户端
// content 时 prompt 独占唯一的 text 项；seconds 作为 duration 兜底。
func TestConvertToRequestPayloadLegacyPromptOwnsText(t *testing.T) {
	adaptor := &TaskAdaptor{}
	req := relaycommon.TaskSubmitReq{
		Model:   "doubao-seedance-1-5-pro",
		Prompt:  "animate the first frame",
		Images:  []string{"https://example.com/first.png"},
		Seconds: "8",
	}

	r, err := adaptor.convertToRequestPayload(&req)
	require.NoError(t, err)

	require.Len(t, r.Content, 2)
	assert.Equal(t, "image_url", r.Content[0].Type)
	assert.Equal(t, "text", r.Content[1].Type)
	assert.Equal(t, "animate the first frame", *r.Content[1].Text)
	require.NotNil(t, r.Duration)
	assert.Equal(t, 8, int(*r.Duration))
}

// TestConvertToRequestPayloadRatioDefault 锁定 ratio 转发契约：客户端显式
// 传 ratio 时原样下发；缺失时按 Ark 规范默认 "adaptive"，避免上游报
// "ratio is required"。
func TestConvertToRequestPayloadRatioDefault(t *testing.T) {
	adaptor := &TaskAdaptor{}

	explicit := relaycommon.TaskSubmitReq{
		Model:  "doubao-seedance-2-0-260128",
		Prompt: "p",
		Ratio:  lo.ToPtr("16:9"),
	}
	r, err := adaptor.convertToRequestPayload(&explicit)
	require.NoError(t, err)
	assert.Equal(t, "16:9", r.Ratio)

	absent := relaycommon.TaskSubmitReq{
		Model:  "doubao-seedance-2-0-260128",
		Prompt: "p",
	}
	r, err = adaptor.convertToRequestPayload(&absent)
	require.NoError(t, err)
	assert.Equal(t, "adaptive", r.Ratio)

	// 显式空串不是合法 ratio，与缺省一样按 Ark 规范落到 adaptive。
	explicitEmpty := relaycommon.TaskSubmitReq{
		Model:  "doubao-seedance-2-0-260128",
		Prompt: "p",
		Ratio:  lo.ToPtr(""),
	}
	r, err = adaptor.convertToRequestPayload(&explicitEmpty)
	require.NoError(t, err)
	assert.Equal(t, "adaptive", r.Ratio)
}

// TestParseTaskResultExpiredIsFailure 是回归测试：上游 expired/cancelled
// 是终态，必须映射为失败，否则 default 分支会让任务永远按 IN_PROGRESS 轮询。
func TestParseTaskResultExpiredIsFailure(t *testing.T) {
	adaptor := &TaskAdaptor{}

	taskInfo, err := adaptor.ParseTaskResult(nil, nil, []byte(`{"id":"t1","status":"expired"}`))
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusFailure, taskInfo.Status)
	assert.NotEmpty(t, taskInfo.Reason)

	taskInfo, err = adaptor.ParseTaskResult(nil, nil, []byte(`{"id":"t1","status":"cancelled","error":{"code":"user_cancel","message":"cancelled by user"}}`))
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusFailure, taskInfo.Status)
	assert.Equal(t, "cancelled by user", taskInfo.Reason)
}

// TestConvertToOpenAIVideoFailureStatuses 是回归测试：失败/过期/取消等终态
// 映射为 FAILURE 后，转换出的视频必须携带 terminal error（优先上游错误信息，
// 为空时退回状态文案）；成功任务不得携带 error。
func TestConvertToOpenAIVideoFailureStatuses(t *testing.T) {
	adaptor := &TaskAdaptor{}

	tests := []struct {
		name        string
		data        string
		status      model.TaskStatus
		wantMessage string
	}{
		{
			name:        "failed carries upstream error",
			data:        `{"id":"t1","status":"failed","error":{"code":"content_filter","message":"内容审核失败"}}`,
			status:      model.TaskStatusFailure,
			wantMessage: "内容审核失败",
		},
		{
			name:        "expired without message falls back to status text",
			data:        `{"id":"t1","status":"expired"}`,
			status:      model.TaskStatusFailure,
			wantMessage: "task expired",
		},
		{
			name:        "cancelled carries upstream message",
			data:        `{"id":"t1","status":"cancelled","error":{"code":"user_cancel","message":"cancelled by user"}}`,
			status:      model.TaskStatusFailure,
			wantMessage: "cancelled by user",
		},
		{
			name:        "success has no error",
			data:        `{"id":"t1","status":"succeeded","content":{"video_url":"https://cdn.example.com/v.mp4"}}`,
			status:      model.TaskStatusSuccess,
			wantMessage: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originTask := &model.Task{
				TaskID:     "task_123",
				Status:     tt.status,
				Progress:   "100%",
				CreatedAt:  1000,
				UpdatedAt:  2000,
				Properties: model.Properties{OriginModelName: "doubao-seedance-2-0-260128"},
				Data:       json.RawMessage(tt.data),
			}

			data, err := adaptor.ConvertToOpenAIVideo(originTask)
			require.NoError(t, err)

			var ov dto.OpenAIVideo
			require.NoError(t, common.Unmarshal(data, &ov))
			if tt.wantMessage == "" {
				assert.Nil(t, ov.Error)
			} else {
				require.NotNil(t, ov.Error)
				assert.Equal(t, tt.wantMessage, ov.Error.Message)
			}
		})
	}
}

// TestConvertToArkVideo 锁定 Ark 风格视频端点（/v1/videos/generations/tasks）
// 查询响应的返回契约：任何状态都携带 id/status/model/created_at/updated_at；
// 成功态补充 content.video_url/output.duration/usage.completion_tokens；
// 终态失败按原始上游状态区分 expired 与 failed，并携带对应的 error code。
func TestConvertToArkVideo(t *testing.T) {
	adaptor := &TaskAdaptor{}

	newTask := func(data string, status model.TaskStatus) *model.Task {
		return &model.Task{
			TaskID:     "vt_123",
			Status:     status,
			Progress:   "100%",
			CreatedAt:  1000,
			UpdatedAt:  2000,
			Properties: model.Properties{OriginModelName: "doubao-seedance-2-0-260128"},
			Data:       json.RawMessage(data),
		}
	}

	tests := []struct {
		name           string
		task           *model.Task
		wantStatus     string
		wantVideoURL   string
		wantDuration   int
		wantCompletion int
		wantErrorCode  string
		wantErrorMsg   string
	}{
		{
			name:       "queued maps to queued",
			task:       newTask(`{"id":"t1","status":"queued"}`, model.TaskStatusQueued),
			wantStatus: taskdto.ArkVideoStatusQueued,
		},
		{
			name:       "running maps to running",
			task:       newTask(`{"id":"t1","status":"processing"}`, model.TaskStatusInProgress),
			wantStatus: taskdto.ArkVideoStatusRunning,
		},
		{
			name:           "succeeded carries url/duration/usage",
			task:           newTask(`{"id":"t1","status":"succeeded","content":{"video_url":"https://cdn.example.com/v.mp4"},"duration":5,"usage":{"completion_tokens":109431}}`, model.TaskStatusSuccess),
			wantStatus:     taskdto.ArkVideoStatusSucceeded,
			wantVideoURL:   "https://cdn.example.com/v.mp4",
			wantDuration:   5,
			wantCompletion: 109431,
		},
		{
			name:          "failed carries video_task_failed",
			task:          newTask(`{"id":"t1","status":"failed","error":{"code":"content_filter","message":"内容审核失败"}}`, model.TaskStatusFailure),
			wantStatus:    taskdto.ArkVideoStatusFailed,
			wantErrorCode: taskdto.ArkVideoErrorFailed,
			wantErrorMsg:  "内容审核失败",
		},
		{
			name:          "expired maps to expired with dedicated code",
			task:          newTask(`{"id":"t1","status":"expired"}`, model.TaskStatusFailure),
			wantStatus:    taskdto.ArkVideoStatusExpired,
			wantErrorCode: taskdto.ArkVideoErrorExpired,
			wantErrorMsg:  "task expired",
		},
		{
			name:          "cancelled maps to failed",
			task:          newTask(`{"id":"t1","status":"cancelled","error":{"code":"user_cancel","message":"cancelled by user"}}`, model.TaskStatusFailure),
			wantStatus:    taskdto.ArkVideoStatusFailed,
			wantErrorCode: taskdto.ArkVideoErrorFailed,
			wantErrorMsg:  "cancelled by user",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := adaptor.ConvertToArkVideo(tt.task)
			require.NoError(t, err)

			var task taskdto.ArkVideoTask
			require.NoError(t, common.Unmarshal(data, &task))

			// 必含字段：id/status/model/created_at/updated_at
			assert.Equal(t, "vt_123", task.ID)
			assert.Equal(t, "doubao-seedance-2-0-260128", task.Model)
			assert.Equal(t, int64(1000), task.CreatedAt)
			assert.Equal(t, int64(2000), task.UpdatedAt)
			assert.Equal(t, tt.wantStatus, task.Status)

			if tt.wantVideoURL != "" {
				require.NotNil(t, task.Content)
				assert.Equal(t, tt.wantVideoURL, task.Content.VideoURL)
			} else {
				assert.Nil(t, task.Content)
			}
			if tt.wantDuration != 0 {
				require.NotNil(t, task.Output)
				assert.Equal(t, tt.wantDuration, task.Output.Duration)
			} else {
				assert.Nil(t, task.Output)
			}
			if tt.wantCompletion != 0 {
				require.NotNil(t, task.Usage)
				assert.Equal(t, tt.wantCompletion, task.Usage.CompletionTokens)
			} else {
				assert.Nil(t, task.Usage)
			}
			if tt.wantErrorCode != "" {
				require.NotNil(t, task.Error)
				assert.Equal(t, tt.wantErrorCode, task.Error.Code)
				assert.Equal(t, tt.wantErrorMsg, task.Error.Message)
			} else {
				assert.Nil(t, task.Error)
			}
		})
	}
}

// TestParseResponseArkSubmitShape 锁定 Ark 风格端点提交响应形态：
// /v1/videos/generations/tasks 返回 {id, model, status:"queued", created_at}，
// 不携带 OpenAI 视频字段（object/progress/task_id）与上游原始 task ID。
// ParseResponse 不写回客户端，ClientResponse 由控制器在持久化屏障后呈现。
func TestParseResponseArkSubmitShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations/tasks", nil)

	adaptor := &TaskAdaptor{}
	info := &relaycommon.RelayInfo{
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "vt_123"},
		OriginModelName: "doubao-seedance-2-0-260128",
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"id":"upstream_456"}`)),
	}

	submitResp, taskErr := adaptor.ParseResponse(context, resp, info)

	require.Nil(t, taskErr)
	require.NotNil(t, submitResp)
	assert.Equal(t, "upstream_456", submitResp.UpstreamTaskID)
	require.NotNil(t, submitResp.ClientResponse)
	task, ok := submitResp.ClientResponse.(*taskdto.ArkVideoTask)
	require.True(t, ok)
	assert.Equal(t, "vt_123", task.ID)
	assert.Equal(t, "doubao-seedance-2-0-260128", task.Model)
	assert.Equal(t, taskdto.ArkVideoStatusQueued, task.Status)
	assert.Greater(t, task.CreatedAt, int64(0))
	// 提交响应只含 id/model/status/created_at，无 OpenAI 视频字段。
	assert.Empty(t, task.UpdatedAt)
	assert.Nil(t, task.Content)
	assert.Nil(t, task.Error)
	// 原始上游响应原样缓存为 TaskData，供轮询阶段解析；客户端未收到任何写入。
	assert.Contains(t, string(submitResp.TaskData), "upstream_456")
	assert.Empty(t, recorder.Body.String())
}

// TestEstimateBillingVideoTableWinsOverStatic 锁定估算优先级:模型配置了视频
// 按秒表时表系数全权接管(table-wins,与 JS 插件任务适配器语义一致),不再叠加
// 内置 video_input 静态倍率;清表后静态逻辑按原行为回归。
func TestEstimateBillingVideoTableWinsOverStatic(t *testing.T) {
	const model = "doubao-seedance-2-0-260128"
	adaptor := &TaskAdaptor{}
	req := relaycommon.TaskSubmitReq{
		Model:      model,
		Duration:   10,
		Resolution: "1080p",
		Content: []relaycommon.TaskContentItem{
			{Type: "video_url", VideoURL: &relaycommon.TaskMediaURL{URL: lo.ToPtr("https://example.com/ref.mp4")}},
		},
	}

	t.Run("table_wins_over_static_video_input", func(t *testing.T) {
		err := ratio_setting.UpdateVideoPriceByJSONString(`{
		  "doubao-seedance-2-0-260128": {"rows": [
		    {"resolution":"1080p","normal_price":1.0,"off_peak_price":1.0},
		    {"resolution":"720p","normal_price":0.8,"off_peak_price":0.8}]}
		}`)
		require.NoError(t, err)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", req)
		got := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{OriginModelName: model})
		// 命中表:seconds 系数(1080p 为锚点行无 size 系数),不含 video_input。
		assert.Equal(t, map[string]float64{"seconds": 10}, got)
	})

	t.Run("static_video_input_fallback_when_no_table", func(t *testing.T) {
		err := ratio_setting.UpdateVideoPriceByJSONString(`{}`)
		require.NoError(t, err)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", req)
		got := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{OriginModelName: model})
		// 1080p + 视频输入 → 31.0/46.0(内置表的既有语义不回归)。
		assert.Equal(t, map[string]float64{"video_input": 31.0 / 46.0}, got)
	})

	t.Run("static_size_only_resolves_tier", func(t *testing.T) {
		// 无按秒表 + 仅传 OpenAI size + 视频输入:分辨率归一 1080p 后静态表
		// 应选 31/46,与 convert 转发给上游的档位一致(CodeRabbit Major 回归)。
		sizeOnly := req
		sizeOnly.Resolution = ""
		sizeOnly.Size = "1920x1080"
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", sizeOnly)
		got := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{OriginModelName: model})
		assert.Equal(t, map[string]float64{"video_input": 31.0 / 46.0}, got)
	})

	t.Run("static_no_video_input_nil", func(t *testing.T) {
		noVideo := req
		noVideo.Content = nil
		noVideo.Resolution = "720p" // 720p 非视频输入 = 基准价 46,比率 1.0 → nil
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", noVideo)
		got := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{OriginModelName: model})
		assert.Nil(t, got)
	})
}

// TestConvertToRequestPayloadResolutionFromSize 锁定 OpenAI 风格 size 归一:
// 仅当 metadata 与顶层 resolution 均缺省时,size 归一到档位写入上游 resolution。
func TestConvertToRequestPayloadResolutionFromSize(t *testing.T) {
	adaptor := &TaskAdaptor{}

	tests := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want string
	}{
		{
			name: "size_pixels_to_1080p",
			req:  relaycommon.TaskSubmitReq{Model: "doubao-seedance-2-0-260128", Prompt: "x", Size: "1920x1080"},
			want: "1080p",
		},
		{
			name: "size_4k",
			req:  relaycommon.TaskSubmitReq{Model: "doubao-seedance-2-0-260128", Prompt: "x", Size: "3840x2160"},
			want: "4k",
		},
		{
			name: "top_resolution_wins_over_size",
			req:  relaycommon.TaskSubmitReq{Model: "doubao-seedance-2-0-260128", Prompt: "x", Resolution: "720p", Size: "1920x1080"},
			want: "720p",
		},
		{
			name: "metadata_resolution_wins_over_top_and_size",
			req: relaycommon.TaskSubmitReq{
				Model: "doubao-seedance-2-0-260128", Prompt: "x", Resolution: "720p", Size: "1920x1080",
				Metadata: map[string]interface{}{"resolution": "540p"},
			},
			want: "540p",
		},
		{
			name: "garbage_size_keeps_empty",
			req:  relaycommon.TaskSubmitReq{Model: "doubao-seedance-2-0-260128", Prompt: "x", Size: "fhd"},
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := adaptor.convertToRequestPayload(&tt.req)
			require.NoError(t, err)
			assert.Equal(t, tt.want, body.Resolution)
		})
	}
}

// Ark 的 duration:-1 是自动时长哨兵（由上游决定成片长度，实测 8~12s）。
// 成形链路必须把它原样下发：改成缺省 5 会让上游按固定 5 秒出片，客户端
// 拿不到自动时长语义。metadata.duration 优先于顶层 duration。
func TestConvertToRequestPayloadAutoDurationPassthrough(t *testing.T) {
	adaptor := &TaskAdaptor{}

	topLevel := relaycommon.TaskSubmitReq{
		Model:    "doubao-seedance-2-0-260128",
		Prompt:   "x",
		Duration: relaycommon.AutoTaskDurationSeconds,
	}
	body, err := adaptor.convertToRequestPayload(&topLevel)
	require.NoError(t, err)
	require.NotNil(t, body.Duration)
	assert.Equal(t, relaycommon.AutoTaskDurationSeconds, int(*body.Duration))

	metadata := relaycommon.TaskSubmitReq{
		Model:  "doubao-seedance-2-0-260128",
		Prompt: "x",
		Metadata: map[string]interface{}{
			"duration": float64(relaycommon.AutoTaskDurationSeconds),
		},
	}
	body, err = adaptor.convertToRequestPayload(&metadata)
	require.NoError(t, err)
	require.NotNil(t, body.Duration)
	assert.Equal(t, relaycommon.AutoTaskDurationSeconds, int(*body.Duration))
}

// 完成响应带回上游实际时长：doubao 的 succeeded 响应含顶层 duration。
// 自动时长任务的计费事实要带出 seconds，供完成结算按实际时长折算。
// 显式时长任务同样带出（与实际一致时结算为 no-op，不一致时按实际修正）。
func TestParseTaskResultReportsActualSeconds(t *testing.T) {
	adaptor := &TaskAdaptor{}

	taskInfo, err := adaptor.ParseTaskResult(nil, nil, []byte(`{"id":"t1","status":"succeeded","duration":12,"usage":{"completion_tokens":100}}`))
	require.NoError(t, err)
	require.NotNil(t, taskInfo.UsageFacts)
	assert.Equal(t, float64(12), taskInfo.UsageFacts["seconds"])
}

// 估算对自动时长必须给兜底值（缺省 5 秒），不能把 -1 当乘数。
func TestExtractUsageFactsAutoDurationEstimatesFallback(t *testing.T) {
	adaptor := &TaskAdaptor{}
	gin.SetMode(gin.TestMode)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
	context.Set("task_request", relaycommon.TaskSubmitReq{
		Model:    "doubao-seedance-2-0-260128",
		Prompt:   "x",
		Duration: relaycommon.AutoTaskDurationSeconds,
	})

	facts, err := adaptor.ExtractUsageFactsValidated(context, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}})
	require.NoError(t, err)
	require.NotNil(t, facts)
	assert.Equal(t, "720p", facts["resolution"])
	// 兜底 5 秒 × 2.0 的 720p 速率（21608.7 token/s）= 108044（向上取整）
	assert.Equal(t, float64(108044), facts["tokens"])
}
