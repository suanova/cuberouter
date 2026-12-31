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
	"encoding/binary"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newASRInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://api.modelverse.cn",
			ChannelType:       constant.ChannelTypeAstraFlow,
			ApiKey:            "sk-test",
			UpstreamModelName: "qwen-audio-3.1-asr-flash",
		},
		RelayMode:       relayconstant.RelayModeAudioTranscription,
		RelayFormat:     types.RelayFormatOpenAIAudio,
		OriginModelName: "qwen-audio-3.1-asr-flash",
	}
}

type asrMultipartFile struct {
	filename    string
	contentType string
	data        []byte
}

func newASRMultipartContext(t *testing.T, fields map[string][]string, file *asrMultipartFile) *gin.Context {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, values := range fields {
		for _, value := range values {
			require.NoError(t, writer.WriteField(key, value))
		}
	}
	if file != nil {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", `form-data; name="file"; filename="`+file.filename+`"`)
		contentType := file.contentType
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		header.Set("Content-Type", contentType)
		part, err := writer.CreatePart(header)
		require.NoError(t, err)
		_, err = part.Write(file.data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	return c
}

func newASRJSONContext(t *testing.T, payload string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	return c
}

func decodeASRRequest(t *testing.T, reader io.Reader) map[string]any {
	t.Helper()
	body, err := io.ReadAll(reader)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	return payload
}

func requireASRBadRequest(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var apiErr *types.NewAPIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
}

// TestConvertAudioRequestTranscriptionFromMultipart 锁定 OpenAI 表单上传到
// ModelVerse JSON 的成形：文件转 data URI + metadata.format，白名单外参数
// （temperature / response_format）不发给 additionalProperties=false 的上游。
func TestConvertAudioRequestTranscriptionFromMultipart(t *testing.T) {
	gin.SetMode(gin.TestMode)
	audioBytes := []byte("RIFF....WAVEfmt ")
	c := newASRMultipartContext(t, map[string][]string{
		"model":                     {"qwen-audio-3.1-asr-flash"},
		"language":                  {"zh"},
		"prompt":                    {"户部巷 热干面"},
		"response_format":           {"verbose_json"},
		"temperature":               {"0.2"},
		"timestamp_granularities[]": {"word"},
	}, &asrMultipartFile{filename: "sample.wav", contentType: "audio/wav", data: audioBytes})

	reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
		Model:          "qwen-audio-3.1-asr-flash",
		ResponseFormat: "verbose_json",
		Language:       []byte(`"zh"`),
		Prompt:         "户部巷 热干面",
	})
	require.NoError(t, err)
	payload := decodeASRRequest(t, reader)

	assert.Equal(t, "qwen-audio-3.1-asr-flash", payload["model"])
	assert.Equal(t, "zh", payload["language"])
	assert.Equal(t, "户部巷 热干面", payload["prompt"])
	assert.NotContains(t, payload, "temperature")
	assert.NotContains(t, payload, "response_format")

	audioData, ok := payload["audio_data"].(string)
	require.True(t, ok, "audio_data must be a data URI")
	assert.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(audioBytes), audioData)

	metadata, ok := payload["metadata"].(map[string]any)
	require.True(t, ok, "metadata must be an object")
	assert.Equal(t, "wav", metadata["format"])

	assert.Equal(t, "verbose_json", c.GetString(contextKeyASRResponseFormat))
	assert.Equal(t, "zh", c.GetString(contextKeyASRLanguage))
	assert.True(t, c.GetBool(contextKeyASRWantWords))
}

// TestConvertAudioRequestTranscriptionInfersFormatFromContentType 锁定无后缀
// 上传：文件名推断不到时用文件分片的 Content-Type 推断 format 与 data URI MIME。
func TestConvertAudioRequestTranscriptionInfersFormatFromContentType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	audioBytes := []byte("ID3fake-mp3")
	c := newASRMultipartContext(t, map[string][]string{
		"model": {"qwen-audio-3.1-asr-flash"},
	}, &asrMultipartFile{filename: "audio", contentType: "audio/mpeg", data: audioBytes})

	reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash"})
	require.NoError(t, err)
	payload := decodeASRRequest(t, reader)

	assert.Equal(t, "data:audio/mpeg;base64,"+base64.StdEncoding.EncodeToString(audioBytes), payload["audio_data"])
	metadata := payload["metadata"].(map[string]any)
	assert.Equal(t, "mp3", metadata["format"])
	// 未指定 response_format 时按 OpenAI 默认 json 处理，非 verbose 不带字级时间戳。
	assert.Equal(t, "json", c.GetString(contextKeyASRResponseFormat))
	assert.False(t, c.GetBool(contextKeyASRWantWords))
}

