package controller

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

// startRelayOrganizationBillingHeartbeat keeps the organization billing session
// alive for the whole relay lifetime. Streaming paths renew the session on every
// chunk; non-streaming upstreams can run for many minutes and would otherwise be
// refunded by the repair task before they settle.
func startRelayOrganizationBillingHeartbeat(relayInfo *relaycommon.RelayInfo) func() {
	return service.StartOrganizationBillingSessionHeartbeat(relayInfo)
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		if !middleware.RequestLimits(c, c.GetString("original_model")).AdmitUncappedGeneration(c) {
			return
		}
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	rateLimitResponded := false
	defer func() {
		if newAPIError != nil && !rateLimitResponded {
			middleware.SetRequestErrorAttribution(c, attributionForRelayError(newAPIError))
			logger.LogError(c, fmt.Sprintf("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			// 流错误出口(returnOpenAIStreamError)已幂等补过 request id 时跳过,
			// 避免 message 尾部重复追加 "(request id: …)"。
			if !strings.Contains(newAPIError.Error(), "(request id: ") {
				newAPIError.SetMessage(common.MessageWithRequestId(newAPIError.Error(), requestId))
			}
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, newAPIError.ToOpenAIError())
			case types.RelayFormatClaude:
				c.JSON(newAPIError.StatusCode, gin.H{
					"type":  "error",
					"error": newAPIError.ToClaudeError(),
				})
			default:
				c.JSON(newAPIError.StatusCode, gin.H{
					"error": newAPIError.ToOpenAIError(),
				})
			}
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		}
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	// Playground and its plugin rounds enter Relay without the API limiter.
	// Each round has its own context. Bind the rule policy here without
	// adding legacy group counters to session-authenticated routes.
	if relayInfo.IsPlayground {
		if !middleware.BindRatePolicy(c) {
			return
		}
		defer middleware.CloseRateLease(c)
	}
	limits := middleware.RequestLimits(c, relayInfo.OriginModelName)
	if err := limits.ApplyDefaultOutputLimit(c, request); err != nil {
		newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		return
	}
	if err := limits.ValidateOutputChannel(c, request, common.GetContextKeyInt(c, constant.ContextKeyChannelType)); err != nil {
		newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		return
	}

	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)

	if relayFormat != types.RelayFormatOpenAIRealtime {
		input, output := tokens, 0
		if limits.NeedsTokens() {
			countMeta := meta
			if !needCountToken {
				countMeta = request.GetTokenCountMeta()
				input, err = service.CountRequestToken(c, countMeta, relayInfo)
				if err != nil {
					newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
					return
				}
			}
			if countMeta != nil {
				output = countMeta.MaxTokens
			}
		}
		if !limits.Admit(c, request, input, output) {
			return
		}
	}

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}
	// 把估算构成分解挂到预扣明细上，随消费日志输出（请求作用域）
	if bd := service.GetTokenEstimateBreakdown(c); bd != nil && priceData.PreConsumeDetail != nil {
		priceData.PreConsumeDetail.EstimateBreakdown = bd
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	// 非流式长请求没有 chunk 可以触发续租；不启动心跳的话，修复协程会在
	// 会话 TTL（StreamingTimeout*2）到期时把仍在进行的预扣当成孤儿退款。
	stopOrganizationBillingHeartbeat := startRelayOrganizationBillingHeartbeat(relayInfo)
	defer stopOrganizationBillingHeartbeat()

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	// Selection can reset the per-group retry index when switching groups.
	attempted := false
	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		addUsedChannel(c, channel.Id)
		if billingErr := service.PrepareTieredBillingForSelectedGroup(c, relayInfo); billingErr != nil {
			newAPIError = billingErr
			break
		}

		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		if lease := service.RateLease(c); lease != nil && attempted {
			if err := limits.ValidateOutputChannel(c, request, channel.Type); err != nil {
				newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				return
			}
			deny, retryErr := lease.Retry(c.Request.Context())
			if !middleware.RateLimitResult(c, deny, retryErr) {
				rateLimitResponded = true
				return
			}
		}
		attempted = true
		// Bedrock constructs its own HTTP request from the inbound context.
		inbound := c.Request
		traceSDK := channel.Type == constant.ChannelTypeAws && service.RateLease(c) != nil
		if traceSDK {
			c.Request = service.TraceRateLimitSend(c, inbound)
		}
		switch relayFormat {
		case types.RelayFormatOpenAIRealtime:
			newAPIError = relay.WssHelper(c, relayInfo)
		case types.RelayFormatClaude:
			newAPIError = relay.ClaudeHelper(c, relayInfo)
		case types.RelayFormatGemini:
			newAPIError = geminiRelayHandler(c, relayInfo)
		default:
			newAPIError = relayHandler(c, relayInfo)
		}

		if traceSDK {
			c.Request = inbound
		}
		if newAPIError == nil {
			// Adaptors with a private transport may not expose write hooks.
			service.MarkRateLimitSent(c)
			relayInfo.LastError = nil
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError, relayInfo)

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	recordRelayFinalUsageFailure(c, relayInfo, newAPIError)
	// 异常结束但已部分结算的流不在这里采样：样本已由结算路径记过一次（失败），
	// 再记会让同一次中断被计成两次请求。
	if newAPIError != nil && !relayInfo.AbnormalStreamSettled {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
	}
}

