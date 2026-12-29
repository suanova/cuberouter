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
package volcengine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleTTSWebSocketResponsePreservesUpstreamStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "app|token"}}

	wsURL := strings.Replace(server.URL, "http://", "ws://", 1)
	_, apiErr := handleTTSWebSocketResponse(c, wsURL, VolcengineTTSRequest{}, info, "mp3")
	require.NotNil(t, apiErr)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))
	require.NotNil(t, apiErr.Diagnostics)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.Diagnostics.StatusCode)
	assert.Equal(t, errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "429"},
		errattribution.Classify(errattribution.Input{
			ErrorCode:      string(apiErr.GetErrorCode()),
			StatusCode:     apiErr.StatusCode,
			UpstreamStatus: apiErr.Diagnostics.StatusCode,
		}))
}

func TestHandleTTSWebSocketResponseDoesNotMarkAttemptBeforeAuthValidates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "invalid"}}

	_, apiErr := handleTTSWebSocketResponse(c, "ws://127.0.0.1:1", VolcengineTTSRequest{}, info, "mp3")
	require.NotNil(t, apiErr)
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamAttempted))
}
