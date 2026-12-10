package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAstraFlowChannelRegistration 锁定 AstraFlow 渠道（59）在三层注册表中
// 的映射契约：渠道类型 → API 类型、端点类型。AstraFlow 的 Seedance 视频走
// Ark 风格任务端点（/v1/videos/generations/tasks），端点类型必须是
// ark-video，而不是 OpenAI video 任务端点（openai-video 归 Sora / doubao）。
func TestAstraFlowChannelRegistration(t *testing.T) {
	apiType, ok := ChannelType2APIType(constant.ChannelTypeAstraFlow)
	require.True(t, ok)
	assert.Equal(t, constant.APITypeAstraFlow, apiType)

	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeAstraFlow, "doubao-seedance-2-0-260128")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeArkVideo}, endpointTypes)
}

// TestDoubaoVideoChannelRegistration 锁定 doubao-video 渠道（54）的端点类型
// 映射：OpenAI video 任务端点。此前遗漏该渠道导致定价页对 doubao 视频模型
// 展示聊天示例而非视频示例。
func TestDoubaoVideoChannelRegistration(t *testing.T) {
	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeDoubaoVideo, "doubao-seedance-2-0-260128")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, endpointTypes)
}

// TestTaskPluginChannelRegistration 锁定任务插件渠道（62）的端点类型映射：客户端
// 入口是通用任务端点 /v1/video/generations，端点类型必须是 video-generation
// （默认路径 /v1/video/generations）。此前 62 类落到 default 分支被标注为 openai，
// 定价页把 minimax-h3-a 等任务视频模型的端点显示成 Chat、代码示例也按聊天渲染。
func TestTaskPluginChannelRegistration(t *testing.T) {
	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeTaskPlugin, "minimax-h3-a")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeVideoGeneration}, endpointTypes)

	info, ok := GetDefaultEndpointInfo(constant.EndpointTypeVideoGeneration)
	require.True(t, ok)
	assert.Equal(t, "/v1/video/generations", info.Path)
	assert.Equal(t, "POST", info.Method)
}

// TestAstraFlowMultiModelEndpointTypes 锁定 AstraFlow 渠道（59）的多模态端点
// 类型映射契约：视频模型（Seedance）走 Ark 风格任务端点（ark-video）；普通
// 文本/响应模型暴露 OpenAI 与 OpenAI 响应端点；response-only 模型只暴露响应
// 端点；生图模型额外前置 image-generation 端点。
func TestAstraFlowMultiModelEndpointTypes(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		wantTypes []constant.EndpointType
	}{
		{
			name:      "seedance video model uses ark-video",
			model:     "doubao-seedance-2-0-260128",
			wantTypes: []constant.EndpointType{constant.EndpointTypeArkVideo},
		},
		{
			name:      "wan3 video model uses ark-video",
			model:     "wan3.0-video",
			wantTypes: []constant.EndpointType{constant.EndpointTypeArkVideo},
		},
		{
			name:      "minimax h3 video model uses ark-video",
			model:     "MiniMax-H3",
			wantTypes: []constant.EndpointType{constant.EndpointTypeArkVideo},
		},
		{
			name:      "happywan video model uses ark-video",
			model:     "happywan",
			wantTypes: []constant.EndpointType{constant.EndpointTypeArkVideo},
		},
		{
			name:      "happywan-prime video model uses ark-video",
			model:     "happywan-prime",
			wantTypes: []constant.EndpointType{constant.EndpointTypeArkVideo},
		},
		{
			name:      "minimax h3 context ir text model keeps chat endpoints",
			model:     "minimax-h3-context-ir",
			wantTypes: []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse},
		},
		{
			name:      "chat model exposes openai and openai-response",
			model:     "deepseek-v3",
			wantTypes: []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse},
		},
		{
			name:      "response-only model exposes openai-response only",
			model:     "o3-pro",
			wantTypes: []constant.EndpointType{constant.EndpointTypeOpenAIResponse},
		},
		{
			name:      "image generation model prepends image-generation",
			model:     "gpt-image-1",
			wantTypes: []constant.EndpointType{constant.EndpointTypeImageGeneration, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeAstraFlow, tt.model)
			assert.Equal(t, tt.wantTypes, endpointTypes)
		})
	}
}

