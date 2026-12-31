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
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// 转写会话的请求态（response_format / language / 字级时间戳开关）在
// ConvertAudioRequest 里解析，供 DoResponse 按客户端要求的形状回写。
const (
	contextKeyASRResponseFormat = "astraflow_asr_response_format"
	contextKeyASRLanguage       = "astraflow_asr_language"
	contextKeyASRWantWords      = "astraflow_asr_want_words"
	defaultASRResponseFormat    = "json"
	// maxASRResponseBytes 限制转写响应体大小，防止异常上游返回超大报文耗尽内存。
	maxASRResponseBytes = 32 << 20
)

// asrResponseFormats 是网关对外承诺的 response_format 取值（与 OpenAI
// /v1/audio/transcriptions 契约一致）。上游始终只返回 JSON，形状转换由网关完成。
var asrResponseFormats = map[string]struct{}{
	"json":         {},
	"text":         {},
	"verbose_json": {},
	"srt":          {},
	"vtt":          {},
}

// asrFormatMIME 把 metadata.format 映射为 audio_data data URI 的 MIME 类型，
// 上游要求 MIME 与实际编码一致并与 format 对应。只列出网关能本地解析时长
// （预扣估算依赖）的编码格式。
var asrFormatMIME = map[string]string{
	"wav":  "audio/wav",
	"mp3":  "audio/mpeg",
	"opus": "audio/opus",
	"aac":  "audio/aac",
}

// asrExtensionFormats 把上传文件后缀归一到上游 metadata.format 的取值。
var asrExtensionFormats = map[string]string{
	".wav":  "wav",
	".wave": "wav",
	".mp3":  "mp3",
	".opus": "opus",
	".ogg":  "opus",
	".oga":  "opus",
	".aac":  "aac",
}

var asrContentTypeFormats = map[string]string{
	"audio/wav":   "wav",
	"audio/x-wav": "wav",
	"audio/wave":  "wav",
	"audio/mpeg":  "mp3",
	"audio/mp3":   "mp3",
	"audio/opus":  "opus",
	"audio/ogg":   "opus",
	"audio/aac":   "aac",
}

// asrUpstreamRequest 是 ModelVerse /v1/audio/transcriptions 的 JSON 报文。
// 上游 additionalProperties=false：只发送白名单字段（OpenAI 表单里的 temperature
// 等参数不得透传，否则上游会以 "invalid audio_transcriptions request parameters" 拒绝）。
type asrUpstreamRequest struct {
	Model     string                     `json:"model"`
	URL       string                     `json:"url,omitempty"`
	AudioURL  string                     `json:"audio_url,omitempty"`
	AudioData string                     `json:"audio_data,omitempty"`
	Language  string                     `json:"language,omitempty"`
	Prompt    string                     `json:"prompt,omitempty"`
	Metadata  map[string]json.RawMessage `json:"metadata"`
}

