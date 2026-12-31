package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func sendStreamData(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool) error {
	if data == "" {
		return nil
	}

	if !forceFormat && !thinkToContent {
		return helper.StringData(c, data)
	}

	var lastStreamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &lastStreamResponse); err != nil {
		return err
	}

	if !thinkToContent {
		return helper.ObjectData(c, lastStreamResponse)
	}

	hasThinkingContent := false
	hasContent := false
	var thinkingContent strings.Builder
	for _, choice := range lastStreamResponse.Choices {
		if len(choice.Delta.GetReasoningContent()) > 0 {
			hasThinkingContent = true
			thinkingContent.WriteString(choice.Delta.GetReasoningContent())
		}
		if len(choice.Delta.GetContentString()) > 0 {
			hasContent = true
		}
	}

	// Handle think to content conversion
	if info.ThinkingContentInfo.IsFirstThinkingContent {
		if hasThinkingContent {
			response := lastStreamResponse.Copy()
			for i := range response.Choices {
				// send `think` tag with thinking content
				response.Choices[i].Delta.SetContentString("<think>\n" + thinkingContent.String())
				response.Choices[i].Delta.ReasoningContent = nil
				response.Choices[i].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.IsFirstThinkingContent = false
			info.ThinkingContentInfo.HasSentThinkingContent = true
			return helper.ObjectData(c, response)
		}
	}

	if lastStreamResponse.Choices == nil || len(lastStreamResponse.Choices) == 0 {
		return helper.ObjectData(c, lastStreamResponse)
	}

	// Process each choice
	for i, choice := range lastStreamResponse.Choices {
		// Handle transition from thinking to content
		// only send `</think>` tag when previous thinking content has been sent
		if hasContent && !info.ThinkingContentInfo.SendLastThinkingContent && info.ThinkingContentInfo.HasSentThinkingContent {
			response := lastStreamResponse.Copy()
			for j := range response.Choices {
				response.Choices[j].Delta.SetContentString("\n</think>\n")
				response.Choices[j].Delta.ReasoningContent = nil
				response.Choices[j].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.SendLastThinkingContent = true
			helper.ObjectData(c, response)
		}

		// Convert reasoning content to regular content if any
		if len(choice.Delta.GetReasoningContent()) > 0 {
			lastStreamResponse.Choices[i].Delta.SetContentString(choice.Delta.GetReasoningContent())
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		} else if !hasThinkingContent && !hasContent {
			// flush thinking content
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		}
	}

	return helper.ObjectData(c, lastStreamResponse)
}

const statusClientClosedRequest = 499

// openAIStreamResultError 把流式扫描器的异常结束原因映射为对外的 OpenAI 错误。
// 客户端断开/空闲超时/扫描器或数据处理错误均返回错误——调用方据此跳过计费。
func openAIStreamResultError(st *relaycommon.StreamStatus) *types.NewAPIError {
	underlyingErr := st.EndError
	if underlyingErr == nil {
		underlyingErr = fmt.Errorf("stream ended with reason %s", st.EndReason)
	}
	switch st.EndReason {
	case relaycommon.StreamEndReasonTimeout:
		return types.NewOpenAIError(underlyingErr, types.ErrorCodeStreamIdleTimeout, http.StatusGatewayTimeout, types.ErrOptionWithSkipRetry())
	case relaycommon.StreamEndReasonClientGone, relaycommon.StreamEndReasonPingFail:
		return types.NewOpenAIError(underlyingErr, types.ErrorCodeStreamClientClosed, statusClientClosedRequest, types.ErrOptionWithSkipRetry())
	case relaycommon.StreamEndReasonHandlerStop:
		return types.NewOpenAIError(underlyingErr, types.ErrorCodeStreamDataHandler, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	default:
		return types.NewOpenAIError(underlyingErr, types.ErrorCodeStreamScannerFailed, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
}

// incompleteOpenAIStreamError 上游流在 [DONE] 或完整结束响应之前就关闭。
func incompleteOpenAIStreamError() *types.NewAPIError {
	return types.NewOpenAIError(
		fmt.Errorf("upstream stream ended before [DONE] or a complete finish response"),
		types.ErrorCodeStreamIncomplete,
		http.StatusBadGateway,
		types.ErrOptionWithSkipRetry(),
	)
}

// lastOpenAIStreamResponseFinished 判断最后一条 SSE 数据是否表示完整结束
// （含 finish_reason 的 choices）。
func lastOpenAIStreamResponseFinished(lastStreamData string) bool {
	if lastStreamData == "" {
		return false
	}
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(lastStreamData, &streamResponse); err != nil {
		return false
	}
	return streamResponse.IsFinished()
}

// returnOpenAIStreamError 处理流错误响应：客户端已断开则直接返回；尚未写出任何
// 数据则清掉 SSE 头并返回普通 HTTP 错误；否则在流里发一个 OpenAI 兼容的错误事件。
func returnOpenAIStreamError(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError, clientDisconnected bool) (*dto.Usage, *types.NewAPIError) {
	// 幂等补充网关侧 request id，与 controller.Relay 统一错误出口的格式
	// (message 尾部追加 "(request id: …)")一致。流式中断类错误可能经不经过
	// Relay defer 的出口(如 /v1/responses 插件协议桥)直接序列化,此前这类
	// 502 报文体里没有 request id,运维无法关联网关日志。
	if c != nil {
		if requestID := c.GetString(common.RequestIdKey); requestID != "" &&
			!strings.Contains(apiErr.Error(), "(request id: ") {
			apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), requestID))
		}
	}
	if clientDisconnected {
		helper.MarkStreamErrorResponseHandled(c)
		return nil, apiErr
	}
	if c == nil || c.Writer == nil || !c.Writer.Written() {
		helper.ClearEventStreamHeaders(c)
		return nil, apiErr
	}
	if info == nil || info.RelayFormat != types.RelayFormatOpenAI {
		helper.MarkStreamErrorResponseHandled(c)
		return nil, apiErr
	}
	if err := helper.OpenAIStreamError(c, apiErr); err != nil {
		logger.LogError(c, "failed to send stream error event: "+err.Error())
	}
	return nil, apiErr
}

func OaiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	model := info.UpstreamModelName
	var responseId string
	var createAt int64 = 0
	var systemFingerprint string
	var containStreamUsage bool
	var responseTextBuilder strings.Builder
	var toolCount int
	var usage = &dto.Usage{}
	var lastStreamData string
	var secondLastStreamData string // 保留倒数第二个stream data；部分兼容网关把完整usage放在倒数第二个事件
	seenStreamToolCalls := make(map[string]struct{})
	var streamFunctionCallNames []string

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if lastStreamData != "" {
			if err := HandleStreamFormat(c, info, lastStreamData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
				common.SysLog("error handling stream format: " + err.Error())
				sr.Error(err)
			}
		}
		if len(data) > 0 {
			if lastStreamData != "" {
				secondLastStreamData = lastStreamData
			}

			lastStreamData = data
			collectStreamFunctionCallNames(data, seenStreamToolCalls, &streamFunctionCallNames)
			if err := processTokenData(info.RelayMode, data, &responseTextBuilder, &toolCount); err != nil {
				logger.LogError(c, "error processing stream token data: "+err.Error())
				sr.Error(err)
			}
		}
	})

	// 处理最后的响应；异常结束时错误只记日志，usage 仍要取到最后一份证据
	shouldSendLastResp := true
	if err := handleLastResponse(lastStreamData, &responseId, &createAt, &systemFingerprint, &model, &usage,
		&containStreamUsage, info, &shouldSendLastResp); err != nil {
		logger.LogError(c, fmt.Sprintf("error handling last response: %s, lastStreamData: [%s]", err.Error(), lastStreamData))
	}

	// 部分兼容网关把完整的累计usage附在倒数第二个事件上，随后发送一个空的最后事件。
	// 仅当最后一个事件没有有效usage时，回退到倒数第二个事件的完整快照。
	usageFrame := lastStreamData
	if !containStreamUsage && secondLastStreamData != "" {
		var streamResp struct {
			Usage *dto.Usage `json:"usage"`
		}
		err := common.Unmarshal([]byte(secondLastStreamData), &streamResp)
		if err == nil && streamResp.Usage != nil &&
			((info.OrganizationSyncAttempt && service.ValidUsage(streamResp.Usage)) ||
				(streamResp.Usage.PromptTokens > 0 && (streamResp.Usage.CompletionTokens > 0 || streamResp.Usage.TotalTokens > 0))) {
			usage = dto.MergeUsageNonZero(usage, streamResp.Usage)
			containStreamUsage = true
			usageFrame = secondLastStreamData

			if common.DebugEnabled {
				logger.LogDebug(c, "usage extracted from second last SSE: PromptTokens=%d, CompletionTokens=%d, TotalTokens=%d, InputTokens=%d, OutputTokens=%d",
					usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens,
					usage.InputTokens, usage.OutputTokens)
			}
		}
	}

	if info.OrganizationSyncAttempt {
		reported := hasChatTokenCounts(usageFrame)
		if !containStreamUsage {
			reported = reported || hasChatTokenCounts(secondLastStreamData)
			containStreamUsage = reported
		}
		common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, !reported)
	}
	if !containStreamUsage {
		usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		usage.CompletionTokens += toolCount * 7
	}

	applyUsagePostProcessing(info, usage, common.StringToByteSlice(usageFrame))

	// 流式扫描异常（空闲超时 / 扫描器错误 / 客户端断开 / panic / ping 失败）：
	// 上游通常已开工并按上游口径计费，这里按已掌握用量部分结算（宁多收不漏收），
	// 再返回错误；结算后 controller 的退款 defer 不再退款。
	if st := info.StreamStatus; st != nil && !st.IsNormalEnd() {
		service.SettleAbnormalStreamEnd(c, info, usage)
		clientDisconnected := st.EndReason == relaycommon.StreamEndReasonClientGone ||
			st.EndReason == relaycommon.StreamEndReasonPingFail
		return returnOpenAIStreamError(c, info, openAIStreamResultError(st), clientDisconnected)
	}
	// 干净 EOF 但未收到完整结束响应（无 [DONE] / finish_reason）：视为不完整流。
	if st := info.StreamStatus; st != nil && st.EndReason == relaycommon.StreamEndReasonEOF &&
		!lastOpenAIStreamResponseFinished(lastStreamData) {
		service.SettleAbnormalStreamEnd(c, info, usage)
		return returnOpenAIStreamError(c, info, incompleteOpenAIStreamError(), false)
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		if shouldSendLastResp {
			_ = sendStreamData(c, info, lastStreamData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent)
		}
	}

	for _, name := range streamFunctionCallNames {
		info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
	}

	HandleFinalResponse(c, info, lastStreamData, responseId, createAt, model, systemFingerprint, usage, containStreamUsage)

	return usage, nil
}

