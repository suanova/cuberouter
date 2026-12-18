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
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestValidateAssetProviderConfigReturnsWarnings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-settings.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })
	require.NoError(t, db.Create(&model.Channel{
		Id: 54, Type: constant.ChannelTypeVolcEngine, Key: "AK|SK",
		Status: common.ChannelStatusEnabled, Name: "ark-asset", Group: "default",
	}).Error)

	run := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/option/asset-provider/validate", strings.NewReader(body))
		ValidateAssetProviderConfig(c)
		return recorder
	}

	valid := run(fmt.Sprintf(
		`{"value":%q}`,
		`{"ark":{"channel_id":54,"project_name":"proj","endpoint":"https://ark.example.com","region":"cn-beijing","qps":8,"groups":["yiguang"]}}`,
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

	invalid := run(`{"value":"{"}`)
	require.Equal(t, http.StatusOK, invalid.Code)
	require.NoError(t, common.Unmarshal(invalid.Body.Bytes(), &parsed))
	assert.True(t, parsed.Success)
	require.Len(t, parsed.Data.Warnings, 1)
	assert.Contains(t, parsed.Data.Warnings[0], "not valid JSON")

	badBody := run(`{`)
	assert.Equal(t, http.StatusBadRequest, badBody.Code)
}
