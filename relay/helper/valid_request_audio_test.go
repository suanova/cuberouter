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
package helper

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type oversizedBodyStorage struct{}

func (oversizedBodyStorage) Read([]byte) (int, error)       { return 0, io.EOF }
func (oversizedBodyStorage) Seek(int64, int) (int64, error) { return 0, nil }
func (oversizedBodyStorage) Close() error                   { return nil }
func (oversizedBodyStorage) Bytes() ([]byte, error)         { return nil, nil }
func (oversizedBodyStorage) Size() int64 {
	return int64(dto.MaxAudioTranscriptionRequestBytes) + 1
}
func (oversizedBodyStorage) IsDisk() bool { return false }
func (oversizedBodyStorage) NewReader() (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(nil)), nil
}

// TestGetAndValidAudioRequestRejectsOversizedBodyAsRequestTooLarge 锁定转写请求
// 体超过 36MB 时沿用请求体过大的错误语义（controller 映射为 413）。
func TestGetAndValidAudioRequestRejectsOversizedBodyAsRequestTooLarge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	c.Set(common.KeyBodyStorage, oversizedBodyStorage{})

	_, err := GetAndValidAudioRequest(c, relayconstant.RelayModeAudioTranscription)
	require.Error(t, err)
	assert.True(t, common.IsRequestBodyTooLargeError(err))
	assert.Contains(t, err.Error(), "36 MB limit")
}
