package astraflow

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
	"github.com/samber/lo"
)

// ============================
// Request / Response structures
// ============================

// ContentItem、MediaURL 与网关统一的 Ark 内容项类型一致，
// 客户端直传的 content 数组可零拷贝透传。
type ContentItem = relaycommon.TaskContentItem

type MediaURL = relaycommon.TaskMediaURL

// taskInput 对应提交体中的 input 部分，与 Ark 的 content 数组一致。
type taskInput struct {
	Content []ContentItem `json:"content,omitempty"`
}

// taskParameters 与 Ark 顶层除 model/content 以外的参数一一对应，
// 嵌套在提交体的 parameters 之下。
type taskParameters struct {
	CallbackURL           string         `json:"callback_url,omitempty"`
	ReturnLastFrame       *dto.BoolValue `json:"return_last_frame,omitempty"`
	ServiceTier           string         `json:"service_tier,omitempty"`
	ExecutionExpiresAfter *dto.IntValue  `json:"execution_expires_after,omitempty"`
	GenerateAudio         *dto.BoolValue `json:"generate_audio,omitempty"`
	Draft                 *dto.BoolValue `json:"draft,omitempty"`
	Tools                 []struct {
		Type string `json:"type,omitempty"`
	} `json:"tools,omitempty"`
	SafetyIdentifier string         `json:"safety_identifier,omitempty"`
	Priority         *dto.IntValue  `json:"priority,omitempty"`
	Resolution       string         `json:"resolution,omitempty"`
	Ratio            string         `json:"ratio,omitempty"`
	Duration         *dto.IntValue  `json:"duration,omitempty"`
	Frames           *dto.IntValue  `json:"frames,omitempty"`
	Seed             *dto.IntValue  `json:"seed,omitempty"`
	CameraFixed      *dto.BoolValue `json:"camera_fixed,omitempty"`
	Watermark        *dto.BoolValue `json:"watermark,omitempty"`
}

// requestPayload 是提交任务请求体：
// { "model": "...", "input": {"content": [...]}, "parameters": {...} }。
type requestPayload struct {
	Model      string         `json:"model"`
	Input      taskInput      `json:"input"`
	Parameters taskParameters `json:"parameters,omitempty"`
}

// ============================
// kling 家族请求形态
// ============================

// kling（kling-v3 / kling-v3-omni）不走 Ark content 数组：上游要求
// input.prompt + parameters 的家族方言（首尾帧、参考图、模式、声音都在
// parameters 下；运动控制的参考图/视频在 input 下）。与 seedance 的 Ark
// 形态是两套参数体系，见 modelverse 文档 video_api/Kling-v3 与 Kling-O3。
type klingInput struct {
	Prompt string `json:"prompt,omitempty"`
	// 运动控制（motion_control）的参考图 / 参考视频。
	ImgURL   string `json:"img_url,omitempty"`
	VideoURL string `json:"video_url,omitempty"`
}

// klingParameters 是 kling 家族的 parameters 集合：统一请求字段与客户端
// metadata 共同填充（metadata 显式值优先）。
type klingParameters struct {
	KlingV3Type          string                 `json:"kling_v3_type,omitempty"`
	Image                string                 `json:"image,omitempty"`
	ImageTail            string                 `json:"image_tail,omitempty"`
	Mode                 string                 `json:"mode,omitempty"`
	Sound                string                 `json:"sound,omitempty"`
	AspectRatio          string                 `json:"aspect_ratio,omitempty"`
	Duration             *dto.IntValue          `json:"duration,omitempty"`
	CharacterOrientation string                 `json:"character_orientation,omitempty"`
	KeepOriginalSound    string                 `json:"keep_original_sound,omitempty"`
	MultiShot            *dto.BoolValue         `json:"multi_shot,omitempty"`
	ShotType             string                 `json:"shot_type,omitempty"`
	MultiPrompt          []klingMultiPromptShot `json:"multi_prompt,omitempty"`
	ImageList            []klingImageRef        `json:"image_list,omitempty"`
	VideoList            []klingVideoRef        `json:"video_list,omitempty"`
}

type klingImageRef struct {
	ImageURL string `json:"image_url"`
	Type     string `json:"type,omitempty"`
}

type klingVideoRef struct {
	VideoURL          string `json:"video_url"`
	ReferType         string `json:"refer_type,omitempty"`
	KeepOriginalSound string `json:"keep_original_sound,omitempty"`
}

type klingMultiPromptShot struct {
	Index    int    `json:"index"`
	Prompt   string `json:"prompt"`
	Duration string `json:"duration"`
}

// klingRequestPayload 是 kling 家族的提交体：
// { "model": "...", "input": {"prompt": ...}, "parameters": {...} }。
type klingRequestPayload struct {
	Model      string          `json:"model"`
	Input      klingInput      `json:"input"`
	Parameters klingParameters `json:"parameters,omitempty"`
}

const (
	klingModeStd     = "std"
	klingModePro     = "pro"
	klingSoundOn     = "on"
	klingSoundOff    = "off"
	klingAspectRatio = "16:9"
	klingDefaultSec  = 5
	klingTypeT2V     = "t2v"
	klingTypeI2V     = "i2v"
	klingTypeMotion  = "motion_control"
	klingRefYes      = "ref"
	klingRefNo       = "noref"
)

var (
	klingModes        = map[string]bool{klingModeStd: true, klingModePro: true, "4k": true}
	klingSounds       = map[string]bool{klingSoundOn: true, klingSoundOff: true}
	klingAspectRatios = map[string]bool{"16:9": true, "9:16": true, "1:1": true}
	klingTypes        = map[string]bool{klingTypeT2V: true, klingTypeI2V: true, klingTypeMotion: true}
)

