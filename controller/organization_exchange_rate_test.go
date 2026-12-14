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
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// installExchangeRateTranslation 在 controller 包内不能调用 i18n.Init()（sync.Once 会
// 永久替换 common.TranslateMessage，破坏其它用例对原始 key 的断言），改用局部替身：
// 记录 handler 送到翻译层的键，并按 key 原样返回。
type exchangeRateTranslation struct {
	key string
}

func (translation *exchangeRateTranslation) translate(_ *gin.Context, key string, _ ...map[string]any) string {
	translation.key = key
	return key
}

func installExchangeRateTranslation(t *testing.T) *exchangeRateTranslation {
	t.Helper()
	translation := &exchangeRateTranslation{}
	previous := common.TranslateMessage
	common.TranslateMessage = translation.translate
	t.Cleanup(func() { common.TranslateMessage = previous })
	return translation
}

// performUpdateOrganizationExchangeRateRequest 直调 handler：补齐路由层提供的 :id
// 参数与鉴权中间件写入的操作者身份、访问模式。
func performUpdateOrganizationExchangeRateRequest(t *testing.T, operatorUserId, organizationId int, accessMode, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(organizationId)}}
	c.Set("id", operatorUserId)
	common.SetContextKey(c, constant.ContextKeyOrganizationAccessMode, accessMode)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/organizations/"+strconv.Itoa(organizationId)+"/exchange-rate", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	UpdateOrganizationExchangeRate(c)
	return recorder
}

// TestUpdateOrganizationExchangeRateRequestParsing 覆盖 PUT 请求体的三种形态：
// 字段缺省必须 400（rate 必填）；null 是「跟随站点汇率」而不是「缺省」；
// 0 落在范围校验里；显式数字与生效时间原样交给服务层。
func TestUpdateOrganizationExchangeRateRequestParsing(t *testing.T) {
	setupControllerOrganizationTestDB(t)
	translation := installExchangeRateTranslation(t)
	owner := model.User{Username: "exchange-rate-parsing-owner", AffCode: "exchange-rate-parsing-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&owner).Error)
	organization := model.Organization{Name: "Exchange Rate Parsing Org", Slug: "exchange-rate-parsing-org", Status: model.OrganizationStatusActive, OwnerUserId: owner.Id, CreatedBy: owner.Id}
	require.NoError(t, model.DB.Create(&organization).Error)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: owner.Id, Role: model.OrganizationRoleOwner, Status: model.OrganizationMemberStatusActive}).Error)

	t.Run("missing rate is required", func(t *testing.T) {
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, `{}`)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Equal(t, i18n.MsgOrganizationExchangeRateRequired, translation.key)
		var rows int64
		require.NoError(t, model.DB.Model(&model.OrganizationExchangeRate{}).Where("organization_id = ?", organization.Id).Count(&rows).Error)
		assert.Zero(t, rows, "缺省 rate 不落库")
	})

	t.Run("null follows site rate", func(t *testing.T) {
		effectiveAt := common.GetTimestamp() + 3600
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, fmt.Sprintf(`{"rate":null,"effective_at":%d}`, effectiveAt))

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":true`)
		row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, effectiveAt)
		require.NoError(t, err)
		require.NotNil(t, row)
		assert.Nil(t, row.Rate)
	})

	t.Run("zero rate is rejected", func(t *testing.T) {
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, `{"rate":0}`)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Equal(t, i18n.MsgOrganizationExchangeRateRange, translation.key)
	})

	t.Run("explicit rate and effective time", func(t *testing.T) {
		effectiveAt := common.GetTimestamp() + 7200
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, fmt.Sprintf(`{"rate":8.0,"effective_at":%d}`, effectiveAt))

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, effectiveAt)
		require.NoError(t, err)
		require.NotNil(t, row)
		require.NotNil(t, row.Rate)
		assert.Equal(t, 8.0, *row.Rate)
	})

	t.Run("organization admin cannot backdate", func(t *testing.T) {
		past := common.GetTimestamp() - 60
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, fmt.Sprintf(`{"rate":8.0,"effective_at":%d}`, past))

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Equal(t, i18n.MsgOrganizationExchangeRatePast, translation.key)
	})

	t.Run("invalid effective time", func(t *testing.T) {
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, `{"rate":8.0,"effective_at":0}`)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Equal(t, i18n.MsgOrganizationExchangeRateTime, translation.key)
	})

	t.Run("malformed body is invalid params", func(t *testing.T) {
		recorder := performUpdateOrganizationExchangeRateRequest(t, owner.Id, organization.Id, service.OrganizationAccessModeManagement, `{"rate":`)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"success":false`)
	})
}
