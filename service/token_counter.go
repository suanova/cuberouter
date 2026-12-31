package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	constant2 "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func getImageToken(c *gin.Context, fileMeta *types.FileMeta, model string, stream bool) (int, error) {
	if fileMeta == nil || fileMeta.Source == nil {
		return 0, fmt.Errorf("image_url_is_nil")
	}

	// Defaults for 4o/4.1/4.5 family unless overridden below
	baseTokens := 85
	tileTokens := 170

	// Model classification
	lowerModel := strings.ToLower(model)

	// Special cases from existing behavior
	if strings.HasPrefix(lowerModel, "glm-4") {
		return 1047, nil
	}

	// Patch-based models (32x32 patches, capped at 1536, with multiplier)
	isPatchBased := false
	multiplier := 1.0
	switch {
	case strings.Contains(lowerModel, "gpt-4.1-mini"):
		isPatchBased = true
		multiplier = 1.62
	case strings.Contains(lowerModel, "gpt-4.1-nano"):
		isPatchBased = true
		multiplier = 2.46
	case strings.HasPrefix(lowerModel, "o4-mini"):
		isPatchBased = true
		multiplier = 1.72
	case strings.HasPrefix(lowerModel, "gpt-5-mini"):
		isPatchBased = true
		multiplier = 1.62
	case strings.HasPrefix(lowerModel, "gpt-5-nano"):
		isPatchBased = true
		multiplier = 2.46
	}

	// Tile-based model tokens and bases per doc
	if !isPatchBased {
		if strings.HasPrefix(lowerModel, "gpt-4o-mini") {
			baseTokens = 2833
			tileTokens = 5667
		} else if strings.HasPrefix(lowerModel, "gpt-5-chat-latest") || (strings.HasPrefix(lowerModel, "gpt-5") && !strings.Contains(lowerModel, "mini") && !strings.Contains(lowerModel, "nano")) {
			baseTokens = 70
			tileTokens = 140
		} else if strings.HasPrefix(lowerModel, "o1") || strings.HasPrefix(lowerModel, "o3") || strings.HasPrefix(lowerModel, "o1-pro") {
			baseTokens = 75
			tileTokens = 150
		} else if strings.Contains(lowerModel, "computer-use-preview") {
			baseTokens = 65
			tileTokens = 129
		} else if strings.Contains(lowerModel, "4.1") || strings.Contains(lowerModel, "4o") || strings.Contains(lowerModel, "4.5") {
			baseTokens = 85
			tileTokens = 170
		}
	}

	// Respect existing feature flags/short-circuits
	if fileMeta.Detail == "low" && !isPatchBased {
		return baseTokens, nil
	}

	// Whether to count image tokens at all
	if !constant.GetMediaToken {
		return 3 * baseTokens, nil
	}

	if !constant.GetMediaTokenNotStream && !stream {
		return 3 * baseTokens, nil
	}
	// Normalize detail
	if fileMeta.Detail == "auto" || fileMeta.Detail == "" {
		fileMeta.Detail = "high"
	}

	// 使用统一的文件服务获取图片配置
	config, format, err := GetImageConfig(c, fileMeta.Source)
	if err != nil {
		return 0, err
	}
	if config.Width == 0 || config.Height == 0 {
		// not an image, but might be a valid file
		if format != "" {
			// file type
			return 3 * baseTokens, nil
		}
		return 0, errors.New(fmt.Sprintf("fail to decode image config: %s", fileMeta.GetIdentifier()))
	}

	width := config.Width
	height := config.Height
	logger.LogDebug(c, "image token input: format=%s, width=%d, height=%d", format, width, height)

	if isPatchBased {
		// 32x32 patch-based calculation with 1536 cap and model multiplier
		ceilDiv := func(a, b int) int { return (a + b - 1) / b }
		rawPatchesW := ceilDiv(width, 32)
		rawPatchesH := ceilDiv(height, 32)
		rawPatches := rawPatchesW * rawPatchesH
		if rawPatches > 1536 {
			// scale down
			area := float64(width * height)
			r := math.Sqrt(float64(32*32*1536) / area)
			wScaled := float64(width) * r
			hScaled := float64(height) * r
			// adjust to fit whole number of patches after scaling
			adjW := math.Floor(wScaled/32.0) / (wScaled / 32.0)
			adjH := math.Floor(hScaled/32.0) / (hScaled / 32.0)
			adj := math.Min(adjW, adjH)
			if !math.IsNaN(adj) && adj > 0 {
				r = r * adj
			}
			wScaled = float64(width) * r
			hScaled = float64(height) * r
			patchesW := math.Ceil(wScaled / 32.0)
			patchesH := math.Ceil(hScaled / 32.0)
			imageTokens := int(patchesW * patchesH)
			if imageTokens > 1536 {
				imageTokens = 1536
			}
			return common.QuotaRound(float64(imageTokens) * multiplier), nil
		}
		// below cap
		imageTokens := rawPatches
		return common.QuotaRound(float64(imageTokens) * multiplier), nil
	}

	// Tile-based calculation for 4o/4.1/4.5/o1/o3/etc.
	// Step 1: fit within 2048x2048 square
	maxSide := math.Max(float64(width), float64(height))
	fitScale := 1.0
	if maxSide > 2048 {
		fitScale = maxSide / 2048.0
	}
	fitW := int(math.Round(float64(width) / fitScale))
	fitH := int(math.Round(float64(height) / fitScale))

	// Step 2: scale so that shortest side is exactly 768
	minSide := math.Min(float64(fitW), float64(fitH))
	if minSide == 0 {
		return baseTokens, nil
	}
	shortScale := 768.0 / minSide
	finalW := int(math.Round(float64(fitW) * shortScale))
	finalH := int(math.Round(float64(fitH) * shortScale))

	// Count 512px tiles
	tilesW := (finalW + 512 - 1) / 512
	tilesH := (finalH + 512 - 1) / 512
	tiles := tilesW * tilesH

	logger.LogDebug(c, "image token scaled size: width=%d, height=%d, tiles=%d", finalW, finalH, tiles)

	return tiles*tileTokens + baseTokens, nil
}

