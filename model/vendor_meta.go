package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// 供应商定价锚定币种：模型按 vendor_id 继承，USD 锚定的模型在组织上下文
// 按组织汇率展示/结算，CNY 锚定保持站点汇率。
const (
	VendorPriceAnchorCNY = "CNY"
	VendorPriceAnchorUSD = "USD"
)

// NormalizeVendorPriceAnchor 归一化定价锚定币种：去空白并转大写，
// 空值回落 CNY（站点汇率）；仅接受 CNY / USD。
func NormalizeVendorPriceAnchor(anchor string) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(anchor))
	switch normalized {
	case "":
		return VendorPriceAnchorCNY, nil
	case VendorPriceAnchorCNY, VendorPriceAnchorUSD:
		return normalized, nil
	}
	return "", fmt.Errorf("不支持的定价锚定币种: %s（仅支持 CNY / USD）", anchor)
}

// Vendor 用于存储供应商信息，供模型引用
// Name 唯一，用于在模型中关联
// Icon 采用 @lobehub/icons 的图标名，前端可直接渲染
// Status 预留字段，1 表示启用
// 本表同样遵循 3NF 设计范式

type Vendor struct {
	Id          int            `json:"id"`
	Name        string         `json:"name" gorm:"size:128;not null;uniqueIndex:uk_vendor_name_delete_at,priority:1"`
	Description string         `json:"description,omitempty" gorm:"type:text"`
	Icon        string         `json:"icon,omitempty" gorm:"type:varchar(128)"`
	Status      int            `json:"status" gorm:"default:1"`
	PriceAnchor string         `json:"price_anchor" gorm:"type:varchar(8);not null;default:'CNY'"`
	CreatedTime int64          `json:"created_time" gorm:"bigint"`
	UpdatedTime int64          `json:"updated_time" gorm:"bigint"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index;uniqueIndex:uk_vendor_name_delete_at,priority:2"`
}

// Insert 创建新的供应商记录
func (v *Vendor) Insert() error {
	now := common.GetTimestamp()
	v.CreatedTime = now
	v.UpdatedTime = now
	return DB.Create(v).Error
}

// IsVendorNameDuplicated 检查供应商名称是否重复（排除自身 ID）
func IsVendorNameDuplicated(id int, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	var cnt int64
	err := DB.Model(&Vendor{}).Where("name = ? AND id <> ?", name, id).Count(&cnt).Error
	return cnt > 0, err
}

// Update 更新供应商记录。omitColumns 用于跳过不应被本次写入覆盖的列
// （例如旧版客户端未提交的 price_anchor，避免用读到的旧值覆盖并发更新）。
func (v *Vendor) Update(omitColumns ...string) error {
	v.UpdatedTime = common.GetTimestamp()
	query := DB
	if len(omitColumns) > 0 {
		query = query.Omit(omitColumns...)
	}
	return query.Save(v).Error
}

// Delete 软删除供应商
func (v *Vendor) Delete() error {
	return DB.Delete(v).Error
}

// GetVendorByID 根据 ID 获取供应商
func GetVendorByID(id int) (*Vendor, error) {
	var v Vendor
	err := DB.First(&v, id).Error
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// GetAllVendors 获取全部供应商（分页）
func GetAllVendors(offset int, limit int) ([]*Vendor, error) {
	var vendors []*Vendor
	err := DB.Offset(offset).Limit(limit).Find(&vendors).Error
	return vendors, err
}

// SearchVendors 按关键字搜索供应商
func SearchVendors(keyword string, offset int, limit int) ([]*Vendor, int64, error) {
	db := DB.Model(&Vendor{})
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("name LIKE ? OR description LIKE ?", like, like)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var vendors []*Vendor
	if err := db.Offset(offset).Limit(limit).Order("id DESC").Find(&vendors).Error; err != nil {
		return nil, 0, err
	}
	return vendors, total, nil
}