// init 注册 kling 家族的计费事实 schema：表达式保存时按此校验 u() 键并生成
// 冒烟测试向量（setting/billing_setting.SmokeTestTaskExprWithFacts）。按子系列
// 分开注册——非 omni 运行时只产生 variant，omni 只产生 reference——schema 的键
// 集合必须与 deriveKlingRequest 的推导一致，否则会放行运行时不存在的 u() 键
// （求值为 0/空字符串导致静默错档）。两个 schema 的冒烟组合数（54/36）均在 64
// 上限内，全部枚举值参与校验。
func init() {
	billingexpr.RegisterTaskUsageSchema(isKlingOmniModel, map[string]billingexpr.UsageFieldSchema{
		"seconds":   {Type: "number", Unit: "second"},
		"mode":      {Type: "string", Enum: []string{klingModeStd, klingModePro, "4k"}},
		"sound":     {Type: "string", Enum: []string{klingSoundOn, klingSoundOff}},
		"reference": {Type: "string", Enum: []string{klingRefYes, klingRefNo}},
	})
	billingexpr.RegisterTaskUsageSchema(func(model string) bool {
		return isKlingModel(model) && !isKlingOmniModel(model)
	}, map[string]billingexpr.UsageFieldSchema{
		"seconds": {Type: "number", Unit: "second"},
		"mode":    {Type: "string", Enum: []string{klingModeStd, klingModePro, "4k"}},
		"sound":   {Type: "string", Enum: []string{klingSoundOn, klingSoundOff}},
		"variant": {Type: "string", Enum: []string{klingTypeT2V, klingTypeI2V, klingTypeMotion}},
	})
	// happywan 上游按"输入视频秒数 + 输出视频秒数"分别计价（且 prime 的输入、
	// 输出单价不同），事实必须拆成 input_seconds/output_seconds；seconds 保留
	// 上游 usage.duration（输入+输出的总秒数）。
	billingexpr.RegisterTaskUsageSchema(isHappyWanModel, map[string]billingexpr.UsageFieldSchema{
		"seconds":        {Type: "number", Unit: "second"},
		"input_seconds":  {Type: "number", Unit: "second"},
		"output_seconds": {Type: "number", Unit: "second"},
		"resolution":     {Type: "string", Enum: []string{"480p", "720p", "1080p"}},
	})
}

type submitResponseBody struct {
	Output struct {
		TaskID string `json:"task_id"`
	} `json:"output"`
}

type queryTaskResponseBody struct {
	Output struct {
		TaskID       string   `json:"task_id"`
		TaskStatus   string   `json:"task_status"`
		URLs         []string `json:"urls"`
		ErrorMessage string   `json:"error_message"`
	} `json:"output"`
	Usage struct {
		Duration            int      `json:"duration"`
		InputVideoDuration  *float64 `json:"input_video_duration"`
		OutputVideoDuration *float64 `json:"output_video_duration"`
		SR                  int      `json:"SR"`
		CompletionTokens    int      `json:"completion_tokens"`
	} `json:"usage"`
}

// ============================
// Adaptor implementation
// ============================

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

// EstimateBilling 模型命中视频按秒表时按请求推导计费系数(seconds/size/time,
// 与 JS 插件任务适配器语义一致);未配表返回 nil,保持倍率模型的 token 差额
// 结算路径不变。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	return helper.VideoPriceRatiosFromTaskContext(c, info.OriginModelName, false)
}

// ValidateRequestAndSetAction parses body, validates fields and sets default action.
// Ark 风格 content 数组请求由本渠道接受。
func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) (taskErr *taskdto.TaskError) {
	if taskErr := relaycommon.ValidateBasicTaskRequestWithArkContent(c, info, constant.TaskActionGenerate); taskErr != nil {
		return taskErr
	}
	// 自动时长（duration:-1）只有 doubao/wan 家族支持；kling 没有自动时长
	// 语义，放行到成形阶段会变成 500。按模型收窄回 400。
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil || !relaycommon.TaskRequestsAutoDuration(req) {
		return nil
	}
	model := req.Model
	if info != nil && info.UpstreamModelName != "" {
		model = info.UpstreamModelName
	}
	if isKlingModel(model) {
		return service.TaskErrorWrapperLocal(fmt.Errorf("kling does not support auto duration (duration:-1)"), "invalid_seconds", http.StatusBadRequest)
	}
	return nil
}

// BuildRequestURL constructs the upstream URL for submitting a task.
func (a *TaskAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	return fmt.Sprintf("%s/v1/tasks/submit", a.baseURL), nil
}

// BuildRequestHeader sets required headers.
func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	return nil
}

// BuildRequestBody converts TaskSubmitReq into the provider's submit format.
func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}

	// 成形按映射后的上游模型名选择家族（kling 方言 / 其余按 Ark 形态）。
	model := req.Model
	if info.IsModelMapped {
		model = info.UpstreamModelName
	} else {
		info.UpstreamModelName = model
	}
	req.Model = model

	var body any
	switch {
	case isKlingModel(model):
		body, err = a.convertKlingRequestPayload(&req, model)
	case isWanModel(model):
		body, err = deriveWanRequest(&req, model)
	case isHappyWanModel(model):
		body, err = a.convertHappyWanRequestPayload(&req, model)
	default:
		body, err = a.convertToRequestPayload(&req)
	}
	if err != nil {
		return nil, errors.Wrap(err, "convert request payload failed")
	}
	data, err := common.Marshal(body)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// DoRequest delegates to common helper.
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

// ParseResponse handles the upstream submit response and returns the parsed
// task result. It never writes to the client response — the controller presents
// ClientResponse after the durable task barrier and billing settlement.
func (a *TaskAdaptor) ParseResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
	}
	_ = resp.Body.Close()

	var sResp submitResponseBody
	if err := common.Unmarshal(responseBody, &sResp); err != nil {
		return nil, service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
	}

	if sResp.Output.TaskID == "" {
		return nil, service.TaskErrorWrapper(fmt.Errorf("task_id is empty"), "invalid_response", http.StatusInternalServerError)
	}

	// Ark 风格端点（/v1/videos/generations/tasks）返回 Ark 提交形态，
	// 其余路径保持 OpenAI 视频格式。
	var clientResponse any
	if relaycommon.IsArkVideoPath(c) {
		clientResponse = taskdto.NewArkVideoSubmit(info.PublicTaskID, info.OriginModelName, time.Now().Unix())
	} else {
		ov := dto.NewOpenAIVideo()
		// 与其他 task 适配器保持一致：对外返回网关预生成的公开 task ID，
		// 上游原始 ID 由提交流程存入 PrivateData.UpstreamTaskID。
		ov.ID = info.PublicTaskID
		ov.TaskID = info.PublicTaskID
		ov.CreatedAt = time.Now().Unix()
		ov.Model = info.OriginModelName
		clientResponse = ov
	}

	return &channel.TaskSubmitResponse{
		UpstreamTaskID: sResp.Output.TaskID,
		TaskData:       responseBody,
		ClientResponse: clientResponse,
	}, nil
}

// GetModelList returns the list of supported models.
func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

// GetChannelName returns the channel name.
func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}

// ============================
// Task querying
// ============================

