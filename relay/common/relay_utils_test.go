package common

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeURLForLogMasksSensitiveQueryValues(t *testing.T) {
	rawURL := "https://example.test/v1beta/models/gemini:streamGenerateContent?alt=sse&key=sk-secret&access_token=ya29-secret&api-version=2024-02-01"

	got := SanitizeURLForLog(rawURL)

	assert.NotContains(t, got, "sk-secret")
	assert.NotContains(t, got, "ya29-secret")
	parsedURL, err := url.Parse(got)
	require.NoError(t, err)
	query := parsedURL.Query()
	assert.Equal(t, "***masked***", query.Get("key"))
	assert.Equal(t, "***masked***", query.Get("access_token"))
	assert.Equal(t, "sse", query.Get("alt"))
	assert.Equal(t, "2024-02-01", query.Get("api-version"))
}

func TestSanitizeURLForLogMasksAWSAndSecretLikeQueryKeys(t *testing.T) {
	rawURL := "https://example.test/path?X-Amz-Credential=credential&X-Amz-Signature=signature&session_token=session&client_secret=secret&model=gpt-test"

	got := SanitizeURLForLog(rawURL)

	assert.NotContains(t, got, "X-Amz-Credential=credential")
	assert.NotContains(t, got, "X-Amz-Signature=signature")
	assert.NotContains(t, got, "session_token=session")
	assert.NotContains(t, got, "client_secret=secret")
	parsedURL, err := url.Parse(got)
	require.NoError(t, err)
	query := parsedURL.Query()
	assert.Equal(t, "***masked***", query.Get("X-Amz-Credential"))
	assert.Equal(t, "***masked***", query.Get("X-Amz-Signature"))
	assert.Equal(t, "***masked***", query.Get("session_token"))
	assert.Equal(t, "***masked***", query.Get("client_secret"))
	assert.Equal(t, "gpt-test", query.Get("model"))
}

func TestSanitizeURLForLogKeepsURLWithoutSensitiveQuery(t *testing.T) {
	rawURL := "https://example.test/v1/chat/completions?api-version=2024-02-01&alt=sse"

	got := SanitizeURLForLog(rawURL)

	assert.Equal(t, rawURL, got)
}

func TestValidateMultipartDirectNormalizesImageField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := strings.NewReader(`{"model":"wan2.7-i2v","prompt":"animate","image":" https://example.com/first.png "}`)
	request := httptest.NewRequest(http.MethodPost, "/v1/video/generations", body)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	info := &RelayInfo{
		TaskRelayInfo: &TaskRelayInfo{},
	}

	taskErr := ValidateMultipartDirect(context, info)

	require.Nil(t, taskErr)
	storedReq, err := GetTaskRequest(context)
	require.NoError(t, err)
	require.Equal(t, []string{"https://example.com/first.png"}, storedReq.Images)
	require.Equal(t, constant.TaskActionImageToVideo, info.Action)
}

