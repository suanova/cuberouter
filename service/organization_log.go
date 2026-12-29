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
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

type OrganizationLogListRequest struct {
	Offset            int
	Limit             int
	ResponsibleUserId int
	TokenId           int
	Type              int
	TokenName         string
	ResponsibleName   string
	ModelName         string
	Group             string
	RequestId         string
	UpstreamRequestId string
	StartTimestamp    int64
	EndTimestamp      int64
}

type OrganizationLogStats struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

func ListOrganizationLogs(operatorUserId, organizationId int, accessMode string, req OrganizationLogListRequest) ([]*model.Log, int64, error) {
	if req.Limit <= 0 {
		req.Limit = 20
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	var total int64
	logs := make([]*model.Log, 0)
	err := forEachOrganizationLogBatch(operatorUserId, organizationId, accessMode, req, false, func(tx *gorm.DB) error {
		var count int64
		if err := tx.Session(&gorm.Session{}).Count(&count).Error; err != nil {
			return err
		}
		total += count
		if int64(req.Offset) >= count {
			req.Offset -= int(count)
			return nil
		}
		if len(logs) == req.Limit {
			return nil
		}
		var page []*model.Log
		order := "id DESC"
		if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
			order = "created_at DESC, responsible_user_id DESC, request_id DESC"
		}
		if err := tx.Order(order).Limit(req.Limit - len(logs)).Offset(req.Offset).Find(&page).Error; err != nil {
			return err
		}
		logs = append(logs, page...)
		req.Offset = 0
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	for _, log := range logs {
		if accessMode != OrganizationAccessModeAdmin {
			log.Other = model.StripUserHiddenLogFields(log.Other)
			log.Other = model.StripOrganizationRawErrorFields(log.Other)
			// Error log content embeds the same raw upstream error text, so it
			// stays hidden from non-platform-admin organization readers.
			if log.Type == model.LogTypeError {
				log.Content = ""
			}
		}
		model.NormalizeLogScope(log)
	}
	if err := hydrateOrganizationLogResponsibleUsers(logs); err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

func hydrateOrganizationLogResponsibleUsers(logs []*model.Log) error {
	if len(logs) == 0 {
		return nil
	}
	responsibleUserIds := make([]int, 0, len(logs))
	seen := map[int]bool{}
	for _, log := range logs {
		if log == nil {
			continue
		}
		if log.ResponsibleUsername == "" && log.Username != "" {
			log.ResponsibleUsername = log.Username
		}
		if log.ResponsibleDisplayName == "" && log.ResponsibleName != "" {
			log.ResponsibleDisplayName = log.ResponsibleName
		}
		if log.ResponsibleUsername != "" && log.ResponsibleDisplayName != "" {
			continue
		}
		if log.ResponsibleUserId <= 0 || seen[log.ResponsibleUserId] {
			continue
		}
		seen[log.ResponsibleUserId] = true
		responsibleUserIds = append(responsibleUserIds, log.ResponsibleUserId)
	}
	if len(responsibleUserIds) == 0 {
		return nil
	}
	var users []model.User
	if err := model.DB.Select("id", "username", "display_name").Where("id IN ?", responsibleUserIds).Find(&users).Error; err != nil {
		return err
	}
	userById := make(map[int]model.User, len(users))
	for _, user := range users {
		userById[user.Id] = user
	}
	for _, log := range logs {
		if log.ResponsibleUsername != "" && log.ResponsibleDisplayName != "" {
			continue
		}
		user, ok := userById[log.ResponsibleUserId]
		if !ok {
			continue
		}
		if log.ResponsibleUsername == "" {
			log.ResponsibleUsername = user.Username
		}
		if log.ResponsibleDisplayName == "" {
			log.ResponsibleDisplayName = user.DisplayName
		}
	}
	return nil
}

func GetOrganizationLogStats(operatorUserId, organizationId int, accessMode string, req OrganizationLogListRequest) (OrganizationLogStats, error) {
	var stats OrganizationLogStats
	err := forEachOrganizationLogBatch(operatorUserId, organizationId, accessMode, req, false, func(tx *gorm.DB) error {
		var row OrganizationLogStats
		tx = tx.Where("type = ?", model.LogTypeConsume)
		if err := tx.Select("COALESCE(SUM(quota), 0) AS quota").Scan(&row).Error; err != nil {
			return err
		}
		stats.Quota += row.Quota
		return nil
	})
	if err != nil {
		return OrganizationLogStats{}, err
	}
	err = forEachOrganizationLogBatch(operatorUserId, organizationId, accessMode, req, true, func(tx *gorm.DB) error {
		var row OrganizationLogStats
		tx = tx.Where("type = ?", model.LogTypeConsume)
		if err := tx.Select("COUNT(*) AS rpm, COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) AS tpm").Scan(&row).Error; err != nil {
			return err
		}
		stats.Rpm += row.Rpm
		stats.Tpm += row.Tpm
		return nil
	})
	if err != nil {
		return OrganizationLogStats{}, err
	}
	return stats, nil
}

func forEachOrganizationLogBatch(operatorUserId, organizationId int, accessMode string, req OrganizationLogListRequest, realtime bool, visit func(*gorm.DB) error) error {
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return err
	}
	tx := model.LOG_DB.Model(&model.Log{})
	tx = tx.Where("billing_account_type = ? AND billing_account_id = ? AND organization_id = ?", model.AccountContextTypeOrganization, organizationId, organizationId)
	// Type=8 rows are internal usage-accounting records and stay hidden from
	// every log list, matching the admin and user log queries.
	tx = tx.Where("type <> ?", model.LogTypeUsageFailure)
	filters := model.LogTextFilters{
		ModelName: req.ModelName, TokenName: req.TokenName, Group: req.Group,
		RequestID: req.RequestId, UpstreamRequestID: req.UpstreamRequestId,
	}
	var responsibleName string
	if !actor.Capabilities.CanViewOrganizationWideData {
		tx = tx.Where("responsible_user_id = ?", operatorUserId)
	} else if req.ResponsibleUserId > 0 {
		tx = tx.Where("responsible_user_id = ?", req.ResponsibleUserId)
	} else {
		responsibleName = req.ResponsibleName
	}
	if req.Type != model.LogTypeUnknown {
		tx = tx.Where("type = ?", req.Type)
	}
	if req.TokenId > 0 {
		tx = tx.Where("token_id = ?", req.TokenId)
	}
	if realtime {
		tx = tx.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())
	} else {
		if req.StartTimestamp > 0 {
			tx = tx.Where("created_at >= ?", req.StartTimestamp)
		}
		if req.EndTimestamp > 0 {
			tx = tx.Where("created_at <= ?", req.EndTimestamp)
		}
	}
	tx, err = filters.Apply(tx)
	if err != nil {
		return err
	}
	return model.ForEachResponsibleLogBatch(tx, responsibleName, visit)
}
