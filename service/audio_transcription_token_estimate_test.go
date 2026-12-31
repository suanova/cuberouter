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
package service

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testTranscriptionWAV 生成指定秒数的 16kHz 单声道 16bit PCM WAV。
func testTranscriptionWAV(seconds int) []byte {
	return testTranscriptionWAVWithRate(seconds, 16000)
}

// testTranscriptionWAVWithRate 生成指定采样率（可由伪造 WAV 头放大时长）与秒数的 WAV。
func testTranscriptionWAVWithRate(seconds, sampleRate int) []byte {
	dataSize := sampleRate * seconds * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

type testAudioFile struct {
	filename    string
	contentType string
	data        []byte
}

func newTranscriptionMultipartContext(t *testing.T, filename string, data []byte) *gin.Context {
	t.Helper()
	return newTranscriptionMultipartContextFiles(t, testAudioFile{filename: filename, data: data})
}

func newTranscriptionMultipartContextFiles(t *testing.T, files ...testAudioFile) *gin.Context {
	t.Helper()
	return newTranscriptionMultipartFieldsFilesContext(t, nil, files...)
}

func newTranscriptionMultipartFieldsFilesContext(t *testing.T, fields map[string]string, files ...testAudioFile) *gin.Context {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "qwen-audio-3.1-asr-flash"))
	for key, value := range fields {
		require.NoError(t, writer.WriteField(key, value))
	}
	for _, file := range files {
		var part io.Writer
		var err error
		if file.contentType == "" {
			part, err = writer.CreateFormFile("file", file.filename)
		} else {
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", `form-data; name="file"; filename="`+file.filename+`"`)
			header.Set("Content-Type", file.contentType)
			part, err = writer.CreatePart(header)
		}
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

func newTranscriptionMultipartFieldsContext(t *testing.T, fields map[string]string) *gin.Context {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		require.NoError(t, writer.WriteField(key, value))
	}
	require.NoError(t, writer.Close())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	return c
}

// TestCountRequestTokenAudioTranscription 锁定转写请求的预扣估算：multipart
// 上传与 JSON audio_data 都按音频时长（1000 token/分钟）折算，后缀大小写不
// 敏感；估算不出来的请求（url 来源、未知格式、异常时长）在发往上游前直接
// 报错拒绝，避免无法计费的请求先打上游。
func TestCountRequestTokenAudioTranscription(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newJSONContext := func(t *testing.T, body string) *gin.Context {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewBufferString(body))
		c.Request.Header.Set("Content-Type", "application/json")
		t.Cleanup(func() { common.CleanupBodyStorage(c) })
		return c
	}
	dataURI := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(testTranscriptionWAV(3))
	wavDataURI := func(seconds, sampleRate int) string {
		return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(testTranscriptionWAVWithRate(seconds, sampleRate))
	}
	tests := []struct {
		name    string
		ctx     func(t *testing.T) *gin.Context
		want    int
		wantErr bool
	}{
		{
			name: "multipart wav estimates by duration",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.wav", testTranscriptionWAV(3))
			},
			want: 50,
		},
		{
			name: "multipart uppercase extension is accepted",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.WAV", testTranscriptionWAV(3))
			},
			want: 50,
		},
		{
			name: "multipart wave alias is accepted",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.wave", testTranscriptionWAV(3))
			},
			want: 50,
		},
		{
			name: "multipart extensionless file uses content-type",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContextFiles(t, testAudioFile{
					filename: "audio", contentType: "audio/wav", data: testTranscriptionWAV(3),
				})
			},
			want: 50,
		},
		{
			name: "multipart metadata format overrides unknown filename",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartFieldsFilesContext(t,
					map[string]string{"metadata": `{"format":"wav"}`},
					testAudioFile{filename: "audio.bin", contentType: "application/octet-stream", data: testTranscriptionWAV(3)},
				)
			},
			want: 50,
		},
		{
			name: "multipart metadata format is case-insensitive",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartFieldsFilesContext(t,
					map[string]string{"metadata": `{"format":"WAV"}`},
					testAudioFile{filename: "audio.bin", contentType: "application/octet-stream", data: testTranscriptionWAV(3)},
				)
			},
			want: 50,
		},
		{
			name: "multipart metadata format overrides mismatched extension",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartFieldsFilesContext(t,
					map[string]string{"metadata": `{"format":"wav"}`},
					testAudioFile{filename: "sample.mp3", contentType: "audio/mpeg", data: testTranscriptionWAV(3)},
				)
			},
			want: 50,
		},
		{
			name: "multipart without file is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartFieldsContext(t, map[string]string{
					"model": "qwen-audio-3.1-asr-flash",
				})
			},
			wantErr: true,
		},
		{
			name: "multipart url without file is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartFieldsContext(t, map[string]string{
					"model":    "qwen-audio-3.1-asr-flash",
					"url":      "https://example.com/a.mp3",
					"metadata": `{"format":"mp3"}`,
				})
			},
			wantErr: true,
		},
		{
			name: "multipart estimates only the first file",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContextFiles(t,
					testAudioFile{filename: "first.wav", data: testTranscriptionWAV(3)},
					testAudioFile{filename: "second.wav", data: testTranscriptionWAV(3)},
				)
			},
			want: 50,
		},
		{
			name: "multipart unsupported format is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.amr", []byte("amr-bytes"))
			},
			wantErr: true,
		},
		{
			name: "multipart forged duration is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "forged.wav", testTranscriptionWAVWithRate(100000, 8))
			},
			wantErr: true,
		},
		{
			name: "json audio_data wav estimates by duration",
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, dataURI))
			},
			want: 50,
		},
		{
			name: "json two-hour audio is not capped at one-hour video limit",
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, wavDataURI(7200, 8)))
			},
			want: 120000,
		},
		{
			name: "json implausibly long duration is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, wavDataURI(100000, 8)))
			},
			wantErr: true,
		},
		{
			name: "json unsupported format is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"amr"}}`, dataURI))
			},
			wantErr: true,
		},
		{
			name: "json url source is rejected",
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription}
			got, err := CountRequestToken(tt.ctx(t), &types.TokenCountMeta{}, info)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "audio duration cannot be estimated")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestCountRequestTokenAudioTranscriptionReusesParsedRequest 锁定 JSON 转写
