package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, responsesResponse.Usage == nil || !hasReportedTokenCounts(string(responseBody), "usage", "input_tokens", "output_tokens"))
	usage := relayconvert.NormalizeResponsesUsage(responsesResponse.Usage)
	// Count actual tool invocations from Output (not tool declarations).
	for _, output := range responsesResponse.Output {
		switch output.Type {
		case dto.BuildInCallWebSearchCall:
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		case dto.BuildInCallFileSearchCall:
			info.CountBillableToolCall(dto.BuildInCallFileSearchCall, "")
		case dto.BuildInCallFunctionCall:
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, output.Name)
		}
	}

	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	if !relaycommon.IsNonBillableResponsesStatus(responsesResponse.Status) {
		for i := range responsesResponse.Output {
			idx := i
			imageCounter.Observe(&responsesResponse.Output[i], &idx)
		}
	}
	imageCounter.Commit(info)

	return usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	var usage = &dto.Usage{}
	var responseTextBuilder strings.Builder
	var sawCompleted, sawUsage bool
	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	imageCommitted := false

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		var streamResponse dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			logger.LogError(c, "failed to unmarshal stream response: "+err.Error())
			sr.Error(err)
			return
		}
		sendResponsesStreamData(c, streamResponse, data)
		// Capture partial consumption independently of completion and image delivery.
		completed := streamResponse.Type == "response.completed" || streamResponse.Type == "response.done"
		if (completed || (info.OrganizationSyncAttempt && streamResponse.Type == "response.incomplete")) &&
			streamResponse.Response != nil && streamResponse.Response.Usage != nil {
			sawUsage = sawUsage || hasReportedTokenCounts(data, "response.usage", "input_tokens", "output_tokens")
			incomingUsage := relayconvert.NormalizeResponsesUsage(streamResponse.Response.Usage)
			usage = dto.MergeUsageNonZero(usage, incomingUsage)
		}
		switch streamResponse.Type {
		case "response.completed", "response.done":
			sawCompleted = true
			if streamResponse.Response != nil {
				if !imageCommitted {
					if relaycommon.IsNonBillableResponsesStatus(streamResponse.Response.Status) {
						imageCounter.Reset()
						imageCounter.Commit(info)
						imageCommitted = true
					} else {
						for i := range streamResponse.Response.Output {
							idx := i
							imageCounter.Observe(&streamResponse.Response.Output[i], &idx)
						}
						imageCounter.Commit(info)
						imageCommitted = true
					}
				}
			} else if !imageCommitted {
				imageCounter.Commit(info)
				imageCommitted = true
			}
		case "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
			if !imageCommitted {
				imageCounter.Reset()
				imageCounter.Commit(info)
				imageCommitted = true
			}
		case "response.output_text.delta":
			// 处理输出文本
			responseTextBuilder.WriteString(streamResponse.Delta)
		case dto.ResponsesOutputTypeItemDone:
			// 函数调用处理
			if streamResponse.Item != nil {
				switch streamResponse.Item.Type {
				case dto.BuildInCallWebSearchCall:
					if info != nil && info.ResponsesUsageInfo != nil && info.ResponsesUsageInfo.BuiltInTools != nil {
						if webSearchTool, exists := info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview]; exists && webSearchTool != nil {
							webSearchTool.CallCount++
						}
					}
				}
			}
		}
	})

	common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, !sawUsage)

	// 流式扫描异常（空闲超时 / 扫描器错误 / 客户端断开 / panic / ping 失败）：
	// 上游通常已开工并按上游口径计费，按已掌握用量部分结算（宁多收不漏收）后返回错误。
	if st := info.StreamStatus; st != nil && !st.IsNormalEnd() {
		service.SettleAbnormalStreamEnd(c, info, responsesStreamTailUsage(info, usage, responseTextBuilder.String()))
		clientDisconnected := st.EndReason == relaycommon.StreamEndReasonClientGone ||
			st.EndReason == relaycommon.StreamEndReasonPingFail
		return returnOpenAIStreamError(c, info, openAIStreamResultError(st), clientDisconnected)
	}
	// 未收到 response.completed 就 EOF：视为不完整流，按已掌握用量部分结算。
	if st := info.StreamStatus; st != nil && st.EndReason == relaycommon.StreamEndReasonEOF && !sawCompleted {
		service.SettleAbnormalStreamEnd(c, info, responsesStreamTailUsage(info, usage, responseTextBuilder.String()))
		return returnOpenAIStreamError(c, info, incompleteOpenAIStreamError(), false)
	}

	return responsesStreamTailUsage(info, usage, responseTextBuilder.String()), nil
}

// responsesStreamTailUsage 用已收文本补齐上游没在 completed 事件里给出的 usage：
// 输出文本估算 completion、请求期估算补 prompt，并同步 BillingUsage 快照。
// 正常结束与异常结束（部分结算）共用，保证两条路径口径一致。
func responsesStreamTailUsage(info *relaycommon.RelayInfo, usage *dto.Usage, responseText string) *dto.Usage {
	if usage == nil {
		usage = &dto.Usage{}
	}
	if info.OrganizationSyncAttempt {
		// Keep missing or partial usage distinct from local estimates.
		return usage
	}
	if usage.CompletionTokens == 0 && responseText != "" {
		usage.CompletionTokens = service.CountTextToken(responseText, info.UpstreamModelName)
	}
	if usage.PromptTokens == 0 && usage.CompletionTokens != 0 {
		usage.PromptTokens = info.GetEstimatePromptTokens()
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	if usage.BillingUsage != nil {
		usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
	}
	return usage
}