// FetchTask fetches task status from the upstream API.
func (a *TaskAdaptor) FetchTask(baseUrl, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil || task.GetUpstreamTaskID() == "" {
		return nil, fmt.Errorf("invalid task_id")
	}
	taskID := task.GetUpstreamTaskID()

	uri := fmt.Sprintf("%s/v1/tasks/status?task_id=%s", baseUrl, taskID)

	req, err := http.NewRequest(http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}
	return client.Do(req)
}

// ParseTaskResult parses the task query response.
func (a *TaskAdaptor) ParseTaskResult(task *model.Task, resp *http.Response, respBody []byte) (*relaycommon.TaskInfo, error) {
	resTask := queryTaskResponseBody{}
	if err := common.Unmarshal(respBody, &resTask); err != nil {
		return nil, errors.Wrap(err, "unmarshal task result failed")
	}

	taskResult := relaycommon.TaskInfo{
		Code: 0,
	}

	// 终态事实按模型家族分流：happywan 需要把输入/输出视频秒数拆开（prime
	// 两种秒数的单价不同）；其余模型沿用 seconds=duration 的旧口径。
	taskModel := ""
	if task != nil {
		taskModel = task.Properties.UpstreamModelName
		if taskModel == "" {
			taskModel = task.Properties.OriginModelName
		}
	}

	// 上游任务状态：Pending / Running / Success / Failure / Expired
	switch resTask.Output.TaskStatus {
	case "Pending":
		taskResult.Status = model.TaskStatusQueued
		taskResult.Progress = "10%"
	case "Running":
		taskResult.Status = model.TaskStatusInProgress
		taskResult.Progress = "50%"
	case "Success":
		taskResult.Status = model.TaskStatusSuccess
		taskResult.Progress = "100%"
		if len(resTask.Output.URLs) > 0 {
			taskResult.Url = resTask.Output.URLs[0]
		}
		// 解析 usage 信息用于按倍率计费。上游仅返回 completion_tokens，
		// 视频生成没有 prompt 用量，因此把它同时作为 total_tokens 参与
		// token 结算（与 doubao 适配器一致：成功时按 token 差额结算，
		// 而非一直保留预扣额度）。
		taskResult.CompletionTokens = resTask.Usage.CompletionTokens
		taskResult.TotalTokens = resTask.Usage.CompletionTokens
		// 终态事实：结算时与提交事实合并后重跑表达式（例如上游修正后的时长）。
		// happywan 只上报实际出现的字段——缺失字段保留提交阶段的估算值，
		// 否则成功但缺 usage 的响应会把预扣清零；负数时长视为未上报（计费事实
		// 必须非负，见 pkg/billingexpr/expr.md Task Usage 节）。
		if isHappyWanModel(taskModel) {
			facts := map[string]any{}
			if resTask.Usage.Duration > 0 {
				facts["seconds"] = float64(resTask.Usage.Duration)
			}
			inputSeconds, outputSeconds := 0.0, 0.0
			inputKnown := resTask.Usage.InputVideoDuration != nil && *resTask.Usage.InputVideoDuration >= 0
			outputKnown := resTask.Usage.OutputVideoDuration != nil && *resTask.Usage.OutputVideoDuration >= 0
			if inputKnown {
				inputSeconds = *resTask.Usage.InputVideoDuration
			}
			if outputKnown {
				outputSeconds = *resTask.Usage.OutputVideoDuration
			} else if total := float64(resTask.Usage.Duration); total > 0 && total >= inputSeconds {
				if derived := total - inputSeconds; derived >= 0 {
					outputSeconds = derived
					outputKnown = true
				}
			}
			if inputKnown {
				facts["input_seconds"] = inputSeconds
			}
			if outputKnown {
				facts["output_seconds"] = outputSeconds
			}
			if _, ok := facts["seconds"]; !ok && (inputKnown || outputKnown) {
				facts["seconds"] = inputSeconds + outputSeconds
			}
			switch resTask.Usage.SR {
			case 480, 720, 1080:
				facts["resolution"] = fmt.Sprintf("%dp", resTask.Usage.SR)
			}
			if len(facts) > 0 {
				taskResult.UsageFacts = facts
			}
		} else if resTask.Usage.Duration > 0 {
			taskResult.UsageFacts = map[string]any{"seconds": float64(resTask.Usage.Duration)}
		}
	case "Failure", "Expired":
		taskResult.Status = model.TaskStatusFailure
		taskResult.Progress = "100%"
		taskResult.Reason = resTask.Output.ErrorMessage
		if taskResult.Reason == "" {
			taskResult.Reason = fmt.Sprintf("task %s", strings.ToLower(resTask.Output.TaskStatus))
		}
	default:
		// 未知状态映射为 UNKNOWN：轮询层按失败预算处理（连续超限 → 失败并退款），
		// 不再当作处理中无限等待 24h 超时——否则上游的真实失败态会被永久静默。
		taskResult.Status = model.TaskStatusUnknown
	}

	return &taskResult, nil
}

// ============================
// OpenAI video response conversion
// ============================

func (a *TaskAdaptor) ConvertToOpenAIVideo(originTask *model.Task) ([]byte, error) {
	var afResp queryTaskResponseBody
	if err := common.Unmarshal(originTask.Data, &afResp); err != nil {
		return nil, errors.Wrap(err, "unmarshal task data failed")
	}

	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = originTask.TaskID
	openAIVideo.TaskID = originTask.TaskID
	openAIVideo.Status = originTask.Status.ToVideoStatus()
	openAIVideo.SetProgressStr(originTask.Progress)
	if len(afResp.Output.URLs) > 0 {
		openAIVideo.SetMetadata("url", afResp.Output.URLs[0])
	}
	openAIVideo.CreatedAt = originTask.CreatedAt
	openAIVideo.CompletedAt = originTask.UpdatedAt
	openAIVideo.Model = originTask.Properties.OriginModelName

	if originTask.Status == model.TaskStatusFailure {
		// 失败/过期等终态折叠为失败后必须携带 terminal error，否则客户端会把
		// 失败任务当成成功处理。优先用上游错误信息，为空时退回状态文案
		// （与 ParseTaskResult 保持一致）。
		message := afResp.Output.ErrorMessage
		if message == "" {
			message = fmt.Sprintf("task %s", strings.ToLower(afResp.Output.TaskStatus))
		}
		openAIVideo.Error = &dto.OpenAIVideoError{
			Message: message,
			Code:    "task_failed",
		}
	}

	return common.Marshal(openAIVideo)
}

