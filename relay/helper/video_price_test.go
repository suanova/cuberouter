package helper

import (
	"net/http/httptest"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// beijing returns a fixed time instant expressed in Asia/Shanghai, so tests
// stay deterministic regardless of the machine's local timezone.
func beijing(layout, value string) time.Time {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	t, err := time.ParseInLocation(layout, value, loc)
	if err != nil {
		panic(err)
	}
	return t
}

// seedVideoPrice 写入与 vidu 价目表一致的管理员配置(分辨率 × 正常/错峰 USD/s)。
func seedVideoPrice(t *testing.T) {
	t.Helper()
	err := ratio_setting.UpdateVideoPriceByJSONString(`{
	  "viduq3-pro": {"rows": [
	    {"resolution":"1080p","normal_price":0.75,"off_peak_price":0.375},
	    {"resolution":"720p","normal_price":0.625,"off_peak_price":0.3125},
	    {"resolution":"540p","normal_price":0.28125,"off_peak_price":0.15625}]},
	  "viduq3-turbo": {"rows": [
	    {"resolution":"1080p","normal_price":0.40625,"off_peak_price":0.21875},
	    {"resolution":"720p","normal_price":0.375,"off_peak_price":0.1875},
	    {"resolution":"540p","normal_price":0.21875,"off_peak_price":0.125}]}
	}`)
	require.NoError(t, err)
}

func TestComputeVideoPriceRatiosUnconfiguredModel(t *testing.T) {
	// 未配置视频价格表的模型:不产生任何系数(计费按模型基础价,与插件默认行为一致)
	require.Nil(t, ComputeVideoPriceRatios(relaycommon.TaskSubmitReq{}, "viduq3-pro-fast", time.Now()))
}

func TestComputeVideoPriceRatios(t *testing.T) {
	seedVideoPrice(t)
	peak := beijing("2006-01-02 15:04:05", "2026-09-01 12:00:00")
	offpeak := beijing("2006-01-02 15:04:05", "2026-09-01 23:00:00")

	tests := []struct {
		name  string
		req   relaycommon.TaskSubmitReq
		model string
		now   time.Time
		want  map[string]float64
	}{
		{
			name:  "defaults_pro_720p",
			req:   relaycommon.TaskSubmitReq{},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name:  "defaults_turbo_720p",
			req:   relaycommon.TaskSubmitReq{},
			model: "viduq3-turbo",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 12.0 / 13.0},
		},
		{
			name:  "explicit_1080p_no_size_key",
			req:   relaycommon.TaskSubmitReq{Duration: 10, Size: "1080p"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 10},
		},
		{
			name:  "turbo_540p",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "540p"},
			model: "viduq3-turbo",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 7.0 / 13.0},
		},
		{
			name:  "uppercase_resolution_normalized",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "720P"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name:  "resolution_field_fallback_when_size_empty",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Resolution: "1080p"},
			model: "viduq3-turbo",
			now:   peak,
			want:  map[string]float64{"seconds": 5},
		},
		{
			name:  "duration_saturated_at_max",
			req:   relaycommon.TaskSubmitReq{Duration: 99999},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": relaycommon.MaxTaskDurationSeconds, "size": 5.0 / 6.0},
		},
		{
			name:  "negative_duration_falls_back",
			req:   relaycommon.TaskSubmitReq{Duration: -5},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name:  "seconds_string_fallback",
			req:   relaycommon.TaskSubmitReq{Seconds: "8", Size: "540p"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 8, "size": 3.0 / 8.0},
		},
		{
			name:  "unknown_resolution_conservative_1",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "4k"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5},
		},
		{
			name:  "offpeak_pro_720p_half",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "720p"},
			model: "viduq3-pro",
			now:   offpeak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0, "time": 0.5},
		},
		{
			name:  "offpeak_pro_540p_not_half",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "540p"},
			model: "viduq3-pro",
			now:   offpeak,
			want:  map[string]float64{"seconds": 5, "size": 3.0 / 8.0, "time": 5.0 / 9.0},
		},
		{
			name:  "offpeak_turbo_1080p_not_half",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "1080p"},
			model: "viduq3-turbo",
			now:   offpeak,
			want:  map[string]float64{"seconds": 5, "time": 7.0 / 13.0},
		},
		{
			name:  "offpeak_turbo_540p_not_half",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "540p"},
			model: "viduq3-turbo",
			now:   offpeak,
			want:  map[string]float64{"seconds": 5, "size": 7.0 / 13.0, "time": 4.0 / 7.0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ComputeVideoPriceRatios(tt.req, tt.model, tt.now)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestVideoResolutionTier(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "tier_360p", raw: "360p", want: "360p"},
		{name: "tier_480p", raw: "480p", want: "480p"},
		{name: "tier_540p", raw: "540p", want: "540p"},
		{name: "tier_720p", raw: "720p", want: "720p"},
		{name: "tier_768p", raw: "768p", want: "768p"},
		{name: "tier_768p_uppercase", raw: "768P", want: "768p"},
		{name: "tier_1080p", raw: "1080p", want: "1080p"},
		{name: "tier_2k", raw: "2k", want: "2k"},
		{name: "tier_2k_uppercase", raw: "2K", want: "2k"},
		{name: "tier_4k", raw: "4k", want: "4k"},
		{name: "tier_2160p_alias", raw: "2160p", want: "4k"},
		{name: "tier_uppercase_and_space", raw: " 720P ", want: "720p"},
		{name: "px_1080p", raw: "1920x1080", want: "1080p"},
		{name: "px_asterisk", raw: "1920*1080", want: "1080p"},
		{name: "px_portrait_1080p", raw: "1080x1920", want: "1080p"},
		{name: "px_4k", raw: "3840x2160", want: "4k"},
		{name: "px_ultrawide_4k", raw: "4096x2304", want: "4k"},
		{name: "px_720p", raw: "1280x720", want: "720p"},
		{name: "px_480p", raw: "854x480", want: "480p"},
		{name: "px_540p", raw: "960x540", want: "540p"},
		{name: "px_360_content_480_tier", raw: "640x360", want: "480p"},
		{name: "px_360p", raw: "320x240", want: "360p"},
		{name: "empty", raw: "", want: ""},
		{name: "garbage_label", raw: "fhd", want: ""},
		{name: "garbage_single_dimension", raw: "1920", want: ""},
		{name: "garbage_no_width", raw: "x1080", want: ""},
		{name: "garbage_bad_width", raw: "abcx1080", want: ""},
		{name: "garbage_negative", raw: "-1920x1080", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, VideoResolutionTier(tt.raw))
		})
	}
}