func collectStreamFunctionCallNames(data string, seen map[string]struct{}, names *[]string) {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
		return
	}
	for _, choice := range streamResponse.Choices {
		for i, tc := range choice.Delta.ToolCalls {
			name := strings.TrimSpace(tc.Function.Name)
			if name == "" {
				continue
			}
			toolIdx := i
			if tc.Index != nil {
				toolIdx = *tc.Index
			}
			fallbackKey := fmt.Sprintf("index\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			activeKey := fmt.Sprintf("active\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			callID := strings.TrimSpace(tc.ID)
			if callID != "" {
				idKey := fmt.Sprintf("id\x00%d\x00%s", choice.Index, callID)
				if _, ok := seen[idKey]; ok {
					continue
				}
				seen[idKey] = struct{}{}
				seen[activeKey] = struct{}{}
				if _, delayedID := seen[fallbackKey]; delayedID {
					delete(seen, fallbackKey)
					continue
				}
			} else {
				if _, ok := seen[fallbackKey]; ok {
					continue
				}
				if _, ok := seen[activeKey]; ok {
					continue
				}
				seen[fallbackKey] = struct{}{}
				seen[activeKey] = struct{}{}
			}
			*names = append(*names, name)
		}
	}
}

// Chat DTOs store usage by value. Check the wire data when zero counts
// could mean either missing usage or an explicit report of zero tokens.
func hasChatTokenCounts(data string) bool {
	return hasReportedTokenCounts(data, "usage", "prompt_tokens", "completion_tokens")
}

