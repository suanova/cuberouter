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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func createPlaygroundOrganizationFixture(t *testing.T, name, group string, quota, usedQuota int) *model.Organization {
	t.Helper()
	organization := &model.Organization{
		Name:      name,
		Slug:      "pg-" + strings.ToLower(strings.ReplaceAll(name, " ", "-")),
		Group:     group,
		Status:    model.OrganizationStatusActive,
		Quota:     quota,
		UsedQuota: usedQuota,
	}
	require.NoError(t, model.DB.Create(organization).Error)
	return organization
}

func addPlaygroundOrganizationMember(t *testing.T, userId, organizationId int, status string) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.OrganizationMember{
		OrganizationId: organizationId,
		UserId:         userId,
		Role:           model.OrganizationRoleMember,
		Status:         status,
	}).Error)
}

func TestBuildPlaygroundOrganizationScope(t *testing.T) {
	organization := &model.Organization{Id: 7, Group: "", Quota: 200000, UsedQuota: 50000}

	scope := BuildPlaygroundOrganizationScope(organization, 42)

	require.NotNil(t, scope)
	require.Equal(t, model.AccountContextTypeOrganization, scope.ScopeType)
	require.Equal(t, 7, scope.ScopeId)
	require.Equal(t, model.AccountContextTypeOrganization, scope.BillingAccountType)
	require.Equal(t, 7, scope.BillingAccountId)
	require.Equal(t, 7, scope.OrganizationId)
	require.Equal(t, 42, scope.ActorUserId)
	require.Equal(t, 42, scope.CreatorUserId)
	require.Equal(t, 42, scope.ResponsibleUserId)
	require.Equal(t, 150000, scope.OrganizationQuota)
	require.Equal(t, "default", scope.AccountGroup)

	organization.Group = "org-x"
	require.Equal(t, "org-x", BuildPlaygroundOrganizationScope(organization, 42).AccountGroup)
	require.Nil(t, BuildPlaygroundOrganizationScope(nil, 42))
}