// ConvertToArkVideo 将任务转换为 Ark 风格视频响应（/v1/videos/generations/tasks
// 查询端点的对外返回）。与 ConvertToOpenAIVideo 共用 originTask.Data 中缓存的
// 上游任务快照；终态失败时按原始上游状态区分 expired / failed。
func (a *TaskAdaptor) ConvertToArkVideo(originTask *model.Task) ([]byte, error) {
	var afResp queryTaskResponseBody
	if err := common.Unmarshal(originTask.Data, &afResp); err != nil {
		return nil, errors.Wrap(err, "unmarshal task data failed")
	}

	task := taskdto.ArkVideoTask{
		ID:        originTask.TaskID,
		Model:     originTask.Properties.OriginModelName,
		CreatedAt: originTask.CreatedAt,
		UpdatedAt: originTask.UpdatedAt,
	}

	switch originTask.Status {
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		task.Status = taskdto.ArkVideoStatusQueued
	case model.TaskStatusInProgress:
		task.Status = taskdto.ArkVideoStatusRunning
	case model.TaskStatusSuccess:
		task.Status = taskdto.ArkVideoStatusSucceeded
		if len(afResp.Output.URLs) > 0 {
			task.Content = &taskdto.ArkVideoContent{VideoURL: afResp.Output.URLs[0]}
		}
		if afResp.Usage.Duration > 0 {
			task.Output = &taskdto.ArkVideoOutput{Duration: afResp.Usage.Duration}
		}
		if afResp.Usage.CompletionTokens > 0 {
			task.Usage = &taskdto.ArkVideoUsage{CompletionTokens: afResp.Usage.CompletionTokens}
		}
	case model.TaskStatusFailure:
		// Expired 终态在 ParseTaskResult 阶段与 Failure 一并折叠为 FAILURE，
		// 这里依据缓存的原始上游状态区分 expired 与 failed。
		task.Status = taskdto.ArkVideoStatusFailed
		errorCode := taskdto.ArkVideoErrorFailed
		if afResp.Output.TaskStatus == "Expired" {
			task.Status = taskdto.ArkVideoStatusExpired
			errorCode = taskdto.ArkVideoErrorExpired
		}
		message := afResp.Output.ErrorMessage
		if message == "" {
			message = fmt.Sprintf("task %s", strings.ToLower(afResp.Output.TaskStatus))
		}
		task.Error = &taskdto.ArkVideoError{Code: errorCode, Message: message}
	}

	return common.Marshal(&task)
}

// ============================
// helpers
// ============================

// convertToRequestPayload 将网关统一请求转换为本渠道的提交格式：
// model 与 input.content[] 沿用 Ark 内容协议，其余 Ark 顶层参数嵌套在
// parameters 之下。duration 优先级：metadata 覆盖 > 顶层 duration > seconds。
func (a *TaskAdaptor) convertToRequestPayload(req *relaycommon.TaskSubmitReq) (*requestPayload, error) {
	r := requestPayload{
		Model: req.Model,
	}

	if len(req.Content) > 0 {
		r.Input.Content = append(r.Input.Content, req.Content...)
	} else if req.HasImage() {
		for _, imgURL := range req.Images {
			r.Input.Content = append(r.Input.Content, ContentItem{
				Type:     "image_url",
				ImageURL: &MediaURL{URL: lo.ToPtr(imgURL)},
			})
		}
	}

	// metadata 与 Ark 顶层参数名对齐：content 整体替换 input.content，
	// 其余参数（duration/resolution/seed/...）落入 parameters。
	var metaShim struct {
		Content []ContentItem `json:"content,omitempty"`
	}
	if err := req.UnmarshalMetadata(&metaShim); err != nil {
		return nil, errors.Wrap(err, "unmarshal metadata content failed")
	}
	// 顶层 content 与 metadata.content 都是客户端直接给定的内容数组，
	// 其中的 text 项（即客户端提示词）都必须原样保留。
	contentFromClient := len(req.Content) > 0
	if len(metaShim.Content) > 0 {
		r.Input.Content = metaShim.Content
		contentFromClient = true
	}
	if err := req.UnmarshalMetadata(&r.Parameters); err != nil {
		return nil, errors.Wrap(err, "unmarshal metadata parameters failed")
	}

	if r.Parameters.Duration == nil {
		if isEffectiveAstraflowDuration(req.Duration) {
			r.Parameters.Duration = lo.ToPtr(dto.IntValue(req.Duration))
		} else if sec, _ := strconv.Atoi(req.Seconds); isEffectiveAstraflowDuration(sec) {
			r.Parameters.Duration = lo.ToPtr(dto.IntValue(sec))
		}
	}

	if r.Parameters.Resolution == "" {
		if req.Resolution != "" {
			r.Parameters.Resolution = req.Resolution
		} else if tier := helper.VideoResolutionTier(req.Size); tier != "" {
			// OpenAI 风格请求只传 size(如 1920x1080)时归一到档位,让上游与
			// 计费(视频按秒表)按同一档位取值。
			r.Parameters.Resolution = tier
		}
	}

	// 首帧/首尾帧模式(内容含无角色或 first_frame/last_frame 标注的
	// image_url,含 OpenAI 风格 images 转换来的无角色图)的输出比例由首帧图
	// 决定,上游拒绝携带 ratio(InvalidParameter.TaskTypeConstraint),
	// 此时整段不发送——客户端显式值与默认 adaptive 都跳过。
	// reference_image 等参考角色不受此限,按文生视频路径处理。
	hasFrameImage := false
	for _, item := range r.Input.Content {
		if item.Type != "image_url" {
			continue
		}
		role := ""
		if item.Role != nil {
			role = *item.Role
		}
		if role == "" || role == "first_frame" || role == "last_frame" {
			hasFrameImage = true
			break
		}
	}
	if hasFrameImage {
		r.Parameters.Ratio = ""
	} else {
		// ratio 与 Ark 规范一致默认 "adaptive"：上游在字段缺失时报
		// "ratio is required"，因此显式下发规范默认值。req.Ratio 为指针，
		// 以区分客户端缺省（nil）与显式空串；两者都落到 adaptive，空串
		// 不是合法 ratio。
		if r.Parameters.Ratio == "" && req.Ratio != nil {
			r.Parameters.Ratio = *req.Ratio
		}
		if r.Parameters.Ratio == "" {
			r.Parameters.Ratio = "adaptive"
		}
	}

	if contentFromClient {
		// content 直传时其中的 text 项即提示词；仅在非空 text 缺失且顶层
		// prompt 非空时才补齐，避免改写客户端给定的提示词。空的 text 项
		// 不视为已携带提示词，直接用顶层 prompt 覆盖或追加。
		hasText := false
		emptyTextIdx := -1
		for i, c := range r.Input.Content {
			if c.Type == "text" {
				if c.Text != nil && strings.TrimSpace(*c.Text) != "" {
					hasText = true
					break
				}
				if emptyTextIdx == -1 {
					emptyTextIdx = i
				}
			}
		}
		if !hasText && strings.TrimSpace(req.Prompt) != "" {
			if emptyTextIdx >= 0 {
				r.Input.Content[emptyTextIdx].Text = lo.ToPtr(req.Prompt)
			} else {
				r.Input.Content = append(r.Input.Content, ContentItem{Type: "text", Text: lo.ToPtr(req.Prompt)})
			}
		}
	} else {
		r.Input.Content = lo.Reject(r.Input.Content, func(c ContentItem, _ int) bool { return c.Type == "text" })
		r.Input.Content = append(r.Input.Content, ContentItem{
			Type: "text",
			Text: lo.ToPtr(req.Prompt),
		})
	}

	return &r, nil
}