// TestDeepSeekChannelRegistration 锁定 DeepSeek 渠道（43）的端点类型映射：
// 上游同时提供 OpenAI chat、Responses 与 Anthropic messages 三种端点，
// 渠道声明必须包含三者，否则 /v1/models 与模型页只会展示 chat。
func TestDeepSeekChannelRegistration(t *testing.T) {
	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeDeepSeek, "deepseek-v4-pro")
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
		constant.EndpointTypeAnthropic,
	}, endpointTypes)
}

// TestVideoOnlyChannelsKeepOpenAIVideo 锁定拆分后的回归契约：Sora/DoubaoVideo
// 渠道不随模型名变化，始终只暴露 OpenAI video 任务端点。
func TestVideoOnlyChannelsKeepOpenAIVideo(t *testing.T) {
	for _, channelType := range []int{constant.ChannelTypeSora, constant.ChannelTypeDoubaoVideo} {
		endpointTypes := GetEndpointTypesByChannelType(channelType, "some-chat-model")
		assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, endpointTypes)
	}
}

// TestAstraFlowEndpointTypeDiffersFromOpenAIVideo 锁定 AstraFlow（ark-video）
// 与 Sora（openai-video）的端点类型区分，防止回归到共用一个视频端点类型。
func TestAstraFlowEndpointTypeDiffersFromOpenAIVideo(t *testing.T) {
	astraFlow := GetEndpointTypesByChannelType(constant.ChannelTypeAstraFlow, "doubao-seedance-2-0-260128")
	sora := GetEndpointTypesByChannelType(constant.ChannelTypeSora, "sora-2")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeArkVideo}, astraFlow)
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, sora)
}

// TestQwenImageNameDoesNotDeclareImageGeneration 锁定回归：ImageGenerationModels
// 里的 "qwen-image" 子串曾把只支持编辑的 qwen-image-edit-2511 也推断成
// /v1/images/generations 模型，Media Studio 于是在文生图选择器里列出它，请求被
// 上游 404 拒绝。模型名不再声明图片能力——改由模型元数据标签声明，见
// model/pricing.go 的标签端点推断。qwen-image-2512 一并覆盖：它同样是靠标签
// 重新获得 image-generation，而不是继续靠名字。
func TestQwenImageNameDoesNotDeclareImageGeneration(t *testing.T) {
	for _, model := range []string{"qwen-image-edit-2511", "qwen-image-2512"} {
		endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, model)
		assert.NotContains(t, endpointTypes, constant.EndpointTypeImageGeneration, model)
		assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, endpointTypes, model)
	}
}

// TestAliChannelVideoTaskEndpointTypes 锁定 Ali（17）渠道的视频任务模型端点：
// 万镜一刻（Yike）视频由 alibaba 任务插件承载，客户端入口是通用任务端点
// /v1/video/generations，端点类型必须是 video-generation；文本模型仍只暴露
// OpenAI 兼容端点。
func TestAliChannelVideoTaskEndpointTypes(t *testing.T) {
	for _, model := range []string{"seedance-2.0-a", "seedance-2.5-a"} {
		endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeAli, model)
		assert.Equal(t, []constant.EndpointType{constant.EndpointTypeVideoGeneration}, endpointTypes, model)
	}

	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeAli, "deepseek-v4.1-flash-a")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, endpointTypes)

	endpointTypes = GetEndpointTypesByChannelType(constant.ChannelTypeAli, "o3-pro")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIResponse}, endpointTypes)
}

// TestVolcEngineChannelVideoTaskEndpointTypes 锁定 VolcEngine（45）渠道的视频任务
// 模型端点：Doubao Seedance 视频由 doubao 任务适配器承载，客户端入口是通用任务
// 端点 /v1/video/generations，端点类型必须是 video-generation；文本模型保持默认
// OpenAI 端点（response-only 仍标 openai-response）。
func TestVolcEngineChannelVideoTaskEndpointTypes(t *testing.T) {
	for _, model := range []string{"doubao-seedance-2-5-h", "doubao-seedance-2-0-h", "doubao-seedance-2-5-260628"} {
		endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeVolcEngine, model)
		assert.Equal(t, []constant.EndpointType{constant.EndpointTypeVideoGeneration}, endpointTypes, model)
	}

	endpointTypes := GetEndpointTypesByChannelType(constant.ChannelTypeVolcEngine, "deepseek-v4-1-flash-261017-h")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, endpointTypes)

	endpointTypes = GetEndpointTypesByChannelType(constant.ChannelTypeVolcEngine, "o3-pro")
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIResponse}, endpointTypes)
}