func EstimateRequestToken(c *gin.Context, meta *types.TokenCountMeta, info *relaycommon.RelayInfo) (int, error) {
	// 转写/翻译的时长估算同时承担预扣与防漏计费闸门：即使 CountToken 关闭，
	// 也不能跳过估算把不可计费的音频发往上游。
	if info != nil &&
		(info.RelayMode == constant2.RelayModeAudioTranscription || info.RelayMode == constant2.RelayModeAudioTranslation) {
		return CountRequestToken(c, meta, info)
	}
	// 是否统计token
	if !constant.CountToken {
		return 0, nil
	}
	return CountRequestToken(c, meta, info)
}

// CountRequestToken counts request tokens regardless of the billing estimation
// switch. Utility endpoints such as Claude's messages/count_tokens must remain
// available even when operators disable request-token estimation for relays.
func CountRequestToken(c *gin.Context, meta *types.TokenCountMeta, info *relaycommon.RelayInfo) (int, error) {
	if meta == nil {
		return 0, errors.New("token count meta is nil")
	}

	if info.RelayFormat == types.RelayFormatOpenAIRealtime {
		return 0, nil
	}
	if info.RelayMode == constant2.RelayModeAudioTranscription || info.RelayMode == constant2.RelayModeAudioTranslation {
		// 转写请求必须在发往上游前拿到可用于预扣与结算兜底的音频时长估算：
		// multipart 上传按文件解析，JSON 请求按 audio_data data URI 解析；
		// 估算不出来（url 来源、未知格式、异常时长）直接 400 拒绝，避免无法
		// 计费的请求先打上游（上游已计费而网关只能退款）。
		contentType := strings.ToLower(c.Request.Header.Get("Content-Type"))
		if !strings.Contains(contentType, gin.MIMEMultipartPOSTForm) {
			tokens := estimateDataURIJSONAudioTokens(c, info)
			if tokens <= 0 {
				return 0, transcriptionEstimateError()
			}
			return tokens, nil
		}
		multiForm, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return 0, fmt.Errorf("error parsing multipart form: %v", err)
		}
		// ReadForm 会把超过内存阈值的大分片写到临时文件，请求结束后必须清理。
		defer multiForm.RemoveAll()
		fileHeaders := multiForm.File["file"]
		if len(fileHeaders) == 0 {
			// multipart 只支持 file 上传；带 url/audio_data 字段的 multipart
			// 请求也无法本地估时长，直接拒绝，避免零估算请求打上游。
			return 0, transcriptionEstimateError()
		}
		// 适配器只使用第一个 file 分片，估算同样只按第一个文件计，避免额外
		// file 分片把预扣估算放大甚至提前触发余额不足。
		fileHeader := fileHeaders[0]
		file, err := fileHeader.Open()
		if err != nil {
			return 0, fmt.Errorf("error opening audio file: %v", err)
		}
		// 解析器按小写后缀分派；与适配器一致，metadata.format 优先于文件名
		// 后缀与 Content-Type；.wave 归一成 .wav 由 audioDurationExtension 处理。
		ext := audioMetadataFormatExtension(multiForm.Value["metadata"])
		if ext == "" {
			ext = audioDurationExtension(fileHeader.Filename, fileHeader.Header.Get("Content-Type"))
		}
		duration, err := common.GetAudioDuration(c.Request.Context(), file, ext)
		_ = file.Close()
		if err != nil {
			logger.LogWarn(c, fmt.Sprintf("failed to estimate audio duration for transcription: %v", err))
			return 0, transcriptionEstimateError()
		}
		// duration 来自用户上传文件的元数据，可被伪造成负数或天文数字；
		// estimateTranscriptionTokens 把不可信时长判为不可估算。
		tokens, ok := estimateTranscriptionTokens(duration)
		if !ok || tokens <= 0 {
			logger.LogWarn(c, fmt.Sprintf("audio duration out of range for transcription estimate: %.0fs", duration))
			return 0, transcriptionEstimateError()
		}
		return tokens, nil
	}

	model := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	tkm := 0

	// 估算构成分解（供消费日志展示预扣估算的来龙去脉）
	breakdown := &hosttypes.TokenEstimateBreakdown{}

	if meta.TokenType == types.TokenTypeTextNumber {
		breakdown.MethodName = "rune_count"
		tkm += utf8.RuneCountInString(meta.CombineText)
	} else {
		breakdown.MethodName = "heuristic"
		tkm += CountTextToken(meta.CombineText, model)
	}
	breakdown.TextTokens = tkm

	if info.RelayFormat == types.RelayFormatOpenAI {
		breakdown.ToolsOverhead = meta.ToolsCount * 8
		breakdown.MessagesOverhead = meta.MessagesCount * 3 // 每条消息的格式化token数量
		breakdown.NamesOverhead = meta.NameCount * 3
		breakdown.BaseOverhead = 3
		tkm += breakdown.ToolsOverhead
		tkm += breakdown.MessagesOverhead
		tkm += breakdown.NamesOverhead
		tkm += breakdown.BaseOverhead
	}

	shouldFetchFiles := true

	if info.RelayFormat == types.RelayFormatGemini {
		shouldFetchFiles = false
	}

	// 是否本地计算媒体token数量
	if !constant.GetMediaToken {
		shouldFetchFiles = false
	}

	// 是否在非流模式下本地计算媒体token数量
	if !constant.GetMediaTokenNotStream && !info.IsStream {
		shouldFetchFiles = false
	}

	// 使用统一的文件服务获取文件类型
	for _, file := range meta.Files {
		if file.Source == nil {
			continue
		}

		// 如果文件类型未知且需要获取，通过 MIME 类型检测
		if file.FileType == "" || (file.Source.IsURL() && shouldFetchFiles) {
			// 注意：这里我们直接调用 LoadFileSource 而不是 GetMimeType
			// 因为 GetMimeType 内部可能会调用 GetFileTypeFromUrl (HEAD 请求)
			// 而我们这里既然要计算 token，通常需要完整数据
			cachedData, err := LoadFileSource(c, file.Source, "token_counter")
			if err != nil {
				if shouldFetchFiles {
					return 0, fmt.Errorf("error getting file type: %v", err)
				}
				continue
			}
			file.FileType = DetectFileType(cachedData.MimeType)
		}
	}

	for i, file := range meta.Files {
		switch file.FileType {
		case types.FileTypeImage:
			if common.IsOpenAITextModel(model) {
				token, err := getImageToken(c, file, model, info.IsStream)
				if err != nil {
					return 0, fmt.Errorf("error counting image token, media index[%d], identifier[%s], err: %v", i, file.GetIdentifier(), err)
				}
				breakdown.MediaTokens += token
				tkm += token
			} else {
				breakdown.MediaTokens += 520
				tkm += 520
			}
		case types.FileTypeAudio:
			breakdown.MediaTokens += 256
			tkm += 256
		case types.FileTypeVideo:
			breakdown.MediaTokens += 4096 * 2
			tkm += 4096 * 2
		case types.FileTypeFile:
			breakdown.MediaTokens += 4096
			tkm += 4096
		default:
			breakdown.MediaTokens += 4096
			tkm += 4096 // Default case for unknown file types
		}
	}

	breakdown.Total = tkm
	common.SetContextKey(c, constant.ContextKeyTokenEstimateBreakdown, breakdown)
	common.SetContextKey(c, constant.ContextKeyPromptTokens, tkm)
	return tkm, nil
}