// TestConvertAudioRequestTranscriptionKeepsQwenMetadata 锁定厂商扩展参数：
// multipart 表单里的 metadata（JSON 字符串）与 JSON 直传的 metadata 都要保留，
// 只补齐/规范化 format；客户端给出的 format 优先于文件后缀推断。
func TestConvertAudioRequestTranscriptionKeepsQwenMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Run("multipart metadata string", func(t *testing.T) {
		c := newASRMultipartContext(t, map[string][]string{
			"model":    {"qwen-audio-3.1-asr-flash"},
			"metadata": {`{"format":"wav","vocabulary":{"户部巷":5},"speaker_diarization_enabled":true}`},
		}, &asrMultipartFile{filename: "audio.bin", data: []byte("riff")})

		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
			Model:    "qwen-audio-3.1-asr-flash",
			Metadata: []byte(`"{\"format\":\"wav\",\"vocabulary\":{\"户部巷\":5},\"speaker_diarization_enabled\":true}"`),
		})
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)

		metadata := payload["metadata"].(map[string]any)
		assert.Equal(t, "wav", metadata["format"])
		assert.Equal(t, true, metadata["speaker_diarization_enabled"])
		vocabulary := metadata["vocabulary"].(map[string]any)
		assert.Equal(t, float64(5), vocabulary["户部巷"])
	})

	t.Run("json request passthrough", func(t *testing.T) {
		c := newASRJSONContext(t, `{
			"model": "qwen-audio-3.1-asr-flash",
			"audio_url": "https://example.com/a.mp3",
			"language": "en",
			"metadata": {"format": "mp3", "keep_dialect": true}
		}`)
		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
			Model:    "qwen-audio-3.1-asr-flash",
			AudioURL: "https://example.com/a.mp3",
			Language: []byte(`"en"`),
			Metadata: []byte(`{"format": "mp3", "keep_dialect": true}`),
		})
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)

		assert.Equal(t, "qwen-audio-3.1-asr-flash", payload["model"])
		assert.Equal(t, "https://example.com/a.mp3", payload["audio_url"])
		assert.Equal(t, "en", payload["language"])
		metadata := payload["metadata"].(map[string]any)
		assert.Equal(t, "mp3", metadata["format"])
		assert.Equal(t, true, metadata["keep_dialect"])
	})

	t.Run("uppercase metadata format is normalized", func(t *testing.T) {
		c := newASRJSONContext(t, `{"model":"qwen-audio-3.1-asr-flash","audio_url":"https://example.com/a.mp3","metadata":{"format":"MP3"}}`)
		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
			Model:    "qwen-audio-3.1-asr-flash",
			AudioURL: "https://example.com/a.mp3",
			Metadata: []byte(`{"format":"MP3"}`),
		})
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)
		metadata := payload["metadata"].(map[string]any)
		assert.Equal(t, "mp3", metadata["format"])
	})
}

// asrTestWAV 生成指定秒数的 16kHz 单声道 16bit PCM WAV，用于估算与转换联动测试。
func asrTestWAV(seconds int) []byte {
	dataSize := 16000 * seconds * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16000))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16000*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

