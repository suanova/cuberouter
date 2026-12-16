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
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// FindOrganizationBillingPreConsumePriceAnchor 返回会话最初预扣时已经落库的
// 锚定快照。settle 元数据查询瞬时失败后如果 vendor 锚定被改动，后续补偿优先
// 使用这份请求期快照，避免把改动后的锚定永久写到原结算时间。
func FindOrganizationBillingPreConsumePriceAnchor(organizationId, sessionId int) (string, error) {
	if organizationId <= 0 || sessionId <= 0 {
		return "", nil
	}
	var record OrganizationBillingRecord
	err := DB.Select("id", "price_anchor").
		Where("organization_id = ? AND session_id = ? AND record_type = ? AND price_anchor <> ''", organizationId, sessionId, OrganizationBillingRecordTypePreConsume).
		Order("id ASC").
		First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if anchor, err := NormalizeVendorPriceAnchor(record.PriceAnchor); err == nil {
		return anchor, nil
	}
	return "", nil
}

// resolveOrganizationBillingBackfillAnchor 优先使用预扣快照，其次按会话保存的
// 精确 billed model 解析，最后才退回日志/账本里的模型名；避免 Gizmo 等展示名
// 覆盖真实模型的 USD 锚定，也避免延迟补偿读取供应商后续改动的锚定。
func resolveOrganizationBillingBackfillAnchor(priorAnchor, sessionModelName, fallbackModelName string) (string, bool) {
	if strings.TrimSpace(priorAnchor) != "" {
		if anchor, err := NormalizeVendorPriceAnchor(priorAnchor); err == nil {
			return anchor, true
		}
	}
	sessionModelName = strings.TrimSpace(sessionModelName)
	fallbackModelName = strings.TrimSpace(fallbackModelName)
	for _, candidate := range []string{sessionModelName, fallbackModelName} {
		if candidate == "" {
			continue
		}
		anchor, found, err := resolveModelPriceAnchorForSnapshot(candidate)
		if err != nil {
			common.SysError("failed to resolve model price anchor for organization billing backfill: " + err.Error())
			return "", false
		}
		if found {
			return anchor, true
		}
	}
	if sessionModelName != "" || fallbackModelName != "" {
		return VendorPriceAnchorCNY, true
	}
	return "", false
}

// BackfillOrganizationBillingRecordSnapshotTx 在调用方已锁定会话行的事务里补齐
// settle/refund 的定价锚定快照。refund 一律继承 settle 的锚定与 rate_at，并把
// created_at 抬到不小于 rate_at；历史行（rate_at = 0）保持原样。返回是否有行被修改。
func BackfillOrganizationBillingRecordSnapshotTx(tx *gorm.DB, organizationId, sessionId int, priceAnchor string, priceAnchorResolved bool) (bool, error) {
	if tx == nil || organizationId <= 0 || sessionId <= 0 {
		return false, nil
	}
	var settleRecord OrganizationBillingRecord
	err := tx.Where("organization_id = ? AND session_id = ? AND record_type = ?", organizationId, sessionId, OrganizationBillingRecordTypeSettle).
		First(&settleRecord).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if !priceAnchorResolved {
			return false, nil
		}
		result := tx.Model(&OrganizationBillingRecord{}).
			Where("organization_id = ? AND session_id = ? AND record_type = ? AND rate_at > 0 AND (price_anchor = '' OR price_anchor IS NULL)", organizationId, sessionId, OrganizationBillingRecordTypeRefund).
			UpdateColumn("price_anchor", priceAnchor)
		if result.Error != nil {
			return false, fmt.Errorf("backfill refund snapshot: %w", result.Error)
		}
		return result.RowsAffected > 0, nil
	}
	if err != nil {
		return false, fmt.Errorf("load settle record: %w", err)
	}
	if settleRecord.RateAt <= 0 {
		return false, nil
	}
	changed := false
	if settleRecord.PriceAnchor == "" {
		if !priceAnchorResolved {
			return false, nil
		}
		result := tx.Model(&OrganizationBillingRecord{}).
			Where("id = ? AND rate_at > 0 AND (price_anchor = '' OR price_anchor IS NULL)", settleRecord.Id).
			UpdateColumn("price_anchor", priceAnchor)
		if result.Error != nil {
			return false, fmt.Errorf("backfill settle snapshot: %w", result.Error)
		}
		if result.RowsAffected > 0 {
			changed = true
			settleRecord.PriceAnchor = priceAnchor
		} else {
			var current OrganizationBillingRecord
			if err := tx.Select("id", "price_anchor").First(&current, settleRecord.Id).Error; err != nil {
				return false, fmt.Errorf("reload settle snapshot: %w", err)
			}
			settleRecord.PriceAnchor = current.PriceAnchor
		}
	}
	if settleRecord.PriceAnchor == "" {
		return changed, nil
	}
	result := tx.Model(&OrganizationBillingRecord{}).
		Where("organization_id = ? AND session_id = ? AND record_type = ?", organizationId, sessionId, OrganizationBillingRecordTypeRefund).
		UpdateColumns(map[string]any{
			"price_anchor": settleRecord.PriceAnchor,
			"rate_at":      settleRecord.RateAt,
			"created_at":   gorm.Expr("CASE WHEN created_at < ? THEN ? ELSE created_at END", settleRecord.RateAt, settleRecord.RateAt),
		})
	if result.Error != nil {
		return false, fmt.Errorf("inherit refund snapshot: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		changed = true
	}
	return changed, nil
}