// transcriptionEstimateError 返回转写时长不可估算的客户端错误（400）。
func transcriptionEstimateError() error {
	return types.NewErrorWithStatusCode(
		errors.New("audio duration cannot be estimated: submit a wav/mp3/opus/aac file or audio_data data URI with a supported format (url sources are not supported)"),
		types.ErrorCodeInvalidRequest,
		http.StatusBadRequest,
	)
}

// audioDurationExtension 把上传文件归一成 common.GetAudioDuration 认识的扩展名：
// 后缀大小写不敏感、.wave 归一成 .wav，无可用后缀时用分片的 Content-Type 兜底。
func audioDurationExtension(filename, contentType string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".wave" {
		return ".wav"
	}
	switch ext {
	case ".wav", ".mp3", ".ogg", ".oga", ".opus", ".aac", ".flac", ".m4a", ".mp4", ".aiff", ".aif", ".aifc", ".webm":
		return ext
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = contentType
	}
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/ogg":
		return ".ogg"
	case "audio/opus":
		return ".opus"
	case "audio/aac":
		return ".aac"
	}
	return ext
}

// audioFormatExtension 把 metadata.format 归一成 common.GetAudioDuration 认识
// 的后缀（大小写不敏感，与适配器一致）。
func audioFormatExtension(format string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		return ""
	}
	return "." + format
}