// TestTaskDurationBounds guards the billing invariant that user-supplied
// video duration (a quota multiplier via OtherRatio "seconds") is bounded, so
// it can never overflow quota calculation into a negative charge.
func TestTaskDurationBounds(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newContext := func(t *testing.T, body string) (*gin.Context, *RelayInfo) {
		request := httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = request
		return context, &RelayInfo{TaskRelayInfo: &TaskRelayInfo{}}
	}

	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{
			name:    "huge duration is rejected",
			body:    `{"model":"sora-2","prompt":"a cat","duration":9999999999}`,
			wantErr: true,
		},
		{
			name:    "huge seconds string is rejected",
			body:    `{"model":"sora-2","prompt":"a cat","seconds":"9999999999"}`,
			wantErr: true,
		},
		{
			name:    "negative duration is rejected",
			body:    `{"model":"sora-2","prompt":"a cat","duration":-8}`,
			wantErr: true,
		},
		{
			name: "normal duration is accepted",
			body: `{"model":"sora-2","prompt":"a cat","seconds":"8"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+" (multipart direct)", func(t *testing.T) {
			context, info := newContext(t, tt.body)
			taskErr := ValidateMultipartDirect(context, info)
			if tt.wantErr {
				require.NotNil(t, taskErr)
				require.Equal(t, "invalid_seconds", taskErr.Code)
			} else {
				require.Nil(t, taskErr)
			}
		})
		t.Run(tt.name+" (basic task request)", func(t *testing.T) {
			context, info := newContext(t, tt.body)
			taskErr := ValidateBasicTaskRequest(context, info, constant.TaskActionImageToVideo)
			if tt.wantErr {
				require.NotNil(t, taskErr)
				require.Equal(t, "invalid_seconds", taskErr.Code)
			} else {
				require.Nil(t, taskErr)
			}
		})
	}
}

// TestValidateBasicTaskRequestArkContentGating 保护 content 字段的按渠道
// 准入契约：Ark 风格渠道（doubao/astraflow）接受 content 数组并从 text 项
// 回填 prompt；其余渠道必须显式拒绝，避免参考视频/音频被静默丢弃却照常计费。
func TestValidateBasicTaskRequestArkContentGating(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newContext := func(body string) (*gin.Context, *RelayInfo) {
		request := httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = request
		return context, &RelayInfo{TaskRelayInfo: &TaskRelayInfo{}}
	}

	t.Run("content accepted and prompt backfilled on ark channel", func(t *testing.T) {
		context, info := newContext(`{"model":"doubao-seedance-2-0-260128","duration":10,"content":[{"type":"text","text":"dance like this"},{"type":"video_url","video_url":{"url":"https://example.com/ref.mp4"},"role":"reference_video"}]}`)
		taskErr := ValidateBasicTaskRequestWithArkContent(context, info, constant.TaskActionGenerate)
		require.Nil(t, taskErr)

		storedReq, err := GetTaskRequest(context)
		require.NoError(t, err)
		require.Len(t, storedReq.Content, 2)
		assert.Equal(t, "reference_video", *storedReq.Content[1].Role)
		assert.Equal(t, "dance like this", storedReq.Prompt)
		assert.Equal(t, 10, storedReq.Duration)
	})

	t.Run("explicit prompt is not overwritten by content text", func(t *testing.T) {
		context, info := newContext(`{"model":"doubao-seedance-2-0-260128","prompt":"keep me","content":[{"type":"text","text":"other prompt"}]}`)
		taskErr := ValidateBasicTaskRequestWithArkContent(context, info, constant.TaskActionGenerate)
		require.Nil(t, taskErr)

		storedReq, err := GetTaskRequest(context)
		require.NoError(t, err)
		assert.Equal(t, "keep me", storedReq.Prompt)
	})

	t.Run("content rejected on non-ark channel", func(t *testing.T) {
		context, info := newContext(`{"model":"sora-2","prompt":"a cat","content":[{"type":"text","text":"a cat"}]}`)
		taskErr := ValidateBasicTaskRequest(context, info, constant.TaskActionGenerate)
		require.NotNil(t, taskErr)
		assert.Equal(t, "invalid_request", taskErr.Code)
	})

	t.Run("content rejected on multipart direct channels", func(t *testing.T) {
		context, info := newContext(`{"model":"sora-2","prompt":"a cat","content":[{"type":"text","text":"a cat"}]}`)
		taskErr := ValidateMultipartDirect(context, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, "invalid_request", taskErr.Code)
	})
}

// 插件原生入口（/doubao/... 等）把请求体以原始 JSON 形态写进 task_request，
// 其中的 seconds 由插件归一为数字（与 OpenAI /v1/videos 一致）。结构体断言
// 失败后走 JSON 往返，TaskSubmitReq.Seconds 是 string，数字秒数会让整个
// 请求被 "invalid task request type" 拒绝（Seedance 带 duration 的提交是首次
// 触达该路径的真实场景）。这里锁定数字与字符串两种秒数都能解析成语义一致的请求。
func TestGetTaskRequestCoercedAcceptsNumericSeconds(t *testing.T) {
	newContext := func(body string) *gin.Context {
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		request := httptest.NewRequest(http.MethodPost, "/doubao/api/v3/contents/generations/tasks", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		context.Request = request
		var stored any
		require.NoError(t, common.UnmarshalJsonStr(body, &stored))
		context.Set("task_request", stored)
		return context
	}

	context := newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"seconds":5}`)
	req, err := GetTaskRequestCoerced(context)
	require.NoError(t, err)
	assert.Equal(t, "5", req.Seconds)

	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"seconds":"7"}`)
	req, err = GetTaskRequestCoerced(context)
	require.NoError(t, err)
	assert.Equal(t, "7", req.Seconds)

	// 既非字符串也非整数（12.5）不能静默成功返回空 Seconds：计费会按缺省 5 秒
	// 预扣，而上行按 12 秒出片。显式拒绝，与改动前数字 seconds 被拒行为一致。
	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"seconds":12.5}`)
	_, err = GetTaskRequestCoerced(context)
	require.Error(t, err)

	// duration 同理：小数会被静默丢弃（Duration=0 → 计费缺省 5 秒），必须拒绝；
	// 整数字符串与整数都应接受。
	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"duration":12.5}`)
	_, err = GetTaskRequestCoerced(context)
	require.Error(t, err)

	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"duration":10}`)
	req, err = GetTaskRequestCoerced(context)
	require.NoError(t, err)
	assert.Equal(t, 10, req.Duration)

	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"duration":"9"}`)
	req, err = GetTaskRequestCoerced(context)
	require.NoError(t, err)
	assert.Equal(t, 9, req.Duration)

	// seconds 与 duration 冲突时上行（插件取 seconds）与计费（取 duration）
	// 会各按一套时长结算，必须拒绝；相等则放行。
	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"seconds":10,"duration":5}`)
	_, err = GetTaskRequestCoerced(context)
	require.Error(t, err)

	context = newContext(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"p"}],"seconds":"10","duration":10}`)
	req, err = GetTaskRequestCoerced(context)
	require.NoError(t, err)
	assert.Equal(t, "10", req.Seconds)
	assert.Equal(t, 10, req.Duration)

	// duration:-1 是自动时长语义（kling 等），与 seconds 并存不算冲突。
	context = newContext(`{"model":"kling-v3","prompt":"p","seconds":"5","duration":-1}`)
	_, err = GetTaskRequestCoerced(context)
	require.NoError(t, err)
}

// Ark 视频模型支持 duration:-1（自动时长，由模型决定成片长度，实测 8~12s）。
// -1 只在 Ark 风格渠道（doubao/astraflow）放行：它不是计费乘数，而是"交给
// 上游决定"的哨兵；其余渠道（sora 等）保持拒绝，避免把无效值静默改写。
func TestTaskDurationAutoSentinel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newContext := func(body string) (*gin.Context, *RelayInfo) {
		request := httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = request
		return context, &RelayInfo{TaskRelayInfo: &TaskRelayInfo{}}
	}

	tests := []struct {
		name               string
		body               string
		arrow              bool // true = Ark 风格渠道入口
		wantErr            bool
		wantDurationStored int
	}{
		{
			name:               "auto duration accepted on ark channel",
			body:               `{"model":"doubao-seedance-2-0-260128","prompt":"a cat","duration":-1}`,
			arrow:              true,
			wantDurationStored: -1,
		},
		{
			name:    "auto duration rejected on non-ark channel",
			body:    `{"model":"sora-2","prompt":"a cat","duration":-1}`,
			wantErr: true,
		},
		{
			name:    "other negative durations stay rejected on ark channel",
			body:    `{"model":"doubao-seedance-2-0-260128","prompt":"a cat","duration":-2}`,
			wantErr: true,
		},
		{
			name:    "huge duration stays rejected on ark channel",
			body:    `{"model":"doubao-seedance-2-0-260128","prompt":"a cat","duration":9999999999}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			context, info := newContext(tt.body)
			var taskErr *taskdto.TaskError
			if tt.arrow {
				taskErr = ValidateBasicTaskRequestWithArkContent(context, info, constant.TaskActionGenerate)
			} else {
				taskErr = ValidateBasicTaskRequest(context, info, constant.TaskActionGenerate)
			}
			if tt.wantErr {
				require.NotNil(t, taskErr)
				return
			}
			require.Nil(t, taskErr)
			stored, err := GetTaskRequest(context)
			require.NoError(t, err)
			require.Equal(t, tt.wantDurationStored, stored.Duration)
		})
	}
}

