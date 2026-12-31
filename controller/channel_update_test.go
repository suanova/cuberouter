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
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateChannelPersistsClearedModels(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	channel := &model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled,
		Name:   "clear-models-channel",
		Key:    "key",
		Models: "model-a",
		Group:  "root",
	}
	require.NoError(t, channel.Insert())

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 1)
	ctx.Set("role", common.RoleRootUser)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/",
		bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"models":""}`, channel.Id)))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)

	var stored model.Channel
	require.NoError(t, db.First(&stored, "id = ?", channel.Id).Error)
	require.Empty(t, stored.Models)

	var abilities int64
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Count(&abilities).Error)
	require.Zero(t, abilities)
}

func TestUpdateChannelSparseVertexKeys(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	for _, tc := range []struct {
		name, settings, initial, appendKey string
		want                               []string
	}{
		{
			name: "service account array", settings: `{"vertex_key_type":"json"}`,
			initial:   `{"project_id":"existing"}`,
			appendKey: `[{"project_id":"second"},{"project_id":"third"}]`,
			want:      []string{`{"project_id":"existing"}`, `{"project_id":"second"}`, `{"project_id":"third"}`},
		},
		{
			name: "API keys separated by newline", settings: `{"vertex_key_type":"api_key"}`,
			initial: "existing", appendKey: "second\nthird",
			want: []string{"existing", "second", "third"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := &model.Channel{
				Type: constant.ChannelTypeVertexAi, Name: tc.name,
				Status: common.ChannelStatusEnabled, Group: "default", Models: "sample",
				Other: `{"default":"us-central1"}`, OtherSettings: tc.settings, Key: tc.initial,
				ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 1},
			}
			require.NoError(t, ch.Insert())
			raw, err := common.Marshal(gin.H{"id": ch.Id, "key": tc.appendKey, "key_mode": "append"})
			require.NoError(t, err)
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Set("id", 1)
			ctx.Set("role", common.RoleRootUser)
			ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", bytes.NewReader(raw))
			ctx.Request.Header.Set("Content-Type", "application/json")
			UpdateChannel(ctx)
			var response struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
			require.True(t, response.Success, response.Message)
			var stored model.Channel
			require.NoError(t, db.First(&stored, ch.Id).Error)
			assert.Equal(t, tc.want, stored.GetKeys())
			assert.Equal(t, len(tc.want), stored.ChannelInfo.MultiKeySize)
			assert.Equal(t, tc.settings, stored.OtherSettings)
			assert.Equal(t, constant.ChannelTypeVertexAi, stored.Type)
			assert.Equal(t, ch.Other, stored.Other)
		})
	}
}