// buildASRRequest 把 OpenAI 风格的 /v1/audio/transcriptions 请求（multipart 上传
// file，或 JSON 直传 url/audio_url/audio_data）成形为 ModelVerse 的 JSON 报文。
func buildASRRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	responseFormat := strings.ToLower(strings.TrimSpace(request.ResponseFormat))
	if responseFormat == "" {
		responseFormat = defaultASRResponseFormat
	}
	if _, ok := asrResponseFormats[responseFormat]; !ok {
		return nil, asrBadRequestError(fmt.Errorf("unsupported response_format %q", request.ResponseFormat))
	}
	if asrStreamRequested(request.Stream) ||
		strings.EqualFold(strings.TrimSpace(request.StreamFormat), "sse") ||
		(info != nil && info.IsStream) {
		return nil, asrBadRequestError(errors.New("streaming transcription is not supported"))
	}

	metadata, err := parseASRMetadata(request.Metadata)
	if err != nil {
		return nil, asrBadRequestError(fmt.Errorf("invalid metadata: %w", err))
	}
	language, err := parseASRStringField(request.Language, "language")
	if err != nil {
		return nil, asrBadRequestError(err)
	}

	var form *multipart.Form
	if strings.Contains(strings.ToLower(c.Request.Header.Get("Content-Type")), "multipart/form-data") {
		parsed, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return nil, asrBadRequestError(fmt.Errorf("failed to parse multipart form: %w", err))
		}
		// ReadForm 会把超过内存阈值的大分片写到临时文件，请求结束后必须清理。
		defer parsed.RemoveAll()
		form = parsed
	}

	payload := asrUpstreamRequest{
		Model:     info.UpstreamModelName,
		URL:       request.URL,
		AudioURL:  request.AudioURL,
		AudioData: request.AudioData,
		Language:  language,
		Prompt:    request.Prompt,
	}
	if payload.Model == "" {
		payload.Model = request.Model
	}
	if payload.Prompt == "" {
		payload.Prompt = request.Instructions
	}

	// 单来源契约：url / audio_url / audio_data / 上传文件只能出现一个，
	// 否则预扣估算的音频与实际转发给上游的来源可能不一致，上游也会收到歧义报文。
	sourceCount := 0
	for _, source := range []string{payload.URL, payload.AudioURL, payload.AudioData} {
		if source != "" {
			sourceCount++
		}
	}
	if form != nil && len(form.File["file"]) > 0 {
		sourceCount++
	}
	if sourceCount > 1 {
		return nil, asrBadRequestError(errors.New("only one audio source is supported"))
	}

	var uploadHeader *multipart.FileHeader
	inferredFormat := ""
	if payload.URL == "" && payload.AudioURL == "" && payload.AudioData == "" {
		if form == nil {
			return nil, asrBadRequestError(errors.New("audio source is required: url, audio_url, audio_data or file"))
		}
		fileHeaders := form.File["file"]
		if len(fileHeaders) == 0 {
			return nil, asrBadRequestError(errors.New("file is required"))
		}
		if len(fileHeaders) > 1 {
			return nil, asrBadRequestError(errors.New("only one audio file is supported"))
		}
		uploadHeader = fileHeaders[0]
		if uploadHeader.Size > dto.MaxAudioTranscriptionFileBytes {
			return nil, asrBadRequestError(fmt.Errorf("audio file exceeds %d MB limit", dto.MaxAudioTranscriptionFileBytes>>20))
		}
		if uploadHeader.Size == 0 {
			return nil, asrBadRequestError(errors.New("audio file is empty"))
		}
		inferredFormat = asrFormatFromFilename(uploadHeader.Filename)
		if inferredFormat == "" {
			inferredFormat = asrFormatFromContentType(uploadHeader.Header.Get("Content-Type"))
		}
	}

	format, err := asrMetadataFormat(metadata)
	if err != nil {
		return nil, asrBadRequestError(err)
	}
	if format == "" {
		format = inferredFormat
	}
	if format == "" {
		if uploadHeader != nil {
			return nil, asrBadRequestError(errors.New("cannot determine audio format: use a .wav/.mp3/.opus/.ogg/.aac file or set metadata.format"))
		}
		return nil, asrBadRequestError(errors.New("metadata.format is required"))
	}
	uploadMIME := ""
	if uploadHeader != nil {
		uploadMIME = asrFormatMIME[strings.ToLower(format)]
		if uploadMIME == "" {
			return nil, asrBadRequestError(fmt.Errorf("unsupported audio format %q", format))
		}
	} else if payload.AudioData != "" {
		// JSON 直传的 data URI 同样限制体量，防止单体请求放大成数倍内存占用；
		// 同时检查编码后长度，缺逗号的畸形 data URI 也不能绕过上限。
		if asrDataURIDecodedSize(payload.AudioData) > dto.MaxAudioTranscriptionFileBytes ||
			len(payload.AudioData) > base64.StdEncoding.EncodedLen(dto.MaxAudioTranscriptionFileBytes)+128 {
			return nil, asrBadRequestError(fmt.Errorf("audio data exceeds %d MB limit", dto.MaxAudioTranscriptionFileBytes>>20))
		}
	}
	formatJSON, err := common.Marshal(format)
	if err != nil {
		return nil, asrBadRequestError(fmt.Errorf("failed to encode metadata.format: %w", err))
	}
	metadata["format"] = json.RawMessage(formatJSON)
	payload.Metadata = metadata

	var granularities []string
	if form != nil {
		granularities = append(granularities, form.Value["timestamp_granularities[]"]...)
		granularities = append(granularities, form.Value["timestamp_granularities"]...)
	} else if storage, err := common.GetBodyStorage(c); err == nil {
		// 只流式读取 granularity 字段：不为这个可选参数把整包 JSON 请求体
		// （最高 36MB，disk-backed 时会再分配一份）读进内存。
		if reader, err := storage.NewReader(); err == nil {
			var extra struct {
				TimestampGranularities []string `json:"timestamp_granularities"`
				BracketGranularities   []string `json:"timestamp_granularities[]"`
			}
			decodeErr := common.DecodeJson(reader, &extra)
			_ = reader.Close()
			if decodeErr == nil {
				granularities = append(granularities, extra.TimestampGranularities...)
				granularities = append(granularities, extra.BracketGranularities...)
			}
		}
	}
	wantWords := false
	for _, granularity := range granularities {
		if strings.EqualFold(strings.TrimSpace(granularity), "word") {
			wantWords = true
			break
		}
	}

	var jsonData []byte
	if uploadHeader != nil {
		file, err := uploadHeader.Open()
		if err != nil {
			return nil, asrBadRequestError(fmt.Errorf("failed to open audio file: %w", err))
		}
		defer func() { _ = file.Close() }()
		jsonData, err = buildASRRequestBody(
			payload,
			io.LimitReader(file, dto.MaxAudioTranscriptionFileBytes+1),
			uploadMIME,
			uploadHeader.Size,
		)
		if err != nil {
			return nil, asrBadRequestError(err)
		}
	} else {
		jsonData, err = common.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("error marshalling astraflow asr request: %w", err)
		}
	}
	c.Set(contextKeyASRResponseFormat, responseFormat)
	c.Set(contextKeyASRLanguage, language)
	c.Set(contextKeyASRWantWords, wantWords)
	return bytes.NewReader(jsonData), nil
}