// CountClaudeTokens implements Anthropic's token-counting utility endpoint.
// It deliberately skips upstream generation and billing; callers use this
// endpoint to size prompts before creating a Message.
func CountClaudeTokens(c *gin.Context) {
	if !middleware.RequestLimits(c, c.GetString("original_model")).AdmitCountOnly(c) {
		return
	}
	request, err := helper.GetAndValidateClaudeRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": common.MessageWithRequestId(err.Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	info := relaycommon.GenRelayInfoClaude(c, request)
	inputTokens, err := service.CountRequestToken(c, request.GetTokenCountMeta(), info)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "api_error",
				"message": common.MessageWithRequestId(err.Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"input_tokens": inputTokens})
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if c.GetString(service.StudioExecutionContext) != "" {
		return false
	}
	if openaiErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if service.GetChannelConstraints(c).SuppressesRetry() {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

const maxErrorDetailFieldLength = 256

// appendErrorDetail records the structured upstream/client error object (type,
// code, param, message) from the relay error so usage log details can tell
// which parameter or condition was rejected. Fields are masked and bounded;
// message is capped even when debug logging is enabled.
func appendErrorDetail(other map[string]interface{}, err *types.NewAPIError) {
	if other == nil || err == nil || err.RelayError == nil {
		return
	}
	detail := map[string]string{}
	switch relayErr := err.RelayError.(type) {
	case types.OpenAIError:
		detail["message"] = relayErr.Message
		detail["type"] = relayErr.Type
		detail["param"] = relayErr.Param
		if relayErr.Code != nil {
			detail["code"] = fmt.Sprintf("%v", relayErr.Code)
		}
	case types.ClaudeError:
		detail["message"] = relayErr.Message
		detail["type"] = relayErr.Type
	default:
		return
	}
	for key, value := range detail {
		value = strings.TrimSpace(value)
		if value == "" {
			delete(detail, key)
			continue
		}
		if key == "message" {
			value = common.BoundedLogPreview(common.MaskSensitiveInfo(value), common.LocalLogContentLimit)
		} else {
			value = common.TruncateUTF8Bytes(common.MaskSensitiveURLsAndKeys(value), maxErrorDetailFieldLength)
		}
		detail[key] = value
	}
	if len(detail) == 0 {
		return
	}
	other["error_detail"] = detail
}

// attachUpstreamErrorDiagnostics adds the upstream response details captured by
// RelayErrorHandler to the error log's `other` field. It also backfills the
// upstream request id column when the provider returned an id header that the
// generic capture path did not recognize.
func attachUpstreamErrorDiagnostics(c *gin.Context, other map[string]interface{}, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if other == nil || err == nil || err.Diagnostics == nil {
		return
	}
	diagnostics := *err.Diagnostics
	if relayInfo != nil {
		diagnostics.RequestedModel = relayInfo.OriginModelName
		if relayInfo.ChannelMeta != nil {
			diagnostics.Endpoint = relayInfo.ChannelBaseUrl
			diagnostics.UpstreamModel = relayInfo.UpstreamModelName
		}
	}
	other["upstream_error"] = diagnostics
	if diagnostics.RequestID != "" && c != nil && c.GetString(common.UpstreamRequestIdKey) == "" {
		c.Set(common.UpstreamRequestIdKey, diagnostics.RequestID)
	}
}

func attributionForMidjourneyError(mjErr *taskdto.MidjourneyResponse) errattribution.Attribution {
	if mjErr == nil {
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "midjourney_error"}
	}
	if mjErr.Code == 30 {
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "overload", Code: "429"}
	}
	code := midjourneyErrorCode(mjErr.Description)
	if mjErr.FromUpstream {
		if mjErr.UpstreamStatusCode >= 400 {
			return errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: strconv.Itoa(mjErr.UpstreamStatusCode)}
		}
		return errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: code}
	}
	if mjErr.Code == constant.MjErrorUnknown {
		switch mjErr.Description {
		case "do_request_failed":
			if mjErr.TransportCause == errattribution.TransportCanceled {
				return errattribution.Attribution{Source: errattribution.SourceClient, Category: "cancelled", Code: "request_cancelled"}
			}
			cause := mjErr.TransportCause
			if cause == "" {
				cause = errattribution.TransportOther
			}
			return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: cause}
		case "read_request_body_failed":
			return errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: code}
		case "read_response_body_failed":
			if mjErr.TransportCause == errattribution.TransportCanceled {
				return errattribution.Attribution{Source: errattribution.SourceClient, Category: "cancelled", Code: "request_cancelled"}
			}
			return errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: code}
		case "unmarshal_response_body_failed", "empty_response_body", "bad_response_status_code":
			return errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: code}
		default:
			return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: code}
		}
	}
	switch mjErr.Description {
	case "quota_not_enough":
		return errattribution.Attribution{Source: errattribution.SourceClient, Category: "quota", Code: code}
	case "get_channel_info_failed", "该任务所属渠道已被禁用":
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "channel", Code: code}
	case "insert_midjourney_task_failed", "update_midjourney_task_failed",
		"copy_response_body_failed", "close_response_body_failed",
		"marshal_request_body_failed", "create_request_failed", "model_price_error":
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: code}
	case "bind_request_body_failed", "sour_base64_and_target_base64_is_required",
		"prompt_is_required", "task_id_is_required", "action_is_required",
		"index_is_required", "content_is_required", "content_parse_failed",
		"task_not_found", "task_no_found", "task_status_not_success",
		"invalid_request", "unknown_relay_action", "custom_id_is_required",
		"unknown_action", "index_parse_failed", "midjourney_task_not_found":
		return errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: code}
	}
	if strings.HasPrefix(mjErr.Description, "unknown_action:") {
		return errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: code}
	}
	return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: code}
}