// A decoded usage object can be empty, null, or carry unrelated metadata.
// A positive total without a usable breakdown cannot establish a zero bill.
func hasReportedTokenCounts(data, path string, fields ...string) bool {
	usage := gjson.Get(data, path)
	total := usage.Get("total_tokens")
	zero := total.Type == gjson.Number && total.Int() == 0
	positive := false
	// A partial positive report is useful. Zero requires an explicit total
	// or a complete input/output pair from the same naming convention.
	for i := 0; i+1 < len(fields); i += 2 {
		input, output := usage.Get(fields[i]), usage.Get(fields[i+1])
		hasInput, hasOutput := input.Type == gjson.Number, output.Type == gjson.Number
		if (hasInput && input.Int() < 0) || (hasOutput && output.Int() < 0) {
			return false
		}
		positive = positive || (hasInput && input.Int() > 0) || (hasOutput && output.Int() > 0)
		zero = zero || (hasInput && hasOutput && input.Int() == 0 && output.Int() == 0)
	}
	if positive {
		return !total.Exists() || total.Int() > 0
	}
	if !zero || total.Int() != 0 {
		return false
	}
	// Reuse the accounting DTO's checks for cache writes, image, reasoning,
	// and other counters. OutputTokensDetails is a separate native alias.
	var counts dto.Usage
	if common.UnmarshalJsonStr(usage.Raw, &counts) != nil {
		return false
	}
	for current := &counts; current != nil; {
		if dto.HasOpenAIUsageTokens(current) ||
			(current.OutputTokensDetails != nil && *current.OutputTokensDetails != (dto.OutputTokenDetails{})) {
			return false
		}
		billing := current.BillingUsage
		if billing == nil {
			break
		}
		if dto.HasClaudeUsageTokens(billing.ClaudeUsage) || dto.HasGeminiUsageMetadataTokens(billing.GeminiUsageMetadata) {
			return false
		}
		current = billing.OpenAIUsage
	}
	return true
}

func OpenaiHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	var simpleResponse dto.OpenAITextResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	logger.LogDebug(c, "upstream response body: %s", responseBody)
	// Unmarshal to simpleResponse
	if info.ChannelType == constant.ChannelTypeOpenRouter && info.ChannelOtherSettings.IsOpenRouterEnterprise() {
		// 尝试解析为 openrouter enterprise
		var enterpriseResponse openrouter.OpenRouterEnterpriseResponse
		err = common.Unmarshal(responseBody, &enterpriseResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if enterpriseResponse.Success {
			responseBody = enterpriseResponse.Data
		} else {
			logger.LogError(c, fmt.Sprintf("openrouter enterprise response success=false, data: %s", enterpriseResponse.Data))
			return nil, types.NewOpenAIError(fmt.Errorf("openrouter response success=false"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	err = common.Unmarshal(responseBody, &simpleResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if oaiError := simpleResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	for _, choice := range simpleResponse.Choices {
		if choice.FinishReason == constant.FinishReasonContentFilter {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "openai_finish_reason=content_filter")
			break
		}
	}

	for _, choice := range simpleResponse.Choices {
		for _, tc := range choice.Message.ParseToolCalls() {
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, tc.Function.Name)
		}
	}

	forceFormat := false
	if info.ChannelSetting.ForceFormat {
		forceFormat = true
	}

	usageModified := false
	if info.OrganizationSyncAttempt {
		// Never fill a missing prompt with an estimate alongside real output.
		reported := hasChatTokenCounts(string(responseBody))
		common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, !reported)
	} else if simpleResponse.Usage.PromptTokens == 0 {
		completionTokens := simpleResponse.Usage.CompletionTokens
		if completionTokens == 0 {
			for _, choice := range simpleResponse.Choices {
				ctkm := service.CountTextToken(choice.Message.StringContent()+choice.Message.GetReasoningContent(), info.UpstreamModelName)
				completionTokens += ctkm
			}
		}
		fallbackUsage := &dto.Usage{
			PromptTokens:     info.GetEstimatePromptTokens(),
			CompletionTokens: completionTokens,
			TotalTokens:      info.GetEstimatePromptTokens() + completionTokens,
		}
		simpleResponse.Usage = *fallbackUsage
		usageModified = true
	}

	applyUsagePostProcessing(info, &simpleResponse.Usage, responseBody)

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if usageModified {
			var bodyMap map[string]interface{}
			err = common.Unmarshal(responseBody, &bodyMap)
			if err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			bodyMap["usage"] = simpleResponse.Usage
			responseBody, _ = common.Marshal(bodyMap)
		}
		if forceFormat {
			responseBody, err = common.Marshal(simpleResponse)
			if err != nil {
				return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
			}
		} else {
			break
		}
	case types.RelayFormatClaude:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatClaude, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatGemini, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		geminiRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = geminiRespStr
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &simpleResponse.Usage, nil
}