// buildASRRequestBody 把 payload 与 base64 流式编码的音频拼成 JSON：音频直接从
// 文件流编码进目标缓冲，避免原文、base64 字符串与整份 JSON 同时驻留内存。
func buildASRRequestBody(payload asrUpstreamRequest, file io.Reader, mimeType string, expectedSize int64) ([]byte, error) {
	baseJSON, err := common.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("error marshalling astraflow asr request: %w", err)
	}
	var buf bytes.Buffer
	if expectedSize > 0 && expectedSize <= dto.MaxAudioTranscriptionFileBytes {
		buf.Grow(base64.StdEncoding.EncodedLen(int(expectedSize)) + len(baseJSON) + 64)
	}
	buf.WriteString(`{"audio_data":"data:`)
	buf.WriteString(mimeType)
	buf.WriteString(`;base64,`)
	encoder := base64.NewEncoder(base64.StdEncoding, &buf)
	written, copyErr := io.Copy(encoder, file)
	closeErr := encoder.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("failed to read audio file: %w", copyErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("failed to encode audio file: %w", closeErr)
	}
	if written == 0 {
		return nil, errors.New("audio file is empty")
	}
	if written > dto.MaxAudioTranscriptionFileBytes {
		return nil, fmt.Errorf("audio file exceeds %d MB limit", dto.MaxAudioTranscriptionFileBytes>>20)
	}
	buf.WriteByte('"')
	if len(baseJSON) > 2 {
		buf.WriteByte(',')
		buf.Write(baseJSON[1:])
	} else {
		buf.WriteByte('}')
	}
	return buf.Bytes(), nil
}

func asrBadRequestError(err error) error {
	return types.NewOpenAIError(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest)
}

func asrFormatFromFilename(name string) string {
	return asrExtensionFormats[strings.ToLower(filepath.Ext(name))]
}

func asrFormatFromContentType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = contentType
	}
	return asrContentTypeFormats[strings.ToLower(strings.TrimSpace(mediaType))]
}