func TestComputeVideoPriceRatiosForTaskSubmit(t *testing.T) {
	seedVideoPrice(t)
	peak := beijing("2006-01-02 15:04:05", "2026-09-01 12:00:00")
	offpeak := beijing("2006-01-02 15:04:05", "2026-09-01 23:00:00")

	tests := []struct {
		name  string
		req   relaycommon.TaskSubmitReq
		model string
		now   time.Time
		want  map[string]float64
	}{
		{
			name:  "no_table_nil",
			req:   relaycommon.TaskSubmitReq{Duration: 5},
			model: "viduq3-pro-fast",
			now:   peak,
			want:  nil,
		},
		{
			name:  "metadata_duration_float64_wins",
			req:   relaycommon.TaskSubmitReq{Duration: 3, Metadata: map[string]interface{}{"duration": float64(10)}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 10, "size": 5.0 / 6.0},
		},
		{
			name:  "metadata_duration_int_wins",
			req:   relaycommon.TaskSubmitReq{Duration: 3, Metadata: map[string]interface{}{"duration": int(12)}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 12, "size": 5.0 / 6.0},
		},
		{
			name:  "metadata_duration_string_wins",
			req:   relaycommon.TaskSubmitReq{Duration: 3, Metadata: map[string]interface{}{"duration": "8"}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 8, "size": 5.0 / 6.0},
		},
		{
			name:  "metadata_duration_invalid_ignored",
			req:   relaycommon.TaskSubmitReq{Duration: 6, Metadata: map[string]interface{}{"duration": "abc"}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 6, "size": 5.0 / 6.0},
		},
		{
			name:  "metadata_resolution_overrides_top_and_size",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Resolution: "720p", Size: "1920x1080", Metadata: map[string]interface{}{"resolution": "540p"}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 3.0 / 8.0},
		},
		{
			name:  "top_resolution_beats_size",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Resolution: "720p", Size: "1920x1080"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name:  "size_pixels_anchor_row",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "1920x1080"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5},
		},
		{
			name:  "size_pixels_540p_tier",
			req:   relaycommon.TaskSubmitReq{Duration: 5, Size: "960x540"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5, "size": 3.0 / 8.0},
		},
		{
			name:  "size_garbage_conservative_no_size_ratio",
			req:   relaycommon.TaskSubmitReq{Size: "fhd"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 5},
		},
		{
			name:  "seconds_string_fallback",
			req:   relaycommon.TaskSubmitReq{Seconds: "7", Size: "720p"},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": 7, "size": 5.0 / 6.0},
		},
		{
			name:  "duration_saturated_at_max",
			req:   relaycommon.TaskSubmitReq{Metadata: map[string]interface{}{"duration": float64(99999)}},
			model: "viduq3-pro",
			now:   peak,
			want:  map[string]float64{"seconds": relaycommon.MaxTaskDurationSeconds, "size": 5.0 / 6.0},
		},
		{
			name:  "offpeak_default_720p_half",
			req:   relaycommon.TaskSubmitReq{},
			model: "viduq3-pro",
			now:   offpeak,
			want:  map[string]float64{"seconds": 5, "size": 5.0 / 6.0, "time": 0.5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ComputeVideoPriceRatiosForTaskSubmit(tt.req, tt.model, tt.now, true)
			assert.Equal(t, tt.want, got)
		})
	}
}

