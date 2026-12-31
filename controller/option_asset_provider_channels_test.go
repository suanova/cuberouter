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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateOptionSavesAssetProviderChannels(t *testing.T) {
	db := setupAssetSettingsTest(t)
	previousLogDB := model.LOG_DB
	previousRedisEnabled := common.RedisEnabled
	model.LOG_DB = db
	common.RedisEnabled = false
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	t.Cleanup(func() {
		model.LOG_DB = previousLogDB
		common.RedisEnabled = previousRedisEnabled
	})

	raw := `{"yiguang":{"channel_id":54,"project_name":"platform"}}`
	body := strings.NewReader(`{"key":"AssetProviderChannels","value":` + mustJSONString(t, raw) + `}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/option/", body)

	UpdateOption(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)

	var stored model.Option
	require.NoError(t, db.Where("`key` = ?", setting.AssetProviderChannelsKey).First(&stored).Error)
	assert.Equal(t, raw, stored.Value)
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, raw, common.OptionMap[setting.AssetProviderChannelsKey])
	common.OptionMapRWMutex.RUnlock()
}

func mustJSONString(t *testing.T, value string) string {
	t.Helper()
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

func TestUpdateOptionRejectsAssetProviderChannelsCollidingWithOrganizationLibrary(t *testing.T) {
	db := setupAssetSettingsTest(t)
	previousLogDB := model.LOG_DB
	previousRedisEnabled := common.RedisEnabled
	model.LOG_DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.LOG_DB = previousLogDB
		common.RedisEnabled = previousRedisEnabled
	})
	seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/option/",
		strings.NewReader(`{"key":"AssetProviderChannels","value":"{\"wumi-ark\":{\"channel_id\":54}}"}`),
	)

	UpdateOption(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Contains(t, response.Message, "organization asset library")
	assert.Contains(t, response.Message, "wumi-ark")

	var stored int64
	require.NoError(t, db.Model(&model.Option{}).Where("`key` = ?", setting.AssetProviderChannelsKey).Count(&stored).Error)
	assert.Zero(t, stored)
	common.OptionMapRWMutex.RLock()
	_, updated := common.OptionMap[setting.AssetProviderChannelsKey]
	common.OptionMapRWMutex.RUnlock()
	assert.False(t, updated)
}
