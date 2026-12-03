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
package model

import (
	"sort"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestListSelfVisibleTokenIDsIncludesPersonalAndUsableOrganizationKeys(t *testing.T) {
	setupModelTestDB(t)
	user := User{Username: "visible-user", Password: "password", Status: common.UserStatusEnabled, AffCode: "visible-user"}
	other := User{Username: "other-user", Password: "password", Status: common.UserStatusEnabled, AffCode: "other-user"}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, DB.Create(&other).Error)
	org := Organization{Name: "Visible Org", Slug: "visible-org", OwnerUserId: other.Id, Status: OrganizationStatusActive}
	require.NoError(t, DB.Create(&org).Error)
	require.NoError(t, DB.Create(&OrganizationMember{
		OrganizationId: org.Id, UserId: user.Id,
		Role: OrganizationRoleMember, Status: OrganizationMemberStatusActive,
	}).Error)

	personal := Token{UserId: user.Id, Key: "k-personal", Name: "personal", ScopeType: TokenScopePersonal}
	publicOrg := Token{UserId: other.Id, Key: "k-public", Name: "public", ScopeType: TokenScopeOrganization, OrganizationId: org.Id, Visibility: TokenVisibilityPublic}
	responsibleOrg := Token{UserId: user.Id, Key: "k-resp", Name: "responsible", ScopeType: TokenScopeOrganization, OrganizationId: org.Id, Visibility: TokenVisibilityPrivate, ResponsibleUserId: user.Id, CreatorUserId: other.Id}
	createdOrg := Token{UserId: other.Id, Key: "k-created", Name: "created", ScopeType: TokenScopeOrganization, OrganizationId: org.Id, Visibility: TokenVisibilityPrivate, ResponsibleUserId: other.Id, CreatorUserId: user.Id}
	foreignOrg := Token{UserId: other.Id, Key: "k-foreign", Name: "foreign", ScopeType: TokenScopeOrganization, OrganizationId: org.Id, Visibility: TokenVisibilityPrivate, ResponsibleUserId: other.Id, CreatorUserId: other.Id}
	foreignPersonal := Token{UserId: other.Id, Key: "k-other", Name: "other-personal", ScopeType: TokenScopePersonal}
	// 逐条创建：GORM 在新版 SQLite 方言下的批量插入不会把自增 ID 回填到结构体，
	// 而本用例需要创建后的 Id 作为查询输入。
	require.NoError(t, DB.Create(&personal).Error)
	require.NoError(t, DB.Create(&publicOrg).Error)
	require.NoError(t, DB.Create(&responsibleOrg).Error)
	require.NoError(t, DB.Create(&createdOrg).Error)
	require.NoError(t, DB.Create(&foreignOrg).Error)
	require.NoError(t, DB.Create(&foreignPersonal).Error)

	ids := []int{personal.Id, publicOrg.Id, responsibleOrg.Id, createdOrg.Id, foreignOrg.Id, foreignPersonal.Id}
	visible, err := ListSelfVisibleTokenIDs(user.Id, ids)
	require.NoError(t, err)
	sort.Ints(visible)
	// createdOrg 由该用户创建，但使用者是别人：转交即转移控制，创建者身份
	// 不再让它可见（PRD §11）。foreignOrg / foreignPersonal 同理不可见。
	require.Equal(t, []int{personal.Id, publicOrg.Id, responsibleOrg.Id}, visible)
}

func TestListAdminVisibleTokenIDsFollowsRoleHierarchy(t *testing.T) {
	setupModelTestDB(t)
	root := User{Username: "root-user", Password: "password", Status: common.UserStatusEnabled, Role: common.RoleRootUser, AffCode: "root-user"}
	admin := User{Username: "admin-user", Password: "password", Status: common.UserStatusEnabled, Role: common.RoleAdminUser, AffCode: "admin-user"}
	commonUser := User{Username: "common-user", Password: "password", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, AffCode: "common-user"}
	require.NoError(t, DB.Create(&root).Error)
	require.NoError(t, DB.Create(&admin).Error)
	require.NoError(t, DB.Create(&commonUser).Error)
	rootToken := Token{UserId: root.Id, Key: "k-root", Name: "root", ScopeType: TokenScopePersonal}
	adminToken := Token{UserId: admin.Id, Key: "k-admin", Name: "admin", ScopeType: TokenScopePersonal}
	commonToken := Token{UserId: commonUser.Id, Key: "k-common", Name: "common", ScopeType: TokenScopePersonal}
	require.NoError(t, DB.Create(&rootToken).Error)
	require.NoError(t, DB.Create(&adminToken).Error)
	require.NoError(t, DB.Create(&commonToken).Error)
	ids := []int{rootToken.Id, adminToken.Id, commonToken.Id}

	visible, err := ListAdminVisibleTokenIDs(root.Id, common.RoleRootUser, ids)
	require.NoError(t, err)
	require.ElementsMatch(t, ids, visible)

	visible, err = ListAdminVisibleTokenIDs(admin.Id, common.RoleAdminUser, ids)
	require.NoError(t, err)
	require.ElementsMatch(t, []int{adminToken.Id, commonToken.Id}, visible)

	visible, err = ListAdminVisibleTokenIDs(commonUser.Id, common.RoleCommonUser, ids)
	require.NoError(t, err)
	require.ElementsMatch(t, []int{commonToken.Id}, visible)
}
