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
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupOrganizationAssetLibraryRouterTest(t *testing.T) *gin.Engine {
	t.Helper()
	setupOrganizationPolicyRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.OrganizationAssetLibrary{}, &model.Asset{}, &model.AssetGroup{}, &model.Option{}))
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("router-test-secret"))))
	SetApiRouter(router)
	return router
}

func organizationAssetLibraryRouterRequest(router *gin.Engine, method, path string, user model.User, organizationId int, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", user.GetAccessToken())
	req.Header.Set("New-Api-User", strconv.Itoa(user.Id))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if organizationId > 0 {
		req.Header.Set("X-Account-Context-Type", "organization")
		req.Header.Set("X-Account-Context-Id", strconv.Itoa(organizationId))
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestOrganizationAssetLibraryRouter(t *testing.T) {
	router := setupOrganizationAssetLibraryRouterTest(t)
	platformAdmin := createOrganizationPolicyRouterUser(t, "router-asset-lib-platform-admin", common.RoleAdminUser)
	owner := createOrganizationPolicyRouterUser(t, "router-asset-lib-owner", common.RoleCommonUser)
	admin := createOrganizationPolicyRouterUser(t, "router-asset-lib-admin", common.RoleCommonUser)
	member := createOrganizationPolicyRouterUser(t, "router-asset-lib-member", common.RoleCommonUser)
	organization, err := service.CreateOrganization(owner.Id, service.CreateOrganizationRequest{Name: "Router Asset Library Org"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: admin.Id, Role: model.OrganizationRoleAdmin, Status: model.OrganizationMemberStatusActive}).Error)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: member.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)

	orgBase := "/api/organizations/" + strconv.Itoa(organization.Id)
	adminBase := "/api/admin/organizations/" + strconv.Itoa(organization.Id)
	rawAccessKey := "AKLTrouteraccesskey1234"
	rawSecretKey := "routersecretkeyvalue5678"
	accessKeyMask := service.MaskAssetCredential(rawAccessKey)
	secretKeyMask := service.MaskAssetCredential(rawSecretKey)
	libraryBody := `{"library_id":"router-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `","project_name":"router-project","qps":6}`

	// 成员面 owner 创建
	recorder := organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", owner, organization.Id, libraryBody)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body := recorder.Body.String()
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, `"library_id":"router-ark"`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.Contains(t, body, `"secret_key_masked":"`+secretKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	// 重复库 ID 返回 409 Conflict
	duplicateRecorder := organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", owner, organization.Id, libraryBody)
	require.Equal(t, http.StatusConflict, duplicateRecorder.Code, duplicateRecorder.Body.String())
	assert.Contains(t, duplicateRecorder.Body.String(), `"success":false`)
	assert.Contains(t, duplicateRecorder.Body.String(), "already exists")

	// 成员面列表
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, orgBase+"/asset-libraries", owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, `"items"`)
	assert.Contains(t, body, `"library_id":"router-ark"`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	// 成员面 admin 创建、列表、修改、删除
	adminBody := `{"library_id":"admin-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `"}`
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", admin, organization.Id, adminBody)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_id":"admin-ark"`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, orgBase+"/asset-libraries", admin, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_id":"admin-ark"`)
	assert.Contains(t, recorder.Body.String(), `"library_id":"router-ark"`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, orgBase+"/asset-libraries/admin-ark", admin, organization.Id, `{"project_name":"updated-project","qps":4}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"project_name":"updated-project"`)
	assert.Contains(t, body, `"qps":4`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodDelete, orgBase+"/asset-libraries/admin-ark", admin, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	// owner 修改 router-ark（留空凭据保持原值）
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, orgBase+"/asset-libraries/router-ark", owner, organization.Id, `{"project_name":"router-updated"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"project_name":"router-updated"`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	// 普通成员 GET/POST/PUT/DELETE 均 403
	memberCases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "list", method: http.MethodGet, path: orgBase + "/asset-libraries"},
		{name: "create", method: http.MethodPost, path: orgBase + "/asset-libraries", body: `{"library_id":"member-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `"}`},
		{name: "update", method: http.MethodPut, path: orgBase + "/asset-libraries/router-ark", body: `{"project_name":"denied"}`},
		{name: "delete", method: http.MethodDelete, path: orgBase + "/asset-libraries/router-ark"},
	}
	for _, tc := range memberCases {
		t.Run("member "+tc.name, func(t *testing.T) {
			recorder := organizationAssetLibraryRouterRequest(router, tc.method, tc.path, member, organization.Id, tc.body)
			require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), `"success":false`)
		})
	}

	// 校验失败 400、不存在 404
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", owner, organization.Id, `{"library_id":"ark","access_key":"ak","secret_key":"sk"}`)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, orgBase+"/asset-libraries/router-ark", owner, organization.Id, `{"access_key":"only-access-key"}`)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, orgBase+"/asset-libraries/missing-ark", owner, organization.Id, `{"project_name":"missing"}`)
	require.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodDelete, orgBase+"/asset-libraries/missing-ark", owner, organization.Id, "")
	require.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	// 删除占用 409，force=true 允许
	require.NoError(t, model.DB.Create(&model.Asset{
		UserId:          owner.Id,
		Provider:        model.OrganizationAssetLibraryProviderArk,
		LibraryId:       "router-ark",
		ProviderAssetId: "router-asset-1",
		Name:            "router-asset",
		Status:          "active",
	}).Error)
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodDelete, orgBase+"/asset-libraries/router-ark", owner, organization.Id, "")
	require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodDelete, orgBase+"/asset-libraries/router-ark?force=true", owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	var retainedAsset model.Asset
	require.NoError(t, model.DB.Where("library_id = ?", "router-ark").First(&retainedAsset).Error)
	assert.Zero(t, retainedAsset.DeletedAt)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, orgBase+"/asset-libraries", owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), `"library_id":"router-ark"`)

	// 管理面：平台管理员 GET/POST/PUT/DELETE 成功
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, adminBase+"/asset-libraries", platformAdmin, 0, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Contains(t, recorder.Body.String(), `"items":[]`)

	platformBody := `{"library_id":"platform-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `"}`
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPost, adminBase+"/asset-libraries", platformAdmin, 0, platformBody)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, `"library_id":"platform-ark"`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, adminBase+"/asset-libraries", platformAdmin, 0, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"library_id":"platform-ark"`)
	assert.Contains(t, body, `"secret_key_masked":"`+secretKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, adminBase+"/asset-libraries/platform-ark", platformAdmin, 0, `{"project_name":"platform-updated"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body = recorder.Body.String()
	assert.Contains(t, body, `"project_name":"platform-updated"`)
	assert.Contains(t, body, `"access_key_masked":"`+accessKeyMask+`"`)
	assert.NotContains(t, body, rawAccessKey)
	assert.NotContains(t, body, rawSecretKey)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodDelete, adminBase+"/asset-libraries/platform-ark", platformAdmin, 0, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	// 管理面：普通用户 GET/POST/PUT/DELETE 均 403
	ordinaryCases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "list", method: http.MethodGet, path: adminBase + "/asset-libraries"},
		{name: "create", method: http.MethodPost, path: adminBase + "/asset-libraries", body: platformBody},
		{name: "update", method: http.MethodPut, path: adminBase + "/asset-libraries/platform-ark", body: `{"project_name":"denied"}`},
		{name: "delete", method: http.MethodDelete, path: adminBase + "/asset-libraries/platform-ark"},
	}
	for _, tc := range ordinaryCases {
		t.Run("ordinary user admin "+tc.name, func(t *testing.T) {
			recorder := organizationAssetLibraryRouterRequest(router, tc.method, tc.path, member, 0, tc.body)
			require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), `"success":false`)
		})
	}
}

