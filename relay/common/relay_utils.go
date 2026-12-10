package common

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

type HasPrompt interface {
	GetPrompt() string
}

type HasImage interface {
	HasImage() bool
}

// ArkVideoPathPrefix 是 Ark 风格视频端点（/v1/videos/generations/tasks）的
// 路径前缀。该端点仅对 doubao/astraflow 渠道开放，渠道准入由 relay 层校验。
const ArkVideoPathPrefix = "/v1/videos/generations/tasks"

// IsArkVideoPath 判断请求路径是否命中 Ark 风格视频端点（含其子路径）。
// gin.Context 在测试/构造场景下可能没有挂载 Request，此时按非 Ark 路径处理。
func IsArkVideoPath(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	return strings.HasPrefix(c.Request.URL.Path, ArkVideoPathPrefix)
}

func GetFullRequestURL(baseURL string, requestURL string, channelType int) string {
	fullRequestURL := fmt.Sprintf("%s%s", baseURL, requestURL)

	if strings.HasPrefix(baseURL, "https://gateway.ai.cloudflare.com") {
		switch channelType {
		case constant.ChannelTypeOpenAI:
			fullRequestURL = fmt.Sprintf("%s%s", baseURL, strings.TrimPrefix(requestURL, "/v1"))
		case constant.ChannelTypeAzure:
			fullRequestURL = fmt.Sprintf("%s%s", baseURL, strings.TrimPrefix(requestURL, "/openai/deployments"))
		}
	}
	return fullRequestURL
}

func SanitizeURLForLog(rawURL string) string {
	if rawURL == "" {
		return rawURL
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	query := parsedURL.Query()
	if len(query) == 0 {
		return rawURL
	}

	changed := false
	for key := range query {
		if isSensitiveURLQueryKey(key) {
			query.Set(key, "***masked***")
			changed = true
		}
	}
	if !changed {
		return rawURL
	}

	parsedURL.RawQuery = query.Encode()
	return parsedURL.String()
}

func isSensitiveURLQueryKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	switch normalized {
	case "key",
		"api_key",
		"api-key",
		"apikey",
		"x-api-key",
		"access_token",
		"refresh_token",
		"id_token",
		"token",
		"authorization",
		"auth",
		"client_secret",
		"secret",
		"password",
		"passwd",
		"signature",
		"sig",
		"awsaccesskeyid",
		"x-amz-credential",
		"x-amz-security-token",
		"x-amz-signature":
		return true
	}
	return strings.Contains(normalized, "token") ||
		strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "signature")
}

func GetAPIVersion(c *gin.Context) string {
	query := c.Request.URL.Query()
	apiVersion := query.Get("api-version")
	if apiVersion == "" {
		apiVersion = c.GetString("api_version")
	}
	return apiVersion
}

func createTaskError(err error, code string, statusCode int, localError bool) *dto.TaskError {
	return &dto.TaskError{
		Code:       code,
		Message:    err.Error(),
		StatusCode: statusCode,
		LocalError: localError,
		Error:      err,
	}
}

func storeTaskRequest(c *gin.Context, info *RelayInfo, action string, requestObj TaskSubmitReq) {
	info.Action = action
	c.Set("task_request", requestObj)
}
func GetTaskRequest(c *gin.Context) (TaskSubmitReq, error) {
	v, exists := c.Get("task_request")
	if !exists {
		return TaskSubmitReq{}, fmt.Errorf("request not found in context")
	}
	req, ok := v.(TaskSubmitReq)
	if !ok {
		return TaskSubmitReq{}, fmt.Errorf("invalid task request type")
	}
	return req, nil
}

// GetTaskRequestCoerced 与 GetTaskRequest 同源，但额外接受 pinned 入口
// （/v1/tasks/:key、插件原生路由、主机协议）写入的原始 JSON 形态：这些入口由
// 插件解码阶段直接以 map 存入上下文，结构体断言会失败。需要按统一任务体解读
// 请求的调用方（视频按秒计费）用它，legacy 任务路由写入的结构体原样返回。
func GetTaskRequestCoerced(c *gin.Context) (TaskSubmitReq, error) {
	v, exists := c.Get("task_request")
	if !exists {
		return TaskSubmitReq{}, fmt.Errorf("request not found in context")
	}
	if req, ok := v.(TaskSubmitReq); ok {
		return req, nil
	}
	data, err := common.Marshal(v)
	if err != nil {
		return TaskSubmitReq{}, fmt.Errorf("invalid task request type")
	}
	var req TaskSubmitReq
	if err := common.Unmarshal(data, &req); err != nil {
		return TaskSubmitReq{}, fmt.Errorf("invalid task request type")
	}
	return req, nil
}

func validatePrompt(prompt string) *dto.TaskError {
	if strings.TrimSpace(prompt) == "" {
		return createTaskError(fmt.Errorf("prompt is required"), "invalid_request", http.StatusBadRequest, true)
	}
	return nil
}