func midjourneyErrorCode(description string) string {
	description = strings.TrimSpace(description)
	if description == "" {
		return "midjourney_error"
	}
	if strings.HasPrefix(description, "unknown_action:") {
		return "unknown_action"
	}
	if !isKnownMidjourneyErrorDescription(description) {
		return "midjourney_error"
	}
	return description
}

// isKnownMidjourneyErrorDescription keeps metric codes bounded to the
// enumerated Midjourney error descriptions; callers also put raw err.Error()
// strings into Description, which must not become metric keys.
func isKnownMidjourneyErrorDescription(description string) bool {
	switch description {
	case "quota_not_enough",
		"get_channel_info_failed", "该任务所属渠道已被禁用",
		"insert_midjourney_task_failed", "update_midjourney_task_failed",
		"copy_response_body_failed", "close_response_body_failed",
		"close_request_body_failed", "marshal_request_body_failed",
		"create_request_failed", "model_price_error",
		"do_request_failed", "read_request_body_failed",
		"read_response_body_failed", "unmarshal_response_body_failed",
		"empty_response_body", "bad_response_status_code",
		"bind_request_body_failed", "sour_base64_and_target_base64_is_required",
		"prompt_is_required", "task_id_is_required", "action_is_required",
		"index_is_required", "content_is_required", "content_parse_failed",
		"task_not_found", "task_no_found", "task_status_not_success",
		"invalid_request", "unknown_relay_action", "custom_id_is_required",
		"unknown_action", "index_parse_failed", "midjourney_task_not_found":
		return true
	default:
		return false
	}
}

func taskErrorAttribution(taskErr *taskdto.TaskError) errattribution.Attribution {
	if taskErr == nil {
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "task_error"}
	}
	cause := ""
	if taskErr.Error != nil {
		var apiErr *types.NewAPIError
		if errors.As(taskErr.Error, &apiErr) {
			cause = apiErr.GetTransportCause()
		}
		if cause == "" && taskErr.Code == "do_request_failed" {
			cause = errattribution.ClassifyTransportError(taskErr.Error, nil)
		}
	}
	return errattribution.ClassifyTaskError(taskErr.Code, taskErr.StatusCode, taskErr.LocalError, cause)
}