// audioMetadataFormatFromJSON 从 metadata JSON（对象，或 multipart 表单经序列化
// 得到的 JSON 字符串）里取出 format 字段。
func audioMetadataFormatFromJSON(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var encoded string
		if err := common.Unmarshal(trimmed, &encoded); err != nil {
			return ""
		}
		trimmed = bytes.TrimSpace([]byte(encoded))
		if len(trimmed) == 0 {
			return ""
		}
	}
	var metadata struct {
		Format string `json:"format"`
	}
	if err := common.Unmarshal(trimmed, &metadata); err != nil {
		return ""
	}
	return metadata.Format
}

// audioMetadataFormatExtension 从 multipart 的 metadata 字段读取 format：适配器
// 允许 metadata.format 覆盖文件名/Content-Type 推断，预扣估算必须按同一有效
// 格式解析时长，否则合法上传（如 audio.bin + metadata.format=wav）会被误拒。
func audioMetadataFormatExtension(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return audioFormatExtension(audioMetadataFormatFromJSON([]byte(strings.TrimSpace(values[0]))))
}

// maxTranscriptionDurationSeconds 是本地解析出的可信音频时长上限：远高于
// 25MB 上传在常见编码下可达的时长（最低码率 AMR 约 11.7 小时），超过即视为
// 伪造音频头/异常元数据。不沿用任务视频的 1 小时上限，避免合法的长音频
// （如 2 小时会议录音）被少算。
const maxTranscriptionDurationSeconds = 24 * 60 * 60