// ============================
// kling 家族：成形与计费事实
// ============================

// isKlingModel 判断模型是否属于 kling 家族（kling-v3 / kling-v3-omni）。
func isKlingModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "kling")
}

// isKlingOmniModel 判断模型是否属于 kling omni 子系列（事实集合与非 omni 不同）。
func isKlingOmniModel(model string) bool {
	return isKlingModel(model) && strings.Contains(strings.ToLower(model), "omni")
}

// convertKlingRequestPayload 把统一任务请求成形为 kling 方言提交体。
func (a *TaskAdaptor) convertKlingRequestPayload(req *relaycommon.TaskSubmitReq, model string) (*klingRequestPayload, error) {
	payload, _, err := deriveKlingRequest(req, model)
	return payload, err
}

// klingUsageFacts 推导 kling 的计费事实（tiered_expr 的 u() 变量）：
// seconds/mode/sound 通用，kling-v3 另有 variant（t2v/i2v/motion_control），
// kling-v3-omni 另有 reference（ref/noref）。
func klingUsageFacts(req *relaycommon.TaskSubmitReq, model string) (map[string]any, error) {
	_, facts, err := deriveKlingRequest(req, model)
	return facts, err
}

// deriveKlingRequest 同时产出成形载荷与计费事实：两条链路共用同一份推导，
// 避免"发给上游的参数"与"计费读取的档位"漂移（例如时长、模式不一致）。
func deriveKlingRequest(req *relaycommon.TaskSubmitReq, model string) (*klingRequestPayload, map[string]any, error) {
	omni := strings.Contains(strings.ToLower(model), "omni")
	payload := &klingRequestPayload{Model: model}
	if err := req.UnmarshalMetadata(&payload.Parameters); err != nil {
		return nil, nil, errors.Wrap(err, "unmarshal kling metadata parameters failed")
	}
	// 运动控制的参考图/视频在 input 下，metadata 直传。
	var metaInput struct {
		ImgURL   string `json:"img_url"`
		VideoURL string `json:"video_url"`
	}
	if err := req.UnmarshalMetadata(&metaInput); err != nil {
		return nil, nil, errors.Wrap(err, "unmarshal kling metadata input failed")
	}
	payload.Input.Prompt = req.Prompt
	payload.Input.ImgURL = metaInput.ImgURL
	payload.Input.VideoURL = metaInput.VideoURL

	images := req.Images
	if len(images) == 0 && req.Image != "" {
		images = []string{req.Image}
	}

	// 时长优先级与 Ark 路径一致：metadata 覆盖 > 顶层 duration > seconds > 缺省 5。
	if payload.Parameters.Duration == nil {
		if req.Duration > 0 {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(req.Duration))
		} else if sec, parseErr := strconv.Atoi(strings.TrimSpace(req.Seconds)); parseErr == nil && sec > 0 {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(sec))
		}
	}
	if payload.Parameters.Duration == nil {
		payload.Parameters.Duration = lo.ToPtr(dto.IntValue(klingDefaultSec))
	}
	seconds := int(*payload.Parameters.Duration)
	if seconds <= 0 || seconds > relaycommon.MaxTaskDurationSeconds {
		return nil, nil, fmt.Errorf("kling: duration %d out of range", seconds)
	}

	// 模式：metadata > 顶层 mode > 家族默认（v3=std，omni=pro）。
	if payload.Parameters.Mode == "" {
		payload.Parameters.Mode = req.Mode
	}
	if payload.Parameters.Mode == "" {
		if omni {
			payload.Parameters.Mode = klingModePro
		} else {
			payload.Parameters.Mode = klingModeStd
		}
	}
	if !klingModes[payload.Parameters.Mode] {
		return nil, nil, fmt.Errorf("kling: unsupported mode %q", payload.Parameters.Mode)
	}

	// 声音：默认 off（计费按 sound 档位，非法值直接拒绝，不静默落到默认价）。
	if payload.Parameters.Sound == "" {
		payload.Parameters.Sound = klingSoundOff
	}
	if !klingSounds[payload.Parameters.Sound] {
		return nil, nil, fmt.Errorf("kling: unsupported sound %q", payload.Parameters.Sound)
	}

	// 宽高比：kling 只认 16:9/9:16/1:1；顶层 ratio 里非 kling 取值（adaptive 等）
	// 不转发；视频编辑（refer_type=base）时上游允许省略，此时不下发默认值。
	videoEditBase := false
	for _, v := range payload.Parameters.VideoList {
		if v.ReferType == "base" {
			videoEditBase = true
		}
	}
	if payload.Parameters.AspectRatio == "" && !videoEditBase {
		if req.Ratio != nil && klingAspectRatios[*req.Ratio] {
			payload.Parameters.AspectRatio = *req.Ratio
		} else {
			payload.Parameters.AspectRatio = klingAspectRatio
		}
	}

	if omni {
		// omni：统一 images 映射为 image_list——单图首帧、双图首尾帧、
		// 三张及以上不带类型（参考图）；metadata.image_list 显式值优先。
		if len(payload.Parameters.ImageList) == 0 && len(images) > 0 {
			list := make([]klingImageRef, 0, len(images))
			for i, u := range images {
				ref := klingImageRef{ImageURL: u}
				if len(images) == 1 || (len(images) == 2 && i == 0) {
					ref.Type = "first_frame"
				} else if len(images) == 2 && i == 1 {
					ref.Type = "end_frame"
				}
				list = append(list, ref)
			}
			payload.Parameters.ImageList = list
		}
	} else {
		// v3：显式 kling_v3_type 优先；否则按入参推导（有参考视频/图 → motion_control，
		// 有首帧图 → i2v，否则 t2v）。
		if payload.Parameters.KlingV3Type == "" {
			switch {
			case payload.Input.VideoURL != "" || payload.Input.ImgURL != "":
				payload.Parameters.KlingV3Type = klingTypeMotion
			case len(images) > 0 || payload.Parameters.Image != "":
				payload.Parameters.KlingV3Type = klingTypeI2V
			default:
				payload.Parameters.KlingV3Type = klingTypeT2V
			}
		}
		if !klingTypes[payload.Parameters.KlingV3Type] {
			return nil, nil, fmt.Errorf("kling: unsupported kling_v3_type %q", payload.Parameters.KlingV3Type)
		}
		if payload.Parameters.KlingV3Type == klingTypeI2V {
			if payload.Parameters.Image == "" && len(images) > 0 {
				payload.Parameters.Image = images[0]
			}
			if payload.Parameters.ImageTail == "" && len(images) > 1 {
				payload.Parameters.ImageTail = images[1]
			}
		}
		if payload.Parameters.KlingV3Type == klingTypeMotion && payload.Input.ImgURL == "" && len(images) > 0 {
			payload.Input.ImgURL = images[0]
		}
	}

	facts := map[string]any{
		"seconds": float64(seconds),
		"mode":    payload.Parameters.Mode,
		"sound":   payload.Parameters.Sound,
	}
	if omni {
		reference := klingRefNo
		if len(payload.Parameters.VideoList) > 0 {
			reference = klingRefYes
		} else {
			for _, ref := range payload.Parameters.ImageList {
				if ref.Type == "" {
					reference = klingRefYes
					break
				}
			}
		}
		// 显式覆盖：metadata.reference = ref/noref（歧义场景由调用方定档）。
		var metaFacts struct {
			Reference string `json:"reference"`
		}
		if err := req.UnmarshalMetadata(&metaFacts); err == nil && (metaFacts.Reference == klingRefYes || metaFacts.Reference == klingRefNo) {
			reference = metaFacts.Reference
		}
		facts["reference"] = reference
	} else {
		facts["variant"] = payload.Parameters.KlingV3Type
	}
	return payload, facts, nil
}