// TestAudioTranscriptionEstimationAndConversionSourceContracts 锁定预估与转换
// 的联动边界：metadata.format 覆盖对两条路径一致（audio.bin + metadata.format
// 可通过预扣估算并转换）；file 与 url 同时出现时在转发上游前拒绝。
func TestAudioTranscriptionEstimationAndConversionSourceContracts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Run("metadata format override passes estimate and conversion", func(t *testing.T) {
		c := newASRMultipartContext(t, map[string][]string{
			"model":    {"qwen-audio-3.1-asr-flash"},
			"metadata": {`{"format":"WAV"}`},
		}, &asrMultipartFile{filename: "audio.bin", contentType: "application/octet-stream", data: asrTestWAV(3)})

		estimateInfo := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription}
		tokens, err := service.CountRequestToken(c, &types.TokenCountMeta{}, estimateInfo)
		require.NoError(t, err)
		assert.Equal(t, 50, tokens)

		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
			Model:    "qwen-audio-3.1-asr-flash",
			Metadata: []byte(`"{\"format\":\"WAV\"}"`),
		})
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)
		metadata := payload["metadata"].(map[string]any)
		assert.Equal(t, "wav", metadata["format"])
		audioData, ok := payload["audio_data"].(string)
		require.True(t, ok)
		assert.True(t, strings.HasPrefix(audioData, "data:audio/wav;base64,"))
	})

	t.Run("multipart file with url is rejected before forwarding", func(t *testing.T) {
		c := newASRMultipartContext(t, map[string][]string{
			"model": {"qwen-audio-3.1-asr-flash"},
			"url":   {"https://example.com/other.mp3"},
		}, &asrMultipartFile{filename: "a.wav", contentType: "audio/wav", data: asrTestWAV(3)})

		estimateInfo := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription}
		tokens, err := service.CountRequestToken(c, &types.TokenCountMeta{}, estimateInfo)
		require.NoError(t, err)
		assert.Equal(t, 50, tokens)

		_, err = (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{
			Model: "qwen-audio-3.1-asr-flash",
			URL:   "https://example.com/other.mp3",
		})
		requireASRBadRequest(t, err)
		assert.Contains(t, err.Error(), "only one audio source is supported")
	})
}

func TestConvertAudioRequestTranscriptionRejectsInvalidRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name        string
		fields      map[string][]string
		file        *asrMultipartFile
		jsonBody    string
		request     dto.AudioRequest
		errContains string
	}{
		{
			name:        "missing metadata.format on json source",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3"}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3"},
			errContains: "metadata.format is required",
		},
		{
			name:        "non-string metadata.format",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":1}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", Metadata: []byte(`{"format":1}`)},
			errContains: "metadata.format must be a string",
		},
		{
			name:        "unsupported response_format",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", Metadata: []byte(`{"format":"mp3"}`), ResponseFormat: "xml"},
			errContains: "unsupported response_format",
		},
		{
			name:        "stream true is rejected",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","stream":true,"metadata":{"format":"mp3"}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", Metadata: []byte(`{"format":"mp3"}`), Stream: []byte(`true`)},
			errContains: "streaming transcription is not supported",
		},
		{
			name:        "multipart stream string true is rejected",
			fields:      map[string][]string{"model": {"qwen-audio-3.1-asr-flash"}, "stream": {"true"}},
			file:        &asrMultipartFile{filename: "a.wav", data: []byte("riff")},
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", Stream: []byte(`"true"`)},
			errContains: "streaming transcription is not supported",
		},
		{
			name:        "stream_format sse is rejected",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"},"stream_format":"sse"}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", Metadata: []byte(`{"format":"mp3"}`), StreamFormat: "sse"},
			errContains: "streaming transcription is not supported",
		},
		{
			name:        "json request without audio source",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash"}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash"},
			errContains: "audio source is required",
		},
		{
			name:        "url and audio_data sources conflict",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","audio_data":"data:audio/wav;base64,AAAA","metadata":{"format":"wav"}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", AudioData: "data:audio/wav;base64,AAAA", Metadata: []byte(`{"format":"wav"}`)},
			errContains: "only one audio source is supported",
		},
		{
			name:        "url and audio_url sources conflict",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","audio_url":"https://example.com/b.mp3","metadata":{"format":"mp3"}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", AudioURL: "https://example.com/b.mp3", Metadata: []byte(`{"format":"mp3"}`)},
			errContains: "only one audio source is supported",
		},
		{
			name:        "multipart file and url sources conflict",
			fields:      map[string][]string{"model": {"qwen-audio-3.1-asr-flash"}, "url": {"https://example.com/a.mp3"}},
			file:        &asrMultipartFile{filename: "a.wav", contentType: "audio/wav", data: []byte("riff")},
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3"},
			errContains: "only one audio source is supported",
		},
		{
			name:        "multipart without file",
			fields:      map[string][]string{"model": {"qwen-audio-3.1-asr-flash"}},
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash"},
			errContains: "file is required",
		},
		{
			name:        "multipart unknown format without metadata",
			fields:      map[string][]string{"model": {"qwen-audio-3.1-asr-flash"}},
			file:        &asrMultipartFile{filename: "audio.bin", data: []byte("riff")},
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash"},
			errContains: "cannot determine audio format",
		},
		{
			name:        "invalid language type",
			jsonBody:    `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`,
			request:     dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash", URL: "https://example.com/a.mp3", Metadata: []byte(`{"format":"mp3"}`), Language: []byte(`["zh"]`)},
			errContains: "invalid language",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c *gin.Context
			if tt.jsonBody != "" {
				c = newASRJSONContext(t, tt.jsonBody)
			} else {
				c = newASRMultipartContext(t, tt.fields, tt.file)
			}
			_, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), tt.request)
			requireASRBadRequest(t, err)
			assert.Contains(t, err.Error(), tt.errContains)
		})
	}
}