// seedVideoPriceContextModel 写入 off_peak == normal 的独立模型,让依赖
// time.Now() 的 FromTaskContext 断言在任意运行时刻(含北京时间 22:00–8:00 的
// 错峰窗口)都确定。表整体 ReplaceAll,各测试自行 seed 后使用,互不依赖顺序。
func seedVideoPriceContextModel(t *testing.T) {
	t.Helper()
	err := ratio_setting.UpdateVideoPriceByJSONString(`{
	  "ut-video-price-context": {"rows": [
	    {"resolution":"1080p","normal_price":1.0,"off_peak_price":1.0},
	    {"resolution":"720p","normal_price":0.8,"off_peak_price":0.8},
	    {"resolution":"540p","normal_price":0.4,"off_peak_price":0.4}]}
	}`)
	require.NoError(t, err)
}

func TestVideoPriceRatiosFromTaskContext(t *testing.T) {
	seedVideoPriceContextModel(t)
	const model = "ut-video-price-context"

	t.Run("request_from_context", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Duration: 10, Size: "1920x1080"})
		got := VideoPriceRatiosFromTaskContext(c, model, true)
		assert.Equal(t, map[string]float64{"seconds": 10}, got)
	})

	t.Run("metadata_overlay", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{
			Duration: 2,
			Metadata: map[string]interface{}{"duration": float64(9), "resolution": "540p"},
		})
		got := VideoPriceRatiosFromTaskContext(c, model, true)
		assert.Equal(t, map[string]float64{"seconds": 9, "size": 0.4}, got)
	})

	t.Run("no_table_nil", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Duration: 5})
		got := VideoPriceRatiosFromTaskContext(c, "ut-video-price-context-unconfigured", true)
		assert.Nil(t, got)
	})

	t.Run("missing_task_request_defaults_without_panic", func(t *testing.T) {
		// 构造上不可达(适配器 Validate* 总是写入请求);断言护栏按缺省参数推导而非 panic。
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		got := VideoPriceRatiosFromTaskContext(c, model, true)
		assert.Equal(t, map[string]float64{"seconds": 5, "size": 0.8}, got)
	})
}