// ============================
// wan 家族：wan3.0-video / wan3.0-video-prime（阿里万相 3.0 全模态）
// ============================

// wan3（wan3.0-video / wan3.0-video-prime）不走 Ark content 数组：上游是
// Aliyun 风格方言——提示词在 input.prompt，图片/视频/音频参考统一放
// input.media 的 {type, url} 数组，模型按 media 的 type 自动路由任务模式
// （first_frame 图生视频、first_frame+last_frame 首尾帧、reference_* 全模态
// 参考），其余参数在 parameters（resolution/ratio/duration）。与 seedance 的
// Ark 形态是两套参数体系（2026-10-16 对上游实测确认）。
//
// 家族判定按 "wan3." 前缀：wan 老代（wanx2.x 等）参数体系不同，导入前需
// 另行探测，不得靠本方言兜底。
type wanMedia struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type wanInput struct {
	Prompt string     `json:"prompt,omitempty"`
	Media  []wanMedia `json:"media,omitempty"`
}

// wanParameters 是 wan 家族的 parameters 集合：统一请求字段与客户端
// metadata 共同填充（metadata 显式值优先）。仅保留已实测生效的字段；
// 其余参数（prompt_extend 等）待验证后再扩展。
type wanParameters struct {
	Resolution string        `json:"resolution,omitempty"`
	Ratio      string        `json:"ratio,omitempty"`
	Duration   *dto.IntValue `json:"duration,omitempty"`
}

// wanRequestPayload 是 wan 家族的提交体：
// { "model": "...", "input": {"prompt": ..., "media": [...]}, "parameters": {...} }。
type wanRequestPayload struct {
	Model      string        `json:"model"`
	Input      wanInput      `json:"input"`
	Parameters wanParameters `json:"parameters,omitempty"`
}

const (
	wanMediaFirstFrame = "first_frame"
	wanMediaLastFrame  = "last_frame"
	wanMediaReference  = "reference_image"
	// wanDefaultResolution 必须显式下发：上游缺省 1080p，而网关计费按
	// relay/helper/video_price.go 的缺省档 720p 锚定——不下发会按 720p 收费
	// 却按 1080p 出片。
	wanDefaultResolution = "720p"
	wanDefaultSec        = 5
	wanRatioAdaptive     = "adaptive"
)

// isWanModel 判断模型是否属于 wan3 家族（wan3.0-video / wan3.0-video-prime）。
func isWanModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "wan3.")
}

// isEffectiveAstraflowDuration 判断时长取值是否参与优先级选择：正数是显式
// 时长，-1 是 Ark 自动时长哨兵（宿主校验已按 Ark 渠道放行，成形保持同一
// 口径）；0 与其余负数视为未提供。
func isEffectiveAstraflowDuration(seconds int) bool {
	return seconds > 0 || seconds == relaycommon.AutoTaskDurationSeconds
}