// TestASRDataURIDecodedSize 锁定 data URI 解码体量计算扣除 base64 填充：
// 恰好 25MiB 的上传编码后不能被多算成超限。
func TestASRDataURIDecodedSize(t *testing.T) {
	tests := []struct {
		name    string
		dataURI string
		want    int
	}{
		{name: "one byte with padding", dataURI: "data:audio/wav;base64," + base64.StdEncoding.EncodeToString([]byte{1}), want: 1},
		{name: "two bytes with padding", dataURI: "data:audio/wav;base64," + base64.StdEncoding.EncodeToString([]byte{1, 2}), want: 2},
		{name: "three bytes without padding", dataURI: "data:audio/wav;base64," + base64.StdEncoding.EncodeToString([]byte{1, 2, 3}), want: 3},
		{name: "twelve bytes", dataURI: "data:audio/mpeg;base64," + base64.StdEncoding.EncodeToString(make([]byte, 12)), want: 12},
		{name: "malformed without comma", dataURI: "data:audio/wav;base64", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, asrDataURIDecodedSize(tt.dataURI))
		})
	}
}

// TestSetupRequestHeaderTranscriptionUsesJSON 锁定转写请求头：上游收到的是
// 网关重建的 JSON 报文，不能沿用客户端 multipart 的 Content-Type。
func TestSetupRequestHeaderTranscriptionUsesJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=abc")

	headers := http.Header{}
	require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, &headers, newASRInfo()))
	assert.Equal(t, "application/json", headers.Get("Content-Type"))
	assert.Equal(t, "Bearer sk-test", headers.Get("Authorization"))

	info := newASRInfo()
	info.RequestURLPath = "/v1/audio/transcriptions"
	url, err := (&Adaptor{}).GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://api.modelverse.cn/v1/audio/transcriptions", url)
}

const asrUpstreamResponseBody = `{
	"sentence": {
		"sentence_id": 1,
		"begin_time": 160,
		"end_time": 1698,
		"text": "关于使用阿里云。",
		"channel_id": 0,
		"sentence_end": true,
		"words": [
			{"begin_time": 160, "end_time": 520, "text": "关于", "punctuation": "", "fixed": true, "speaker_id": null},
			{"begin_time": 520, "end_time": 880, "text": "使用", "punctuation": "", "fixed": true, "speaker_id": null},
			{"begin_time": 880, "end_time": 1698, "text": "阿里云", "punctuation": "。", "fixed": true, "speaker_id": null}
		]
	},
	"text": "关于使用阿里云。",
	"request_id": "885efe89-5bbb-9fc4-8399-690faa90ad71",
	"output": {
		"sentence": {
			"sentence_id": 1,
			"begin_time": 160,
			"end_time": 1698,
			"text": "关于使用阿里云。",
			"channel_id": 0,
			"sentence_end": true,
			"words": [
				{"begin_time": 160, "end_time": 520, "text": "关于", "punctuation": "", "fixed": true, "speaker_id": null},
				{"begin_time": 520, "end_time": 880, "text": "使用", "punctuation": "", "fixed": true, "speaker_id": null},
				{"begin_time": 880, "end_time": 1698, "text": "阿里云", "punctuation": "。", "fixed": true, "speaker_id": null}
			]
		},
		"text": "关于使用阿里云。",
		"request_id": "885efe89-5bbb-9fc4-8399-690faa90ad71"
	},
	"usage": {"duration": 2, "input_tokens": 22, "output_tokens": 5, "total_tokens": 27}
}`

func newASRResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// TestAudioTranscriptionResponseJSON 锁定默认 json 形状与计费 usage：
// ModelVerse 的 input_tokens/output_tokens 直接作为 prompt/completion token，
// text 以 output.text 为准。
func TestAudioTranscriptionResponseJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	info := newASRInfo()

	usageAny, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(asrUpstreamResponseBody), info)
	require.Nil(t, apiErr)
	usage, ok := usageAny.(*dto.Usage)
	require.True(t, ok, "usage must be *dto.Usage, got %T", usageAny)

	assert.Equal(t, 22, usage.PromptTokens)
	assert.Equal(t, 5, usage.CompletionTokens)
	assert.Equal(t, 27, usage.TotalTokens)

	var got map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &got))
	assert.Equal(t, "关于使用阿里云。", got["text"])
	usageObj, ok := got["usage"].(map[string]any)
	require.True(t, ok, "usage must be present")
	assert.Equal(t, "tokens", usageObj["type"])
	assert.Equal(t, float64(22), usageObj["input_tokens"])
	assert.Equal(t, float64(5), usageObj["output_tokens"])
	assert.Equal(t, float64(27), usageObj["total_tokens"])
	assert.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
}

func TestAudioTranscriptionResponsePrefersOutputText(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	body := `{"text":"top","output":{"text":"nested","sentence":{"sentence_id":1,"begin_time":0,"end_time":1000,"text":"nested"}},"usage":{"input_tokens":1,"output_tokens":1}}`

	_, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(body), newASRInfo())
	require.Nil(t, apiErr)

	var got map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &got))
	assert.Equal(t, "nested", got["text"])
}