func attributionForRelayError(err *types.NewAPIError) errattribution.Attribution {
	if err == nil {
		return errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "unknown"}
	}
	input := errattribution.Input{
		ErrorCode:    string(err.GetErrorCode()),
		StatusCode:   err.StatusCode,
		FailureCause: err.GetTransportCause(),
	}
	if err.Diagnostics != nil && err.Diagnostics.StatusCode > 0 {
		input.UpstreamStatus = err.Diagnostics.StatusCode
	} else if status := err.GetUpstreamStatus(); status > 0 {
		input.UpstreamStatus = status
	}
	return errattribution.Classify(input)
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	processChannelErrorWithAttribution(c, channelError, err, relayInfo, attributionForRelayError(err))
}

func processChannelErrorWithAttribution(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo, attribution errattribution.Attribution) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.Error())))
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = err.GetErrorType()
		other["error_code"] = err.GetErrorCode()
		other["error_source"] = string(attribution.Source)
		other["error_category"] = attribution.Category
		other["status_code"] = err.StatusCode
		if cause := err.GetTransportCause(); cause != "" {
			other["failure_cause"] = cause
		}
		appendErrorDetail(other, err)
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		if relayInfo != nil {
			if diagnostics := relayInfo.ConversionDiagnostics(); len(diagnostics) > 0 {
				adminInfo["conversion_diagnostics"] = diagnostics
			}
			if relayInfo.ConversionDiagnosticsTruncated() {
				adminInfo["conversion_diagnostics_truncated"] = true
			}
		}
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		other["admin_info"] = adminInfo
		service.AppendTaskPluginContextAuditInfo(c, other)
		attachUpstreamErrorDiagnostics(c, other, err, relayInfo)
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		// 作用域/归属必须从 RelayInfo 带入，否则组织 Key 的失败日志会被归一化成个人视图。
		model.RecordErrorLog(c, userId, service.RelayConsumeLogParams(relayInfo, model.RecordConsumeLogParams{
			ChannelId:      channelId,
			ModelName:      modelName,
			TokenName:      tokenName,
			Content:        err.MaskSensitiveErrorWithStatusCode(),
			TokenId:        tokenId,
			UseTimeSeconds: useTimeSeconds,
			IsStream:       common.GetContextKeyBool(c, constant.ContextKeyIsStream),
			Group:          userGroup,
			Other:          other,
		}))
	}

}

// recordRelayUsageFailure writes the internal type=8 usage-failure row for a
// request that reached upstream. It is a no-op when no upstream request was
// attempted.
func recordRelayUsageFailure(c *gin.Context, relayInfo *relaycommon.RelayInfo, content string, other map[string]interface{}) {
	if c == nil || !common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted) {
		return
	}
	userId := c.GetInt("id")
	modelName := c.GetString("original_model")
	tokenName := c.GetString("token_name")
	tokenId := c.GetInt("token_id")
	userGroup := c.GetString("group")
	channelId := common.GetContextKeyInt(c, constant.ContextKeyUpstreamAttemptedChannelId)
	if channelId == 0 {
		channelId = c.GetInt("channel_id")
	}
	channelName := common.GetContextKeyString(c, constant.ContextKeyUpstreamAttemptedChannelName)
	if channelName == "" {
		channelName = c.GetString("channel_name")
	}
	if relayInfo != nil {
		if userId == 0 {
			userId = relayInfo.UserId
		}
		if modelName == "" {
			modelName = relayInfo.OriginModelName
		}
		if tokenId == 0 {
			tokenId = relayInfo.TokenId
		}
		if userGroup == "" {
			userGroup = relayInfo.UsingGroup
		}
		if channelId == 0 && relayInfo.ChannelMeta != nil {
			channelId = relayInfo.ChannelMeta.ChannelId
		}
	}
	if userId == 0 {
		return
	}
	if other == nil {
		other = make(map[string]interface{})
	}
	if channelId > 0 {
		other["channel_id"] = channelId
	}
	if channelName != "" {
		other["channel_name"] = channelName
	}
	useTimeSeconds := 0
	if startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime); !startTime.IsZero() {
		useTimeSeconds = int(time.Since(startTime).Seconds())
	}
	params := model.RecordConsumeLogParams{
		ChannelId:      channelId,
		ModelName:      modelName,
		TokenName:      tokenName,
		TokenId:        tokenId,
		Group:          userGroup,
		Content:        content,
		UseTimeSeconds: useTimeSeconds,
		IsStream:       common.GetContextKeyBool(c, constant.ContextKeyIsStream),
		Other:          other,
	}
	if relayInfo != nil {
		params.DiscountRatio = relayInfo.PriceData.GroupRatioInfo.UserModelDiscount
	}
	model.RecordUsageFailureLog(c, userId, service.RelayConsumeLogParams(relayInfo, params))
}

