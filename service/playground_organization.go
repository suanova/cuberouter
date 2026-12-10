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

import "github.com/QuantumNous/new-api/model"

// BuildPlaygroundOrganizationScope 构造游乐场组织兜底的计费作用域。
// 发起人即 actor/creator/responsible：账本与日志因此能落到具体的人。
func BuildPlaygroundOrganizationScope(organization *model.Organization, actorUserId int) *TokenScopeContext {
	if organization == nil {
		return nil
	}
	return &TokenScopeContext{
		ScopeType:          model.AccountContextTypeOrganization,
		ScopeId:            organization.Id,
		BillingAccountType: model.AccountContextTypeOrganization,
		BillingAccountId:   organization.Id,
		OrganizationId:     organization.Id,
		CreatorUserId:      actorUserId,
		ResponsibleUserId:  actorUserId,
		ActorUserId:        actorUserId,
		OrganizationQuota:  organization.Quota - organization.UsedQuota,
		AccountGroup:       normalizeOrganizationGroup(organization.Group),
	}
}
