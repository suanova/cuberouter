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
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func setOrganizationApiRoutes(apiRouter *gin.RouterGroup) {
	organizationRoute := apiRouter.Group("/organizations")
	organizationRoute.Use(middleware.UserAuth())
	{
		organizationRoute.GET("", controller.ListSelfOrganizations)
		organizationRoute.GET("/self", controller.ListSelfOrganizations)
		organizationRoute.GET("/:id", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganization), controller.GetOrganization)
		organizationRoute.PATCH("/:id", middleware.OrganizationManagementAuth(service.OrganizationCapabilityUpdateOrganization), controller.UpdateOrganization)
		organizationRoute.PATCH("/:id/status", middleware.OrganizationManagementAuth(), controller.UpdateOrganizationStatus)
		organizationRoute.DELETE("/:id", middleware.OrganizationManagementAuth(service.OrganizationCapabilityDissolveOrganization), controller.DissolveOrganization)
		organizationRoute.PUT("/:id/owner", middleware.OrganizationManagementAuth(), controller.TransferOrganizationOwner)
		organizationRoute.GET("/:id/groups", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganization), controller.GetOrganizationGroups)
		// 成员名单只给能看到全组织数据的人：普通成员连自己那一行也看不到，成员页整体对他们不存在。
		organizationRoute.GET("/:id/members", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.ListOrganizationMembers)
		organizationRoute.PATCH("/:id/members/:userId", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMembers), controller.UpdateOrganizationMember)
		organizationRoute.DELETE("/:id/members/me", middleware.OrganizationAccountContextAuth(service.OrganizationCapabilityExitOrganization), controller.ExitOrganization)
		organizationRoute.DELETE("/:id/members/:userId", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMembers), controller.RemoveOrganizationMember)
		// 成员折扣挂在成员个人身上、跟随人走：读与成员名单同级，写是独立能力
		// manage_member_discounts（owner/admin），不并入 manage_members。
		organizationRoute.GET("/:id/members/:userId/model-discounts", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.GetOrganizationMemberModelDiscounts)
		organizationRoute.PUT("/:id/members/:userId/model-discounts", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMemberDiscounts), controller.UpdateOrganizationMemberModelDiscounts)
		// 模型白名单同样挂在成员个人身上：读与成员名单同级，写是独立能力
		// manage_member_models（owner/admin），不并入 manage_members。
		organizationRoute.GET("/:id/members/:userId/model-access", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.GetOrganizationMemberModelAccess)
		organizationRoute.PUT("/:id/members/:userId/model-access", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMemberModels), controller.UpdateOrganizationMemberModelAccess)
		// 成员配额同样挂在成员个人身上：读与成员名单同级，写是独立能力
		// manage_member_quotas（owner/admin），不并入 manage_members。
		organizationRoute.GET("/:id/members/:userId/quota", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.GetOrganizationMemberQuota)
		organizationRoute.PUT("/:id/members/:userId/quota", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMemberQuotas), controller.UpdateOrganizationMemberQuota)
		// 邀请弹窗的限制选项（组织组模型全集 + 成员配额预算）：只读，与成员名单同权限。
		organizationRoute.GET("/:id/member-restriction-options", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.GetOrganizationMemberRestrictionOptions)
		organizationRoute.GET("/:id/invitations", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewInvitations), controller.ListOrganizationInvites)
		organizationRoute.GET("/:id/tokens", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationTokens), controller.ListOrganizationTokens)
		organizationRoute.GET("/:id/tokens/:tokenId", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationTokens), controller.GetOrganizationToken)
		// 概览页的每个数字都属于组织而非浏览者，所以除了 view_organization_usage 还要
		// view_members_full：成员看得到自己那份用量（/billing/members/me），看不到组织总量。
		organizationRoute.GET("/:id/quota-data", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull, service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationQuotaData)
		organizationRoute.GET("/:id/usage", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull, service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationUsage)
		organizationRoute.GET("/:id/usage/export", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull, service.OrganizationCapabilityViewOrganizationUsage), controller.ExportOrganizationUsage)
		organizationRoute.GET("/:id/logs", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationLogs)
		organizationRoute.GET("/:id/logs/stats", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.GetOrganizationLogStats)
		organizationRoute.GET("/:id/tasks", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationTasks)
		organizationRoute.GET("/:id/midjourney-tasks", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationMidjourneyTasks)
		organizationRoute.GET("/:id/billing/summary", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull, service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationBillingSummary)
		organizationRoute.GET("/:id/billing/members/me", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.GetMyOrganizationMemberBilling)
		organizationRoute.GET("/:id/billing/user-summaries", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingUserSummaries)
		organizationRoute.GET("/:id/billing/monthly-summaries", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingMonthlySummaries)
		organizationRoute.GET("/:id/billing/records", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingDetails)
		organizationRoute.GET("/:id/audit-logs", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganizationAuditLogs), controller.ListOrganizationAuditLogs)
		// 结算汇率：读沿用 view_organization，写是独立能力 manage_organization_exchange_rate（owner/admin）。
		organizationRoute.GET("/:id/exchange-rate", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewOrganization), controller.GetOrganizationExchangeRate)
		organizationRoute.PUT("/:id/exchange-rate", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageOrganizationExchangeRate), controller.UpdateOrganizationExchangeRate)
		// 组织素材库：列表与成员名单同级（view_members_full），写是独立能力
		// manage_organization_asset_libraries（owner/admin/平台管理员）。
		organizationRoute.GET("/:id/asset-libraries", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.ListOrganizationAssetLibraries)
		organizationRoute.POST("/:id/asset-libraries", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.CreateOrganizationAssetLibrary)
		organizationRoute.PUT("/:id/asset-libraries/:libraryId", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.UpdateOrganizationAssetLibrary)
		organizationRoute.DELETE("/:id/asset-libraries/:libraryId", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.DeleteOrganizationAssetLibrary)
		// 成员素材库分配只在成员面，与成员模型白名单一致：读与成员名单同级（view_members_full），
		// 写是独立能力 manage_member_asset_libraries（owner/admin，平台管理员不持有）。
		organizationRoute.GET("/:id/members/:userId/asset-libraries", middleware.OrganizationReadAccessAuth(service.OrganizationCapabilityViewMembersFull), controller.GetOrganizationMemberAssetLibraries)
		organizationRoute.PUT("/:id/members/:userId/asset-libraries", middleware.OrganizationManagementAuth(service.OrganizationCapabilityManageMemberAssetLibraries), controller.UpdateOrganizationMemberAssetLibraries)
	}

	// 创建组织是平台管理动作，不是成员自助动作：只有 admin/root 能建，创建者即该组织的 owner。
	//
	// 用同前缀的兄弟分组，而不是给这一条路由追加中间件：authHelper 自己会 c.Next()，叠在
	// UserAuth 链上会让同一个请求跑两遍认证。这里必须挂在 apiRouter 下——挂在 organizationRoute
	// 下会把 UserAuth 一并继承，就白拆了。
	organizationCreationRoute := apiRouter.Group("/organizations")
	organizationCreationRoute.Use(middleware.AdminAuth())
	{
		organizationCreationRoute.POST("", controller.CreateOrganization)
	}

	organizationAccountContextRoute := apiRouter.Group("/organizations")
	organizationAccountContextRoute.Use(middleware.UserAuth(), middleware.AccountContext(), middleware.OrganizationAccountContextAuth())
	{
		organizationAccountContextRoute.POST("/:id/invitations", controller.CreateOrganizationInvite)
		organizationAccountContextRoute.POST("/:id/invitations/:invitationId/regenerate-link", controller.RegenerateOrganizationInviteLink)
		organizationAccountContextRoute.DELETE("/:id/invitations/:invitationId", controller.RevokeOrganizationInvite)
		organizationAccountContextRoute.POST("/:id/tokens", controller.CreateOrganizationToken)
		organizationAccountContextRoute.POST("/:id/token-batches", controller.BatchCreateOrganizationTokens)
		organizationAccountContextRoute.POST("/:id/token-deletions", controller.BatchDeleteOrganizationTokens)
		organizationAccountContextRoute.PATCH("/:id/tokens/:tokenId", controller.UpdateOrganizationToken)
		organizationAccountContextRoute.DELETE("/:id/tokens/:tokenId", controller.DeleteOrganizationToken)
		organizationAccountContextRoute.PATCH("/:id/tokens/:tokenId/responsible-user", controller.UpdateOrganizationTokenResponsibility)
	}

	apiRouter.GET("/organization-invitations/:token", middleware.TryUserAuth(), controller.GetOrganizationInvite)
	apiRouter.PATCH("/organization-invitations/:token", middleware.UserAuth(), controller.AcceptOrganizationInvite)

	adminOrganizationRoute := apiRouter.Group("/admin/organizations")
	adminOrganizationRoute.Use(middleware.AdminAuth())
	{
		adminOrganizationRoute.GET("", controller.ListOrganizations)
		adminOrganizationRoute.GET("/:id", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganization), controller.GetOrganization)
		adminOrganizationRoute.PATCH("/:id", middleware.OrganizationAdminAuth(service.OrganizationCapabilityUpdateOrganization), controller.UpdateOrganization)
		adminOrganizationRoute.PATCH("/:id/status", middleware.OrganizationAdminAuth(), controller.UpdateOrganizationPlatformStatus)
		adminOrganizationRoute.DELETE("/:id", middleware.OrganizationAdminAuth(service.OrganizationCapabilityDissolveOrganization), controller.DissolveOrganization)
		adminOrganizationRoute.PUT("/:id/owner", middleware.OrganizationAdminAuth(), controller.TransferOrganizationOwner)
		adminOrganizationRoute.POST("/:id/quota-adjustments", middleware.OrganizationAdminAuth(service.OrganizationCapabilityAdjustOrganizationQuota), controller.AdjustOrganizationQuota)
		adminOrganizationRoute.GET("/:id/members", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganization), controller.ListOrganizationMembers)
		adminOrganizationRoute.POST("/:id/members", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageMembers), controller.AddOrganizationMember)
		adminOrganizationRoute.PATCH("/:id/members/:userId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageMembers), controller.UpdateOrganizationMember)
		adminOrganizationRoute.DELETE("/:id/members/:userId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageMembers), controller.RemoveOrganizationMember)
		adminOrganizationRoute.GET("/:id/tokens", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationTokens), controller.ListOrganizationTokens)
		adminOrganizationRoute.POST("/:id/token-deletions", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationTokens), controller.BatchDeleteOrganizationTokens)
		adminOrganizationRoute.GET("/:id/tokens/:tokenId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationTokens), controller.GetOrganizationToken)
		adminOrganizationRoute.PATCH("/:id/tokens/:tokenId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationTokens), controller.UpdateOrganizationToken)
		adminOrganizationRoute.DELETE("/:id/tokens/:tokenId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationTokens), controller.DeleteOrganizationToken)
		adminOrganizationRoute.PATCH("/:id/tokens/:tokenId/responsible-user", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationTokens), controller.UpdateOrganizationTokenResponsibility)
		adminOrganizationRoute.GET("/:id/logs", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationLogs)
		adminOrganizationRoute.GET("/:id/logs/stats", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.GetOrganizationLogStats)
		adminOrganizationRoute.GET("/:id/tasks", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationTasks)
		adminOrganizationRoute.GET("/:id/midjourney-tasks", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationLogs), controller.ListOrganizationMidjourneyTasks)
		adminOrganizationRoute.GET("/:id/quota-data", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationQuotaData)
		adminOrganizationRoute.GET("/:id/usage", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationUsage)
		adminOrganizationRoute.GET("/:id/usage/export", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ExportOrganizationUsage)
		adminOrganizationRoute.GET("/:id/billing/summary", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.GetOrganizationBillingSummary)
		adminOrganizationRoute.GET("/:id/billing/user-summaries", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingUserSummaries)
		adminOrganizationRoute.GET("/:id/billing/monthly-summaries", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingMonthlySummaries)
		adminOrganizationRoute.GET("/:id/billing/records", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationUsage), controller.ListOrganizationBillingDetails)
		adminOrganizationRoute.GET("/:id/audit-logs", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganizationAuditLogs), controller.ListOrganizationAuditLogs)
		adminOrganizationRoute.GET("/:id/exchange-rate", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewOrganization), controller.GetOrganizationExchangeRate)
		adminOrganizationRoute.PUT("/:id/exchange-rate", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationExchangeRate), controller.UpdateOrganizationExchangeRate)
		// 管理面只开放组织素材库 CRUD；成员分配仅在成员面，与成员模型白名单一致。
		adminOrganizationRoute.GET("/:id/asset-libraries", middleware.OrganizationAdminAuth(service.OrganizationCapabilityViewMembersFull), controller.ListOrganizationAssetLibraries)
		adminOrganizationRoute.POST("/:id/asset-libraries", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.CreateOrganizationAssetLibrary)
		adminOrganizationRoute.PUT("/:id/asset-libraries/:libraryId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.UpdateOrganizationAssetLibrary)
		adminOrganizationRoute.DELETE("/:id/asset-libraries/:libraryId", middleware.OrganizationAdminAuth(service.OrganizationCapabilityManageOrganizationAssetLibraries), controller.DeleteOrganizationAssetLibrary)
	}

	// 加入规则决定谁能进这个组织，而普通成员就能读到组织全部 API Key，所以配置权
	// 收在 root。这里用同前缀的兄弟分组，而不是 adminOrganizationRoute 里追加中间件：
	// authHelper 自己会 c.Next()，叠在父组的 AdminAuth 之上会让同一个请求跑两遍认证，
	// 并留下两条重复的操作审计行（理由同 organizationCreationRoute）。
	//
	// 顺序不能反：RootAuth 也是 authHelper，它先跑才有 c.GetInt("id") 给
	// OrganizationAdminAuth 用——后者负责写入访问模式上下文（controller 的
	// organizationAccessMode 依赖它），RootAuth 则把平台管理员挡在外面。
	joinRuleRoute := apiRouter.Group("/admin/organizations/:id/join-rules")
	joinRuleRoute.Use(middleware.RootAuth(), middleware.OrganizationAdminAuth())
	{
		joinRuleRoute.GET("", controller.ListOrganizationJoinRules)
		joinRuleRoute.POST("", controller.CreateOrganizationJoinRules)
		joinRuleRoute.DELETE("/:ruleId", controller.DeleteOrganizationJoinRule)
	}

	adminOrganizationAuditRoute := apiRouter.Group("/admin/organization-audit-logs")
	adminOrganizationAuditRoute.Use(middleware.AdminAuth())
	{
		adminOrganizationAuditRoute.GET("/", controller.ListAllOrganizationAuditLogs)
	}
}