func asrDataURIDecodedSize(dataURI string) int {
	comma := strings.IndexByte(dataURI, ',')
	if comma < 0 {
		return 0
	}
	encoded := dataURI[comma+1:]
	// DecodedLen 返回不扣填充的上界；精确扣除末尾的 "=" / "==" 才能让恰好
	// 等于上限的音频通过（25MiB 整的 base64 会多算 2 字节）。
	size := base64.StdEncoding.DecodedLen(len(encoded))
	switch {
	case strings.HasSuffix(encoded, "=="):
		size -= 2
	case strings.HasSuffix(encoded, "="):
		size -= 1
	}
	if size < 0 {
		return 0
	}
	return size
}

func parseASRMetadata(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]json.RawMessage{}, nil
	}
	if trimmed[0] == '"' {
		// multipart 表单的 metadata 字段会被 processFormMap 序列化成 JSON 字符串。
		var encoded string
		if err := common.Unmarshal(trimmed, &encoded); err != nil {
			return nil, err
		}
		trimmed = bytes.TrimSpace([]byte(encoded))
		if len(trimmed) == 0 {
			return map[string]json.RawMessage{}, nil
		}
	}
	var metadata map[string]json.RawMessage
	if err := common.Unmarshal(trimmed, &metadata); err != nil {
		return nil, err
	}
	if metadata == nil {
		metadata = map[string]json.RawMessage{}
	}
	return metadata, nil
}

