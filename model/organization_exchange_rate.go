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
	"errors"

	"gorm.io/gorm"
)

// OrganizationExchangeRate 组织级的 USD→CNY 结算汇率历史。
//
// 一条记录表示「从 EffectiveAt 起，该组织的汇率是 Rate」；一笔用量按
// effective_at <= 用量时间 的最新一行解析，没有命中任何行时跟随站点汇率。
// Rate 为 NULL 表示从该时刻起主动回到站点汇率（阻断继承更早的自定义汇率），
// 因此写入路径只新增行、不删除历史。汇率只用于组织↔成员的展示/结算视角，
// 不进入平台计费公式。
//
// (organization_id, effective_at) 的唯一索引故意不写成 gorm 的 uniqueIndex 标签，
// 而是由 ensureOrganizationExchangeRateIndexes 显式建出：SQLite 上只要表里带
// uniqueIndex 标签，每次 AutoMigrate 都会整表重建（见 ensureModelUniqueIndex 的注释）。
// organization_id 上的普通索引也省略：它是复合索引的最左列，单列查询直接命中。
type OrganizationExchangeRate struct {
	Id             int      `json:"id"`
	OrganizationId int      `json:"organization_id" gorm:"not null"`
	EffectiveAt    int64    `json:"effective_at" gorm:"bigint;not null;index"`
	Rate           *float64 `json:"rate"`
	CreatedBy      int      `json:"created_by" gorm:"not null;default:0"`
	CreatedAt      int64    `json:"created_at" gorm:"bigint"`
	UpdatedAt      int64    `json:"updated_at" gorm:"bigint"`
}

// ensureOrganizationExchangeRateIndexes 幂等地补上 (organization_id, effective_at)
// 唯一索引。索引不在结构体标签里（原因见 OrganizationExchangeRate 的注释），
// AutoMigrate 因此不会建它，必须由迁移流程和自建测试库显式调用。
func ensureOrganizationExchangeRateIndexes(db *gorm.DB) error {
	return ensureModelUniqueMultiColumnIndex(
		db,
		"organization_exchange_rates",
		"idx_org_exchange_rate_effective",
		"organization_id",
		"effective_at",
	)
}

// GetOrganizationExchangeRateAt 解析组织在 at 时刻生效的汇率行：
// effective_at <= at 的最新一行。没有生效行时返回 (nil, nil)，由调用方
// 回落站点汇率；Rate 为 nil 的行表示跟随站点汇率。
func GetOrganizationExchangeRateAt(organizationId int, at int64) (*OrganizationExchangeRate, error) {
	var rate OrganizationExchangeRate
	err := DB.Where("organization_id = ? AND effective_at <= ?", organizationId, at).
		Order("effective_at DESC").
		First(&rate).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &rate, nil
}

// ListOrganizationExchangeRates 按生效时间倒序（最新在前）返回组织的汇率历史。
// limit <= 0 表示不限制条数。
func ListOrganizationExchangeRates(organizationId int, limit int) ([]OrganizationExchangeRate, error) {
	query := DB.Where("organization_id = ?", organizationId).Order("effective_at DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var rates []OrganizationExchangeRate
	if err := query.Find(&rates).Error; err != nil {
		return nil, err
	}
	return rates, nil
}

// FindOrganizationExchangeRateByEffectiveAt 精确查找组织某个生效时间的汇率行。
// 未命中返回 (nil, nil)，写入路径据此判断是新增还是收敛到已有行。
func FindOrganizationExchangeRateByEffectiveAt(organizationId int, effectiveAt int64) (*OrganizationExchangeRate, error) {
	var rate OrganizationExchangeRate
	err := DB.Where("organization_id = ? AND effective_at = ?", organizationId, effectiveAt).
		First(&rate).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &rate, nil
}