// TestAudioTranscriptionResponseVerboseJSON 锁定 verbose_json 的 OpenAI 形状：
// 句子时间轴（毫秒）转成秒级 segments；客户端请求 word 粒度时附带 words。
func TestAudioTranscriptionResponseVerboseJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	c.Set(contextKeyASRResponseFormat, "verbose_json")
	c.Set(contextKeyASRLanguage, "zh")
	c.Set(contextKeyASRWantWords, true)

	usageAny, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(asrUpstreamResponseBody), newASRInfo())
	require.Nil(t, apiErr)
	require.NotNil(t, usageAny)

	var got struct {
		Task     string  `json:"task"`
		Language string  `json:"language"`
		Duration float64 `json:"duration"`
		Text     string  `json:"text"`
		Segments []struct {
			Id    int     `json:"id"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
		Words []struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"words"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &got))

	assert.Equal(t, "transcribe", got.Task)
	assert.Equal(t, "zh", got.Language)
	assert.Equal(t, float64(2), got.Duration)
	assert.Equal(t, "关于使用阿里云。", got.Text)
	require.Len(t, got.Segments, 1)
	assert.Equal(t, 1, got.Segments[0].Id)
	assert.Equal(t, 0.16, got.Segments[0].Start)
	assert.Equal(t, 1.698, got.Segments[0].End)
	assert.Equal(t, "关于使用阿里云。", got.Segments[0].Text)
	require.Len(t, got.Words, 3)
	assert.Equal(t, "关于", got.Words[0].Word)
	assert.Equal(t, 0.16, got.Words[0].Start)
	assert.Equal(t, "阿里云。", got.Words[2].Word)
	assert.Equal(t, 22, got.Usage.InputTokens)
	assert.Equal(t, 5, got.Usage.OutputTokens)
}

func TestAudioTranscriptionResponseTextAndSubtitles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name        string
		format      string
		wantBody    string
		contentType string
	}{
		{
			name:        "text",
			format:      "text",
			wantBody:    "关于使用阿里云。",
			contentType: "text/plain",
		},
		{
			name:   "srt",
			format: "srt",
			wantBody: "1\n" +
				"00:00:00,160 --> 00:00:01,698\n" +
				"关于使用阿里云。\n\n",
			contentType: "application/x-subrip",
		},
		{
			name:   "vtt",
			format: "vtt",
			wantBody: "WEBVTT\n\n" +
				"00:00:00.160 --> 00:00:01.698\n" +
				"关于使用阿里云。\n\n",
			contentType: "text/vtt",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
			c.Set(contextKeyASRResponseFormat, tt.format)

			usageAny, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(asrUpstreamResponseBody), newASRInfo())
			require.Nil(t, apiErr)
			assert.Equal(t, 27, usageAny.(*dto.Usage).TotalTokens)
			assert.Equal(t, tt.wantBody, recorder.Body.String())
			assert.Contains(t, recorder.Header().Get("Content-Type"), tt.contentType)
		})
	}
}

// TestAudioTranscriptionResponseSubtitlesRequireTiming 锁定字幕 fallback：
// 只有文本、没有任何时长信息时不输出 0ms→0ms 的不可用 cue；有 usage.duration
// 时用总时长铺满整段文本。
func TestAudioTranscriptionResponseSubtitlesRequireTiming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newInfo := func() *relaycommon.RelayInfo {
		info := newASRInfo()
		info.SetEstimatePromptTokens(67)
		return info
	}
	t.Run("no timing emits no cues", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
		c.Set(contextKeyASRResponseFormat, "srt")

		usageAny, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(`{"text":"你好"}`), newInfo())
		require.Nil(t, apiErr)
		assert.Empty(t, recorder.Body.String())
		assert.Equal(t, 67, usageAny.(*dto.Usage).PromptTokens)
		assert.Greater(t, usageAny.(*dto.Usage).CompletionTokens, 0, "text-only response must still bill completion tokens")
	})

	t.Run("text only with duration emits full-length cue", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
		c.Set(contextKeyASRResponseFormat, "srt")

		_, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(
			`{"text":"你好","usage":{"duration":2,"input_tokens":0,"output_tokens":0,"total_tokens":0}}`), newInfo())
		require.Nil(t, apiErr)
		assert.Equal(t, "1\n00:00:00,000 --> 00:00:02,000\n你好\n\n", recorder.Body.String())
	})

	t.Run("zero-length sentence cue is dropped", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
		c.Set(contextKeyASRResponseFormat, "srt")

		_, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(
			`{"text":"你好","sentence":{"sentence_id":1,"begin_time":500,"end_time":500,"text":"你好"}}`), newInfo())
		require.Nil(t, apiErr)
		assert.Empty(t, recorder.Body.String())
	})
}

// TestAudioTranscriptionResponseUsageFallbackAndBounds 锁定用量边界：
// 上游缺 usage 时回退请求估算并按响应文本估算 completion token（避免整单免费）；
// 负数钳到 0、超大值饱和到 int32 边界。
func TestAudioTranscriptionResponseUsageFallbackAndBounds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	textTokens := service.EstimateTokenByModel("qwen-audio-3.1-asr-flash", "你好")
	require.Greater(t, textTokens, 0)
	tests := []struct {
		name               string
		body               string
		estimatePrompt     int
		wantPromptTokens   int
		wantCompleteTokens int
	}{
		{
			name:               "missing usage falls back to estimate plus response text",
			body:               `{"text":"你好","output":{"text":"你好"}}`,
			estimatePrompt:     67,
			wantPromptTokens:   67,
			wantCompleteTokens: textTokens,
		},
		{
			name:               "zero upstream usage falls back to response text",
			body:               `{"text":"你好","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`,
			estimatePrompt:     67,
			wantPromptTokens:   67,
			wantCompleteTokens: textTokens,
		},
		{
			name:               "partial usage without total estimates completion from text",
			body:               `{"text":"你好","usage":{"input_tokens":10,"output_tokens":0}}`,
			estimatePrompt:     67,
			wantPromptTokens:   10,
			wantCompleteTokens: textTokens,
		},
		{
			name:               "partial usage reconciles implied output from total",
			body:               `{"text":"你好","usage":{"input_tokens":10,"output_tokens":0,"total_tokens":15}}`,
			estimatePrompt:     67,
			wantPromptTokens:   10,
			wantCompleteTokens: 5,
		},
		{
			name:               "output-only usage derives missing input from total",
			body:               `{"text":"你好","usage":{"output_tokens":5,"total_tokens":27}}`,
			estimatePrompt:     67,
			wantPromptTokens:   22,
			wantCompleteTokens: 5,
		},
		{
			name:               "output-only usage without total fills input from request estimate",
			body:               `{"text":"你好","usage":{"output_tokens":5}}`,
			estimatePrompt:     67,
			wantPromptTokens:   67,
			wantCompleteTokens: 5,
		},
		{
			name:               "partial usage with total equal to prompt does not exceed total",
			body:               `{"text":"你好","usage":{"input_tokens":10,"output_tokens":0,"total_tokens":10}}`,
			estimatePrompt:     67,
			wantPromptTokens:   10,
			wantCompleteTokens: 0,
		},
		{
			name:               "total-only usage splits by response text without exceeding total",
			body:               `{"text":"你好","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":27}}`,
			estimatePrompt:     67,
			wantPromptTokens:   27 - textTokens,
			wantCompleteTokens: textTokens,
		},
		{
			name:               "total-only usage with empty text keeps total as prompt",
			body:               `{"text":"","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":27}}`,
			estimatePrompt:     67,
			wantPromptTokens:   27,
			wantCompleteTokens: 0,
		},
		{
			name:               "empty text with reported prompt usage still bills prompt",
			body:               `{"text":"","usage":{"input_tokens":22,"output_tokens":0,"total_tokens":22}}`,
			estimatePrompt:     0,
			wantPromptTokens:   22,
			wantCompleteTokens: 0,
		},
		{
			name:               "missing usage and empty text keeps request estimate",
			body:               `{"text":""}`,
			estimatePrompt:     67,
			wantPromptTokens:   67,
			wantCompleteTokens: 0,
		},
		{
			name:               "negative tokens clamp to zero",
			body:               `{"text":"你好","usage":{"input_tokens":-3,"output_tokens":4,"total_tokens":1}}`,
			estimatePrompt:     67,
			wantPromptTokens:   0,
			wantCompleteTokens: 4,
		},
		{
			name:               "oversized tokens saturate at int32 boundary",
			body:               `{"text":"你好","usage":{"input_tokens":21474836470,"output_tokens":1,"total_tokens":21474836471}}`,
			estimatePrompt:     67,
			wantPromptTokens:   math.MaxInt32,
			wantCompleteTokens: 1,
		},
		{
			name:               "output usage nested under output",
			body:               `{"output":{"text":"你好","usage":{"input_tokens":10,"output_tokens":3,"total_tokens":13}}}`,
			estimatePrompt:     67,
			wantPromptTokens:   10,
			wantCompleteTokens: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
			info := newASRInfo()
			info.SetEstimatePromptTokens(tt.estimatePrompt)

			usageAny, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(tt.body), info)
			require.Nil(t, apiErr)
			usage, ok := usageAny.(*dto.Usage)
			require.True(t, ok, "usage must be *dto.Usage, got %T", usageAny)
			assert.Equal(t, tt.wantPromptTokens, usage.PromptTokens)
			assert.Equal(t, tt.wantCompleteTokens, usage.CompletionTokens)
		})
	}
}

