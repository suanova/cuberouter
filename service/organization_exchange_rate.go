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
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm"
)

// 组织结算汇率的写入校验错误。控制器按类型映射为 400 文案，其余错误走组织通用错误通道。
var (
	ErrOrganizationExchangeRateRequired  = errors.New("organization exchange rate is required")
	ErrOrganizationExchangeRateRange     = errors.New("organization exchange rate must be greater than 0 and at most 1000")
	ErrOrganizationExchangeRatePast      = errors.New("organization exchange rate effective_at must not be in the past")
	ErrOrganizationExchangeRateTime      = errors.New("organization exchange rate effective_at is invalid")
	ErrOrganizationExchangeRateEffective = errors.New("organization exchange rate effective_at is already effective")
)

const organizationExchangeRateMax = 1000

// organizationExchangeRateNow 是汇率服务读取当前时间的入口（测试可替换以覆盖同秒/等锁边界）。
var organizationExchangeRateNow = common.GetTimestamp

// OrganizationExchangeRateHistoryItem 是历史时间轴上的一行。Scheduled 标记尚未生效的
// 预约行（effective_at > 当前时刻）。
type OrganizationExchangeRateHistoryItem struct {
	EffectiveAt int64    `json:"effective_at"`
	Rate        *float64 `json:"rate"`
	CreatedBy   int      `json:"created_by"`
	CreatedAt   int64    `json:"created_at"`
	Scheduled   bool     `json:"scheduled"`
}

// OrganizationExchangeRateView 是组织汇率设置卡片的数据快照：
// ConfiguredRate 是当前生效行的自定义值（nil = 跟随站点汇率），
// EffectiveRate 是当前实际生效的汇率（跟随站点时等于 SiteExchangeRate）。
type OrganizationExchangeRateView struct {
	SiteExchangeRate float64                               `json:"site_exchange_rate"`
	ConfiguredRate   *float64                              `json:"configured_rate"`
	EffectiveRate    float64                               `json:"effective_rate"`
	EffectiveAt      int64                                 `json:"effective_at"`
	History          []OrganizationExchangeRateHistoryItem `json:"history"`
}

// UpdateOrganizationExchangeRateRequest 写入一条汇率生效记录。Rate 为 nil 表示从
// EffectiveAt 起跟随站点汇率；EffectiveAt 为 nil 时取服务端当前时间。
type UpdateOrganizationExchangeRateRequest struct {
	Rate        *float64 `json:"rate"`
	EffectiveAt *int64   `json:"effective_at"`
}

// ResolveOrganizationExchangeRateAt 解析组织在 at 时刻生效的自定义汇率。
// 返回 nil 表示跟随站点汇率（没有生效行，或最近一行的 rate 为 NULL）。
func ResolveOrganizationExchangeRateAt(organizationId int, at int64) (*float64, error) {
	if organizationId <= 0 {
		return nil, errors.New("invalid organization request")
	}
	row, err := model.GetOrganizationExchangeRateAt(organizationId, at)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Rate == nil {
		return nil, nil
	}
	return row.Rate, nil
}

// GetOrganizationExchangeRate 读取组织当前的结算汇率视图与历史时间轴。
// 历史按生效时间升序返回（写入顺序是倒序，这里反转）。
func GetOrganizationExchangeRate(operatorUserId, organizationId int, accessMode string) (*OrganizationExchangeRateView, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return nil, err
	}
	if !actor.Capabilities.CanViewOrganization {
		return nil, errors.New("permission denied")
	}
	now := organizationExchangeRateNow()
	siteRate := operation_setting.GetUSDExchangeRate()
	view := &OrganizationExchangeRateView{
		SiteExchangeRate: siteRate,
		EffectiveRate:    siteRate,
		History:          []OrganizationExchangeRateHistoryItem{},
	}
	configured, err := model.GetOrganizationExchangeRateAt(organizationId, now)
	if err != nil {
		return nil, err
	}
	if configured != nil {
		view.EffectiveAt = configured.EffectiveAt
		if configured.Rate != nil {
			view.ConfiguredRate = configured.Rate
			view.EffectiveRate = *configured.Rate
		}
	}
	rows, err := model.ListOrganizationExchangeRates(organizationId, 100)
	if err != nil {
		return nil, err
	}
	for index := len(rows) - 1; index >= 0; index-- {
		row := rows[index]
		view.History = append(view.History, OrganizationExchangeRateHistoryItem{
			EffectiveAt: row.EffectiveAt,
			Rate:        row.Rate,
			CreatedBy:   row.CreatedBy,
			CreatedAt:   row.CreatedAt,
			Scheduled:   row.EffectiveAt > now,
		})
	}
	return view, nil
}

