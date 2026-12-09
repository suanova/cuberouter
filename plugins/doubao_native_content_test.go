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

package plugins_test

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadDoubaoPlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source("doubao")
	require.NoError(t, err)
	registry := jsplugin.NewRegistry()
	plugin, err := registry.RegisterFactory(source, jsplugin.Options{Key: "doubao"})
	require.NoError(t, err)
	return plugin
}

func callDoubaoNative(t *testing.T, plugin *jsplugin.LoadedPlugin, hook string, args ...any) any {
	t.Helper()
	value, err := plugin.Engine.CallMember(t.Context(), "native", hook, args...)
	require.NoError(t, err)
	return value
}

func decodeAny(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	return decoded
}

// 用户在 /doubao/api/v3/contents/generations/tasks 上按其原生 Ark 语义提交
// content 数组。任务体（kind=submit 的 requestBody）里的 content 必须原样
// 保留交给上游建筑端：含 role 标注（first_frame / reference_image 等）的
// 内容项、asset:// 素材引用、以及多个 text 项的顺序都不能被插件改写、合并
// 或重排——上游只认客户端给出的这种形态。
func TestDoubaoNativeCreateTaskKeepsClientArkContentVerbatim(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-5-260628"
	content := []any{
		map[string]any{"type": "text", "text": "镜头一：猫咪在草地上奔跑"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "asset://asset-2026-01-01-abc"}, "role": "reference_image"},
		map[string]any{"type": "text", "text": "镜头二：镜头缓慢推进"},
		map[string]any{"type": "video_url", "video_url": map[string]any{"url": "asset://asset-2026-01-02-def"}, "role": "reference_video"},
	}

	intent := decodeAny(t, callDoubaoNative(t, plugin, "createTask", map[string]any{
		"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "content": content}},
		"model": model,
	}))

	assert.Equal(t, "submit", intent["kind"])
	requestBody, ok := intent["requestBody"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, content, requestBody["content"], "createTask 的 requestBody.content 必须原样透传")
}

// 同上，但走 buildSubmitRequest（真正的上行请求构建）：createTask 把客户端
// Ark 内容数组放进 requestBody.content，构建上行请求时必须逐项原样保留。
func TestDoubaoBuildSubmitRequestPreservesClientContent(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-5-260628"
	content := []any{
		map[string]any{"type": "text", "text": "猫咪在草地上奔跑"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "asset://asset-abc"}, "role": "first_frame"},
	}

	submit := func(requestBody map[string]any) map[string]any {
		value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"requestBody":   requestBody,
			"baseUrl":       "https://ark.cn-beijing.volces.com",
			"upstreamModel": model,
			"apiKey":        "sk-upstream",
		})
		require.NoError(t, err)
		return decodeAny(t, value)["body"].(map[string]any)
	}

	body := submit(map[string]any{
		"model":    model,
		"prompt":   "猫咪在草地上奔跑",
		"content":  content,
		"metadata": map[string]any{"content": content},
	})
	assert.Equal(t, content, body["content"], "客户端给定的 content 数组不得被拆分或重排")

	// 缺省时长：与按秒预扣（缺省 5 秒）及 Go doubao 适配器一致，显式下发 5。
	assert.Equal(t, float64(5), body["duration"])

	// frames 与 duration 互斥：客户端用 frames 表达时长时不得注入 duration。
	body = submit(map[string]any{
		"model":    model,
		"prompt":   "猫咪在草地上奔跑",
		"metadata": map[string]any{"frames": float64(120)},
	})
	assert.NotContains(t, body, "duration")

	// OpenAI /v1/videos 的时长在顶层 duration（不进 metadata），上行与计费都按它
	// 走：不得被缺省 5 秒覆盖。
	body = submit(map[string]any{
		"model":    model,
		"prompt":   "猫咪在草地上奔跑",
		"duration": float64(10),
	})
	assert.Equal(t, float64(10), body["duration"])

	// metadata.duration 由 metadata 原样并入 body，缺省逻辑不应覆盖它。
	body = submit(map[string]any{
		"model":    model,
		"prompt":   "猫咪在草地上奔跑",
		"metadata": map[string]any{"duration": float64(8)},
	})
	assert.Equal(t, float64(8), body["duration"])

	// content: [] 是"没有原生内容"的语义：必须落回合成分支，保留 prompt 与 images。
	body = submit(map[string]any{
		"model":   model,
		"prompt":  "猫咪在草地上奔跑",
		"images":  []any{"https://cdn.example/first.png"},
		"content": []any{},
	})
	assert.Equal(t, []any{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://cdn.example/first.png"}},
		map[string]any{"type": "text", "text": "猫咪在草地上奔跑"},
	}, body["content"])
}