// recordRelayFinalUsageFailure records a failed relay request that reached
// upstream. Abnormal streaming requests already wrote a failed consume log and
// are excluded so one request is not counted twice.
func recordRelayFinalUsageFailure(c *gin.Context, relayInfo *relaycommon.RelayInfo, newAPIError *types.NewAPIError) {
	if newAPIError == nil || (relayInfo != nil && relayInfo.AbnormalStreamSettled) {
		return
	}
	other := map[string]interface{}{}
	if c != nil && c.Request != nil && c.Request.URL != nil {
		other["request_path"] = c.Request.URL.Path
	}
	other["error_type"] = string(newAPIError.GetErrorType())
	other["error_code"] = string(newAPIError.GetErrorCode())
	other["status_code"] = newAPIError.StatusCode
	if cause := newAPIError.GetTransportCause(); cause != "" {
		other["failure_cause"] = cause
	}
	recordRelayUsageFailure(c, relayInfo, newAPIError.MaskSensitiveErrorWithStatusCode(), other)
}

// recordTaskSubmissionUsageFailure records a task submission that failed before
// its task row was persisted. Persisted submissions stay represented by the
// tasks table even when settlement fails afterward.
func recordTaskSubmissionUsageFailure(c *gin.Context, relayInfo *relaycommon.RelayInfo, taskErr *taskdto.TaskError) {
	if c == nil || taskErr == nil || common.GetContextKeyBool(c, constant.ContextKeyTaskPersisted) {
		return
	}
	content := taskErr.Message
	if content == "" && taskErr.Error != nil {
		content = taskErr.Error.Error()
	}
	other := map[string]interface{}{
		"error_code":  taskErr.Code,
		"status_code": taskErr.StatusCode,
	}
	if c.Request != nil && c.Request.URL != nil {
		other["request_path"] = c.Request.URL.Path
	}
	recordRelayUsageFailure(c, relayInfo, content, other)
}

// midjourneyUsageFailureMode reports whether a Midjourney relay mode submits a
// new task and can therefore produce a type=8 failure row. Query, notify and
// image-seed modes are read-only lookups (local state or upstream metadata).
func midjourneyUsageFailureMode(relayMode int) bool {
	switch relayMode {
	case relayconstant.RelayModeMidjourneyNotify,
		relayconstant.RelayModeMidjourneyTaskFetch,
		relayconstant.RelayModeMidjourneyTaskFetchByCondition,
		relayconstant.RelayModeMidjourneyTaskImageSeed:
		return false
	default:
		return true
	}
}

// recordMidjourneyUsageFailure records a failed Midjourney submit/swap-face
// request when no midjourneys row was created.
func recordMidjourneyUsageFailure(c *gin.Context, relayInfo *relaycommon.RelayInfo, mjErr *taskdto.MidjourneyResponse) {
	if c == nil || mjErr == nil || relayInfo == nil || !midjourneyUsageFailureMode(relayInfo.RelayMode) {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyMidjourneyTaskPersisted) {
		return
	}
	content := strings.TrimSpace(fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result))
	if content == "" {
		content = "midjourney_error"
	}
	other := map[string]interface{}{
		"error_code":  mjErr.Code,
		"description": mjErr.Description,
	}
	if mjErr.UpstreamStatusCode > 0 {
		other["upstream_status"] = mjErr.UpstreamStatusCode
	}
	if c.Request != nil && c.Request.URL != nil {
		other["request_path"] = c.Request.URL.Path
	}
	recordRelayUsageFailure(c, relayInfo, content, other)
}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *taskdto.MidjourneyResponse
	if midjourneyUsageFailureMode(relayInfo.RelayMode) {
		if !middleware.BindRatePolicy(c) || !middleware.RequestLimits(c, relayInfo.OriginModelName).AdmitUncappedGeneration(c) {
			return
		}
		defer middleware.CloseRateLease(c)
	}
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		recordMidjourneyUsageFailure(c, relayInfo, mjErr)
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		middleware.SetRequestErrorAttribution(c, attributionForMidjourneyError(mjErr))
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