// deriveWanRequest 把统一任务请求成形为 wan 方言提交体。时长 / 分辨率优先级
// 与计费推导（relay/helper/video_price.go ComputeVideoPriceRatiosForTaskSubmit）
// 保持一致，避免"发给上游的参数"与"计费读取的档位"漂移。
func deriveWanRequest(req *relaycommon.TaskSubmitReq, model string) (*wanRequestPayload, error) {
	payload := &wanRequestPayload{Model: model}
	if err := req.UnmarshalMetadata(&payload.Parameters); err != nil {
		return nil, errors.Wrap(err, "unmarshal wan metadata parameters failed")
	}
	// metadata.media 显式覆盖：reference_video / reference_audio / file / link
	// 只能由此通道下发（统一请求没有对应的顶层字段）。
	var metaShim struct {
		Media []wanMedia `json:"media"`
	}
	if err := req.UnmarshalMetadata(&metaShim); err != nil {
		return nil, errors.Wrap(err, "unmarshal wan metadata media failed")
	}
	payload.Input.Prompt = req.Prompt
	if len(metaShim.Media) > 0 {
		payload.Input.Media = metaShim.Media
	} else {
		payload.Input.Media = deriveWanMedia(req)
	}

	// 时长优先级（与计费一致）：metadata > 顶层 duration > seconds > 缺省 5。
	// 上游限制 2~30 秒（-1 为自动），越界交给上游拒绝（异步失败会退款）；
	// 这里只拦住计费上不可表达的值（≤0 及超过 MaxTaskDurationSeconds），
	// -1 哨兵原样透传。
	if payload.Parameters.Duration == nil {
		if isEffectiveAstraflowDuration(req.Duration) {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(req.Duration))
		} else if sec, parseErr := strconv.Atoi(strings.TrimSpace(req.Seconds)); parseErr == nil && isEffectiveAstraflowDuration(sec) {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(sec))
		}
	}
	if payload.Parameters.Duration == nil {
		payload.Parameters.Duration = lo.ToPtr(dto.IntValue(wanDefaultSec))
	}
	seconds := int(*payload.Parameters.Duration)
	if seconds != relaycommon.AutoTaskDurationSeconds && (seconds <= 0 || seconds > relaycommon.MaxTaskDurationSeconds) {
		return nil, fmt.Errorf("wan: duration %d out of range", seconds)
	}

	// 分辨率：metadata > 顶层 resolution > size 归一 > 缺省 720p（见
	// wanDefaultResolution 注释）。可归一的尺寸写法（1280x720）归一到档位；
	// 无法识别的非空取值原样下发，交给上游拒绝而不是静默改写。
	if payload.Parameters.Resolution == "" {
		payload.Parameters.Resolution = strings.TrimSpace(req.Resolution)
		if payload.Parameters.Resolution == "" {
			payload.Parameters.Resolution = helper.VideoResolutionTier(req.Size)
		}
	}
	if tier := helper.VideoResolutionTier(payload.Parameters.Resolution); tier != "" {
		payload.Parameters.Resolution = tier
	} else if payload.Parameters.Resolution == "" {
		payload.Parameters.Resolution = wanDefaultResolution
	}

	// 宽高比：metadata/顶层透传；含首帧/尾帧媒体时缺省 adaptive（输出比例
	// 跟随输入图）。其余情况不下发，走上游缺省 16:9。
	if payload.Parameters.Ratio == "" && req.Ratio != nil {
		payload.Parameters.Ratio = *req.Ratio
	}
	if payload.Parameters.Ratio == "" && hasFrameMedia(payload.Input.Media) {
		payload.Parameters.Ratio = wanRatioAdaptive
	}
	return payload, nil
}

// hasFrameMedia 判断 media 中是否含首帧/尾帧（决定 ratio 是否缺省 adaptive）。
func hasFrameMedia(media []wanMedia) bool {
	for _, m := range media {
		if m.Type == wanMediaFirstFrame || m.Type == wanMediaLastFrame {
			return true
		}
	}
	return false
}

// deriveWanMedia 把统一请求的图片/视频/音频映射为 wan media 数组：content
// 数组的角色标注（first_frame / last_frame / reference_image）优先，视频/音频
// 项按 reference_video / reference_audio 归类；无角色图片按数量启发式
// （1 张 = 首帧、2 张 = 首尾帧、3 张及以上 = 参考图，与 kling omni 的标注
// 规则一致）。需要 reference_video / reference_audio / file / link 的完整
// 控制时用 metadata.media 显式下发。
func deriveWanMedia(req *relaycommon.TaskSubmitReq) []wanMedia {
	type candidate struct {
		mediaType string
		url       string
		isImage   bool
	}
	var candidates []candidate
	for _, item := range req.Content {
		switch item.Type {
		case "image_url":
			if item.ImageURL == nil || item.ImageURL.URL == nil {
				continue
			}
			role := ""
			if item.Role != nil {
				role = *item.Role
			}
			switch role {
			case wanMediaFirstFrame, wanMediaLastFrame, wanMediaReference:
				candidates = append(candidates, candidate{mediaType: role, url: *item.ImageURL.URL, isImage: true})
			default:
				candidates = append(candidates, candidate{url: *item.ImageURL.URL, isImage: true})
			}
		case "video_url":
			if item.VideoURL == nil || item.VideoURL.URL == nil {
				continue
			}
			candidates = append(candidates, candidate{mediaType: "reference_video", url: *item.VideoURL.URL})
		case "audio_url":
			if item.AudioURL == nil || item.AudioURL.URL == nil {
				continue
			}
			candidates = append(candidates, candidate{mediaType: "reference_audio", url: *item.AudioURL.URL})
		}
	}
	if len(candidates) == 0 {
		for _, img := range req.Images {
			candidates = append(candidates, candidate{url: img, isImage: true})
		}
	}

	imageTotal := 0
	for _, c := range candidates {
		if c.isImage {
			imageTotal++
		}
	}
	media := make([]wanMedia, 0, len(candidates))
	imageOrdinal := 0
	for _, c := range candidates {
		url := strings.TrimSpace(c.url)
		if url == "" {
			continue
		}
		mediaType := c.mediaType
		if c.isImage {
			if mediaType == "" {
				switch {
				case imageTotal <= 1:
					mediaType = wanMediaFirstFrame
				case imageTotal == 2:
					if imageOrdinal == 0 {
						mediaType = wanMediaFirstFrame
					} else {
						mediaType = wanMediaLastFrame
					}
				default:
					mediaType = wanMediaReference
				}
			}
			imageOrdinal++
		}
		media = append(media, wanMedia{Type: mediaType, URL: url})
	}
	return media
}

// ============================
// happywan 家族：happywan / happywan-prime（阿里 HappyWan 全模态参考）
// ============================

// happywan 与 wan3 同属 Aliyun 风格方言：提示词在 input.prompt，参考素材统一
// 放 input.media 的 {type, url} 数组（first_frame / last_frame /
// reference_image / reference_video / reference_audio），其余参数在
// parameters。差异在于参数集合：reference_task_type（auto/reference/edit/
// extend）、audio、return_last_frame、output_format、watermark；上游默认
// 分辨率 1080P，而计费缺省档是 720p——必须显式下发缺省分辨率，否则按 720p
// 收费却按 1080P 出片。
type happyWanParameters struct {
	ReferenceTaskType string         `json:"reference_task_type,omitempty"`
	Resolution        string         `json:"resolution,omitempty"`
	Ratio             string         `json:"ratio,omitempty"`
	Duration          *dto.IntValue  `json:"duration,omitempty"`
	Audio             *dto.BoolValue `json:"audio,omitempty"`
	ReturnLastFrame   *dto.BoolValue `json:"return_last_frame,omitempty"`
	OutputFormat      string         `json:"output_format,omitempty"`
	Watermark         *dto.BoolValue `json:"watermark,omitempty"`
}

// happyWanRequestPayload 是 happywan 家族的提交体：
// { "model": "...", "input": {"prompt": ..., "media": [...]}, "parameters": {...} }。
type happyWanRequestPayload struct {
	Model      string             `json:"model"`
	Input      wanInput           `json:"input"`
	Parameters happyWanParameters `json:"parameters,omitempty"`
}

