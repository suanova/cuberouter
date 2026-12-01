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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPriceSheetRoutesRegistered asserts the price sheet routes mount on all
// three shared API prefixes.
func TestPriceSheetRoutesRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)

	routes := make(map[string]struct{}, len(engine.Routes()))
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = struct{}{}
	}
	for _, prefix := range []string{"/api", "/api/v1", "/api/v2"} {
		for _, route := range []string{
			http.MethodGet + " " + prefix + "/price_sheet/meta",
			http.MethodPost + " " + prefix + "/price_sheet/quote",
			http.MethodPost + " " + prefix + "/price_sheet/export",
			http.MethodPost + " " + prefix + "/price_sheet/discounts",
		} {
			assert.Containsf(t, routes, route, "price sheet 路由缺失: %s", route)
		}
	}
}

// TestPriceSheetRequiresAdmin asserts AdminAuth gates the meta endpoint:
// no credential 401, common user PAT 403, admin PAT 200.
func TestPriceSheetRequiresAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previousDB := model.DB
	previousDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousSQLitePath := common.SQLitePath
	previousMasterNode := common.IsMasterNode
	previousRedisEnabled := common.RedisEnabled
	common.SQLitePath = t.TempDir() + "/router-price-sheet.db"
	common.IsMasterNode = false
	common.RedisEnabled = false
	t.Setenv("SQL_DSN", "")
	require.NoError(t, model.InitDB())
	database := model.DB
	require.NoError(t, database.AutoMigrate(
		&model.User{},
		&model.PriceSheetSnapshot{},
		&model.PriceSheetDiscount{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
	))
	t.Cleanup(func() {
		sqlDB, closeErr := database.DB()
		require.NoError(t, closeErr)
		require.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.SetDatabaseTypes(previousDatabaseType, previousLogDatabaseType)
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousMasterNode
		common.RedisEnabled = previousRedisEnabled
	})

	adminPAT := "pricesheet-admin-pat-01"
	userPAT := "pricesheet-user-pat-0001"
	require.NoError(t, database.Create(&model.User{
		Username:    "pricesheet-admin",
		Role:        common.RoleAdminUser,
		Status:      common.UserStatusEnabled,
		AffCode:     "psadmin001",
		AccessToken: &adminPAT,
	}).Error)
	require.NoError(t, database.Create(&model.User{
		Username:    "pricesheet-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		AffCode:     "psuser0001",
		AccessToken: &userPAT,
	}).Error)

	engine := gin.New()
	SetApiRouter(engine)

	testCases := []struct {
		name       string
		authHeader string
		wantStatus int
	}{
		{name: "missing credential rejected", wantStatus: http.StatusUnauthorized},
		{name: "common user forbidden", authHeader: "Bearer " + userPAT, wantStatus: http.StatusForbidden},
		{name: "admin allowed", authHeader: "Bearer " + adminPAT, wantStatus: http.StatusOK},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/price_sheet/meta", nil)
			if tc.authHeader != "" {
				request.Header.Set("Authorization", tc.authHeader)
			}
			engine.ServeHTTP(recorder, request)
			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			if tc.wantStatus == http.StatusOK {
				var payload map[string]any
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
				success, ok := payload["success"].(bool)
				require.True(t, ok, "success bool missing")
				assert.True(t, success)
			}
		})
	}
}
