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
package astraflow

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------- happywan 成形 ----------

// TestHappyWanT2VDefaults 锁定文生视频契约：prompt 落 input.prompt；分辨率
// 显式缺省 720p（上游缺省 1080P，与计费缺省档不一致）；ratio 显式 adaptive
// （上游文档缺省值）；duration 缺省 5；无媒体时不下发 media。
func TestHappyWanT2VDefaults(t *testing.T) {
	req := relaycommon.TaskSubmitReq{Model: "happywan", Prompt: "a sunset over the sea"}

	body, facts, err := deriveHappyWanRequest(&req, "happywan")
	require.NoError(t, err)

	require.Equal(t, "happywan", body.Model)
	require.Equal(t, "a sunset over the sea", body.Input.Prompt)
	assert.Empty(t, body.Input.Media)
	assert.Equal(t, "720p", body.Parameters.Resolution)
	assert.Equal(t, "adaptive", body.Parameters.Ratio)
	require.NotNil(t, body.Parameters.Duration)
	assert.Equal(t, 5, int(*body.Parameters.Duration))

	assert.Equal(t, 5.0, facts["output_seconds"])
	assert.Equal(t, 0.0, facts["input_seconds"])
	assert.Equal(t, "720p", facts["resolution"])
}

// TestHappyWanMetadataOverrides 锁定 metadata 显式通道：reference_task_type/
// audio/return_last_frame/output_format/watermark 原样透传；media 整体替换
// 推导结果；resolution/ratio/duration 显式值优先。
func TestHappyWanMetadataOverrides(t *testing.T) {
	req := relaycommon.TaskSubmitReq{
		Model:  "happywan-prime",
		Prompt: "replace the subject",
		Images: []string{"https://cdn.example.com/ignored.jpg"},
		Metadata: map[string]interface{}{
			"reference_task_type": "edit",
			"media": []interface{}{
				map[string]interface{}{"type": "reference_video", "url": "https://cdn.example.com/source.mp4"},
				map[string]interface{}{"type": "reference_image", "url": "https://cdn.example.com/subject.jpg"},
			},
			"resolution":        "1080p",
			"ratio":             "adaptive",
			"duration":          -1,
			"audio":             true,
			"return_last_frame": true,
			"output_format":     "mov",
			"watermark":         true,
		},
	}

	body, facts, err := deriveHappyWanRequest(&req, "happywan-prime")
	require.NoError(t, err)

	require.Len(t, body.Input.Media, 2)
	assert.Equal(t, "reference_video", body.Input.Media[0].Type)
	assert.Equal(t, "reference_image", body.Input.Media[1].Type)
	assert.Equal(t, "edit", body.Parameters.ReferenceTaskType)
	assert.Equal(t, "1080p", body.Parameters.Resolution)
	assert.Equal(t, "adaptive", body.Parameters.Ratio)
	require.NotNil(t, body.Parameters.Duration)
	assert.Equal(t, relaycommon.AutoTaskDurationSeconds, int(*body.Parameters.Duration))
	require.NotNil(t, body.Parameters.Audio)
	assert.True(t, bool(*body.Parameters.Audio))
	require.NotNil(t, body.Parameters.ReturnLastFrame)
	assert.True(t, bool(*body.Parameters.ReturnLastFrame))
	assert.Equal(t, "mov", body.Parameters.OutputFormat)
	require.NotNil(t, body.Parameters.Watermark)
	assert.True(t, bool(*body.Parameters.Watermark))

	// 自动时长提交阶段按缺省 5 秒估算输出，结算时由上游 usage 覆盖。
	assert.Equal(t, 5.0, facts["output_seconds"])
	assert.Equal(t, "1080p", facts["resolution"])
}

// TestHappyWanImageRoles 锁定图片来源：两张无角色图 = 首帧+尾帧；显式角色
// 优先于数量启发式。
func TestHappyWanImageRoles(t *testing.T) {
	req := relaycommon.TaskSubmitReq{
		Model:  "happywan",
		Prompt: "cat stands up",
		Images: []string{"https://cdn.example.com/a.jpg", "https://cdn.example.com/b.jpg"},
	}
	body, _, err := deriveHappyWanRequest(&req, "happywan")
	require.NoError(t, err)
	require.Len(t, body.Input.Media, 2)
	assert.Equal(t, "first_frame", body.Input.Media[0].Type)
	assert.Equal(t, "last_frame", body.Input.Media[1].Type)

	req = relaycommon.TaskSubmitReq{
		Model:  "happywan",
		Prompt: "x",
		Content: []relaycommon.TaskContentItem{
			{Type: "image_url", ImageURL: &relaycommon.TaskMediaURL{URL: lo.ToPtr("https://cdn.example.com/ref.jpg")}, Role: lo.ToPtr("reference_image")},
			{Type: "video_url", VideoURL: &relaycommon.TaskMediaURL{URL: lo.ToPtr("https://cdn.example.com/motion.mp4")}},
			{Type: "audio_url", AudioURL: &relaycommon.TaskMediaURL{URL: lo.ToPtr("https://cdn.example.com/music.mp3")}},
		},
	}
	body, _, err = deriveHappyWanRequest(&req, "happywan")
	require.NoError(t, err)
	require.Len(t, body.Input.Media, 3)
	assert.Equal(t, "reference_image", body.Input.Media[0].Type)
	assert.Equal(t, "reference_video", body.Input.Media[1].Type)
	assert.Equal(t, "reference_audio", body.Input.Media[2].Type)
}

