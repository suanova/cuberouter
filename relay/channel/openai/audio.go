package openai

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func OpenaiTTSHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) *dto.Usage {
	// the status code has been judged before, if there is a body reading failure,
	// it should be regarded as a non-recoverable error, so it should not return err for external retry.
	// Analogous to nginx's load balancing, it will only retry if it can't be requested or
	// if the upstream returns a specific status code, once the upstream has already written the header,
	// the subsequent failure of the response body should be regarded as a non-recoverable error,
	// and can be terminated directly.
	defer service.CloseResponseBodyGracefully(resp)
	usage := &dto.Usage{}
	usage.PromptTokens = info.GetEstimatePromptTokens()
	usage.TotalTokens = info.GetEstimatePromptTokens()
	for k, v := range resp.Header {
		if !service.ShouldCopyUpstreamHeader(c, k, v) {
			continue
		}
		c.Writer.Header().Set(k, v[0])
	}
	c.Writer.WriteHeader(resp.StatusCode)

	if info.IsStream {
		reported := false
		helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
			if service.SundaySearch(data, "usage") {
				var simpleResponse dto.SimpleResponse
				if err := common.Unmarshal([]byte(data), &simpleResponse); err != nil {
					logger.LogError(c, err.Error())
					sr.Error(err)
				} else {
					input, output, total := simpleResponse.InputTokens, simpleResponse.OutputTokens, simpleResponse.TotalTokens
					valid := total > 0
					if info.OrganizationSyncAttempt {
						total, valid = reportedSpeechTokenTotal(data, input, output, total)
					}
					if valid {
						reported = true
						usage.PromptTokens = input
						usage.CompletionTokens = output
						usage.TotalTokens = total
					}
				}
			}
			if err := helper.StringData(c, data); err != nil {
				sr.Error(err)
			}
		})
		common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, !reported)
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, !reported)
	} else {
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		// 读取响应体到缓冲区
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			logger.LogError(c, fmt.Sprintf("failed to read TTS response body: %v", err))
			c.Writer.WriteHeaderNow()
			return usage
		}

		// 写入响应到客户端
		c.Writer.WriteHeaderNow()
		_, err = c.Writer.Write(bodyBytes)
		if err != nil {
			logger.LogError(c, fmt.Sprintf("failed to write TTS response: %v", err))
		}

		// 计算音频时长并更新 usage
		audioFormat := "mp3" // 默认格式
		if audioReq, ok := info.Request.(*dto.AudioRequest); ok && audioReq.ResponseFormat != "" {
			audioFormat = audioReq.ResponseFormat
		}

		var duration float64
		var durationErr error

		if audioFormat == "pcm" {
			// PCM 格式没有文件头，根据 OpenAI TTS 的 PCM 参数计算时长
			// 采样率: 24000 Hz, 位深度: 16-bit (2 bytes), 声道数: 1
			const sampleRate = 24000
			const bytesPerSample = 2
			const channels = 1
			duration = float64(len(bodyBytes)) / float64(sampleRate*bytesPerSample*channels)
		} else {
			ext := "." + audioFormat
			reader := bytes.NewReader(bodyBytes)
			duration, durationErr = common.GetAudioDuration(c.Request.Context(), reader, ext)
		}

		usage.PromptTokensDetails.TextTokens = usage.PromptTokens

		if durationErr != nil {
			logger.LogWarn(c, fmt.Sprintf("failed to get audio duration: %v", durationErr))
			// 如果无法获取时长，则设置保底的 CompletionTokens，根据body大小计算
			sizeInKB := float64(len(bodyBytes)) / 1000.0
			estimatedTokens := int(math.Ceil(sizeInKB)) // 粗略估算每KB约等于1 token
			usage.CompletionTokens = estimatedTokens
			usage.CompletionTokenDetails.AudioTokens = estimatedTokens
		} else if duration > 0 {
			// 计算 token: ceil(duration) / 60.0 * 1000，即每分钟 1000 tokens。
			// duration 解析自上游返回的音频元数据，饱和转换防止 int 回绕。
			completionTokens := common.QuotaRound(math.Ceil(duration) / 60.0 * 1000)
			usage.CompletionTokens = completionTokens
			usage.CompletionTokenDetails.AudioTokens = completionTokens
		}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	return usage
}

