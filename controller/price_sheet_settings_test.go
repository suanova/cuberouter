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

package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/price_sheet_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetPriceSheetSetting(t *testing.T) {
	t.Helper()
	setting := price_sheet_setting.Get()
	originalPublic, originalPrivate := setting.AstraflowPublicApiKey, setting.AstraflowPrivateApiKey
	t.Cleanup(func() {
		setting.AstraflowPublicApiKey = originalPublic
		setting.AstraflowPrivateApiKey = originalPrivate
	})
	setting.AstraflowPublicApiKey = ""
	setting.AstraflowPrivateApiKey = ""
}

func callPriceSheetHandler(t *testing.T, handler gin.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	handler(context)
	return recorder
}

func TestGetPriceSheetSettingsNeverReturnsPrivateKey(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	price_sheet_setting.Get().AstraflowPublicApiKey = "pub-A"
	price_sheet_setting.Get().AstraflowPrivateApiKey = "priv-secret-A"

	recorder := callPriceSheetHandler(t, GetPriceSheetSettings, http.MethodGet, "/api/price_sheet/settings", "")

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "priv-secret-A")

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Public     string `json:"astraflow_public_api_key"`
			PrivateSet bool   `json:"astraflow_private_api_key_set"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.Equal(t, "pub-A", payload.Data.Public)
	assert.True(t, payload.Data.PrivateSet)
}

func TestUpdatePriceSheetSettingsKeepsEmptyPrivateKey(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	setting := price_sheet_setting.Get()
	setting.AstraflowPublicApiKey = "pub-old"
	setting.AstraflowPrivateApiKey = "priv-A"

	recorder := callPriceSheetHandler(t, UpdatePriceSheetSettings, http.MethodPut, "/api/price_sheet/settings",
		`{"astraflow_public_api_key":"pub-new","astraflow_private_api_key":""}`)

	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success, recorder.Body.String())
	assert.Equal(t, "pub-new", setting.AstraflowPublicApiKey)
	assert.Equal(t, "priv-A", setting.AstraflowPrivateApiKey)
}

func TestGetOptionsFiltersPriceSheetKeys(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)

	require.NoError(t, model.UpdateOption("price_sheet_setting.astraflow_public_api_key", "pub-option-value"))
	require.NoError(t, model.UpdateOption("price_sheet_setting.astraflow_private_api_key", "priv-option-value"))

	recorder := callPriceSheetHandler(t, GetOptions, http.MethodGet, "/api/option/", "")

	body := recorder.Body.String()
	assert.NotContains(t, body, "price_sheet_setting.astraflow_public_api_key")
	assert.NotContains(t, body, "price_sheet_setting.astraflow_private_api_key")
	assert.NotContains(t, body, "priv-option-value")
}

func TestTriggerSyncRequiresConfiguredCredentials(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)

	recorder := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")

	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.NotEmpty(t, payload.Message)
}

func TestTriggerSyncEnqueuesAndDedups(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	setting := price_sheet_setting.Get()
	setting.AstraflowPublicApiKey = "pub"
	setting.AstraflowPrivateApiKey = "priv"

	type triggerPayload struct {
		Success bool `json:"success"`
		Data    struct {
			TaskID  string `json:"task_id"`
			Created bool   `json:"created"`
		} `json:"data"`
	}

	first := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")
	var firstPayload triggerPayload
	require.NoError(t, common.Unmarshal(first.Body.Bytes(), &firstPayload))
	require.True(t, firstPayload.Success, first.Body.String())
	assert.NotEmpty(t, firstPayload.Data.TaskID)
	assert.True(t, firstPayload.Data.Created)

	second := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")
	var secondPayload triggerPayload
	require.NoError(t, common.Unmarshal(second.Body.Bytes(), &secondPayload))
	require.True(t, secondPayload.Success, second.Body.String())
	assert.Equal(t, firstPayload.Data.TaskID, secondPayload.Data.TaskID)
	assert.False(t, secondPayload.Data.Created)
}

func TestPriceSheetSyncHandlerSettings(t *testing.T) {
	resetPriceSheetSetting(t)
	handler := priceSheetSyncHandler{}

	assert.Equal(t, model.SystemTaskTypePriceSheetSync, handler.Type())
	assert.False(t, handler.Enabled())
	assert.Equal(t, 24*time.Hour, handler.Interval())
	assert.Nil(t, handler.NewPayload())

	setting := price_sheet_setting.Get()
	setting.AstraflowPublicApiKey = "pub"
	setting.AstraflowPrivateApiKey = "priv"
	assert.True(t, handler.Enabled())
}