func asrMetadataFormat(metadata map[string]json.RawMessage) (string, error) {
	raw, ok := metadata["format"]
	if !ok {
		return "", nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	var format string
	if err := common.Unmarshal(trimmed, &format); err != nil {
		return "", errors.New("metadata.format must be a string")
	}
	return strings.ToLower(strings.TrimSpace(format)), nil
}

func parseASRStringField(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	var value string
	if err := common.Unmarshal(trimmed, &value); err != nil {
		return "", fmt.Errorf("invalid %s: %w", field, err)
	}
	return strings.TrimSpace(value), nil
}

func asrStreamRequested(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	if trimmed[0] == '"' {
		var encoded string
		if err := common.Unmarshal(trimmed, &encoded); err != nil {
			return false
		}
		trimmed = []byte(strings.TrimSpace(encoded))
	}
	requested, err := strconv.ParseBool(string(trimmed))
	return err == nil && requested
}

// asrSentence / asrWord 是 ModelVerse 转写响应里的句级与字级时间轴。
type asrSentence struct {
	SentenceID int       `json:"sentence_id"`
	BeginTime  *float64  `json:"begin_time"`
	EndTime    *float64  `json:"end_time"`
	Text       string    `json:"text"`
	SpeakerID  *int      `json:"speaker_id"`
	Words      []asrWord `json:"words"`
}

type asrWord struct {
	Text        string   `json:"text"`
	BeginTime   *float64 `json:"begin_time"`
	EndTime     *float64 `json:"end_time"`
	Punctuation string   `json:"punctuation"`
	SpeakerID   *int     `json:"speaker_id"`
}

type asrUsagePayload struct {
	Duration     float64 `json:"duration"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
}

type asrOutput struct {
	Text      *string          `json:"text"`
	Sentence  *asrSentence     `json:"sentence"`
	Sentences []asrSentence    `json:"sentences"`
	Usage     *asrUsagePayload `json:"usage"`
	Output    *asrOutput       `json:"output"`
}

type asrResponse struct {
	Text      *string          `json:"text"`
	Sentence  *asrSentence     `json:"sentence"`
	Sentences []asrSentence    `json:"sentences"`
	Output    *asrOutput       `json:"output"`
	Usage     *asrUsagePayload `json:"usage"`
}

// resolveText 按上游文档约定以 output.text 为准，兼容顶层 text 与嵌套 output.output。
func (r *asrResponse) resolveText() string {
	if r == nil {
		return ""
	}
	if r.Output != nil {
		if r.Output.Text != nil {
			return *r.Output.Text
		}
		if r.Output.Output != nil && r.Output.Output.Text != nil {
			return *r.Output.Output.Text
		}
	}
	if r.Text != nil {
		return *r.Text
	}
	return ""
}

func (r *asrResponse) resolveSentences() []asrSentence {
	if r == nil {
		return nil
	}
	if r.Output != nil {
		if len(r.Output.Sentences) > 0 {
			return r.Output.Sentences
		}
		if r.Output.Sentence != nil {
			return []asrSentence{*r.Output.Sentence}
		}
		if r.Output.Output != nil {
			if len(r.Output.Output.Sentences) > 0 {
				return r.Output.Output.Sentences
			}
			if r.Output.Output.Sentence != nil {
				return []asrSentence{*r.Output.Output.Sentence}
			}
		}
	}
	if len(r.Sentences) > 0 {
		return r.Sentences
	}
	if r.Sentence != nil {
		return []asrSentence{*r.Sentence}
	}
	return nil
}

func (r *asrResponse) resolveUsage() *asrUsagePayload {
	if r == nil {
		return nil
	}
	if r.Usage != nil {
		return r.Usage
	}
	if r.Output != nil {
		if r.Output.Usage != nil {
			return r.Output.Usage
		}
		if r.Output.Output != nil {
			return r.Output.Output.Usage
		}
	}
	return nil
}

type asrJSONResponse struct {
	Text  string         `json:"text"`
	Usage *asrTokenUsage `json:"usage,omitempty"`
}

type asrTokenUsage struct {
	Type         string `json:"type"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	TotalTokens  int    `json:"total_tokens"`
}

type asrVerboseWord struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

type asrVerboseResponse struct {
	Task     string           `json:"task"`
	Language string           `json:"language,omitempty"`
	Duration float64          `json:"duration"`
	Text     string           `json:"text"`
	Segments []dto.Segment    `json:"segments"`
	Words    []asrVerboseWord `json:"words,omitempty"`
	Usage    *asrTokenUsage   `json:"usage,omitempty"`
}

type asrSubtitleEntry struct {
	startMs float64
	endMs   float64
	text    string
}

// handleAudioTranscriptionResponse 解析 ModelVerse 转写响应，按客户端的
// response_format 回写 OpenAI 兼容形状，并把上游 input_tokens/output_tokens
// 原样作为 prompt/completion token 结算（模型按输入/输出 token 分别计价）。
func handleAudioTranscriptionResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (any, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxASRResponseBytes+1))
	if err == nil && len(body) > maxASRResponseBytes {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("astraflow transcription response exceeds %d MB", maxASRResponseBytes>>20),
			types.ErrorCodeBadResponse,
			http.StatusInternalServerError,
		)
	}
	if err != nil {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("failed to read astraflow transcription response: %w", err),
			types.ErrorCodeReadResponseBodyFailed,
			http.StatusInternalServerError,
		)
	}
	var parsed asrResponse
	if err := common.Unmarshal(body, &parsed); err != nil {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("failed to parse astraflow transcription response: %w", err),
			types.ErrorCodeBadResponse,
			http.StatusInternalServerError,
		)
	}

	text := parsed.resolveText()
	sentences := parsed.resolveSentences()
	if text == "" && len(sentences) > 0 {
		var builder strings.Builder
		for _, sentence := range sentences {
			builder.WriteString(sentence.Text)
		}
		text = builder.String()
	}

	rawUsage := parsed.resolveUsage()
	usage := asrQuotaUsage(c, rawUsage, text, info)
	if usage.TotalTokens == 0 {
		// 上游既没给用量、响应文本为空、请求也无法估算（如 URL 来源）：
		// 不能按成功零扣费结算，按上游坏响应处理。
		return nil, types.NewErrorWithStatusCode(
			errors.New("astraflow transcription response has no billable usage"),
			types.ErrorCodeBadResponse,
			http.StatusInternalServerError,
		)
	}
	tokenUsage := asrTokenUsagePayload(rawUsage, usage)

	responseFormat := c.GetString(contextKeyASRResponseFormat)
	if responseFormat == "" {
		if request, ok := info.Request.(*dto.AudioRequest); ok {
			responseFormat = strings.ToLower(strings.TrimSpace(request.ResponseFormat))
		}
	}
	if responseFormat == "" {
		responseFormat = defaultASRResponseFormat
	}
	language := c.GetString(contextKeyASRLanguage)
	duration := asrDurationSeconds(rawUsage, sentences)

	switch responseFormat {
	case "text":
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
		return usage, nil
	case "verbose_json":
		payload := asrVerboseResponse{
			Task:     "transcribe",
			Language: language,
			Duration: duration,
			Text:     text,
			Segments: asrVerboseSegments(sentences),
			Usage:    tokenUsage,
		}
		if c.GetBool(contextKeyASRWantWords) {
			payload.Words = asrVerboseWords(sentences)
		}
		return usage, writeASRJSON(c, payload)
	case "srt":
		entries := asrSubtitleEntries(sentences, text, duration)
		c.Data(http.StatusOK, "application/x-subrip; charset=utf-8", []byte(buildASRSubtitle(entries, false)))
		return usage, nil
	case "vtt":
		entries := asrSubtitleEntries(sentences, text, duration)
		c.Data(http.StatusOK, "text/vtt; charset=utf-8", []byte(buildASRSubtitle(entries, true)))
		return usage, nil
	default:
		return usage, writeASRJSON(c, asrJSONResponse{Text: text, Usage: tokenUsage})
	}
}

