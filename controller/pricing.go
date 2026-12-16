package controller

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// collectPricingGroups 汇总价目表里出现的全部业务分组，供平台管理员的全量视图使用。
// 管理员的可用分组不来自本人分组，而是价目表本身；只看本人分组会把管理视角
// 收窄到自己那一组，看不到其它分组配了什么模型。
func collectPricingGroups(pricing []model.Pricing) map[string]string {
	groups := make(map[string]string)
	for _, item := range pricing {
		for _, group := range item.EnableGroup {
			if group == "" || group == "all" {
				continue
			}
			if _, ok := groups[group]; !ok {
				groups[group] = setting.GetUsableGroupDescription(group)
			}
		}
	}
	return groups
}

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		if common.StringsContains(item.EnableGroup, "all") {
			filtered = append(filtered, item)
			continue
		}
		for _, group := range item.EnableGroup {
			if _, ok := usableGroup[group]; ok {
				filtered = append(filtered, item)
				break
			}
		}
	}
	return filtered
}

// pricingAccountContext 描述本次价目表请求的计费身份：组织上下文下 Group 是
// 组织分组、OrganizationId 是组织 id；个人上下文 OrganizationId 恒为 0。
type pricingAccountContext struct {
	Group          string
	OrganizationId int
}

// resolvePricingAccountContext 解析当前生效的分组与组织：组织上下文用组织的分组，
// 否则用用户自己的。
//
// 组织密钥按组织的分组倍率计费，价目表也必须按组织的可用分组过滤，
// 否则用户在组织上下文里会看到自己根本用不了（或者价钱不对）的模型。
// 解析不出组织时退回个人分组——切换上下文失败不该让人看不到价目表。
func resolvePricingAccountContext(userId int) pricingAccountContext {
	context, err := service.ResolveCurrentAccountContext(userId)
	if err == nil && context != nil && context.Type == model.AccountContextTypeOrganization {
		var organization model.Organization
		dbErr := model.DB.Select("id", "group").Where("id = ?", context.Id).First(&organization).Error
		if dbErr == nil {
			return pricingAccountContext{
				Group:          service.NormalizeOrganizationGroup(organization.Group),
				OrganizationId: organization.Id,
			}
		}
		if !errors.Is(dbErr, gorm.ErrRecordNotFound) {
			common.SysError("failed to load organization pricing group: " + dbErr.Error())
		}
	}
	user, err := model.GetUserCache(userId)
	if err == nil {
		return pricingAccountContext{Group: user.Group}
	}
	return pricingAccountContext{}
}

// pricingAccountGroup 只取当前生效的分组，保留给既有调用方。
func pricingAccountGroup(userId int) string {
	return resolvePricingAccountContext(userId).Group
}

func GetPricing(c *gin.Context) {
	pricing := model.GetPricing()
	userId, exists := c.Get("id")
	usableGroup := map[string]string{}
	groupRatio := map[string]float64{}
	for s, f := range ratio_setting.GetGroupRatioCopy() {
		groupRatio[s] = f
	}
	var group string
	var accountContext pricingAccountContext
	if exists {
		if id, ok := userId.(int); ok {
			accountContext = resolvePricingAccountContext(id)
			group = accountContext.Group
			for g := range groupRatio {
				ratio, ok := ratio_setting.GetGroupGroupRatio(group, g)
				if ok {
					groupRatio[g] = ratio
				}
			}
		}
	}
	// 当前用户的模型折扣随价目表一起下发，前端据此展示折后价。折扣只能进这个
	// 独立响应字段：pricing 切片是共享缓存对象，改写元素会串到其他用户。
	userModelDiscounts := map[string]float64{}
	if exists {
		if id, ok := userId.(int); ok {
			// 读不出折扣就按无折扣处理，价目表不该因为折扣读取失败而 500；但失败
			// 必须留痕——前端据此展示折后价与徽标，静默降级会让折扣「看起来没配」。
			loaded, err := model.GetUserModelDiscounts(id, false)
			if err != nil {
				common.SysError(fmt.Sprintf("用户模型折扣读取失败，价目表按原价下发: userId=%d, err=%v", id, err))
			} else if loaded != nil {
				userModelDiscounts = loaded
			}
		}
	}

	if c.GetInt("role") >= common.RoleAdminUser {
		usableGroup = collectPricingGroups(pricing)
	} else {
		usableGroup = service.GetAccountUsableGroups(group)
		pricing = filterPricingByUsableGroups(pricing, usableGroup)
	}
	// 组织成员模型白名单：受限成员只看到白名单内的模型价目（平台管理员与无成员
	// 限制的用户 allow 为 nil，整段跳过）。只按本请求重建切片，绝不改写共享缓存
	// 元素——否则会串到其他用户的价目表。
	if viewerId, ok := userId.(int); exists && ok {
		if allow := model.GetUserModelAllowList(viewerId); allow != nil {
			// 一次请求内只为整张价目表构建一次规范化集合。
			memberAccess := model.BuildMemberModelAccessSet(allow)
			allowedPricing := make([]model.Pricing, 0, len(pricing))
			for _, item := range pricing {
				if memberAccess.Allows(item.ModelName) {
					allowedPricing = append(allowedPricing, item)
				}
			}
			pricing = allowedPricing
		}
	}
	// check groupRatio contains usableGroup
	for group := range ratio_setting.GetGroupRatioCopy() {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
		}
	}

	// 组织上下文附带组织的结算汇率，供前端把 USD 锚定的条目换算成站点货币展示。
	// 0 表示没有自定义汇率、跟随站点汇率；汇率只在展示/结算视角使用，不进入
	// 任何计费公式。读取失败按跟随站点汇率降级，价目表不该因此 500。
	siteExchangeRate := operation_setting.GetUSDExchangeRate()
	organizationExchangeRate := 0.0
	organizationExchangeRateEffectiveAt := int64(0)
	if accountContext.OrganizationId > 0 {
		row, err := model.GetOrganizationExchangeRateAt(accountContext.OrganizationId, common.GetTimestamp())
		if err != nil {
			common.SysError(fmt.Sprintf("组织结算汇率读取失败，价目表按站点汇率下发: organizationId=%d, err=%v", accountContext.OrganizationId, err))
		} else if row != nil && row.Rate != nil {
			organizationExchangeRate = *row.Rate
			organizationExchangeRateEffectiveAt = row.EffectiveAt
		}
	}

	c.JSON(200, gin.H{
		"success": true,
		"data": gin.H{
			"pricings":        pricing,
			"off_peak_window": ratio_setting.GetOffPeakWindow(),
		},
		"vendors":                                 model.GetVendors(),
		"group_ratio":                             groupRatio,
		"user_model_discounts":                    userModelDiscounts,
		"usable_group":                            usableGroup,
		"supported_endpoint":                      model.GetSupportedEndpointMap(),
		"auto_groups":                             service.GetAccountAutoGroup(group),
		"pricing_version":                         "98818c1cae4a4f0b08aaa0395fb087eb",
		"site_exchange_rate":                      siteExchangeRate,
		"organization_exchange_rate":              organizationExchangeRate,
		"organization_exchange_rate_effective_at": organizationExchangeRateEffectiveAt,
	})
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	err = ratio_setting.UpdateModelRatioByJSONString(defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "重置模型倍率成功",
	})
}