// A speech event may omit the total. Never substitute the sum when the
// provider explicitly reported a conflicting total, including zero.
func reportedSpeechTokenTotal(data string, input, output, total int) (int, bool) {
	if !hasReportedTokenCounts(data, "usage", "input_tokens", "output_tokens") ||
		input < 0 || output < 0 || input > math.MaxInt-output {
		return 0, false
	}
	sum := input + output
	return sum, total == 0 || total == sum
}

// sttUsage 是语音转写响应里的 usage。OpenAI 语义为 {type:"tokens",...}；
// 按音频时长计费的上游（如 MOSS）返回
// {type:"duration", seconds, input_audio_seconds, prompt_tokens,...}。
type sttUsage struct {
	dto.Usage
	Type              string  `json:"type"`
	Seconds           float64 `json:"seconds"`
	InputAudioSeconds float64 `json:"input_audio_seconds"`
}

// durationBilledSTTUsage 把按音频时长计费的上游 usage 折算成 whisper-1 口径的
// token（1000 token/分钟）。这类上游回显的 prompt_tokens 与音频秒数不成比例，
// 直接采信会让按秒/小时定价的扣费随音频长度漂移；预扣本来就按上传文件时长
// 以同一口径估算，折算后预扣与结算一致。缺时长或时长为 0 时返回 nil，
// 回退到上游 token。
func durationBilledSTTUsage(usage *sttUsage) *dto.Usage {
	if usage == nil || usage.Type != "duration" {
		return nil
	}
	seconds := usage.InputAudioSeconds
	if seconds <= 0 {
		seconds = usage.Seconds
	}
	if seconds <= 0 {
		return nil
	}
	// 时长来自上游，可能被伪造成天文数字；QuotaRound 在单请求上限饱和。
	tokens := common.QuotaRound(math.Ceil(seconds) / 60.0 * 1000)
	return &dto.Usage{
		PromptTokens: tokens,
		TotalTokens:  tokens,
	}
}

func OpenaiSTTHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, responseFormat string) (*types.NewAPIError, *dto.Usage) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError), nil
	}
	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	var responseData struct {
		Usage *sttUsage `json:"usage"`
	}
	if err := common.Unmarshal(responseBody, &responseData); err == nil && responseData.Usage != nil {
		if durationUsage := durationBilledSTTUsage(responseData.Usage); durationUsage != nil {
			return nil, durationUsage
		}
		if (info.OrganizationSyncAttempt && hasReportedTokenCounts(string(responseBody), "usage", "input_tokens", "output_tokens", "prompt_tokens", "completion_tokens")) || (!info.OrganizationSyncAttempt && responseData.Usage.TotalTokens > 0) {
			common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, false)
			usage := responseData.Usage
			if usage.PromptTokens == 0 {
				usage.PromptTokens = usage.InputTokens
			}
			if usage.CompletionTokens == 0 {
				usage.CompletionTokens = usage.OutputTokens
			}
			// A provider can omit the total while reporting a usable breakdown.
			// An explicit contradictory zero was rejected by hasReportedTokenCounts.
			if info.OrganizationSyncAttempt && usage.TotalTokens == 0 {
				if usage.PromptTokens < 0 || usage.CompletionTokens < 0 || usage.PromptTokens > math.MaxInt-usage.CompletionTokens {
					common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, true)
					return nil, &dto.Usage{}
				}
				usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			}
			return nil, &usage.Usage
		}
	}

	common.SetContextKey(c, constant.ContextKeyUpstreamUsageMissing, true)
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
	usage := &dto.Usage{}
	usage.PromptTokens = info.GetEstimatePromptTokens()
	usage.CompletionTokens = 0
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return nil, usage
}
