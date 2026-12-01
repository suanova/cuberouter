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
	"context"
	"errors"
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
	originalKey := setting.AstraflowApiKey
	t.Cleanup(func() {
		setting.AstraflowApiKey = originalKey
	})
	setting.AstraflowApiKey = ""
}

// stubPriceSheetKeyValidation replaces the upstream check for handler tests.
func stubPriceSheetKeyValidation(t *testing.T, validate func(ctx context.Context, apiKey string) error) {
	t.Helper()
	original := validatePriceSheetKey
	t.Cleanup(func() {
		validatePriceSheetKey = original
	})
	validatePriceSheetKey = validate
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

func TestGetPriceSheetSettingsNeverReturnsApiKey(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	price_sheet_setting.Get().AstraflowApiKey = "sk-secret-astraflow-key"

	recorder := callPriceSheetHandler(t, GetPriceSheetSettings, http.MethodGet, "/api/price_sheet/settings", "")

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "sk-secret-astraflow-key")

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			ApiKeySet bool `json:"astraflow_api_key_set"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.True(t, payload.Data.ApiKeySet)
}

func TestUpdatePriceSheetSettingsKeepsKeyOnEmptyInput(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	setting := price_sheet_setting.Get()
	setting.AstraflowApiKey = "sk-existing"

	validations := 0
	stubPriceSheetKeyValidation(t, func(context.Context, string) error {
		validations++
		return nil
	})

	recorder := callPriceSheetHandler(t, UpdatePriceSheetSettings, http.MethodPut,
		"/api/price_sheet/settings", `{"astraflow_api_key":""}`)

	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success, recorder.Body.String())
	assert.Equal(t, "sk-existing", setting.AstraflowApiKey)
	assert.Zero(t, validations, "empty key must not hit the upstream validator")
}

func TestUpdatePriceSheetSettingsValidatesAndStores(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	setting := price_sheet_setting.Get()

	var validated string
	stubPriceSheetKeyValidation(t, func(_ context.Context, apiKey string) error {
		validated = apiKey
		return nil
	})

	recorder := callPriceSheetHandler(t, UpdatePriceSheetSettings, http.MethodPut,
		"/api/price_sheet/settings", `{"astraflow_api_key":"sk-new-key"}`)

	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success, recorder.Body.String())
	assert.Equal(t, "sk-new-key", validated)
	assert.Equal(t, "sk-new-key", setting.AstraflowApiKey)
}

func TestUpdatePriceSheetSettingsRejectsInvalidKey(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)
	setting := price_sheet_setting.Get()
	setting.AstraflowApiKey = "sk-existing"

	stubPriceSheetKeyValidation(t, func(context.Context, string) error {
		return errors.New("Validate Certification failed")
	})

	recorder := callPriceSheetHandler(t, UpdatePriceSheetSettings, http.MethodPut,
		"/api/price_sheet/settings", `{"astraflow_api_key":"sk-bad-key"}`)

	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.NotEmpty(t, payload.Message)
	assert.Equal(t, "sk-existing", setting.AstraflowApiKey)
}

func TestGetOptionsFiltersPriceSheetKey(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	resetPriceSheetSetting(t)

	require.NoError(t, model.UpdateOption("price_sheet_setting.astraflow_api_key", "sk-option-value"))

	recorder := callPriceSheetHandler(t, GetOptions, http.MethodGet, "/api/option/", "")

	body := recorder.Body.String()
	assert.NotContains(t, body, "price_sheet_setting.astraflow_api_key")
	assert.NotContains(t, body, "sk-option-value")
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
	price_sheet_setting.Get().AstraflowApiKey = "sk-configured"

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

	price_sheet_setting.Get().AstraflowApiKey = "sk-configured"
	assert.True(t, handler.Enabled())
}