// estimateTranscriptionTokens 把本地解析出的音频时长折算成 whisper-1 口径的
// token（1000 token/分钟，与 $price / minute 对齐）。时长来自文件头等可控
// 元数据：非有限值、负值或超过上限的异常值返回 ok=false，由调用方按解析失败
// 处理（不做估算，而不是把已接受的时长替换成上限值）。
func estimateTranscriptionTokens(duration float64) (int, bool) {
	if math.IsNaN(duration) || math.IsInf(duration, 0) ||
		duration < 0 || duration > maxTranscriptionDurationSeconds {
		return 0, false
	}
	return common.QuotaRound(math.Ceil(duration) / 60.0 * 1000), true
}

// estimateDataURIJSONAudioTokens 对 JSON 直传的转写请求尽力按音频时长估算
// token：仅当 audio_data 是 data URI 且本地能解析时长时按 1000 token/分钟
// 折算；url 来源或解析不了的格式返回 0（结算仍以响应 usage 为准）。
// 请求体已由 GetAndValidAudioRequest 解码并保留在 info.Request 中，优先复用
// 这份数据，避免再次物化整包请求体；base64 流式解码到临时文件而不在堆上分配
// 整段音频，控制大请求叠加时的内存峰值。
func estimateDataURIJSONAudioTokens(c *gin.Context, info *relaycommon.RelayInfo) int {
	var request *dto.AudioRequest
	if info != nil {
		request, _ = info.Request.(*dto.AudioRequest)
	}
	audioData := ""
	metadataFormat := ""
	if request != nil {
		audioData = request.AudioData
		metadataFormat = audioMetadataFormatFromJSON(request.Metadata)
	} else {
		storage, err := common.GetBodyStorage(c)
		if err != nil || storage.Size() > int64(dto.MaxAudioTranscriptionRequestBytes) {
			return 0
		}
		reader, err := storage.NewReader()
		if err != nil {
			return 0
		}
		defer reader.Close()
		var payload struct {
			AudioData string `json:"audio_data"`
			Metadata  struct {
				Format string `json:"format"`
			} `json:"metadata"`
		}
		if err := common.DecodeJson(reader, &payload); err != nil {
			return 0
		}
		audioData = payload.AudioData
		metadataFormat = payload.Metadata.Format
	}
	comma := strings.IndexByte(audioData, ',')
	if comma < 0 || !strings.HasPrefix(audioData, "data:") {
		return 0
	}
	encoded := audioData[comma+1:]
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(dto.MaxAudioTranscriptionFileBytes)+128 {
		return 0
	}
	ext := audioFormatExtension(metadataFormat)
	if ext == "" {
		return 0
	}
	audioFile, err := spoolBase64Audio(encoded)
	if err != nil {
		return 0
	}
	defer func() {
		name := audioFile.Name()
		_ = audioFile.Close()
		_ = os.Remove(name)
	}()
	duration, err := common.GetAudioDuration(c.Request.Context(), audioFile, ext)
	if err != nil || duration <= 0 {
		return 0
	}
	tokens, ok := estimateTranscriptionTokens(duration)
	if !ok {
		return 0
	}
	return tokens
}

// spoolBase64Audio 把 base64 音频流式解码进临时文件，供 GetAudioDuration 按
// ReadSeeker 解析，避免在堆上分配完整解码后的音频。调用方负责关闭并删除文件。
func spoolBase64Audio(encoded string) (*os.File, error) {
	file, err := os.CreateTemp("", "cuberouter-asr-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		name := file.Name()
		_ = file.Close()
		_ = os.Remove(name)
	}
	decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
	written, copyErr := io.Copy(file, io.LimitReader(decoder, dto.MaxAudioTranscriptionFileBytes+1))
	if copyErr == nil && (written == 0 || written > dto.MaxAudioTranscriptionFileBytes) {
		copyErr = errors.New("invalid audio data")
	}
	if copyErr != nil {
		cleanup()
		return nil, copyErr
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, err
	}
	return file, nil
}

