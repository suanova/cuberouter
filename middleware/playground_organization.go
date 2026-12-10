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
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// PlaygroundOrganizationFallback 让 /pg 生成入口跟随持久化的账户上下文。
//
// 当前上下文停在组织（且组织可用）时，把组织作用域写入上下文：Distribute 按
// 组织分组选渠道，计费走组织账本——与模型广场的取组口径一致。个人上下文直接
// 放行，走个人分组与个人钱包。组织上下文不可用（停用/解散/已退出）时
// ResolveCurrentAccountContext 会自行回退个人并持久化，这里随之走个人路径。
//
// 必须注册在 UserAuth 之后（需要会话用户）、Distribute 之前（分组影响渠道选择）。
// 任一步失败都 fail-open 降级为个人路径：上下文解析是增强，不该挡住正常请求。
func PlaygroundOrganizationFallback() gin.HandlerFunc {
	return PlaygroundOrganizationFallbackWithGroupAllowed(nil)
}

// PlaygroundOrganizationFallbackWithGroupAllowed 是带分组过滤的变体：组织分组
// 不满足 groupAllowed 时保持个人路径。媒体工作室用它在「组织分组没有 studio
// 渠道」时退回个人分组，避免把个人本可用的图片任务打成 503。
func PlaygroundOrganizationFallbackWithGroupAllowed(groupAllowed func(group string) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodPost ||
			c.GetBool("use_access_token") ||
			common.GetContextKeyString(c, constant.ContextKeyBillingAccountType) == model.AccountContextTypeOrganization {
			c.Next()
			return
		}
		userId := c.GetInt("id")
		if userId <= 0 {
			c.Next()
			return
		}
		ctx, err := service.ResolveCurrentAccountContext(userId)
		if err != nil || ctx == nil || ctx.Type != model.AccountContextTypeOrganization || ctx.Id <= 0 {
			c.Next()
			return
		}
		var organization model.Organization
		if err := model.DB.Select("id", "group", "quota", "used_quota").Where("id = ?", ctx.Id).First(&organization).Error; err != nil {
			common.SysLog(fmt.Sprintf("playground organization context: load organization failed (userId=%d, organizationId=%d): %s", userId, ctx.Id, err.Error()))
			c.Next()
			return
		}
		group := service.NormalizeOrganizationGroup(organization.Group)
		if groupAllowed != nil && !groupAllowed(group) {
			c.Next()
			return
		}
		tempToken := &model.Token{
			UserId:         userId,
			Name:           "playground-org-" + group,
			Group:          group,
			ScopeType:      model.TokenScopeOrganization,
			OrganizationId: organization.Id,
			Visibility:     model.TokenVisibilityPrivate,
		}
		scopeContext := service.BuildPlaygroundOrganizationScope(&organization, userId)
		if err := SetupContextForTokenWithScopeContext(c, tempToken, scopeContext); err != nil {
			common.SysLog(fmt.Sprintf("playground organization context: setup context failed (userId=%d, organizationId=%d): %s", userId, organization.Id, err.Error()))
			c.Next()
			return
		}
		// 与 TokenAuth 的组织分支一致（middleware/auth.go:474-498）：
		// user_group 决定「这个账户能用哪些分组」，using_group 决定「本次用哪个分组」。
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		common.SetContextKey(c, constant.ContextKeyUserGroup, group)
		c.Next()
	}
}