type pendingOrganizationBillingRecordSnapshot struct {
	OrganizationId int
	SessionId      int
	ModelName      string
}

// RepairPendingOrganizationBillingRecordSnapshots 持久化补偿尚未写入锚定或
// settle/refund 快照不一致的新账本记录。历史行（rate_at = 0 且无新 settle）不匹配，
// 不会被追溯改写；瞬时元数据查询失败的行保持原样留待下次重试。
func RepairPendingOrganizationBillingRecordSnapshots(batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 100
	}
	repaired := 0
	lastOrgId, lastSessionId := 0, 0
	for {
		var pending []pendingOrganizationBillingRecordSnapshot
		query := DB.Model(&OrganizationBillingRecord{}).
			Select("organization_id, session_id, COALESCE(MAX(model_name), '') AS model_name").
			Where("session_id > 0").
			Where(`(
				(record_type = ? AND rate_at > 0 AND (price_anchor = '' OR price_anchor IS NULL))
				OR (record_type = ? AND (
					((price_anchor = '' OR price_anchor IS NULL) AND rate_at > 0)
					OR EXISTS (
						SELECT 1 FROM organization_billing_records s
						WHERE s.organization_id = organization_billing_records.organization_id
							AND s.session_id = organization_billing_records.session_id
							AND s.record_type = ?
							AND s.rate_at > 0
							AND (
								organization_billing_records.price_anchor IS NULL
								OR organization_billing_records.price_anchor <> s.price_anchor
								OR organization_billing_records.rate_at <> s.rate_at
								OR organization_billing_records.created_at < s.rate_at
							)
					)
				))
			)`, OrganizationBillingRecordTypeSettle, OrganizationBillingRecordTypeRefund, OrganizationBillingRecordTypeSettle).
			Group("organization_id, session_id").
			Order("organization_id ASC, session_id ASC").
			Limit(batchSize)
		if lastOrgId > 0 || lastSessionId > 0 {
			query = query.Where("organization_id > ? OR (organization_id = ? AND session_id > ?)", lastOrgId, lastOrgId, lastSessionId)
		}
		if err := query.Scan(&pending).Error; err != nil {
			return repaired, err
		}
		if len(pending) == 0 {
			break
		}
		for _, item := range pending {
			lastOrgId, lastSessionId = item.OrganizationId, item.SessionId
			sessionModelName := ""
			var session OrganizationBillingSession
			err := DB.Select("id", "model_name").Where("id = ? AND organization_id = ?", item.SessionId, item.OrganizationId).First(&session).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				common.SysError("failed to load organization billing session for snapshot repair: " + err.Error())
				continue
			}
			if err == nil {
				sessionModelName = session.ModelName
			}
			priorAnchor, err := FindOrganizationBillingPreConsumePriceAnchor(item.OrganizationId, item.SessionId)
			if err != nil {
				common.SysError("failed to load pre-consume price anchor for snapshot repair: " + err.Error())
			}
			anchor, anchorResolved := resolveOrganizationBillingBackfillAnchor(priorAnchor, sessionModelName, item.ModelName)
			changed := false
			err = DB.Transaction(func(tx *gorm.DB) error {
				var session OrganizationBillingSession
				if err := LockForUpdate(tx).Where("id = ? AND organization_id = ?", item.SessionId, item.OrganizationId).First(&session).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return nil
					}
					return err
				}
				var backfillErr error
				changed, backfillErr = BackfillOrganizationBillingRecordSnapshotTx(tx, item.OrganizationId, item.SessionId, anchor, anchorResolved)
				return backfillErr
			})
			if err != nil {
				common.SysError("failed to repair organization billing record snapshot: " + err.Error())
				continue
			}
			if changed {
				repaired++
			}
		}
		if len(pending) < batchSize {
			break
		}
	}
	return repaired, nil
}