// TestHappyWanDurationAndResolutionPriority 锁定时长/分辨率优先级与边界：
// metadata > duration > seconds > 缺省；size 归一；无法识别的非空分辨率
// 原样下发。
func TestHappyWanDurationAndResolutionPriority(t *testing.T) {
	body, _, err := deriveHappyWanRequest(&relaycommon.TaskSubmitReq{Model: "happywan", Prompt: "x", Seconds: "3"}, "happywan")
	require.NoError(t, err)
	assert.Equal(t, 3, int(*body.Parameters.Duration))

	body, _, err = deriveHappyWanRequest(&relaycommon.TaskSubmitReq{Model: "happywan", Prompt: "x", Duration: 7, Seconds: "3"}, "happywan")
	require.NoError(t, err)
	assert.Equal(t, 7, int(*body.Parameters.Duration))

	body, _, err = deriveHappyWanRequest(&relaycommon.TaskSubmitReq{
		Model: "happywan", Prompt: "x", Duration: 7,
		Metadata: map[string]interface{}{"duration": 9},
	}, "happywan")
	require.NoError(t, err)
	assert.Equal(t, 9, int(*body.Parameters.Duration))

	body, _, err = deriveHappyWanRequest(&relaycommon.TaskSubmitReq{Model: "happywan", Prompt: "x", Size: "1920x1080"}, "happywan")
	require.NoError(t, err)
	assert.Equal(t, "1080p", body.Parameters.Resolution)

	body, _, err = deriveHappyWanRequest(&relaycommon.TaskSubmitReq{Model: "happywan", Prompt: "x", Resolution: "hd"}, "happywan")
	require.NoError(t, err)
	assert.Equal(t, "hd", body.Parameters.Resolution)

	_, _, err = deriveHappyWanRequest(&relaycommon.TaskSubmitReq{
		Model: "happywan", Prompt: "x",
		Metadata: map[string]interface{}{"duration": relaycommon.MaxTaskDurationSeconds + 1},
	}, "happywan")
	require.Error(t, err)
}

// TestHappyWanFamilyBoundary 锁定家族边界：happywan / happywan-prime 进入本
// 方言；wan3 与其它命名不受影响。
func TestHappyWanFamilyBoundary(t *testing.T) {
	assert.True(t, isHappyWanModel("happywan"))
	assert.True(t, isHappyWanModel("happywan-prime"))
	assert.False(t, isHappyWanModel("wan3.0-video"))
	assert.False(t, isHappyWanModel("happyhorse-1.1-t2v"))
	assert.False(t, isHappyWanModel("kling-v3"))
}

// TestParseTaskResultHappyWanUsageFacts 锁定终态事实：上游 usage 的
// input_video_duration / output_video_duration 拆成两个计费事实，seconds 保留
// 上游总时长；SR 归一为分辨率档位。wan3 等其它模型仍只产出 seconds。
func TestParseTaskResultHappyWanUsageFacts(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := []byte(`{
		"output": {"task_id": "t1", "task_status": "Success", "urls": ["https://cdn.example.com/v.mp4"]},
		"usage": {"duration": 4, "input_video_duration": 2, "output_video_duration": 2, "SR": 480, "completion_tokens": 0}
	}`)

	task := &model.Task{Properties: model.Properties{UpstreamModelName: "happywan"}}
	info, err := adaptor.ParseTaskResult(task, nil, body)
	require.NoError(t, err)
	require.NotNil(t, info.UsageFacts)
	assert.Equal(t, 4.0, info.UsageFacts["seconds"])
	assert.Equal(t, 2.0, info.UsageFacts["input_seconds"])
	assert.Equal(t, 2.0, info.UsageFacts["output_seconds"])
	assert.Equal(t, "480p", info.UsageFacts["resolution"])

	task = &model.Task{Properties: model.Properties{UpstreamModelName: "wan3.0-video"}}
	info, err = adaptor.ParseTaskResult(task, nil, body)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 4.0}, info.UsageFacts)
}

// TestParseTaskResultHappyWanMissingUsageKeepsEstimates 锁定缺 usage 的契约：
// 成功但对账字段缺失时不得把 input_seconds/output_seconds 写成 0——留空让
// 结算合并保留提交阶段的估算，避免成功任务按零结算。
func TestParseTaskResultHappyWanMissingUsageKeepsEstimates(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := []byte(`{"output": {"task_id": "t1", "task_status": "Success", "urls": ["https://cdn.example.com/v.mp4"]}}`)

	task := &model.Task{Properties: model.Properties{UpstreamModelName: "happywan"}}
	info, err := adaptor.ParseTaskResult(task, nil, body)
	require.NoError(t, err)
	assert.Empty(t, info.UsageFacts)
}

// TestParseTaskResultHappyWanNegativeDurationIgnored 锁定非负约束：上游回显
// 负数秒数时视为未上报，不把负值当计费乘子；仅从总时长推导输出秒数。
func TestParseTaskResultHappyWanNegativeDurationIgnored(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := []byte(`{"output": {"task_status": "Success"}, "usage": {"duration": 4, "input_video_duration": -2}}`)

	task := &model.Task{Properties: model.Properties{UpstreamModelName: "happywan"}}
	info, err := adaptor.ParseTaskResult(task, nil, body)
	require.NoError(t, err)
	require.NotNil(t, info.UsageFacts)
	assert.Equal(t, 4.0, info.UsageFacts["seconds"])
	assert.Equal(t, 4.0, info.UsageFacts["output_seconds"])
	_, hasInput := info.UsageFacts["input_seconds"]
	assert.False(t, hasInput)
}