// MaxTaskDurationSeconds caps user-supplied video duration. Duration is used
// as a billing multiplier (OtherRatio "seconds"); an unbounded value could
// overflow quota calculation into a negative charge.
const MaxTaskDurationSeconds = 3600

// AutoTaskDurationSeconds 是 Ark 视频模型的自动时长哨兵（duration:-1）：
// 由上游按提示词决定成片长度（实测 8~12s）。仅 Ark 风格渠道接受该值；
// 计费不能把它当乘数，预扣按显式兜底值估算、完成时按上游实际时长结算。
const AutoTaskDurationSeconds = -1

// validateTaskDurationBounds 校验 user-supplied 时长。allowAuto 只在
// Ark 风格渠道（接受 duration:-1 的 doubao/astraflow）为 true：-1 是透传
// 给上游的哨兵，不是计费乘数；其余负数与超上限值一律拒绝。
func validateTaskDurationBounds(req TaskSubmitReq, allowAuto bool) *dto.TaskError {
	seconds := req.Duration
	if seconds == 0 && req.Seconds != "" {
		seconds, _ = strconv.Atoi(req.Seconds)
	}
	if allowAuto && seconds == AutoTaskDurationSeconds {
		return nil
	}
	if seconds < 0 || seconds > MaxTaskDurationSeconds {
		return createTaskError(fmt.Errorf("seconds must be between 1 and %d", MaxTaskDurationSeconds), "invalid_seconds", http.StatusBadRequest, true)
	}
	return nil
}

// TaskRequestsAutoDuration 判断任务请求是否使用了自动时长哨兵
// （duration/seconds/metadata.duration 为 -1，Ark 风格语义）。
// 各入口的时长优先级并不一致（doubao 插件顶层 seconds/duration 覆盖
// metadata.duration；doubao/astraflow Go 适配器 metadata 覆盖顶层），
// 所以任一来源为 -1 都按自动时长打标：完成结算按上游实际秒数折算，
// 上游实际收到的是显式时长时折算即 no-op，两种优先级下都不会错账。
// 命中意味着提交时只能按兜底秒数预扣、完成时按上游实际时长结算。
func TaskRequestsAutoDuration(req TaskSubmitReq) bool {
	if raw, ok := req.Metadata["duration"]; ok {
		if seconds, numeric := taskDurationNumber(raw); numeric && seconds == AutoTaskDurationSeconds {
			return true
		}
	}
	if req.Duration == AutoTaskDurationSeconds {
		return true
	}
	if seconds, err := strconv.Atoi(strings.TrimSpace(req.Seconds)); err == nil && seconds == AutoTaskDurationSeconds {
		return true
	}
	return false
}

// taskDurationNumber 把 metadata 里可能出现的时长形态（JSON 数值/整型/字符串）
// 归一为整数秒；无法解析时返回 false（成形链路会忽略该值、走下一优先级）。
func taskDurationNumber(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int(typed)) {
			return 0, false
		}
		return int(typed), true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case string:
		seconds, err := strconv.Atoi(strings.TrimSpace(typed))
		return seconds, err == nil
	}
	return 0, false
}

func validateMultipartTaskRequest(c *gin.Context, info *RelayInfo, action string) (TaskSubmitReq, error) {
	var req TaskSubmitReq
	if _, err := c.MultipartForm(); err != nil {
		return req, err
	}

	formData := c.Request.PostForm
	req = TaskSubmitReq{
		Prompt:   formData.Get("prompt"),
		Model:    formData.Get("model"),
		Mode:     formData.Get("mode"),
		Image:    formData.Get("image"),
		Size:     formData.Get("size"),
		Metadata: make(map[string]interface{}),
	}

	if durationStr := formData.Get("seconds"); durationStr != "" {
		if duration, err := strconv.Atoi(durationStr); err == nil {
			req.Duration = duration
		}
	}

	if images := formData["images"]; len(images) > 0 {
		req.Images = images
	}

	for key, values := range formData {
		if len(values) > 0 && !isKnownTaskField(key) {
			if intVal, err := strconv.Atoi(values[0]); err == nil {
				req.Metadata[key] = intVal
			} else if floatVal, err := strconv.ParseFloat(values[0], 64); err == nil {
				req.Metadata[key] = floatVal
			} else {
				req.Metadata[key] = values[0]
			}
		}
	}
	return req, nil
}

