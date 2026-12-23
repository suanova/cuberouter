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

// Ark 会执行 text 项里的 --resolution/--rs 参数后缀（实测：顶层 resolution
// 缺省时生效、首个出现的键生效、键名大小写敏感、值大小写不敏感、
// --resolution=value 等号形式不生效）。计费必须按同一口径解析，否则 text
// 内指定的高档位会按缺省 720p 少收（按次计费成功任务不做差额结算）。
func TestDoubaoExtractUsageReadsArkTextResolutionSuffix(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-0-260128"

	facts := func(t *testing.T, requestBody map[string]any) map[string]any {
		t.Helper()
		value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
			"model":         model,
			"upstreamModel": model,
			"requestBody":   requestBody,
		})
		require.NoError(t, err)
		return decodeAny(t, value)
	}

	cases := []struct {
		name   string
		body   map[string]any
		expect string
	}{
		{
			name: "text suffix 1080p",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --resolution 1080p"},
			}},
			expect: "1080p",
		},
		{
			name: "alias --rs",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --rs 1080p"},
			}},
			expect: "1080p",
		},
		{
			name: "first occurrence wins",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --resolution 480p --rs 1080p"},
			}},
			expect: "480p",
		},
		{
			name: "value case-insensitive",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --resolution 1080P"},
			}},
			expect: "1080p",
		},
		{
			name: "top-level resolution wins over suffix",
			body: map[string]any{"model": model, "resolution": "480p", "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --resolution 1080p"},
			}},
			expect: "480p",
		},
		{
			name: "equals form ignored",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --resolution=1080p"},
			}},
			expect: "720p",
		},
		{
			name: "uppercase key ignored",
			body: map[string]any{"model": model, "content": []any{
				map[string]any{"type": "text", "text": "猫咪奔跑 --RESOLUTION 1080p"},
			}},
			expect: "720p",
		},
		{
			name:   "prompt suffix for /v1/videos compose path",
			body:   map[string]any{"model": model, "prompt": "猫咪奔跑 --resolution 1080p"},
			expect: "1080p",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expect, facts(t, testCase.body)["resolution"])
		})
	}
}

// /v1/videos 的 size 必须映射成上行 resolution：插件原先不转发 size，上游按
// 缺省 720p 出片，计费却按 size 档位收款（实测 size=1920x1080 出 720p、收
// 1080p 的价）。映射后两边同为 1080p。原生入口的 content 透传不受影响。
func TestDoubaoBuildSubmitRequestMapsSizeToResolution(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-0-260128"

	submit := func(requestBody map[string]any) map[string]any {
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

	assert.Equal(t, "1080p", submit(map[string]any{"model": model, "prompt": "p", "size": "1920x1080"})["resolution"])

	// 显式 resolution 优先于 size。
	body := submit(map[string]any{"model": model, "prompt": "p", "resolution": "480p", "size": "1920x1080"})
	assert.Equal(t, "480p", body["resolution"])

	// content 原样透传时，size 映射只补顶层 resolution，不改写 content。
	content := []any{map[string]any{"type": "text", "text": "p"}}
	body = submit(map[string]any{"model": model, "content": content, "size": "1920x1080"})
	assert.Equal(t, content, body["content"])
	assert.Equal(t, "1080p", body["resolution"])
}

// 无 size、无显式 resolution 时不得凭空注入档位：上游按自身缺省出片，计费
// 缺省同为 720p；注入错误值会改变成片。
func TestDoubaoBuildSubmitRequestNoSyntheticResolution(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-0-260128"
	value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
		"requestBody":   map[string]any{"model": model, "prompt": "p"},
		"baseUrl":       "https://ark.cn-beijing.volces.com",
		"upstreamModel": model,
		"apiKey":        "sk-upstream",
	})
	require.NoError(t, err)
	body := decodeAny(t, value)["body"].(map[string]any)
	assert.NotContains(t, body, "resolution")
}

// 用量取整契约不变：suffix 解析只影响档位，不改变 token 估算公式。
func TestDoubaoExtractUsageSuffixTokens(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	const model = "doubao-seedance-2-0-260128"
	value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
		"model":         model,
		"upstreamModel": model,
		"requestBody": map[string]any{"model": model, "content": []any{
			map[string]any{"type": "text", "text": "p --resolution 1080p"},
		}},
	})
	require.NoError(t, err)
	facts := decodeAny(t, value)
	// 1080p 5s = 5 × 1920 × 1080 × 24 / 1024 = 243000
	assert.Equal(t, float64(243000), facts["tokens"])
	assert.Equal(t, "1080p", facts["resolution"])
}

// Seedance 2.6（doubao-seedance-2-6-261215 / 2-6-flash-261215）必须声明在
// 插件 models 中，否则原生 Ark 提交会被 "not served by this plugin" 拒绝。
// 2.6 标准版支持 4k 输出，extractUsage 需识别该档位并按 5 秒给出预扣事实。
func TestDoubaoDeclaresSeedance26Models(t *testing.T) {
	plugin := loadDoubaoPlugin(t)
	for _, model := range []string{"doubao-seedance-2-6-261215", "doubao-seedance-2-6-flash-261215"} {
		assert.Contains(t, plugin.Meta.Models, model)
	}

	const model = "doubao-seedance-2-6-261215"
	value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
		"model":         model,
		"upstreamModel": model,
		"requestBody": map[string]any{
			"model":    model,
			"prompt":   "p",
			"metadata": map[string]any{"resolution": "4K", "duration": float64(5)},
		},
	})
	require.NoError(t, err)
	facts := decodeAny(t, value)
	// 4k 5s = 5 × 3840 × 2160 × 24 / 1024 = 972000
	assert.Equal(t, float64(972000), facts["tokens"])
	assert.Equal(t, "4k", facts["resolution"])
}