// UpdateOrganizationExchangeRate 按 (organization_id, effective_at) upsert 一条汇率生效记录，
// 并记录组织审计。组织管理员不能回填过去时间；平台管理员可以（纠错路径）。
// 汇率只影响组织↔成员的展示与结算视角，不进入任何计费公式。
func UpdateOrganizationExchangeRate(operatorUserId, organizationId int, accessMode string, req UpdateOrganizationExchangeRateRequest, metadata ...OrganizationAuditRequestMetadata) error {
	if operatorUserId <= 0 || organizationId <= 0 {
		return errors.New("invalid organization request")
	}
	if req.Rate != nil && (math.IsNaN(*req.Rate) || math.IsInf(*req.Rate, 0) || *req.Rate <= 0 || *req.Rate > organizationExchangeRateMax) {
		return ErrOrganizationExchangeRateRange
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return err
	}
	if !actor.Capabilities.CanManageOrganizationExchangeRate {
		return errors.New("permission denied")
	}
	return model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageOrganizationExchangeRate)
		if err != nil {
			return err
		}
		// 平台管理员豁免必须在事务内按最新角色判断：组织 owner 在等锁期间被降级后
		// 不能继续享受回填/覆盖历史行的豁免。
		operatorPlatformRole, err := getUserRoleWithTx(tx, operatorUserId)
		if err != nil {
			return err
		}
		isPlatformAdmin := operatorPlatformRole >= common.RoleAdminUser
		for {
			now := organizationExchangeRateNow()
			effectiveAt := now
			if req.EffectiveAt != nil {
				effectiveAt = *req.EffectiveAt
			}
			if effectiveAt <= 0 {
				return ErrOrganizationExchangeRateTime
			}
			// 同一 (organization_id, effective_at) 的重复提交收敛到同一行：先锁住已有行
			// 再决定更新还是新增，并发提交由唯一索引兜底报重复键。
			var current model.OrganizationExchangeRate
			lockErr := model.LockForUpdate(tx).
				Where("organization_id = ? AND effective_at = ?", organizationId, effectiveAt).
				First(&current).Error
			found := lockErr == nil
			if lockErr != nil && !errors.Is(lockErr, gorm.ErrRecordNotFound) {
				return lockErr
			}
			// 锁等待可能跨过生效时刻：用拿到锁之后的最新时间做越界/只读判断；
			// 缺省生效时间也以最新时间为准，避免默认值变成“回溯插入”。
			freshNow := organizationExchangeRateNow()
			if req.EffectiveAt == nil && freshNow != effectiveAt {
				continue
			}
			if !isPlatformAdmin && effectiveAt < freshNow {
				return ErrOrganizationExchangeRatePast
			}
			var before any
			if found {
				// 组织管理员不能改写已生效的行（包括同一 Unix 秒内的重复提交），
				// 否则该秒内已发生用量的结算汇率会被追溯改动；平台管理员纠错可覆盖。
				if !isPlatformAdmin && current.EffectiveAt <= freshNow {
					return ErrOrganizationExchangeRateEffective
				}
				before = map[string]any{"effective_at": current.EffectiveAt, "rate": current.Rate}
				current.Rate = req.Rate
				current.CreatedBy = operatorUserId
				current.UpdatedAt = freshNow
				if err := tx.Model(&current).Select("rate", "created_by", "updated_at").Updates(&current).Error; err != nil {
					return err
				}
			} else {
				row := &model.OrganizationExchangeRate{
					OrganizationId: organizationId,
					EffectiveAt:    effectiveAt,
					Rate:           req.Rate,
					CreatedBy:      operatorUserId,
					CreatedAt:      freshNow,
					UpdatedAt:      freshNow,
				}
				if err := tx.Create(row).Error; err != nil {
					return err
				}
			}
			after := map[string]any{"effective_at": effectiveAt, "rate": req.Rate}
			return recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionExchangeRateUpdate, "organization", organizationId, before, after, organizationAuditReasonExchangeRateUpdate, metadata...)
		}
	})
}
