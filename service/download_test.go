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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoDownloadRequestWorkerLogMasksAttachmentURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	previousWorkerURL := system_setting.WorkerUrl
	previousHTTPClient := httpClient
	previousWriter := gin.DefaultWriter
	previousSSRF := system_setting.GetFetchSetting().EnableSSRFProtection
	t.Cleanup(func() {
		system_setting.WorkerUrl = previousWorkerURL
		httpClient = previousHTTPClient
		gin.DefaultWriter = previousWriter
		system_setting.GetFetchSetting().EnableSSRFProtection = previousSSRF
	})

	var logs bytes.Buffer
	system_setting.WorkerUrl = server.URL
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	httpClient = server.Client()
	gin.DefaultWriter = &logs

	resp, err := DoDownloadRequest("https://bucket.example.com/file.png?X-Amz-Signature=supersecret&X-Amz-Credential=private-id", "test")

	require.NoError(t, err)
	resp.Body.Close()
	logged := logs.String()
	assert.Contains(t, logged, "downloading file from worker:")
	assert.NotContains(t, logged, "supersecret")
	assert.NotContains(t, logged, "private-id")
	assert.NotContains(t, logged, "bucket.example.com")
	assert.Contains(t, logged, "X-Amz-Signature=***")
	assert.Contains(t, logged, "X-Amz-Credential=***")
}