const (
	// happyWanDefaultResolution 与 wan 家族同理：上游缺省 1080P，计费缺省
	// 720p，下发值必须与计费读取的档位一致。
	happyWanDefaultResolution = "720p"
	happyWanDefaultSec        = 5
	happyWanRatioAdaptive     = "adaptive"
)

// isHappyWanModel 判断模型是否属于 happywan 家族（happywan / happywan-prime）。
func isHappyWanModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "happywan")
}

// convertHappyWanRequestPayload 把统一任务请求成形为 happywan 提交体。
func (a *TaskAdaptor) convertHappyWanRequestPayload(req *relaycommon.TaskSubmitReq, model string) (*happyWanRequestPayload, error) {
	payload, _, err := deriveHappyWanRequest(req, model)
	return payload, err
}

// deriveHappyWanRequest 同时产出成形载荷与计费事实（提交阶段），两条链路
// 共用同一份推导，避免"发给上游的参数"与"计费读取的档位"漂移。
func deriveHappyWanRequest(req *relaycommon.TaskSubmitReq, model string) (*happyWanRequestPayload, map[string]any, error) {
	payload := &happyWanRequestPayload{Model: model}
	if err := req.UnmarshalMetadata(&payload.Parameters); err != nil {
		return nil, nil, errors.Wrap(err, "unmarshal happywan metadata parameters failed")
	}
	// metadata.media 显式覆盖：reference_video / reference_audio 只能由此通道
	// 下发（统一请求没有对应的顶层字段）。
	var metaShim struct {
		Media []wanMedia `json:"media"`
	}
	if err := req.UnmarshalMetadata(&metaShim); err != nil {
		return nil, nil, errors.Wrap(err, "unmarshal happywan metadata media failed")
	}
	payload.Input.Prompt = req.Prompt
	if len(metaShim.Media) > 0 {
		payload.Input.Media = metaShim.Media
	} else {
		payload.Input.Media = deriveWanMedia(req)
	}

	// 时长优先级与 wan 一致：metadata > 顶层 duration > seconds > 缺省 5；
	// -1（自动时长）原样透传，越界交给上游拒绝（异步失败退款）。
	if payload.Parameters.Duration == nil {
		if isEffectiveAstraflowDuration(req.Duration) {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(req.Duration))
		} else if sec, parseErr := strconv.Atoi(strings.TrimSpace(req.Seconds)); parseErr == nil && isEffectiveAstraflowDuration(sec) {
			payload.Parameters.Duration = lo.ToPtr(dto.IntValue(sec))
		}
	}
	if payload.Parameters.Duration == nil {
		payload.Parameters.Duration = lo.ToPtr(dto.IntValue(happyWanDefaultSec))
	}
	seconds := int(*payload.Parameters.Duration)
	if seconds != relaycommon.AutoTaskDurationSeconds && (seconds <= 0 || seconds > relaycommon.MaxTaskDurationSeconds) {
		return nil, nil, fmt.Errorf("happywan: duration %d out of range", seconds)
	}

	// 分辨率：metadata > 顶层 resolution > size 归一 > 缺省 720p（见
	// happyWanDefaultResolution 注释）。无法识别的非空取值原样下发，交给上游拒绝。
	if payload.Parameters.Resolution == "" {
		payload.Parameters.Resolution = strings.TrimSpace(req.Resolution)
		if payload.Parameters.Resolution == "" {
			payload.Parameters.Resolution = helper.VideoResolutionTier(req.Size)
		}
	}
	if tier := helper.VideoResolutionTier(payload.Parameters.Resolution); tier != "" {
		payload.Parameters.Resolution = tier
	} else if payload.Parameters.Resolution == "" {
		payload.Parameters.Resolution = happyWanDefaultResolution
	}

	// 宽高比：metadata/顶层显式值优先；上游文档缺省 adaptive（按输入媒体与
	// 意图自动推荐），因此缺省显式下发 adaptive，不依赖上游隐含缺省。
	if payload.Parameters.Ratio == "" && req.Ratio != nil {
		payload.Parameters.Ratio = *req.Ratio
	}
	if payload.Parameters.Ratio == "" {
		payload.Parameters.Ratio = happyWanRatioAdaptive
	}

	// 提交阶段事实：输出秒数 = 请求时长（自动时长 -1 无法预知，按缺省 5 估算，
	// 结算时用上游 usage 的 input/output 秒数覆盖）；输入视频秒数在提交阶段
	// 不可知，按 0 预扣。
	outputSeconds := float64(seconds)
	if seconds == relaycommon.AutoTaskDurationSeconds || seconds <= 0 {
		outputSeconds = happyWanDefaultSec
	}
	resolutionFact := strings.ToLower(strings.TrimSpace(payload.Parameters.Resolution))
	switch resolutionFact {
	case "480p", "720p", "1080p":
	default:
		resolutionFact = happyWanDefaultResolution
	}
	facts := map[string]any{
		"seconds":        outputSeconds,
		"input_seconds":  float64(0),
		"output_seconds": outputSeconds,
		"resolution":     resolutionFact,
	}
	return payload, facts, nil
}

// happyWanUsageFacts 与 klingUsageFacts 同形：供 ExtractUsageFacts 复用同一条推导。
func happyWanUsageFacts(req *relaycommon.TaskSubmitReq, model string) (map[string]any, error) {
	_, facts, err := deriveHappyWanRequest(req, model)
	return facts, err
}

// ExtractUsageFacts 是计费事实接口的兼容包装（tiered 闸门按
// TaskUsageFactsProvider 判定，故两个接口都要实现）。
func (a *TaskAdaptor) ExtractUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	facts, err := a.ExtractUsageFactsValidated(c, info)
	if err != nil {
		return map[string]any{}
	}
	return facts
}

// ExtractUsageFactsValidated 为 tiered_expr 任务计费提供事实：kling 家族给出
// seconds/mode/sound/variant|reference；happywan 家族给出 seconds/input_seconds/
// output_seconds/resolution；其余模型返回空事实（非本适配器职责）。
func (a *TaskAdaptor) ExtractUsageFactsValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}
	model := req.Model
	if info != nil && info.UpstreamModelName != "" {
		model = info.UpstreamModelName
	}
	switch {
	case isKlingModel(model):
		return klingUsageFacts(&req, model)
	case isHappyWanModel(model):
		return happyWanUsageFacts(&req, model)
	default:
		return map[string]any{}, nil
	}
}