// RelayTaskPluginEndpoint keeps unclaimed shared-endpoint traffic on its
// existing handler while claimed requests enter the generation-pinned
// host-owned protocol bridge.
func RelayTaskPluginEndpoint(c *gin.Context, fallback gin.HandlerFunc) {
	pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint)
	if !exists {
		fallback(c)
		return
	}
	pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint)
	if !ok || pinned.Plugin == nil || pinned.Generation == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": "Task protocol request failed",
				"type":    "new_api_error",
				"code":    "task_protocol_error",
			},
		})
		return
	}
	if pinned.Protocol != "openai_responses" {
		fallback(c)
		return
	}
	serveTaskPluginProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
}

func RelayTaskFetch(c *gin.Context) {
	// A lookup may poll a provider, but it never starts another generation.
	if !middleware.BindRatePolicy(c) {
		return
	}
	// Keep user-only admission ahead of database access. With model RPM
	// rules, reserve all matching scopes together after the ownership check.
	needsModel := middleware.TaskFetchNeedsModel(c)
	if !needsModel && !middleware.RequestLimits(c, "").AdmitCountOnly(c) {
		return
	}
	defer middleware.CloseRateLease(c)
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	task, taskErr := relay.LoadTaskForFetch(c, relayInfo.RelayMode)
	if taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}
	if needsModel {
		name := task.Properties.OriginModelName
		common.SetContextKey(c, constant.ContextKeyOriginalModel, name)
		if !middleware.RequestLimits(c, name).AdmitCountOnly(c) {
			return
		}
	}
	if taskErr := relay.RelayTaskFetch(c, task); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

type taskSubmissionOutcome struct {
	Result    *relay.TaskSubmitResult
	Task      *model.Task
	RelayInfo *relaycommon.RelayInfo
}

func RelayTask(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskSubmissionError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if action := c.GetString("task_action"); action != "" {
		relayInfo.Action = action
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	if taskErr := relay.ApplyOriginTaskAffinity(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}

	if !middleware.BindRatePolicy(c) || !middleware.RequestLimits(c, relayInfo.OriginModelName).AdmitUncappedGeneration(c) {
		return
	}
	defer middleware.CloseRateLease(c)
	outcome, taskErr := executeTaskSubmission(c, relayInfo)
	if taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	presentTaskSubmission(c, outcome)
}

// executeTaskSubmission owns the retry, billing, and persistence lifecycle.
// It deliberately performs no client response writes so JSON and protocol
// presenters share the same durable task barrier. Its cancellation semantics
// come from c.Request.Context: native task endpoints use the client context,
// while the Responses bridge supplies an independently bounded context.
func executeTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (*taskSubmissionOutcome, *taskdto.TaskError) {
	return executeTaskSubmissionWith(c, relayInfo, relay.RelayTaskSubmit)
}

type taskSubmitAttempt func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError)

