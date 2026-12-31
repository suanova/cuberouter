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
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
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
	filename string
	data     []byte
}

func newTranscriptionMultipartContext(t *testing.T, filename string, data []byte) *gin.Context {
	t.Helper()
	return newTranscriptionMultipartContextFiles(t, testAudioFile{filename: filename, data: data})
}

func newTranscriptionMultipartContextFiles(t *testing.T, files ...testAudioFile) *gin.Context {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "qwen-audio-3.1-asr-flash"))
	for _, file := range files {
		part, err := writer.CreateFormFile("file", file.filename)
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

// TestCountRequestTokenAudioTranscription 锁定转写请求的预扣估算：multipart
// 上传与 JSON audio_data 都按音频时长（1000 token/分钟）折算，后缀大小写不
// 敏感；本地解析不了的格式（amr/pcm 等）与 url 来源只在有响应文本兜底的渠道
// 退回 0，依赖时长估算结算的渠道保持报错；异常超长时长按不可估算处理。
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
		name        string
		channelType int
		ctx         func(t *testing.T) *gin.Context
		want        int
		wantErr     bool
	}{
		{
			name:        "multipart wav estimates by duration",
			channelType: constant.ChannelTypeOpenAI,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.wav", testTranscriptionWAV(3))
			},
			want: 50,
		},
		{
			name:        "multipart uppercase extension is accepted",
			channelType: constant.ChannelTypeOpenAI,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.WAV", testTranscriptionWAV(3))
			},
			want: 50,
		},
		{
			name:        "multipart estimates only the first file",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContextFiles(t,
					testAudioFile{filename: "first.wav", data: testTranscriptionWAV(3)},
					testAudioFile{filename: "second.wav", data: testTranscriptionWAV(3)},
				)
			},
			want: 50,
		},
		{
			name:        "multipart unsupported format falls back to zero for fallback channel",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.amr", []byte("amr-bytes"))
			},
			want: 0,
		},
		{
			name:        "multipart unsupported format preserves error for estimate-dependent channel",
			channelType: constant.ChannelTypeOpenAI,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.amr", []byte("amr-bytes"))
			},
			wantErr: true,
		},
		{
			name:        "multipart unsupported format preserves error for cloudflare",
			channelType: constant.ChannelCloudflare,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "sample.amr", []byte("amr-bytes"))
			},
			wantErr: true,
		},
		{
			name:        "json audio_data wav estimates by duration",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, dataURI))
			},
			want: 50,
		},
		{
			name:        "json two-hour audio is not capped at one-hour video limit",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, wavDataURI(7200, 8)))
			},
			want: 120000,
		},
		{
			name:        "json implausibly long duration is not estimated",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"wav"}}`, wavDataURI(100000, 8)))
			},
			want: 0,
		},
		{
			name:        "multipart forged duration falls back to zero for fallback channel",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "forged.wav", testTranscriptionWAVWithRate(100000, 8))
			},
			want: 0,
		},
		{
			name:        "multipart forged duration preserves error for estimate-dependent channel",
			channelType: constant.ChannelTypeOpenAI,
			ctx: func(t *testing.T) *gin.Context {
				return newTranscriptionMultipartContext(t, "forged.wav", testTranscriptionWAVWithRate(100000, 8))
			},
			wantErr: true,
		},
		{
			name:        "json unsupported format falls back to zero",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, fmt.Sprintf(
					`{"model":"qwen-audio-3.1-asr-flash","audio_data":%q,"metadata":{"format":"amr"}}`, dataURI))
			},
			want: 0,
		},
		{
			name:        "json url only skips estimation for fallback channel",
			channelType: constant.ChannelTypeAstraFlow,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`)
			},
			want: 0,
		},
		{
			name:        "json request preserves error for estimate-dependent channel",
			channelType: constant.ChannelTypeOpenAI,
			ctx: func(t *testing.T) *gin.Context {
				return newJSONContext(t, `{"model":"qwen-audio-3.1-asr-flash","url":"https://example.com/a.mp3","metadata":{"format":"mp3"}}`)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.ctx(t)
			common.SetContextKey(c, constant.ContextKeyChannelType, tt.channelType)
			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription}
			got, err := CountRequestToken(c, &types.TokenCountMeta{}, info)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
