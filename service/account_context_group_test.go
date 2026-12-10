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
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListAccountContextsReportsGroupPerContext 每个上下文都带自己的生效分组：
// 个人上下文是 users.group，组织上下文是 organizations.group。
func TestListAccountContextsReportsGroupPerContext(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "ac-group-user", common.RoleCommonUser)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("group", "personal-group").Error)
	org := createPlaygroundOrganizationFixture(t, "ac group org", "org-group", 100000, 0)
	addPlaygroundOrganizationMember(t, user.Id, org.Id, model.OrganizationMemberStatusActive)

	resp, err := ListAccountContexts(user.Id)

	require.NoError(t, err)
	require.NotNil(t, resp.Current)
	assert.Equal(t, "personal-group", resp.Current.Group)
	require.Len(t, resp.Contexts, 2)
	assert.Equal(t, "org-group", resp.Contexts[1].Group)
}

// TestResolveCurrentOrganizationContextReportsOrganizationGroup 当前上下文停在组织时，
// 解析结果带组织分组。
func TestResolveCurrentOrganizationContextReportsOrganizationGroup(t *testing.T) {
	setupServiceTestDB(t)
	user := createServiceTestUser(t, "ac-group-org-current", common.RoleCommonUser)
	org := createPlaygroundOrganizationFixture(t, "ac group current", "org-group-current", 100000, 0)
	addPlaygroundOrganizationMember(t, user.Id, org.Id, model.OrganizationMemberStatusActive)
	require.NoError(t, model.DB.Create(&model.UserAccountContext{
		UserId: user.Id, ContextType: model.AccountContextTypeOrganization, ContextId: org.Id,
	}).Error)

	ctx, err := ResolveCurrentAccountContext(user.Id)

	require.NoError(t, err)
	require.NotNil(t, ctx)
	assert.Equal(t, model.AccountContextTypeOrganization, ctx.Type)
	assert.Equal(t, "org-group-current", ctx.Group)
}