// Ark 会执行 text 项里的 --resolution/--rs 参数后缀（实测：顶层 resolution
// 胜过后缀、首个出现的键生效、键名大小写敏感、值大小写不敏感、
// --resolution=value 等号形式不生效）。Go 任务适配器（doubao/astraflow）
// 共用本 helper 推导按秒计费系数：顶层缺省时必须按同一口径读后缀，
// 否则 text 内指定的高档位按缺省 720p 计费（实测 1080p 出片只收 720p 的钱）。
func TestComputeVideoPriceRatiosForTaskSubmitReadsArkTextResolutionSuffix(t *testing.T) {
	seedVideoPrice(t)
	peak := beijing("2006-01-02 15:04:05", "2026-09-01 12:00:00")

	tests := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want map[string]float64
	}{
		{
			name: "suffix 1080p drives the size ratio",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("猫咪奔跑 --resolution 1080p")}},
			},
			want: map[string]float64{"seconds": 5},
		},
		{
			name: "alias --rs",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("猫咪奔跑 --rs 1080p")}},
			},
			want: map[string]float64{"seconds": 5},
		},
		{
			name: "first suffix wins",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("p --resolution 1080p --rs 720p")}},
			},
			want: map[string]float64{"seconds": 5},
		},
		{
			name: "first suffix wins reversed",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("p --rs 720p --resolution 1080p")}},
			},
			want: map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name: "top-level resolution beats suffix",
			req: relaycommon.TaskSubmitReq{
				Duration:   5,
				Resolution: "720p",
				Content:    []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("p --resolution 1080p")}},
			},
			want: map[string]float64{"seconds": 5, "size": 5.0 / 6.0},
		},
		{
			name: "metadata resolution beats suffix",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Metadata: map[string]interface{}{
					"resolution": "540p",
					"content":    []interface{}{map[string]interface{}{"type": "text", "text": "p --resolution 1080p"}},
				},
			},
			want: map[string]float64{"seconds": 5, "size": 3.0 / 8.0},
		},
		{
			name: "text prompt suffix on legacy prompt field",
			req: relaycommon.TaskSubmitReq{
				Duration: 5,
				Prompt:   "p --resolution 1080p",
			},
			want: map[string]float64{"seconds": 5},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ComputeVideoPriceRatiosForTaskSubmit(tt.req, "viduq3-pro", peak, true)
			assert.Equal(t, tt.want, got)
		})
	}
}

// 后缀解析只对确认执行该语法的上游启用（doubao/Ark）：wan/kling 等方言不
// 解析 text 后缀、按各自显式缺省档出片，按后缀取档位会把正确的 720p 收费
// 变成 1080p（按次计费成功任务不补差）。
func TestComputeVideoPriceRatiosForTaskSubmitSuffixOnlyForArkPaths(t *testing.T) {
	seedVideoPrice(t)
	peak := beijing("2006-01-02 15:04:05", "2026-09-01 12:00:00")

	req := relaycommon.TaskSubmitReq{
		Duration: 5,
		Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("猫咪奔跑 --rs 1080p")}},
	}

	// Ark 路径：后缀生效，1080p 是锚点档，无 size 系数。
	ark := ComputeVideoPriceRatiosForTaskSubmit(req, "viduq3-pro", peak, true)
	assert.Equal(t, map[string]float64{"seconds": 5}, ark)

	// 非 Ark 路径（如 astraflow 的 wan 方言）：忽略后缀，按缺省 720p 档计。
	nonArk := ComputeVideoPriceRatiosForTaskSubmit(req, "viduq3-pro", peak, false)
	assert.Equal(t, map[string]float64{"seconds": 5, "size": 5.0 / 6.0}, nonArk)
}

// metadata.content 存在时整体覆盖顶层 content（convertToRequestPayload 的
// UnmarshalMetadata 语义）：后缀解析必须跟随生效 content，否则顶层旧文本里
// 的档位会覆盖实际下发的 metadata 内容。
func TestComputeVideoPriceRatiosForTaskSubmitSuffixFollowsEffectiveContent(t *testing.T) {
	seedVideoPrice(t)
	peak := beijing("2006-01-02 15:04:05", "2026-09-01 12:00:00")

	// 顶层要求 1080p，metadata.content 实际下发 720p：按 720p 计。
	req := relaycommon.TaskSubmitReq{
		Duration: 5,
		Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("p --resolution 1080p")}},
		Metadata: map[string]interface{}{
			"content": []interface{}{map[string]interface{}{"type": "text", "text": "p --resolution 720p"}},
		},
	}
	got := ComputeVideoPriceRatiosForTaskSubmit(req, "viduq3-pro", peak, true)
	assert.Equal(t, map[string]float64{"seconds": 5, "size": 5.0 / 6.0}, got)

	// 顶层 720p，metadata.content 实际下发 1080p：按 1080p 计。
	req = relaycommon.TaskSubmitReq{
		Duration: 5,
		Content:  []relaycommon.TaskContentItem{{Type: "text", Text: lo.ToPtr("p --resolution 720p")}},
		Metadata: map[string]interface{}{
			"content": []interface{}{map[string]interface{}{"type": "text", "text": "p --resolution 1080p"}},
		},
	}
	got = ComputeVideoPriceRatiosForTaskSubmit(req, "viduq3-pro", peak, true)
	assert.Equal(t, map[string]float64{"seconds": 5}, got)
}