func TestAudioTranscriptionResponseMalformedBodyIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)

	_, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse("not json"), newASRInfo())
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Empty(t, recorder.Body.String(), "must not write a response for a malformed upstream body")
}

// TestAudioTranscriptionResponseRejectsUnbillableSuccess 锁定计费底线：
// 上游缺 usage/零 usage 且请求无法估算音频（如 URL 来源）时，即使响应有文本
// 也不能只按文本 token 成功结算（漏收音频输入），必须按坏响应拒绝。
func TestAudioTranscriptionResponseRejectsUnbillableSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{
		`{"text":""}`,
		`{"text":"你好"}`,
		`{"text":"你好","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`,
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
		info := newASRInfo()
		info.SetEstimatePromptTokens(0)

		_, apiErr := (&Adaptor{}).DoResponse(c, newASRResponse(body), info)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
		assert.Empty(t, recorder.Body.String(), "must not write a zero-audio-billing success response")
	}
}

// TestAudioTranscriptionRejectsMultipleFiles 锁定单文件契约：上游只接收一段
// 音频，多个 file 分片直接 400，与 token 估算只取第一个文件保持一致。
func TestAudioTranscriptionRejectsMultipleFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "qwen-audio-3.1-asr-flash"))
	for _, name := range []string{"first.wav", "second.wav"} {
		part, err := writer.CreateFormFile("file", name)
		require.NoError(t, err)
		_, err = part.Write([]byte("riff-" + name))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })

	_, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), dto.AudioRequest{Model: "qwen-audio-3.1-asr-flash"})
	requireASRBadRequest(t, err)
	assert.Contains(t, err.Error(), "only one audio file is supported")
}