// 自动时长（duration:-1）的识别口径必须与校验/成形/计费三处一致：
// 顶层 duration、seconds 字符串，以及 Ark 原生入口放进 metadata.duration 的
// 形态都要识别。识别结果用于给任务打 AutoDuration 标记——完成时按上游实际
// 时长结算，缺少标记就会把自动时长请求变成系统性少收。
func TestTaskRequestsAutoDuration(t *testing.T) {
	tests := []struct {
		name string
		req  TaskSubmitReq
		want bool
	}{
		{
			name: "top-level duration -1",
			req:  TaskSubmitReq{Duration: -1},
			want: true,
		},
		{
			name: "seconds string -1",
			req:  TaskSubmitReq{Seconds: "-1"},
			want: true,
		},
		{
			name: "metadata duration -1",
			req:  TaskSubmitReq{Metadata: map[string]interface{}{"duration": float64(-1)}},
			want: true,
		},
		{
			name: "metadata duration string -1",
			req:  TaskSubmitReq{Metadata: map[string]interface{}{"duration": "-1"}},
			want: true,
		},
		{
			name: "explicit duration",
			req:  TaskSubmitReq{Duration: 8},
			want: false,
		},
		{
			name: "metadata duration overrides explicit top-level",
			req:  TaskSubmitReq{Duration: 8, Metadata: map[string]interface{}{"duration": float64(-1)}},
			want: true,
		},
		{
			// doubao 插件顶层 duration 优先于 metadata.duration：顶层 -1 时
			// 上游收到的是自动时长，打标不能因 metadata 显式值而漏掉。
			name: "explicit metadata with auto top-level",
			req:  TaskSubmitReq{Duration: -1, Metadata: map[string]interface{}{"duration": float64(8)}},
			want: true,
		},
		{
			name: "absent duration",
			req:  TaskSubmitReq{},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, TaskRequestsAutoDuration(tt.req))
		})
	}
}
