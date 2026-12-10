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
package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupPlaygroundFallbackTestDB 打开游乐场中间件用例需要的内存 SQLite。
// 复用包内共享的 setupOrganizationMiddlewareTestDB：除了建表，它还负责还原
// model.DB / LOG_DB、数据库类型等进程级全局，不还原就会和本包其他用例互相污染。
func setupPlaygroundFallbackTestDB(t *testing.T) {
	t.Helper()
	setupOrganizationMiddlewareTestDB(t,
		&model.User{},
		&model.Token{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.UserAccountContext{},
	)
}

func createPlaygroundFallbackUser(t *testing.T, username, group string, quota int) model.User {
	t.Helper()
	user := model.User{
		Username:    username,
		DisplayName: username,
		Status:      common.UserStatusEnabled,
		Group:       group,
		Quota:       quota,
		AuthVersion: 1,
		AffCode:     username,
	}
	require.NoError(t, model.DB.Create(&user).Error)
	return user
}

func createPlaygroundFallbackOrg(t *testing.T, name, group string, quota, usedQuota int) *model.Organization {
	t.Helper()
	organization := &model.Organization{
		Name:      name,
		Slug:      strings.ToLower(strings.ReplaceAll(name, " ", "-")),
		Group:     group,
		Status:    model.OrganizationStatusActive,
		Quota:     quota,
		UsedQuota: usedQuota,
	}
	require.NoError(t, model.DB.Create(organization).Error)
	return organization
}

func joinPlaygroundFallbackOrg(t *testing.T, userId, organizationId int) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.OrganizationMember{
		OrganizationId: organizationId,
		UserId:         userId,
		Role:           model.OrganizationRoleMember,
		Status:         model.OrganizationMemberStatusActive,
	}).Error)
}

func setPlaygroundAccountContext(t *testing.T, userId, organizationId int) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.UserAccountContext{
		UserId: userId, ContextType: model.AccountContextTypeOrganization, ContextId: organizationId,
	}).Error)
}

func playbackFallbackContext(method, path string, userId int) *gin.Context {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(`{}`))
	c.Request.Header.Set("Content-Type", "application/json")
	if userId > 0 {
		c.Set("id", userId)
	}
	return c
}

// TestPlaygroundFallbackSwitchesToCurrentOrganizationContext 当前上下文停在组织时
// 写组织作用域——不看余额（钱包再充足也切），也不再写用户设置。
func TestPlaygroundFallbackSwitchesToCurrentOrganizationContext(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-ctx-switch", "pg-ctx-user", 1000000)
	organization := createPlaygroundFallbackOrg(t, "ctx switch org", "pg-ctx-org", 100000, 0)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)
	setPlaygroundAccountContext(t, user.Id, organization.Id)

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	PlaygroundOrganizationFallback()(c)

	require.False(t, c.IsAborted())
	assert.Equal(t, model.AccountContextTypeOrganization, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	assert.Equal(t, organization.Id, common.GetContextKeyInt(c, constant.ContextKeyBillingAccountId))
	assert.Equal(t, organization.Id, common.GetContextKeyInt(c, constant.ContextKeyOrganizationId))
	assert.Equal(t, user.Id, common.GetContextKeyInt(c, constant.ContextKeyActorUserId))
	assert.Equal(t, "pg-ctx-org", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
	assert.Equal(t, "pg-ctx-org", common.GetContextKeyString(c, constant.ContextKeyUserGroup))
	assert.Equal(t, "playground-org-pg-ctx-org", c.GetString("token_name"))
	// 不再写用户设置
	userSetting, err := model.GetUserSetting(user.Id, false)
	require.NoError(t, err)
	assert.Zero(t, userSetting.PlaygroundLastOrganizationId)
}

// TestPlaygroundFallbackKeepsPersonalWithoutOrganizationContext 没有组织上下文时
// 保持个人路径——余额为 0 也不再静默切组织。
func TestPlaygroundFallbackKeepsPersonalWithoutOrganizationContext(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-ctx-personal", "pg-ctx-user", 0)
	organization := createPlaygroundFallbackOrg(t, "ctx personal org", "pg-ctx-org", 100000, 0)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	PlaygroundOrganizationFallback()(c)

	require.False(t, c.IsAborted())
	assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
}

// TestPlaygroundFallbackKeepsOrganizationBillingWhenQuotaExhausted 组织额度耗尽
// 仍走组织账：结算阶段报额度不足，不静默回退个人钱包。
func TestPlaygroundFallbackKeepsOrganizationBillingWhenQuotaExhausted(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-ctx-exhausted", "pg-ctx-user", 1000)
	organization := createPlaygroundFallbackOrg(t, "ctx exhausted org", "pg-ctx-org", 50000, 50000)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)
	setPlaygroundAccountContext(t, user.Id, organization.Id)

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	PlaygroundOrganizationFallback()(c)

	require.False(t, c.IsAborted())
	assert.Equal(t, model.AccountContextTypeOrganization, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	assert.Equal(t, "pg-ctx-org", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
}

// TestPlaygroundFallbackFallsBackToPersonalWhenContextOrganizationUnusable 存的组织
// 上下文不可用（此处是已退出的成员）时，ResolveCurrentAccountContext 回退个人，
// 操练场随之走个人路径。
func TestPlaygroundFallbackFallsBackToPersonalWhenContextOrganizationUnusable(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-ctx-unusable", "pg-ctx-user", 1000)
	organization := createPlaygroundFallbackOrg(t, "ctx unusable org", "pg-ctx-org", 100000, 0)
	setPlaygroundAccountContext(t, user.Id, organization.Id)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{
		OrganizationId: organization.Id, UserId: user.Id,
		Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusExited,
	}).Error)

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	PlaygroundOrganizationFallback()(c)

	require.False(t, c.IsAborted())
	assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
}