// 估算复用 GetAndValidAudioRequest 已解析的 AudioRequest（info.Request），
// 不再重新读取/物化请求体；base64 音频流式解码到临时文件后清理。
func TestCountRequestTokenAudioTranscriptionReusesParsedRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dataURI := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(testTranscriptionWAV(3))

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", http.NoBody)
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeAudioTranscription,
		Request: &dto.AudioRequest{
			Model:     "qwen-audio-3.1-asr-flash",
			AudioData: dataURI,
			Metadata:  []byte(`{"format":"wav"}`),
		},
	}
	tokens, err := CountRequestToken(c, &types.TokenCountMeta{}, info)
	require.NoError(t, err)
	assert.Equal(t, 50, tokens)
}

// TestEstimateTranscriptionTokensRejectsNonFinite 锁定异常时长：NaN / ±Inf /
// 负数 / 超过可信上限都不参与估算，避免 NaN 静默变成 0 token。
func TestEstimateTranscriptionTokensRejectsNonFinite(t *testing.T) {
	for _, duration := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1, maxTranscriptionDurationSeconds + 1} {
		tokens, ok := estimateTranscriptionTokens(duration)
		assert.False(t, ok, "duration %v must be rejected", duration)
		assert.Zero(t, tokens)
	}
	tokens, ok := estimateTranscriptionTokens(7200)
	require.True(t, ok)
	assert.Equal(t, 120000, tokens)
}

// TestEstimateRequestTokenTranscriptionIgnoresCountTokenSwitch 锁定转写/翻译
// 的时长估算不受 CountToken 开关关闭影响：仍会估算并在不可估算时拒绝，
// 避免把无法计费的音频发往上游。
func TestEstimateRequestTokenTranscriptionIgnoresCountTokenSwitch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prev := constant.CountToken
	constant.CountToken = false
	t.Cleanup(func() { constant.CountToken = prev })

	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription}
	meta := &types.TokenCountMeta{}

	validCtx := newTranscriptionMultipartContext(t, "sample.wav", testTranscriptionWAV(3))
	tokens, err := EstimateRequestToken(validCtx, meta, info)
	require.NoError(t, err)
	assert.Equal(t, 50, tokens)

	badCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	badCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions",
		bytes.NewBufferString(`{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`))
	badCtx.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(badCtx) })
	_, err = EstimateRequestToken(badCtx, meta, info)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "audio duration cannot be estimated")
}
