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
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupTokenLogTestDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldRedisEnabled := common.RedisEnabled
	oldSQLitePath := common.SQLitePath
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldIsMaster := common.IsMasterNode
	oldDSN, hadDSN := os.LookupEnv("SQL_DSN")
	t.Cleanup(func() {
		if model.DB != nil {
			if sqlDB, err := model.DB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.RedisEnabled = oldRedisEnabled
		common.SQLitePath = oldSQLitePath
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.IsMasterNode = oldIsMaster
		if hadDSN {
			_ = os.Setenv("SQL_DSN", oldDSN)
		} else {
			_ = os.Unsetenv("SQL_DSN")
		}
	})

	common.RedisEnabled = false
	common.IsMasterNode = false
	common.SQLitePath = fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))
	require.NoError(t, model.InitDB())
	model.LOG_DB = model.DB
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Token{}, &model.Log{}))
}

func TestGetLogByKeyStripsOrganizationErrorText(t *testing.T) {
	setupTokenLogTestDB(t)
	owner := model.User{
		Username:    "token-log-owner",
		Password:    "password",
		DisplayName: "Owner",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       1000,
		Group:       "default",
		AffCode:     "token-log-owner",
	}
	require.NoError(t, model.DB.Create(&owner).Error)

	// Public organization key: any organization member holding it can call
	// /api/log/token, so the organization redaction must apply here too.
	orgToken := model.Token{
		UserId:            owner.Id,
		Key:               "orgpublictokenlogkey00000000000000000000001",
		Name:              "org-public-log-key",
		Status:            common.TokenStatusEnabled,
		ExpiredTime:       -1,
		UnlimitedQuota:    true,
		ScopeType:         model.TokenScopeOrganization,
		ScopeId:           9,
		OrganizationId:    9,
		CreatorUserId:     owner.Id,
		ResponsibleUserId: owner.Id,
		Visibility:        model.TokenVisibilityPublic,
	}
	require.NoError(t, model.DB.Create(&orgToken).Error)
	personalToken := model.Token{
		UserId:         owner.Id,
		Key:            "personalprivatetokenkey000000000000000000001",
		Name:           "personal-log-key",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
		ScopeType:      model.TokenScopePersonal,
		Visibility:     model.TokenVisibilityPrivate,
	}
	require.NoError(t, model.DB.Create(&personalToken).Error)

	errorOther := common.MapToJsonStr(map[string]interface{}{
		"error_detail": map[string]interface{}{
			"type":    "invalid_request_error",
			"code":    "bad_request",
			"param":   "temperature",
			"message": "secret upstream message",
		},
		"upstream_error": map[string]interface{}{
			"status_code":  400,
			"body_preview": `{"error":"secret upstream body"}`,
			"endpoint":     "https://internal-upstream.example",
			"headers":      map[string]interface{}{"Retry-After": "5"},
		},
		"admin_info": map[string]interface{}{"use_channel": []interface{}{"1"}},
	})

	createErrorLog := func(token model.Token, scopeType string, organizationId int) {
		log := model.Log{
			UserId:             owner.Id,
			CreatedAt:          time.Now().Unix(),
			Type:               model.LogTypeError,
			Content:            "status_code=400, secret upstream message",
			TokenId:            token.Id,
			TokenName:          token.Name,
			ModelName:          "gpt-4o",
			RequestId:          "req-token-log-" + token.Name,
			Other:              errorOther,
			ScopeType:          scopeType,
			BillingAccountType: scopeType,
			OrganizationId:     organizationId,
			ActorUserId:        owner.Id,
			CreatorUserId:      owner.Id,
			ResponsibleUserId:  owner.Id,
		}
		if scopeType == model.AccountContextTypeOrganization {
			log.ScopeId = organizationId
			log.BillingAccountId = organizationId
		} else {
			log.ScopeId = owner.Id
			log.BillingAccountId = owner.Id
		}
		require.NoError(t, model.LOG_DB.Create(&log).Error)
	}
	createErrorLog(orgToken, model.AccountContextTypeOrganization, 9)
	createErrorLog(personalToken, model.AccountContextTypePersonal, 0)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/log/token", middleware.TokenAuthReadOnly(), GetLogByKey)

	fetch := func(key string) []map[string]interface{} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/log/token", nil)
		request.Header.Set("Authorization", "Bearer sk-"+key)
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code)
		var response struct {
			Success bool                     `json:"success"`
			Data    []map[string]interface{} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success)
		return response.Data
	}

	orgLogs := fetch(orgToken.Key)
	require.Len(t, orgLogs, 1)
	require.Empty(t, orgLogs[0]["content"])
	orgOther, err := common.StrToMap(orgLogs[0]["other"].(string))
	require.NoError(t, err)
	orgDetail, ok := orgOther["error_detail"].(map[string]interface{})
	require.True(t, ok)
	require.NotContains(t, orgDetail, "message")
	require.Equal(t, "temperature", orgDetail["param"])
	orgUpstream, ok := orgOther["upstream_error"].(map[string]interface{})
	require.True(t, ok)
	require.NotContains(t, orgUpstream, "body_preview")
	require.NotContains(t, orgUpstream, "endpoint")
	require.NotContains(t, orgUpstream, "headers")
	require.NotContains(t, orgOther, "admin_info")

	personalLogs := fetch(personalToken.Key)
	require.Len(t, personalLogs, 1)
	require.NotEmpty(t, personalLogs[0]["content"])
	personalOther, err := common.StrToMap(personalLogs[0]["other"].(string))
	require.NoError(t, err)
	personalDetail, ok := personalOther["error_detail"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "secret upstream message", personalDetail["message"])
	personalUpstream, ok := personalOther["upstream_error"].(map[string]interface{})
	require.True(t, ok)
	require.Contains(t, personalUpstream, "body_preview")
}