func CountTokenRealtime(info *relaycommon.RelayInfo, request dto.RealtimeEvent, model string) (int, int, error) {
	audioToken := 0
	textToken := 0
	switch request.Type {
	case dto.RealtimeEventTypeSessionUpdate:
		if request.Session != nil {
			msgTokens := CountTextToken(request.Session.Instructions, model)
			textToken += msgTokens
		}
	case dto.RealtimeEventResponseAudioDelta:
		// count audio token
		atk, err := CountAudioTokenOutput(request.Delta, info.OutputAudioFormat)
		if err != nil {
			return 0, 0, fmt.Errorf("error counting audio token: %v", err)
		}
		audioToken += atk
	case dto.RealtimeEventResponseAudioTranscriptionDelta, dto.RealtimeEventResponseFunctionCallArgumentsDelta:
		// count text token
		tkm := CountTextToken(request.Delta, model)
		textToken += tkm
	case dto.RealtimeEventInputAudioBufferAppend:
		// count audio token
		atk, err := CountAudioTokenInput(request.Audio, info.InputAudioFormat)
		if err != nil {
			return 0, 0, fmt.Errorf("error counting audio token: %v", err)
		}
		audioToken += atk
	case dto.RealtimeEventConversationItemCreated:
		if request.Item != nil {
			switch request.Item.Type {
			case "message":
				for _, content := range request.Item.Content {
					if content.Type == "input_text" {
						tokens := CountTextToken(content.Text, model)
						textToken += tokens
					}
				}
			}
		}
	case dto.RealtimeEventTypeResponseDone:
		// count tools token
		if !info.IsFirstRequest {
			if info.RealtimeTools != nil && len(info.RealtimeTools) > 0 {
				for _, tool := range info.RealtimeTools {
					toolTokens := CountTokenInput(tool, model)
					textToken += 8
					textToken += toolTokens
				}
			}
		}
	}
	return textToken, audioToken, nil
}

func CountTokenInput(input any, model string) int {
	switch v := input.(type) {
	case string:
		return CountTextToken(v, model)
	case []string:
		text := ""
		for _, s := range v {
			text += s
		}
		return CountTextToken(text, model)
	case []interface{}:
		text := ""
		for _, item := range v {
			text += fmt.Sprintf("%v", item)
		}
		return CountTextToken(text, model)
	}
	return CountTokenInput(fmt.Sprintf("%v", input), model)
}

func CountAudioTokenInput(audioBase64 string, audioFormat string) (int, error) {
	if audioBase64 == "" {
		return 0, nil
	}
	duration, err := parseAudio(audioBase64, audioFormat)
	if err != nil {
		return 0, err
	}
	// duration 来自用户提供的音频元数据，饱和转换防止 int 回绕
	return common.QuotaFromFloat(duration / 60 * 100 / 0.06), nil
}

func CountAudioTokenOutput(audioBase64 string, audioFormat string) (int, error) {
	if audioBase64 == "" {
		return 0, nil
	}
	duration, err := parseAudio(audioBase64, audioFormat)
	if err != nil {
		return 0, err
	}
	// duration 来自上游返回的音频元数据，饱和转换防止 int 回绕
	return common.QuotaFromFloat(duration / 60 * 200 / 0.24), nil
}

// CountTextToken 统计文本的token数量，仅OpenAI模型使用tokenizer，其余模型使用估算
func CountTextToken(text string, model string) int {
	if text == "" {
		return 0
	}
	if common.IsOpenAITextModel(model) {
		tokenEncoder := getTokenEncoder(model)
		return getTokenNum(tokenEncoder, text)
	} else {
		// 非openai模型，使用tiktoken-go计算没有意义，使用估算节省资源
		return EstimateTokenByModel(model, text)
	}
}