func TestPlaygroundOrganizationFallbackSkipConditions(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-fb-skip", "pg-fb-user", 0)
	organization := createPlaygroundFallbackOrg(t, "skip org", "pg-fb-org", 100000, 0)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)
	setPlaygroundAccountContext(t, user.Id, organization.Id)

	t.Run("GET request", func(t *testing.T) {
		c := playbackFallbackContext(http.MethodGet, "/pg/video/generations/t1", user.Id)
		PlaygroundOrganizationFallback()(c)
		assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	})

	t.Run("access token (PAT)", func(t *testing.T) {
		c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
		c.Set("use_access_token", true)
		PlaygroundOrganizationFallback()(c)
		assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	})

	t.Run("organization scope already set", func(t *testing.T) {
		c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
		common.SetContextKey(c, constant.ContextKeyBillingAccountType, model.AccountContextTypeOrganization)
		PlaygroundOrganizationFallback()(c)
		assert.Empty(t, c.GetString("token_name"))
	})
}

// TestPlaygroundOrganizationFallbackFailsOpenOnQueryError 解析链路出错时放行
// （不阻断、不写组织作用域）。组织表被删时 ResolveCurrentAccountContext 会先
// 回退个人并持久化，中间件随之走个人路径——这正是 fail-open 的口径。
func TestPlaygroundOrganizationFallbackFailsOpenOnQueryError(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-fb-failopen", "pg-fb-user", 0)
	organization := createPlaygroundFallbackOrg(t, "failopen org", "pg-fb-org", 100000, 0)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)
	setPlaygroundAccountContext(t, user.Id, organization.Id)
	require.NoError(t, model.DB.Migrator().DropTable(&model.Organization{}))

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	require.NotPanics(t, func() {
		PlaygroundOrganizationFallback()(c)
	})

	require.False(t, c.IsAborted())
	assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
}

// TestPlaygroundFallbackGroupAllowedFilterKeepsPersonalForDisallowedGroups
// 带分组过滤的变体：组织分组不在允许集合里时保持个人——媒体工作室据此避免
// 「组织分组没有 studio 渠道」把个人可用的图片任务打成 503。
func TestPlaygroundFallbackGroupAllowedFilterKeepsPersonalForDisallowedGroups(t *testing.T) {
	setupPlaygroundFallbackTestDB(t)
	user := createPlaygroundFallbackUser(t, "pg-ctx-filter", "pg-ctx-user", 1000000)
	organization := createPlaygroundFallbackOrg(t, "ctx filter org", "org-plain", 100000, 0)
	joinPlaygroundFallbackOrg(t, user.Id, organization.Id)
	setPlaygroundAccountContext(t, user.Id, organization.Id)

	allowStudioOnly := func(group string) bool { return group == "image-studio" }

	c := playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	PlaygroundOrganizationFallbackWithGroupAllowed(allowStudioOnly)(c)
	require.False(t, c.IsAborted())
	assert.Empty(t, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))

	c = playbackFallbackContext(http.MethodPost, "/pg/chat/completions", user.Id)
	organization.Group = "image-studio"
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).Update("group", "image-studio").Error)
	PlaygroundOrganizationFallbackWithGroupAllowed(allowStudioOnly)(c)
	require.False(t, c.IsAborted())
	assert.Equal(t, model.AccountContextTypeOrganization, common.GetContextKeyString(c, constant.ContextKeyBillingAccountType))
	assert.Equal(t, "image-studio", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
}
