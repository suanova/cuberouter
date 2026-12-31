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
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPricingRoutesRequireRoot(t *testing.T) {
	setupOrganizationPolicyRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}))
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("router-test-secret"))))
	SetApiRouter(router)
	admin := createOrganizationPolicyRouterUser(t, "pricing-admin", common.RoleAdminUser)
	root := createOrganizationPolicyRouterUser(t, "pricing-root", common.RoleRootUser)
	for _, tc := range []struct {
		name, method string
		actor        model.User
		status       int
	}{
		{"admin cannot read", http.MethodGet, admin, http.StatusForbidden},
		{"admin cannot write", http.MethodPut, admin, http.StatusForbidden},
		{"root reads version", http.MethodGet, root, http.StatusOK},
		{"root cannot overwrite stale version", http.MethodPut, root, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := ""
			if tc.method == http.MethodPut {
				body = `{"name":"sample","version":"old","values":{"ModelPrice":0}}`
			}
			req := httptest.NewRequest(tc.method, "/api/option/model-pricing?model=sample", strings.NewReader(body))
			req.Header.Set("Authorization", tc.actor.GetAccessToken())
			req.Header.Set("New-Api-User", strconv.Itoa(tc.actor.Id))
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			if tc.status == http.StatusOK {
				var response struct {
					Data model.ModelPricing `json:"data"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.Equal(t, "sample", response.Data.Name)
				assert.NotEmpty(t, response.Data.Version)
			}
		})
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Option{}).Count(&count).Error)
	assert.Zero(t, count)
}
