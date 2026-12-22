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

func TestErrorMetricsRouteRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)

	routes := make(map[string]struct{}, len(engine.Routes()))
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = struct{}{}
	}
	for _, prefix := range []string{"/api", "/api/v1", "/api/v2"} {
		assert.Containsf(t, routes, http.MethodGet+" "+prefix+"/error-metrics",
			"error-metrics 路由缺失: GET %s/error-metrics", prefix)
	}
}

func TestErrorMetricsRequiresAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previousDB := model.DB
	previousDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousSQLitePath := common.SQLitePath
	previousMasterNode := common.IsMasterNode
	previousRedisEnabled := common.RedisEnabled
	common.SQLitePath = t.TempDir() + "/router-error-metrics.db"
	common.IsMasterNode = false
	common.RedisEnabled = false
	t.Setenv("SQL_DSN", "")
	require.NoError(t, model.InitDB())
	database := model.DB
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.ErrorMetric{}, &model.ErrorMetricAttempts{}))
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

	adminPAT := "err-admin-pat-01"
	userPAT := "err-user-pat-0001"
	require.NoError(t, database.Create(&model.User{
		Username:    "err-admin",
		Role:        common.RoleAdminUser,
		Status:      common.UserStatusEnabled,
		AffCode:     "erradmin01",
		AccessToken: &adminPAT,
	}).Error)
	require.NoError(t, database.Create(&model.User{
		Username:    "err-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		AffCode:     "erruser0001",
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
			request := httptest.NewRequest(http.MethodGet, "/api/error-metrics?hours=1&node=router-error-metrics-empty-node", nil)
			if tc.authHeader != "" {
				request.Header.Set("Authorization", tc.authHeader)
			}
			engine.ServeHTTP(recorder, request)
			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			if tc.wantStatus == http.StatusOK {
				var payload map[string]any
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
				success, ok := payload["success"].(bool)
				require.True(t, ok)
				assert.True(t, success)
				data, ok := payload["data"].(map[string]any)
				require.True(t, ok)
				series, ok := data["series"].([]any)
				require.True(t, ok)
				assert.Empty(t, series)
			}
		})
	}
}