// 无法解析分辨率时按 720p 计费：必须与 Ark 缺省档一致（按次计费不做差额结算，
// 缺省档偏差就是系统性多收/少收）。
func TestDoubaoExtractUsageDefaultsResolutionTo720p(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
		"model":       "doubao-seedance-2-5-260628",
		"requestBody": map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "p", "metadata": map[string]any{}},
	})
	require.NoError(t, err)
	facts := decodeAny(t, value)
	assert.Equal(t, "720p", facts["resolution"])
	// 缺省时长必须与 buildSubmitRequest 一致（5 秒）：15 秒估算会让预扣按 3 倍
	// token 占额，把本可支付的请求挡在提交前。
	// 720p 5s = 5 × 1280 × 720 × 24 / 1024 = 108000
	assert.Equal(t, float64(108000), facts["tokens"])

	value, err = plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
		"model": "doubao-seedance-2-5-260628",
		"requestBody": map[string]any{
			"model":    "doubao-seedance-2-5-260628",
			"metadata": map[string]any{"resolution": "1920x1080"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "1080p", decodeAny(t, value)["resolution"])
}

// 原生入口同样拒绝小数时长：上行会被 parseInt 截断成整数秒，按秒计费却
// 按 round 进位（12.5 → 13 秒），两边口径必然错位。
func TestDoubaoNativeCreateTaskRejectsFractionalDuration(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-5-260628"
	_, err := plugin.Engine.CallMember(t.Context(), "native", "createTask", map[string]any{
		"body": map[string]any{"kind": "json", "value": map[string]any{
			"model":    model,
			"duration": float64(12.5),
			"content":  []any{map[string]any{"type": "text", "text": "p"}},
		}},
		"model": model,
	})
	require.ErrorContains(t, err, "integer")
}

// /v1/videos 解码入口拒绝会造就"上行一套、计费一套"的时长形态：小数秒/
// 时长（上行 parseInt 截断、计费 UnmarshalJSON 拒收后落缺省 5 秒）与
// seconds/duration 相互冲突（插件上行优先 seconds，按秒计费优先 duration）。
func TestDoubaoOpenAIVideoDecodeRejectsAmbiguousDuration(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	decode := func(body map[string]any) (any, error) {
		return plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": body},
			"model": "doubao-seedance-2-5-260628",
		})
	}

	_, err := decode(map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "p", "duration": 12.5})
	require.ErrorContains(t, err, "integer")

	_, err = decode(map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "p", "seconds": 10, "duration": 5})
	require.ErrorContains(t, err, "must match")

	value, err := decode(map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "p", "seconds": 10, "duration": 10})
	require.NoError(t, err)
	requestBody, ok := decodeAny(t, value)["requestBody"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(10), requestBody["seconds"])

	value, err = decode(map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "p", "duration": 10})
	require.NoError(t, err)
	requestBody, ok = decodeAny(t, value)["requestBody"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(10), requestBody["duration"])
}

// 查询在任务没有缓存上游响应体（提交后首轮轮询之前，data 只有上游的 id）
// 时必须返回火山格式的状态字段，而不是只有一个 id：status 映射到内部取值，
// 失败时带 error。
func TestDoubaoNativeTaskStatusWithoutCachedBody(t *testing.T) {
	plugin := loadDoubaoPlugin(t)

	status := decodeAny(t, callDoubaoNative(t, plugin, "taskStatus", map[string]any{}, map[string]any{
		"task_id": "task_public",
		"status":  "IN_PROGRESS",
		"data":    map[string]any{"id": "task_upstream"},
	}))
	assert.Equal(t, "task_public", status["id"])
	assert.Equal(t, "running", status["status"])

	failed := decodeAny(t, callDoubaoNative(t, plugin, "taskStatus", map[string]any{}, map[string]any{
		"task_id":     "task_public",
		"status":      "FAILURE",
		"fail_reason": "upstream failed",
	}))
	errorValue, ok := failed["error"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "upstream failed", errorValue["message"])
}

// 成功任务（缓存的上游响应体）按火山格式回显 content.video_url 与
// usage.completion_tokens；查询一律以公开任务 ID 呈现。
func TestDoubaoNativeTaskStatusEchoesUpstreamShape(t *testing.T) {
	plugin := loadDoubaoPlugin(t)

	status := decodeAny(t, callDoubaoNative(t, plugin, "taskStatus", map[string]any{}, map[string]any{
		"task_id": "task_public",
		"status":  "SUCCESS",
		"data": map[string]any{
			"id":           "task_upstream",
			"status":       "succeeded",
			"content":      map[string]any{"video_url": "https://cdn.example/video.mp4"},
			"usage":        map[string]any{"completion_tokens": float64(216900), "total_tokens": float64(216900)},
			"duration":     float64(10),
			"resolution":   "720p",
			"service_tier": "default",
		},
	}))
	assert.Equal(t, "task_public", status["id"])
	assert.Equal(t, "succeeded", status["status"])
	content, ok := status["content"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "https://cdn.example/video.mp4", content["video_url"])
	usage, ok := status["usage"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(216900), usage["completion_tokens"])
}