func TestOrganizationMemberAssetLibrariesRouter(t *testing.T) {
	router := setupOrganizationAssetLibraryRouterTest(t)
	platformAdmin := createOrganizationPolicyRouterUser(t, "router-member-asset-platform-admin", common.RoleAdminUser)
	owner := createOrganizationPolicyRouterUser(t, "router-member-asset-owner", common.RoleCommonUser)
	admin := createOrganizationPolicyRouterUser(t, "router-member-asset-admin", common.RoleCommonUser)
	member := createOrganizationPolicyRouterUser(t, "router-member-asset-member", common.RoleCommonUser)
	organization, err := service.CreateOrganization(owner.Id, service.CreateOrganizationRequest{Name: "Router Member Asset Libraries Org"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: admin.Id, Role: model.OrganizationRoleAdmin, Status: model.OrganizationMemberStatusActive}).Error)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: member.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)

	orgBase := "/api/organizations/" + strconv.Itoa(organization.Id)
	adminBase := "/api/admin/organizations/" + strconv.Itoa(organization.Id)
	memberPath := orgBase + "/members/" + strconv.Itoa(member.Id) + "/asset-libraries"
	ownerPath := orgBase + "/members/" + strconv.Itoa(owner.Id) + "/asset-libraries"
	rawAccessKey := "AKLTmemberassetkey1234"
	rawSecretKey := "membersecretkeyvalue5678"
	for _, body := range []string{
		`{"library_id":"zeta-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `","project_name":"zeta-project"}`,
		`{"library_id":"alpha-ark","access_key":"` + rawAccessKey + `","secret_key":"` + rawSecretKey + `","project_name":"alpha-project"}`,
	} {
		recorder := organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", owner, organization.Id, body)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	}

	// 成员分配只在成员面：管理面没有对应路由。
	routes := registeredRouteSet(router)
	require.Contains(t, routes, "GET /api/organizations/:id/members/:userId/asset-libraries")
	require.Contains(t, routes, "PUT /api/organizations/:id/members/:userId/asset-libraries")
	require.NotContains(t, routes, "GET /api/admin/organizations/:id/members/:userId/asset-libraries")
	require.NotContains(t, routes, "PUT /api/admin/organizations/:id/members/:userId/asset-libraries")

	// owner 读取未分配成员：library_ids 为空数组，available 按 library_id 排序。
	recorder := organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	body := recorder.Body.String()
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, `"library_ids":[]`)
	assert.Contains(t, body, `"available":[{"library_id":"alpha-ark","project_name":"alpha-project"},{"library_id":"zeta-ark","project_name":"zeta-project"}]`)

	// owner / admin 全量替换分配。
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, owner, organization.Id, `{"library_ids":["zeta-ark"]}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_ids":["zeta-ark"]`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, admin, organization.Id, `{"library_ids":["zeta-ark","alpha-ark"]}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, admin, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_ids":["alpha-ark","zeta-ark"]`)

	// 缺少或 null 的 library_ids 不视为清空，返回 400 且分配保持不变。
	for _, requestBody := range []string{`{}`, `{"library_ids":null}`} {
		recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, owner, organization.Id, requestBody)
		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"library_ids is required"`)
		recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, owner, organization.Id, "")
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"library_ids":["alpha-ark","zeta-ark"]`)
	}

	// 成员分配不受 owner/平级限制：admin 可以给 owner 分配，owner 也可以分配给自己。
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, ownerPath, admin, organization.Id, `{"library_ids":["alpha-ark"]}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var ownerStored model.OrganizationMember
	require.NoError(t, model.DB.Where("organization_id = ? AND user_id = ?", organization.Id, owner.Id).First(&ownerStored).Error)
	assert.Equal(t, `["alpha-ark"]`, ownerStored.AssetLibraries)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, ownerPath, owner, organization.Id, `{"library_ids":["alpha-ark","zeta-ark"]}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NoError(t, model.DB.Where("organization_id = ? AND user_id = ?", organization.Id, owner.Id).First(&ownerStored).Error)
	assert.Equal(t, `["alpha-ark","zeta-ark"]`, ownerStored.AssetLibraries)

	// 空数组取消全部权限。
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, owner, organization.Id, `{"library_ids":[]}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_ids":[]`)

	// 未知库 400，分配保持不变。
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, owner, organization.Id, `{"library_ids":["missing-ark"]}`)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), `"unknown asset library: missing-ark"`)
	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, memberPath, owner, organization.Id, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"library_ids":[]`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPut, memberPath, owner, organization.Id, `not-json`)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	// 普通成员 403。
	for _, tc := range []struct {
		name   string
		method string
		body   string
	}{
		{name: "get", method: http.MethodGet},
		{name: "put", method: http.MethodPut, body: `{"library_ids":["alpha-ark"]}`},
	} {
		t.Run("member "+tc.name, func(t *testing.T) {
			recorder := organizationAssetLibraryRouterRequest(router, tc.method, memberPath, member, organization.Id, tc.body)
			require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), `"success":false`)
		})
	}

	// 平台管理员：成员面拒绝（非本组织成员），管理面无成员分配路由。
	for _, tc := range []struct {
		name   string
		method string
		body   string
	}{
		{name: "get", method: http.MethodGet},
		{name: "put", method: http.MethodPut, body: `{"library_ids":["alpha-ark"]}`},
	} {
		t.Run("platform admin member surface "+tc.name, func(t *testing.T) {
			recorder := organizationAssetLibraryRouterRequest(router, tc.method, memberPath, platformAdmin, organization.Id, tc.body)
			require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), `"success":false`)
		})
		t.Run("platform admin admin surface "+tc.name, func(t *testing.T) {
			path := adminBase + "/members/" + strconv.Itoa(member.Id) + "/asset-libraries"
			recorder := organizationAssetLibraryRouterRequest(router, tc.method, path, platformAdmin, 0, tc.body)
			require.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		})
	}
}

func TestOrganizationAssetLibraryAdminReadAllowsDissolvedOrganization(t *testing.T) {
	router := setupOrganizationAssetLibraryRouterTest(t)
	platformAdmin := createOrganizationPolicyRouterUser(t, "router-asset-lib-dissolved-platform-admin", common.RoleAdminUser)
	owner := createOrganizationPolicyRouterUser(t, "router-asset-lib-dissolved-owner", common.RoleCommonUser)
	organization, err := service.CreateOrganization(owner.Id, service.CreateOrganizationRequest{Name: "Router Dissolved Asset Library Org"})
	require.NoError(t, err)
	orgBase := "/api/organizations/" + strconv.Itoa(organization.Id)
	adminBase := "/api/admin/organizations/" + strconv.Itoa(organization.Id)

	recorder := organizationAssetLibraryRouterRequest(router, http.MethodPost, orgBase+"/asset-libraries", owner, organization.Id,
		`{"library_id":"dissolved-ark","access_key":"AKLTdissolvedaccesskey1234","secret_key":"dissolvedsecretkey5678"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).
		Update("status", model.OrganizationStatusDissolved).Error)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, adminBase+"/asset-libraries", platformAdmin, 0, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Contains(t, recorder.Body.String(), `"library_id":"dissolved-ark"`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodPost, adminBase+"/asset-libraries", platformAdmin, 0,
		`{"library_id":"dissolved-write","access_key":"AKLTdissolvedaccesskey1234","secret_key":"dissolvedsecretkey5678"}`)
	require.Equal(t, http.StatusGone, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), `"code":"organization_dissolved"`)

	recorder = organizationAssetLibraryRouterRequest(router, http.MethodGet, orgBase+"/asset-libraries", owner, organization.Id, "")
	require.Equal(t, http.StatusGone, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"success":false`)
}