// TestAudioTranscriptionRequestParsingAndDoRequest 锁定真实请求链路：宿主的
// GetAndValidAudioRequest 把 multipart/form-data 与 JSON 请求都解析进
// dto.AudioRequest，适配器成形后以 JSON 发往 /v1/audio/transcriptions。
func TestAudioTranscriptionRequestParsingAndDoRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Run("multipart", func(t *testing.T) {
		c := newASRMultipartContext(t, map[string][]string{
			"model":                     {"qwen-audio-3.1-asr-flash"},
			"language":                  {"zh"},
			"prompt":                    {"武汉 户部巷"},
			"response_format":           {"verbose_json"},
			"stream":                    {"false"},
			"timestamp_granularities[]": {"word"},
			"metadata":                  {`{"format":"wav","sample_rate":"16000"}`},
		}, &asrMultipartFile{filename: "sample.wav", data: []byte("riff-wav")})

		request, err := helper.GetAndValidAudioRequest(c, relayconstant.RelayModeAudioTranscription)
		require.NoError(t, err)
		assert.Equal(t, "qwen-audio-3.1-asr-flash", request.Model)
		assert.Equal(t, "verbose_json", request.ResponseFormat)
		assert.Equal(t, "武汉 户部巷", request.Prompt)
		assert.Equal(t, `"zh"`, string(request.Language))
		assert.Equal(t, `"false"`, string(request.Stream))

		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), *request)
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)
		metadata := payload["metadata"].(map[string]any)
		assert.Equal(t, "wav", metadata["format"])
		assert.Equal(t, "16000", metadata["sample_rate"])
		assert.Equal(t, "zh", payload["language"])
		assert.Equal(t, "武汉 户部巷", payload["prompt"])
		assert.True(t, c.GetBool(contextKeyASRWantWords))
	})

	t.Run("json", func(t *testing.T) {
		c := newASRJSONContext(t, `{
			"model": "qwen-audio-3.1-asr-flash",
			"audio_data": "data:audio/wav;base64,UklGRg==",
			"language": "zh",
			"prompt": "上下文增强",
			"metadata": {"format": "wav", "sample_rate": "16000"},
			"response_format": "text",
			"timestamp_granularities": ["word"]
		}`)

		request, err := helper.GetAndValidAudioRequest(c, relayconstant.RelayModeAudioTranscription)
		require.NoError(t, err)
		assert.Equal(t, "data:audio/wav;base64,UklGRg==", request.AudioData)
		assert.Equal(t, "text", request.ResponseFormat)

		reader, err := (&Adaptor{}).ConvertAudioRequest(c, newASRInfo(), *request)
		require.NoError(t, err)
		payload := decodeASRRequest(t, reader)
		assert.Equal(t, "data:audio/wav;base64,UklGRg==", payload["audio_data"])
		assert.Equal(t, "zh", payload["language"])
		assert.Equal(t, "上下文增强", payload["prompt"])
		assert.Equal(t, "text", c.GetString(contextKeyASRResponseFormat))
		assert.True(t, c.GetBool(contextKeyASRWantWords))
	})
}

func TestTranscriptionDoRequestSendsJSONToUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var (
		gotMethod      string
		gotPath        string
		gotContentType string
		gotAuth        string
		gotBody        []byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(asrUpstreamResponseBody))
	}))
	defer server.Close()

	c := newASRMultipartContext(t, map[string][]string{
		"model": {"qwen-audio-3.1-asr-flash"},
	}, &asrMultipartFile{filename: "sample.wav", data: []byte("riff-wav")})
	request, err := helper.GetAndValidAudioRequest(c, relayconstant.RelayModeAudioTranscription)
	require.NoError(t, err)

	info := newASRInfo()
	info.ChannelBaseUrl = server.URL
	info.RequestURLPath = "/v1/audio/transcriptions"
	reader, err := (&Adaptor{}).ConvertAudioRequest(c, info, *request)
	require.NoError(t, err)

	respAny, err := (&Adaptor{}).DoRequest(c, info, reader)
	require.NoError(t, err)
	resp, ok := respAny.(*http.Response)
	require.True(t, ok, "expected *http.Response, got %T", respAny)
	defer func() { _ = resp.Body.Close() }()

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/v1/audio/transcriptions", gotPath)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "Bearer sk-test", gotAuth)

	var sent map[string]any
	require.NoError(t, common.Unmarshal(gotBody, &sent))
	assert.Equal(t, "qwen-audio-3.1-asr-flash", sent["model"])
	assert.Contains(t, sent["audio_data"], "data:audio/wav;base64,")
	assert.Equal(t, "wav", sent["metadata"].(map[string]any)["format"])
}
