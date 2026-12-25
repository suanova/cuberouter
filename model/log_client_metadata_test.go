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
package model

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newLogRequestContext(t *testing.T, remoteAddr string, userAgent string) *gin.Context {
	t.Helper()
	c, engine := gin.CreateTestContext(httptest.NewRecorder())
	require.NoError(t, engine.SetTrustedProxies(nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.RemoteAddr = remoteAddr
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	c.Request = req
	return c
}

func enableConsumeLogForTest(t *testing.T) {
	t.Helper()
	previousLogConsumeEnabled := common.LogConsumeEnabled
	previousDataExportEnabled := common.DataExportEnabled
	common.LogConsumeEnabled = true
	common.DataExportEnabled = false
	t.Cleanup(func() {
		common.LogConsumeEnabled = previousLogConsumeEnabled
		common.DataExportEnabled = previousDataExportEnabled
	})
}

func TestRecordConsumeLogAlwaysPersistsClientIPAndUserAgent(t *testing.T) {
	setupModelTestDB(t)
	enableConsumeLogForTest(t)

	ctx := newLogRequestContext(t, "203.0.113.10:4321", "claude-cli/2.1.0")
	RecordConsumeLog(ctx, 4, RecordConsumeLogParams{Content: "consume client metadata", Quota: 1})

	var log Log
	require.NoError(t, LOG_DB.Where("content = ?", "consume client metadata").First(&log).Error)
	require.Equal(t, "203.0.113.10", log.Ip)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	require.Equal(t, "claude-cli/2.1.0", other["user_agent"])
}

func TestRecordErrorLogAlwaysPersistsClientIPAndUserAgent(t *testing.T) {
	setupModelTestDB(t)

	ctx := newLogRequestContext(t, "198.51.100.23:9999", "codex-cli/0.50.0")
	RecordErrorLog(ctx, 4, RecordConsumeLogParams{Content: "error client metadata"})

	var log Log
	require.NoError(t, LOG_DB.Where("content = ?", "error client metadata").First(&log).Error)
	require.Equal(t, LogTypeError, log.Type)
	require.Equal(t, "198.51.100.23", log.Ip)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	require.Equal(t, "codex-cli/0.50.0", other["user_agent"])
}

func TestRecordConsumeLogFallsBackToRemoteIPWithoutEngine(t *testing.T) {
	setupModelTestDB(t)
	enableConsumeLogForTest(t)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.RemoteAddr = "203.0.113.30:2000"
	req.Header.Set("User-Agent", "engine-less-client/1.0")
	ctx := &gin.Context{Request: req}

	RecordConsumeLog(ctx, 4, RecordConsumeLogParams{Content: "engine-less ua", Quota: 1})

	var log Log
	require.NoError(t, LOG_DB.Where("content = ?", "engine-less ua").First(&log).Error)
	require.Equal(t, "203.0.113.30", log.Ip)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	require.Equal(t, "engine-less-client/1.0", other["user_agent"])
}

func TestRecordConsumeLogTruncatesUserAgentAndSkipsEmpty(t *testing.T) {
	setupModelTestDB(t)
	enableConsumeLogForTest(t)

	longUA := strings.Repeat("a", 600)
	ctx := newLogRequestContext(t, "203.0.113.11:1000", longUA)
	RecordConsumeLog(ctx, 4, RecordConsumeLogParams{Content: "long ua", Quota: 1})

	var longLog Log
	require.NoError(t, LOG_DB.Where("content = ?", "long ua").First(&longLog).Error)
	longOther, err := common.StrToMap(longLog.Other)
	require.NoError(t, err)
	require.Equal(t, 512, len(longOther["user_agent"].(string)))

	emptyCtx := newLogRequestContext(t, "203.0.113.12:1000", "")
	RecordConsumeLog(emptyCtx, 4, RecordConsumeLogParams{Content: "empty ua", Quota: 1})

	var emptyLog Log
	require.NoError(t, LOG_DB.Where("content = ?", "empty ua").First(&emptyLog).Error)
	emptyOther, err := common.StrToMap(emptyLog.Other)
	require.NoError(t, err)
	_, hasUserAgent := emptyOther["user_agent"]
	require.False(t, hasUserAgent)
}
