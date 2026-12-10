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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ark 的 duration:-1 是自动时长哨兵（由上游按提示词决定成片长度，实测
// 8~12s）。三个入口都必须放行并原样上行：
//   - 原生 Ark 入口（createTask → metadata）：body.duration 原样透传
//   - /v1/videos（openai_video 解码 → buildSubmitRequest）：seconds=-1 不得
//     被拒绝，上行 body.duration 必须是 -1（不能被缺省 5 覆盖）
//   - openai_responses 解码：duration=-1 同样放行
//
// 其余负数与非整数仍然拒绝。
func TestDoubaoAutoDurationAcceptedAndPassedThrough(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-0-260128"

	submitBody := func(t *testing.T, requestBody map[string]any) map[string]any {
		t.Helper()
		value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"requestBody":   requestBody,
			"baseUrl":       "https://ark.cn-beijing.volces.com",
			"upstreamModel": model,
			"apiKey":        "sk-upstream",
		})
		require.NoError(t, err)
		return decodeAny(t, value)["body"].(map[string]any)
	}

	t.Run("native createTask keeps metadata duration -1", func(t *testing.T) {
		intent := decodeAny(t, callDoubaoNative(t, plugin, "createTask", map[string]any{
			"body": map[string]any{"kind": "json", "value": map[string]any{
				"model":    model,
				"duration": float64(-1),
				"content":  []any{map[string]any{"type": "text", "text": "p"}},
			}},
			"model": model,
		}))
		requestBody := intent["requestBody"].(map[string]any)
		metadata := requestBody["metadata"].(map[string]any)
		assert.Equal(t, float64(-1), metadata["duration"])
		assert.Equal(t, float64(-1), submitBody(t, requestBody)["duration"])
	})

	t.Run("openai_video decode accepts seconds -1", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "prompt": "p", "seconds": float64(-1)}},
			"model": model,
		})
		require.NoError(t, err)
		intent := decodeAny(t, value)
		assert.Equal(t, float64(-1), submitBody(t, intent["requestBody"].(map[string]any))["duration"])
	})

	t.Run("openai_video decode accepts duration -1", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "prompt": "p", "duration": float64(-1)}},
			"model": model,
		})
		require.NoError(t, err)
		intent := decodeAny(t, value)
		assert.Equal(t, float64(-1), submitBody(t, intent["requestBody"].(map[string]any))["duration"])
	})

	t.Run("openai_responses decode accepts duration -1", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "input": "p", "duration": float64(-1)}},
			"model": model,
		})
		require.NoError(t, err)
		intent := decodeAny(t, value)
		assert.Equal(t, float64(-1), submitBody(t, intent["requestBody"].(map[string]any))["duration"])
	})

	t.Run("other negative seconds stay rejected", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "prompt": "p", "seconds": float64(-2)}},
			"model": model,
		})
		require.Error(t, err)
	})

	t.Run("fractional auto duration stays rejected", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"body":  map[string]any{"kind": "json", "value": map[string]any{"model": model, "prompt": "p", "seconds": float64(-1.5)}},
			"model": model,
		})
		require.Error(t, err)
	})

	// 自动时长在计费侧按兜底 5 秒预估（与上行缺省一致），不能把 -1 当乘数。
	t.Run("extractUsage estimates fallback for auto duration", func(t *testing.T) {
		value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
			"model":         model,
			"upstreamModel": model,
			"requestBody":   map[string]any{"model": model, "prompt": "p", "duration": float64(-1)},
		})
		require.NoError(t, err)
		facts := decodeAny(t, value)
		assert.Equal(t, "720p", facts["resolution"])
		assert.Equal(t, float64(108000), facts["tokens"])
	})
}

// 完成响应里的实际时长必须作为 seconds 事实回报：自动时长任务的按秒计费
// 预扣是兜底估算，host 用这个事实按实际时长折算差额。
func TestDoubaoExtractUsageOnCompleteReportsSeconds(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	value, err := plugin.Engine.Call(t.Context(), "extractUsageOnComplete", map[string]any{}, map[string]any{}, map[string]any{
		"id":       "task_x",
		"status":   "succeeded",
		"duration": float64(12),
		"content":  map[string]any{"video_url": "https://example.com/v.mp4"},
		"usage":    map[string]any{"completion_tokens": float64(260000)},
	})
	require.NoError(t, err)
	facts := decodeAny(t, value)
	assert.Equal(t, float64(12), facts["seconds"])
	assert.Equal(t, float64(260000), facts["tokens"])

	// 没有 duration 字段时不上报 seconds（不能凭空造事实）。
	value, err = plugin.Engine.Call(t.Context(), "extractUsageOnComplete", map[string]any{}, map[string]any{}, map[string]any{
		"id":     "task_x",
		"status": "succeeded",
		"usage":  map[string]any{"completion_tokens": float64(260000)},
	})
	require.NoError(t, err)
	assert.NotContains(t, decodeAny(t, value), "seconds")
}