func ValidateMultipartDirect(c *gin.Context, info *RelayInfo) *dto.TaskError {
	var prompt string
	var model string
	var seconds int
	var size string
	var hasInputReference bool

	var req TaskSubmitReq
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return createTaskError(err, "invalid_json", http.StatusBadRequest, true)
	}

	if len(req.Content) > 0 {
		// 与 ValidateBasicTaskRequest 的 restrict 一致：非 Ark 渠道 reject，
		// 避免参考视频/音频被静默丢弃却照常计费。
		return createTaskError(fmt.Errorf("content field is not supported by this channel"), "invalid_request", http.StatusBadRequest, true)
	}

	prompt = req.Prompt
	model = req.Model
	size = req.Size
	seconds, _ = strconv.Atoi(req.Seconds)
	if seconds == 0 {
		seconds = req.Duration
	}
	if req.InputReference != "" {
		req.Images = []string{req.InputReference}
	} else if len(req.Images) == 0 && strings.TrimSpace(req.Image) != "" {
		// 兼容单图上传
		req.Images = []string{strings.TrimSpace(req.Image)}
	}

	if strings.TrimSpace(req.Model) == "" {
		return createTaskError(fmt.Errorf("model field is required"), "missing_model", http.StatusBadRequest, true)
	}

	if req.HasImage() {
		hasInputReference = true
	}

	if taskErr := validatePrompt(prompt); taskErr != nil {
		return taskErr
	}

	if taskErr := validateTaskDurationBounds(req, false); taskErr != nil {
		return taskErr
	}

	action := constant.TaskActionTextToVideo
	if hasInputReference {
		action = constant.TaskActionImageToVideo
	}
	if strings.HasPrefix(model, "sora-2") {

		if size == "" {
			size = "720x1280"
		}

		if seconds <= 0 {
			seconds = 4
		}

		if model == "sora-2" && !lo.Contains([]string{"720x1280", "1280x720"}, size) {
			return createTaskError(fmt.Errorf("sora-2 size is invalid"), "invalid_size", http.StatusBadRequest, true)
		}
		if model == "sora-2-pro" && !lo.Contains([]string{"720x1280", "1280x720", "1792x1024", "1024x1792"}, size) {
			return createTaskError(fmt.Errorf("sora-2 size is invalid"), "invalid_size", http.StatusBadRequest, true)
		}
		// OtherRatios 已移到 Sora adaptor 的 EstimateBilling 中设置
	}

	storeTaskRequest(c, info, action, req)

	return nil
}

func isKnownTaskField(field string) bool {
	knownFields := map[string]bool{
		"prompt":          true,
		"model":           true,
		"mode":            true,
		"image":           true,
		"images":          true,
		"size":            true,
		"duration":        true,
		"input_reference": true, // Sora 特有字段
	}
	return knownFields[field]
}

func ValidateBasicTaskRequest(c *gin.Context, info *RelayInfo, action string) *dto.TaskError {
	return validateBasicTaskRequest(c, info, action, false)
}

// ValidateBasicTaskRequestWithArkContent 与 ValidateBasicTaskRequest 一致，
// 但额外接受 Ark 风格 content 数组请求（仅 doubao/astraflow 等 Ark 协议渠道
// 使用）；其余渠道收到 content 时必须显式拒绝。
func ValidateBasicTaskRequestWithArkContent(c *gin.Context, info *RelayInfo, action string) *dto.TaskError {
	return validateBasicTaskRequest(c, info, action, true)
}

func validateBasicTaskRequest(c *gin.Context, info *RelayInfo, action string, allowArkContent bool) *dto.TaskError {
	var err error
	contentType := c.GetHeader("Content-Type")
	var req TaskSubmitReq
	if strings.HasPrefix(contentType, "multipart/form-data") {
		req, err = validateMultipartTaskRequest(c, info, action)
		if err != nil {
			return createTaskError(err, "invalid_multipart_form", http.StatusBadRequest, true)
		}
	}
	// 为了metadata字段的兼容性，统一UnmarshalBodyReusable
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return createTaskError(err, "invalid_request", http.StatusBadRequest, true)
	}

	if len(req.Content) > 0 {
		if !allowArkContent {
			// content 数组是 Ark 风格渠道（doubao/astraflow）的请求格式，
			// 其余渠道不接受，避免参考视频/音频被静默丢弃却照常计费。
			return createTaskError(fmt.Errorf("content field is not supported by this channel"), "invalid_request", http.StatusBadRequest, true)
		}
		if strings.TrimSpace(req.Prompt) == "" {
			// content 数组直传时不一定有顶层 prompt，content 中的 text 项
			// 即提示词，回填供校验及下游日志使用。
			for _, item := range req.Content {
				if item.Type == "text" && item.Text != nil && strings.TrimSpace(*item.Text) != "" {
					req.Prompt = *item.Text
					break
				}
			}
		}
	}

	if taskErr := validatePrompt(req.Prompt); taskErr != nil {
		return taskErr
	}

	// -1（自动时长）只在 Ark 风格渠道放行：它是透传给上游的哨兵，
	// 计费在提交时按兜底值估算、完成时按上游实际时长结算。
	if taskErr := validateTaskDurationBounds(req, allowArkContent); taskErr != nil {
		return taskErr
	}

	if len(req.Images) == 0 && strings.TrimSpace(req.Image) != "" {
		// 兼容单图上传
		req.Images = []string{req.Image}
	}

	storeTaskRequest(c, info, action, req)
	return nil
}
