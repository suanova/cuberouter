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

package router

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetadataRenameProtection(t *testing.T) {
	setupOrganizationPolicyRouterTestDB(t)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster; model.InvalidatePricingCache() })
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}, &model.Option{}, &model.Vendor{}, &model.Channel{}))
	require.NoError(t, authz.Init(model.DB))
	admin := createOrganizationPolicyRouterUser(t, "metadata-writer", common.RoleAdminUser)
	record := model.Model{ModelName: "rename-protected", Status: 1}
	require.NoError(t, record.Insert())
	require.NoError(t, model.DB.Create(&model.Option{Key: "ModelPrice", Value: `{"rename-protected":0}`}).Error)
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("router-test-secret"))))
	SetApiRouter(router)
	id := strconv.Itoa(record.Id)
	var version string
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, id, "", http.StatusOK},
		{http.MethodPut, "", "", http.StatusConflict},
		{http.MethodPut, "?status_only=true", `{"id":` + id + `,"status":0}`, http.StatusOK},
	} {
		if tc.method == http.MethodPut && tc.path == "" {
			tc.body = `{"id":` + id + `,"model_name":"new","name_locked":false,"version":"` + version + `"}`
		}
		req := httptest.NewRequest(tc.method, "/api/models/"+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", admin.GetAccessToken())
		req.Header.Set("New-Api-User", strconv.Itoa(admin.Id))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		var response struct {
			Success bool   `json:"success"`
			Reason  string `json:"reason"`
			Data    struct {
				NameLocked bool   `json:"name_locked"`
				Version    string `json:"version"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		assert.Equal(t, tc.status == http.StatusOK, response.Success, rec.Body.String())
		if tc.method == http.MethodGet {
			assert.True(t, response.Data.NameLocked)
			require.NotEmpty(t, response.Data.Version)
			version = response.Data.Version
		}
		if tc.status == http.StatusConflict {
			assert.Equal(t, "model_name_in_use", response.Reason)
		}
	}
	var saved model.Model
	require.NoError(t, model.DB.First(&saved, record.Id).Error)
	assert.Equal(t, record.ModelName, saved.ModelName)
	assert.Zero(t, saved.Status)
}

func TestMetadataReadOnlyAdminRoutes(t *testing.T) {
	setupOrganizationPolicyRouterTestDB(t)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster })
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}, &model.Model{}, &model.Vendor{}, &model.PrefillGroup{}))
	require.NoError(t, authz.Init(model.DB))
	admin := createOrganizationPolicyRouterUser(t, "metadata-reader", common.RoleAdminUser)
	require.NoError(t, authz.SetUserPermissions(admin.Id, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionRead: true, authz.ActionWrite: false},
	}))

	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("router-test-secret"))))
	SetApiRouter(router)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/models/resolve?model_name=sample", http.StatusOK},
		{http.MethodPut, "/models/resolve", http.StatusForbidden},
		{http.MethodPost, "/models/", http.StatusForbidden},
		{http.MethodPut, "/models/", http.StatusForbidden},
		{http.MethodPut, "/models/?status_only=true", http.StatusForbidden},
		{http.MethodDelete, "/models/1", http.StatusForbidden},
		{http.MethodPost, "/models/sync_upstream", http.StatusForbidden},
		{http.MethodPost, "/vendors/", http.StatusForbidden},
		{http.MethodPut, "/vendors/", http.StatusForbidden},
		{http.MethodDelete, "/vendors/1", http.StatusForbidden},
		{http.MethodGet, "/prefill_group/?type=model", http.StatusOK},
		{http.MethodPost, "/prefill_group/", http.StatusForbidden},
		{http.MethodPut, "/prefill_group/", http.StatusForbidden},
		{http.MethodDelete, "/prefill_group/1", http.StatusForbidden},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api"+tc.path, strings.NewReader("{}"))
			req.Header.Set("Authorization", admin.GetAccessToken())
			req.Header.Set("New-Api-User", strconv.Itoa(admin.Id))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			var result struct {
				Success bool `json:"success"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
			assert.Equal(t, tc.status == http.StatusOK, result.Success, rec.Body.String())
		})
	}
}
