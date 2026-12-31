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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAssetSettingsTest(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-settings.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Option{}, &model.OrganizationAssetLibrary{}))
	previousDB := model.DB
	model.DB = db
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB = previousDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, db.Create(&model.Channel{
		Id: 54, Type: constant.ChannelTypeVolcEngine, Key: "AK|SK",
		Status: common.ChannelStatusEnabled, Name: "ark-asset", Group: "default",
	}).Error)
	return db
}

func seedOrganizationAssetLibrary(t *testing.T, db *gorm.DB, libraryID string, deletedAt int64) {
	t.Helper()
	require.NoError(t, db.Create(&model.OrganizationAssetLibrary{
		OrganizationId: 1,
		LibraryId:      libraryID,
		Provider:       model.OrganizationAssetLibraryProviderArk,
		AccessKey:      "AKLTtestaccesskey1234",
		SecretKey:      "secretkeyvalue5678",
		DeletedAt:      deletedAt,
	}).Error)
}

func TestValidateAssetLibraryConfigReturnsWarnings(t *testing.T) {
	setupAssetSettingsTest(t)

	run := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/asset-library/config/validate", strings.NewReader(body))
		ValidateAssetLibraryConfig(c)
		return recorder
	}

	valid := run(fmt.Sprintf(
		`{"AssetProviderChannels":%q}`,
		`{"yiguang":{"channel_id":54,"project_name":"proj","endpoint":"https://ark.example.com","region":"cn-beijing","qps":8,"groups":["yiguang"]}}`,
	))
	require.Equal(t, http.StatusOK, valid.Code)
	var parsed struct {
		Success bool `json:"success"`
		Data    struct {
			Warnings []string `json:"warnings"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(valid.Body.Bytes(), &parsed))
	assert.True(t, parsed.Success)
	assert.Empty(t, parsed.Data.Warnings)

	invalid := run(`{"AssetProviderChannels":"{"}`)
	require.Equal(t, http.StatusOK, invalid.Code)
	require.NoError(t, common.Unmarshal(invalid.Body.Bytes(), &parsed))
	assert.True(t, parsed.Success)
	require.Len(t, parsed.Data.Warnings, 1)
	assert.Contains(t, parsed.Data.Warnings[0], "AssetProviderChannels is invalid")

	overlong := run(fmt.Sprintf(
		`{"AssetProviderChannels":%q}`,
		fmt.Sprintf("{%q:{\"channel_id\":54}}", strings.Repeat("a", 65)),
	))
	require.Equal(t, http.StatusOK, overlong.Code)
	require.NoError(t, common.Unmarshal(overlong.Body.Bytes(), &parsed))
	assert.True(t, parsed.Success)
	require.Len(t, parsed.Data.Warnings, 1)
	assert.Contains(t, parsed.Data.Warnings[0], "at most 64 characters")

	badBody := run(`{`)
	assert.Equal(t, http.StatusBadRequest, badBody.Code)
}

func TestAssetLibraryConfigGetAndUpdate(t *testing.T) {
	db := setupAssetSettingsTest(t)

	raw := `{"yiguang":{"channel_id":54,"project_name":"sf","groups":["yiguang"]},"supplier_b":{"channel_id":54,"project_name":"other","groups":["supplier_b"]}}`
	updateRecorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(updateRecorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/admin/asset-library/config", strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, raw)))
	UpdateAssetLibraryConfig(c)
	require.Equal(t, http.StatusOK, updateRecorder.Code)
	var updateResponse struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(updateRecorder.Body.Bytes(), &updateResponse))
	assert.True(t, updateResponse.Success)

	var stored model.Option
	require.NoError(t, db.Where("`key` = ?", setting.AssetProviderChannelsKey).First(&stored).Error)
	assert.Equal(t, raw, stored.Value)
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, raw, common.OptionMap[setting.AssetProviderChannelsKey])
	common.OptionMapRWMutex.RUnlock()

	getRecorder := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(getRecorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/asset-library/config", nil)
	GetAssetLibraryConfig(c)
	var getResponse struct {
		Success bool `json:"success"`
		Data    struct {
			AssetProviderChannels string `json:"AssetProviderChannels"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(getRecorder.Body.Bytes(), &getResponse))
	assert.True(t, getResponse.Success)
	assert.Equal(t, raw, getResponse.Data.AssetProviderChannels)

	invalidRecorder := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(invalidRecorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/admin/asset-library/config", strings.NewReader(`{"AssetProviderChannels":"not-json"}`))
	UpdateAssetLibraryConfig(c)
	var invalidResponse struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(invalidRecorder.Body.Bytes(), &invalidResponse))
	assert.False(t, invalidResponse.Success)
}

func TestAssetLibraryConfigUpdateRejectsOverlongLibraryID(t *testing.T) {
	db := setupAssetSettingsTest(t)

	raw := fmt.Sprintf("{%q:{\"channel_id\":54}}", strings.Repeat("a", 65))
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/admin/asset-library/config", strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, raw)))
	UpdateAssetLibraryConfig(c)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Contains(t, response.Message, "at most 64 characters")
	var stored int64
	require.NoError(t, db.Model(&model.Option{}).Count(&stored).Error)
	assert.Zero(t, stored)
}

func TestAssetLibraryConfigUpdateReportsPersistenceFailure(t *testing.T) {
	db := setupAssetSettingsTest(t)
	require.NoError(t, db.Migrator().DropTable(&model.Option{}))

	raw := `{"yiguang":{"channel_id":54,"project_name":"sf"}}`
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/admin/asset-library/config", strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, raw)))
	UpdateAssetLibraryConfig(c)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.NotEmpty(t, response.Message)

	common.OptionMapRWMutex.RLock()
	_, updated := common.OptionMap[setting.AssetProviderChannelsKey]
	common.OptionMapRWMutex.RUnlock()
	assert.False(t, updated)
}

func TestValidateAssetLibraryConfigReportsOrganizationAssetLibraryConflict(t *testing.T) {
	db := setupAssetSettingsTest(t)
	seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

	raw := `{"wumi-ark":{"channel_id":54,"project_name":"org"}}`
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/admin/asset-library/config/validate",
		strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, raw)),
	)
	ValidateAssetLibraryConfig(c)

	var parsed struct {
		Success bool `json:"success"`
		Data    struct {
			Warnings []string `json:"warnings"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &parsed))
	assert.True(t, parsed.Success)
	joined := strings.Join(parsed.Data.Warnings, "\n")
	assert.Contains(t, joined, "organization asset library")
	assert.Contains(t, joined, "wumi-ark")
}

func TestAssetLibraryConfigUpdateRejectsOrganizationAssetLibraryConflict(t *testing.T) {
	db := setupAssetSettingsTest(t)
	seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

	raw := `{"wumi-ark":{"channel_id":54,"project_name":"org"}}`
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/admin/asset-library/config",
		strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, raw)),
	)
	UpdateAssetLibraryConfig(c)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Contains(t, response.Message, "organization asset library")
	assert.Contains(t, response.Message, "wumi-ark")

	var stored int64
	require.NoError(t, db.Model(&model.Option{}).Count(&stored).Error)
	assert.Zero(t, stored)
	common.OptionMapRWMutex.RLock()
	_, updated := common.OptionMap[setting.AssetProviderChannelsKey]
	common.OptionMapRWMutex.RUnlock()
	assert.False(t, updated)

	validRaw := `{"yiguang":{"channel_id":54,"project_name":"platform"}}`
	validRecorder := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(validRecorder)
	c.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/admin/asset-library/config",
		strings.NewReader(fmt.Sprintf(`{"AssetProviderChannels":%q}`, validRaw)),
	)
	UpdateAssetLibraryConfig(c)

	var validResponse struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(validRecorder.Body.Bytes(), &validResponse))
	assert.True(t, validResponse.Success)
	var storedOption model.Option
	require.NoError(t, db.Where("`key` = ?", setting.AssetProviderChannelsKey).First(&storedOption).Error)
	assert.Equal(t, validRaw, storedOption.Value)
}
