package controller

import (
	"errors"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// GetAllVendors 获取供应商列表（分页）
func GetAllVendors(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	vendors, err := model.GetAllVendors(pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var total int64
	model.DB.Model(&model.Vendor{}).Count(&total)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(vendors)
	common.ApiSuccess(c, pageInfo)
}

// SearchVendors 搜索供应商
func SearchVendors(c *gin.Context) {
	keyword := c.Query("keyword")
	pageInfo := common.GetPageQuery(c)
	vendors, total, err := model.SearchVendors(keyword, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(vendors)
	common.ApiSuccess(c, pageInfo)
}

// GetVendorMeta 根据 ID 获取供应商
func GetVendorMeta(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	v, err := model.GetVendorByID(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, v)
}

// CreateVendorMeta 新建供应商
func CreateVendorMeta(c *gin.Context) {
	var v model.Vendor
	if err := c.ShouldBindJSON(&v); err != nil {
		common.ApiError(c, err)
		return
	}
	priceAnchor, err := model.NormalizeVendorPriceAnchor(v.PriceAnchor)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	v.PriceAnchor = priceAnchor
	if v.Name == "" {
		common.ApiErrorMsg(c, "供应商名称不能为空")
		return
	}
	// 创建前先检查名称
	if dup, err := model.IsVendorNameDuplicated(0, v.Name); err != nil {
		common.ApiError(c, err)
		return
	} else if dup {
		common.ApiErrorMsg(c, "供应商名称已存在")
		return
	}

	if err := v.Insert(); err != nil {
		common.ApiError(c, err)
		return
	}
	model.InvalidatePricingCache()
	common.ApiSuccess(c, &v)
}

// UpdateVendorMeta 更新供应商
func UpdateVendorMeta(c *gin.Context) {
	var v model.Vendor
	if err := c.ShouldBindJSON(&v); err != nil {
		common.ApiError(c, err)
		return
	}
	if v.Id == 0 {
		common.ApiErrorMsg(c, "缺少供应商 ID")
		return
	}
	// 旧版客户端不提交 price_anchor：保留既有锚定，但不能把读到的旧值写回去，
	// 否则会覆盖并发请求刚保存的锚定。读取失败（非「记录不存在」）必须中止：
	// 把一次瞬时 DB 错误当成「没有锚定」会把 USD 供应商静默改回 CNY。
	var omitColumns []string
	if v.PriceAnchor == "" {
		existing, err := model.GetVendorByID(v.Id)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		if err == nil {
			v.PriceAnchor = existing.PriceAnchor
		}
		omitColumns = append(omitColumns, "price_anchor")
	}
	priceAnchor, err := model.NormalizeVendorPriceAnchor(v.PriceAnchor)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	v.PriceAnchor = priceAnchor
	// 名称冲突检查
	if dup, err := model.IsVendorNameDuplicated(v.Id, v.Name); err != nil {
		common.ApiError(c, err)
		return
	} else if dup {
		common.ApiErrorMsg(c, "供应商名称已存在")
		return
	}

	if err := v.Update(omitColumns...); err != nil {
		common.ApiError(c, err)
		return
	}
	// 省略 price_anchor 的旧客户端请求可能读到过并发写入前的旧锚定；保存成功后
	// 重新读取一次，响应返回数据库里的真实值（写入本身已用 Omit 跳过该列）。
	if len(omitColumns) > 0 {
		if saved, reloadErr := model.GetVendorByID(v.Id); reloadErr == nil {
			v = *saved
		} else {
			common.SysError("failed to reload vendor after update: " + reloadErr.Error())
		}
	}
	// vendor 锚定变更要立即反映到价目表与结算快照，不等 1 分钟定价缓存 TTL。
	model.InvalidatePricingCache()
	common.ApiSuccess(c, &v)
}

// DeleteVendorMeta 删除供应商
func DeleteVendorMeta(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.Delete(&model.Vendor{}, id).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	model.InvalidatePricingCache()
	common.ApiSuccess(c, nil)
}