func executeTaskSubmissionWith(
	c *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	submit taskSubmitAttempt,
) (outcome *taskSubmissionOutcome, taskErr *taskdto.TaskError) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	diagnostics.start(relayInfo)
	var result *relay.TaskSubmitResult
	durable := false
	stage := "start"
	defer func() {
		if relayInfo.TaskRelayInfo != nil && relayInfo.StopBillingHeartbeat != nil {
			relayInfo.StopBillingHeartbeat()
			relayInfo.StopBillingHeartbeat = nil
		}
		if !durable && relayInfo.Billing != nil {
			diagnostics.refund(stage)
			relayInfo.Billing.Refund(c)
		}
		if taskErr != nil {
			recordTaskSubmissionUsageFailure(c, relayInfo, taskErr)
		}
	}()
	stage = "before_attempt"
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_attempt", 0)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}

	// Selection can reset the per-group retry index when switching groups.
	attempted := false
	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		stage = "select_channel"
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("before_attempt", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}
		diagnostics.attempt(retryParam.GetRetry()+1, channel, relayInfo.LockedChannel != nil)

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			stage = "read_body"
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		stage = "submit"
		if lease := service.RateLease(c); lease != nil && attempted {
			deny, retryErr := lease.Retry(c.Request.Context())
			if retryErr != nil {
				logger.LogWarn(c, "rate limit check failed: "+retryErr.Error())
				return nil, service.TaskErrorWrapperLocal(errors.New("rate limit unavailable"), "rate_limit_check_failed", http.StatusServiceUnavailable)
			}
			if deny != nil {
				message, _ := middleware.RecordLimitDenial(c, deny)
				return nil, service.TaskErrorWrapperLocal(errors.New(message), "rate_limit_exceeded", http.StatusTooManyRequests)
			}
		}
		attempted = true
		result, taskErr = submit(c, relayInfo)
		if taskErr == nil && result != nil {
			service.MarkRateLimitSent(c)
		}
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("after_submit", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		if taskErr == nil {
			diagnostics.attemptSucceeded(retryParam.GetRetry()+1, result)
			break
		}

		if !taskErr.LocalError {
			processChannelErrorWithAttribution(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode),
				relayInfo,
				taskErrorAttribution(taskErr))
		}

		willRetry := shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry())
		diagnostics.attemptFailed(retryParam.GetRetry()+1, channel, taskErr, willRetry)
		if !willRetry {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	if taskErr != nil {
		diagnostics.failed(stage, "task_error", taskErr, false)
		return nil, taskErr
	}
	if result == nil {
		taskErr = service.TaskErrorWrapperLocal(errors.New("task submission returned no result"), "task_submit_failed", http.StatusInternalServerError)
		diagnostics.failed("submit", "missing_result", taskErr, false)
		return nil, taskErr
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_reserve", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// Reserve any submit-time upward billing adjustment before persistence.
	// This keeps insertion failures fully refundable while ensuring settlement
	// after the barrier normally has a zero positive delta.
	if relayInfo.Billing != nil {
		stage = "reserve"
		diagnostics.reserve("reserve_start", result.Quota)
		if reserveErr := relayInfo.Billing.Reserve(result.Quota); reserveErr != nil {
			common.SysError("reserve adjusted task billing error: " + reserveErr.Error())
			taskErr = service.TaskErrorWrapperLocal(errors.New("insufficient quota for adjusted task cost"), string(types.ErrorCodeInsufficientUserQuota), http.StatusForbidden)
			diagnostics.failed("reserve", "insufficient_quota", taskErr, false)
			return nil, taskErr
		}
		diagnostics.reserve("reserve_complete", result.Quota)
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_insert", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	stage = "insert"
	task := model.InitTask(result.Platform, relayInfo)
	task.DiscountRatio = model.NormalizeDiscountRatio(relayInfo.PriceData.GroupRatioInfo.UserModelDiscount)
	task.PrivateData.Execution = service.TaskExecutionSnapshotFromContext(c)
	task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
	task.PrivateData.BillingSource = relayInfo.BillingSource
	task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
	task.PrivateData.TokenId = relayInfo.TokenId
	task.PrivateData.NodeName = common.NodeName
	// 自动时长（duration:-1）的预扣只能按兜底秒数估算，完成时按上游实际
	// 时长结算；标记必须进计费快照，轮询阶段才知道要折算出差额。
	autoDuration := false
	if taskReq, reqErr := relaycommon.GetTaskRequestCoerced(c); reqErr == nil {
		autoDuration = relaycommon.TaskRequestsAutoDuration(taskReq)
	}
	billingContext := &model.TaskBillingContext{
		ModelPrice:         relayInfo.PriceData.ModelPrice,
		GroupRatio:         relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		UserModelDiscount:  relayInfo.PriceData.GroupRatioInfo.UserModelDiscount,
		ModelRatio:         relayInfo.PriceData.ModelRatio,
		OtherRatios:        relayInfo.PriceData.OtherRatios(),
		OriginModelName:    relayInfo.OriginModelName,
		PerCallBilling:     common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
		AutoDuration:       autoDuration,
		TieredSnapshot:     relayInfo.TieredBillingSnapshot,
		BillingRuleVersion: common.BillingRuleVersionA1,
	}
	exactQuota := relayInfo.PriceData.ExactQuota
	if relayInfo.QuotaClamp == nil && !exactQuota.IsNegative() && (!exactQuota.IsZero() || result.Quota == 0) {
		billingContext.ExactQuota = common.FormatExactQuotaState(exactQuota)
	} else {
		// 提交时精确值被钳制/非有限（或与正整数 quota 矛盾）：不得写入
		// 饱和的 ExactQuota，也不得让后续从快照反推精确基线。
		billingContext.ExactQuotaUnavailable = true
	}
	task.PrivateData.BillingContext = billingContext
	task.Quota = result.Quota
	task.Data = result.TaskData
	if len(result.PluginState) > 0 {
		task.PrivateData.PluginState = result.PluginState
	}
	task.Action = relayInfo.Action
	if immediate := result.Immediate; immediate != nil {
		task.Status = model.TaskStatus(immediate.Status)
		task.Progress = immediate.Progress
		if immediate.Status == model.TaskStatusSuccess || immediate.Status == model.TaskStatusFailure {
			task.FinishTime = time.Now().Unix()
		}
		if immediate.Status == model.TaskStatusFailure {
			task.FailReason = immediate.Reason
		}
		if immediate.Url != "" {
			task.PrivateData.ResultURL = immediate.Url
		} else if immediate.Status == model.TaskStatusSuccess {
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
	}
	diagnostics.insertStart(task)
	if insertErr := service.InsertSubmittedTask(c.Request.Context(), task); insertErr != nil {
		// A replay cannot refund the original task's precharge.
		durable = errors.Is(insertErr, service.ErrTaskSessionInUse)
		common.SysError("insert task error: " + insertErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to persist task"), "task_insert_failed", http.StatusInternalServerError)
		diagnostics.failed("insert", "database_error", taskErr, false)
		return nil, taskErr
	}
	common.SetContextKey(c, constant.ContextKeyTaskPersisted, true)
	durable = true
	stage = "settle"
	diagnostics.durable(task)
	diagnostics.settleStart(task, result.Quota)

	if settleErr := service.SettleSubmittedTask(c, relayInfo, task); settleErr != nil {
		common.SysError("settle task billing error: " + settleErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to settle task billing"), "task_billing_settlement_failed", http.StatusInternalServerError)
		diagnostics.failed("settle", "billing_error", taskErr, true)
		return nil, taskErr
	}
	service.LogTaskConsumption(c, relayInfo, task)
	diagnostics.complete(task, result.Quota)

	return &taskSubmissionOutcome{Result: result, Task: task, RelayInfo: relayInfo}, nil
}

func presentTaskSubmission(c *gin.Context, outcome *taskSubmissionOutcome) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	otherRatios := outcome.RelayInfo.PriceData.OtherRatios()
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	if ratiosJSON, err := common.Marshal(otherRatios); err == nil {
		c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedRoute); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedRoute); ok && pinned.Plugin != nil && pinned.Route.Render != "" {
			view, err := service.BuildTaskPluginView(outcome.Task)
			requestValue, _ := c.Get(pluginruntime.ContextKeyRouteRequest)
			requestContext, _ := requestValue.(pluginruntime.RouteRequestContext)
			if err == nil {
				viewValue, valueErr := taskPluginProtocolJSONValue(view)
				if valueErr == nil {
					if body, callErr := pinned.Plugin.Engine.CallPath(c.Request.Context(), "native", []string{pinned.Route.Render}, requestContext.JSValue(), viewValue); callErr == nil {
						diagnostics.present(outcome.Task, "native_presenter")
						c.JSON(http.StatusOK, body)
						return
					} else {
						logger.LogError(c, "task plugin native submit presenter failed: "+callErr.Error())
					}
				} else {
					logger.LogError(c, "encode task plugin native submit view failed: "+valueErr.Error())
				}
			} else {
				logger.LogError(c, "build task plugin native submit view failed: "+err.Error())
			}
		}
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint); ok && pinned.Protocol == "openai_video" && pinned.Operation.Name == "create" {
			diagnostics.present(outcome.Task, "openai_video_create")
			c.JSON(http.StatusOK, outcome.Task.ToOpenAIVideo())
			return
		}
	}
	createdAt := outcome.Task.CreatedAt
	if createdAt == 0 {
		createdAt = outcome.Task.SubmitTime
	}
	diagnostics.present(outcome.Task, "host_fallback")
	c.JSON(http.StatusOK, map[string]any{
		"id":         outcome.Task.TaskID,
		"task_id":    outcome.Task.TaskID,
		"status":     "queued",
		"model":      outcome.RelayInfo.OriginModelName,
		"created_at": createdAt,
	})
}

func respondTaskSubmissionError(c *gin.Context, taskErr *taskdto.TaskError) {
	if taskErr != nil {
		middleware.SetRequestErrorAttribution(c, taskErrorAttribution(taskErr))
	}
	newTaskPluginSubmitDiagnostics(c).presentError(taskErr)
	if middleware.RespondTaskPluginError(c, taskErr) {
		return
	}
	respondTaskError(c, taskErr)
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	if taskErr != nil {
		middleware.SetRequestErrorAttribution(c, taskErrorAttribution(taskErr))
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *taskdto.TaskError, retryTimes int) bool {
	if taskErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if service.GetChannelConstraints(c).SuppressesRetry() {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