func writeASRJSON(c *gin.Context, payload any) *types.NewAPIError {
	data, err := common.Marshal(payload)
	if err != nil {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("failed to marshal astraflow transcription response: %w", err),
			types.ErrorCodeBadResponse,
			http.StatusInternalServerError,
		)
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	return nil
}

// asrQuotaUsage 把上游 usage 映射成计费 usage。上游 token 数来自响应：
//   - 采信 input_tokens / output_tokens（负数钳 0、超大值饱和 int32）；
//   - 只给了 total_tokens 时按响应文本估算输出占比（不超过 total），其余记输入；
//   - 只给了 output_tokens 时保留该输出，缺的输入优先从 total 差额补，没有
//     total 时用请求音频时长估算（音频输入必然存在）；
//   - 分量之和小于 total 时差额补记 output，不让估算把总量撑大；
//   - 完全没有可用用量：按请求时长估算 prompt + 响应文本估算 completion；
//     请求也无法估算时保持零用量，由调用方按坏响应拒绝，避免只收文本 token
//     而漏收音频输入。
func asrQuotaUsage(c *gin.Context, raw *asrUsagePayload, text string, info *relaycommon.RelayInfo) *dto.Usage {
	usage := &dto.Usage{}
	modelName := ""
	estimatePrompt := 0
	if info != nil {
		modelName = info.UpstreamModelName
		estimatePrompt = clampASRTokenCount(info.GetEstimatePromptTokens())
	}
	total := 0
	if raw != nil {
		total = clampASRTokenCount(raw.TotalTokens)
		usage.PromptTokens = clampASRTokenCount(raw.InputTokens)
		usage.CompletionTokens = clampASRTokenCount(raw.OutputTokens)
	}
	inputTokens := usage.PromptTokens
	outputTokens := usage.CompletionTokens
	reportedTokens := inputTokens + outputTokens
	switch {
	case reportedTokens == 0 && total > 0:
		// 只报了 total：按响应文本估算输出占比，估算不超过 total。
		estimated := 0
		if text != "" {
			estimated = service.EstimateTokenByModel(modelName, text)
			if estimated > total {
				estimated = total
			}
		}
		usage.CompletionTokens = estimated
		usage.PromptTokens = total - estimated
	case inputTokens == 0 && outputTokens > 0:
		// 只报了 output：保留已报输出，缺的输入从 total 差额补；没有 total 时
		// 按请求音频时长估算输入，避免漏收音频输入或把输入按输出价计费。
		if total > outputTokens {
			usage.PromptTokens = total - outputTokens
		} else if total == 0 {
			usage.PromptTokens = estimatePrompt
		}
	case total > reportedTokens:
		// 分量之和小于 total：差额视为缺失的 output，不额外叠加文本估算。
		usage.CompletionTokens += total - reportedTokens
	case reportedTokens == 0:
		// 上游没有可用用量：按请求估算 prompt + 响应文本估算 completion。
		// 请求也无法估算时保持零用量，由调用方按坏响应拒绝。
		if estimatePrompt > 0 {
			usage = service.ResponseText2Usage(c, text, modelName, estimatePrompt)
		}
	case total == 0 && outputTokens == 0 && text != "" && inputTokens > 0:
		// 无 total 聚合、只报了 input：按响应文本补估 completion。
		usage.CompletionTokens = service.EstimateTokenByModel(modelName, text)
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return usage
}

func clampASRTokenCount(n int) int {
	if n < 0 {
		return 0
	}
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return n
}

func asrTokenUsagePayload(raw *asrUsagePayload, usage *dto.Usage) *asrTokenUsage {
	if raw == nil {
		return nil
	}
	return &asrTokenUsage{
		Type:         "tokens",
		InputTokens:  usage.PromptTokens,
		OutputTokens: usage.CompletionTokens,
		TotalTokens:  usage.TotalTokens,
	}
}

func asrDurationSeconds(raw *asrUsagePayload, sentences []asrSentence) float64 {
	if raw != nil && raw.Duration > 0 {
		return raw.Duration
	}
	var maxEnd float64
	for _, sentence := range sentences {
		if sentence.EndTime != nil && *sentence.EndTime > maxEnd {
			maxEnd = *sentence.EndTime
		}
	}
	return maxEnd / 1000
}

func asrMilliseconds(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}

func asrVerboseSegments(sentences []asrSentence) []dto.Segment {
	segments := make([]dto.Segment, 0, len(sentences))
	for i, sentence := range sentences {
		id := sentence.SentenceID
		if id == 0 {
			id = i + 1
		}
		segments = append(segments, dto.Segment{
			Id:     id,
			Start:  asrMilliseconds(sentence.BeginTime) / 1000,
			End:    asrMilliseconds(sentence.EndTime) / 1000,
			Text:   sentence.Text,
			Tokens: []int{},
		})
	}
	return segments
}

func asrVerboseWords(sentences []asrSentence) []asrVerboseWord {
	var words []asrVerboseWord
	for _, sentence := range sentences {
		for _, word := range sentence.Words {
			words = append(words, asrVerboseWord{
				Word:  word.Text + word.Punctuation,
				Start: asrMilliseconds(word.BeginTime) / 1000,
				End:   asrMilliseconds(word.EndTime) / 1000,
			})
		}
	}
	return words
}

func asrSubtitleEntries(sentences []asrSentence, text string, duration float64) []asrSubtitleEntry {
	if len(sentences) == 0 {
		// 没有时间轴信息时宁可不出字幕，也不输出 0ms→0ms 的不可用 cue。
		if text == "" || duration <= 0 {
			return nil
		}
		return []asrSubtitleEntry{{startMs: 0, endMs: duration * 1000, text: text}}
	}
	entries := make([]asrSubtitleEntry, 0, len(sentences))
	for _, sentence := range sentences {
		startMs := asrMilliseconds(sentence.BeginTime)
		endMs := asrMilliseconds(sentence.EndTime)
		if sentence.EndTime == nil {
			endMs = duration * 1000
		}
		if endMs <= startMs {
			// 时间轴缺失/为零的句子跳过，避免产生零长度 cue。
			continue
		}
		entries = append(entries, asrSubtitleEntry{
			startMs: startMs,
			endMs:   endMs,
			text:    sentence.Text,
		})
	}
	return entries
}

func formatASRTimestamp(ms float64, separator string) string {
	if math.IsNaN(ms) || ms < 0 {
		ms = 0
	}
	// 时间轴来自上游，异常大值钳到 ~3 万年后避免 float→int64 溢出。
	if ms > 1e15 {
		ms = 1e15
	}
	total := int64(math.Round(ms))
	hours := total / 3600000
	minutes := (total % 3600000) / 60000
	seconds := (total % 60000) / 1000
	millis := total % 1000
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", hours, minutes, seconds, separator, millis)
}

func buildASRSubtitle(entries []asrSubtitleEntry, vtt bool) string {
	var builder strings.Builder
	separator := ","
	if vtt {
		builder.WriteString("WEBVTT\n\n")
		separator = "."
	}
	for idx, entry := range entries {
		if !vtt {
			fmt.Fprintf(&builder, "%d\n", idx+1)
		}
		start := formatASRTimestamp(entry.startMs, separator)
		end := formatASRTimestamp(entry.endMs, separator)
		fmt.Fprintf(&builder, "%s --> %s\n%s\n\n", start, end, entry.text)
	}
	return builder.String()
}
