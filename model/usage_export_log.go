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

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UsageExportLogRow is one raw usage log row streamed for export line-item
// breakdown. Its scope fields mirror the matching aggregate loader so the
// service layer can key raw lines back to the aggregate usage groups.
type UsageExportLogRow struct {
	Id                 int `gorm:"column:id;primaryKey"`
	CreatedAt          int64
	Type               int
	UsageSource        string
	Outcome            string
	BillingAccountType string
	OrganizationID     int
	OrganizationName   string
	ResponsibleUserID  int
	TokenID            int
	TokenName          string
	ModelName          string
	PromptTokens       int
	CompletionTokens   int
	CacheTokens        int
	Quota              int
	DiscountRatio      float64
	Other              string
}

const usageExportLogBaseColumns = "id, created_at, type, " +
	"COALESCE(usage_source,'') AS usage_source, " +
	"COALESCE(outcome,'') AS outcome, " +
	"COALESCE(billing_account_type,'') AS billing_account_type, " +
	"COALESCE(organization_id,0) AS organization_id, " +
	"COALESCE(organization_name,'') AS organization_name, " +
	"COALESCE(token_id,0) AS token_id, " +
	"COALESCE(token_name,'') AS token_name, " +
	"COALESCE(model_name,'') AS model_name, " +
	"COALESCE(prompt_tokens,0) AS prompt_tokens, " +
	"COALESCE(completion_tokens,0) AS completion_tokens, " +
	"COALESCE(cache_tokens,0) AS cache_tokens, " +
	"COALESCE(quota,0) AS quota, " +
	"COALESCE(discount_ratio,0) AS discount_ratio, " +
	"COALESCE(other,'') AS other"

// UsageBucketKey mirrors the SQL FLOOR((created_at + offset) / bucketSeconds)
// used by the usage aggregate loaders.
func UsageBucketKey(ts, bucketSeconds int64) int64 {
	if bucketSeconds <= 0 {
		bucketSeconds = SelfUsageDaySeconds
	}
	return (ts + int64(localUTCOffsetSeconds())) / bucketSeconds
}

func streamUsageExportLogs(query *gorm.DB, fn func(UsageExportLogRow) error) error {
	var rows []UsageExportLogRow
	err := query.FindInBatches(&rows, 1000, func(_ *gorm.DB, _ int) error {
		for i := range rows {
			if err := fn(rows[i]); err != nil {
				return err
			}
		}
		return nil
	}).Error
	if err != nil {
		common.SysError("failed to stream usage export logs: " + err.Error())
		return errors.New("查询用量失败")
	}
	return nil
}

// StreamSelfUsageExportLogs streams the caller's usage logs matching the self
// aggregate scope. The responsible user dimension is intentionally left zero,
// matching GetSelfUsageLogRowsByBucket.
func StreamSelfUsageExportLogs(actorUserId int, startTs, endTs int64, fn func(UsageExportLogRow) error) error {
	if actorUserId <= 0 {
		return errors.New("用户 ID 无效")
	}
	query := LOG_DB.Table("logs").
		Select(usageExportLogBaseColumns).
		Where("actor_user_id = ?", actorUserId)
	query = applySelfUsageLogRowConditions(query, startTs, endTs)
	return streamUsageExportLogs(query, fn)
}

// StreamOrganizationUsageExportLogs streams the organization's usage logs
// matching the organization aggregate scope.
func StreamOrganizationUsageExportLogs(organizationId, responsibleUserId int, startTs, endTs int64, fn func(UsageExportLogRow) error) error {
	if organizationId <= 0 {
		return errors.New("组织 ID 无效")
	}
	query := LOG_DB.Table("logs").
		Select(usageExportLogBaseColumns+", COALESCE(responsible_user_id,0) AS responsible_user_id").
		Where("billing_account_type = ? AND billing_account_id = ? AND organization_id = ?",
			AccountContextTypeOrganization, organizationId, organizationId)
	if responsibleUserId > 0 {
		query = query.Where("responsible_user_id = ?", responsibleUserId)
	}
	query = applySelfUsageLogRowConditions(query, startTs, endTs)
	return streamUsageExportLogs(query, fn)
}

// StreamSiteUsageExportLogs streams site-wide usage logs matching the site
// aggregate scope; the actor dimension is exposed as responsible_user_id to
// match GetSiteUsageLogRowsByBucket.
func StreamSiteUsageExportLogs(filter SiteUsageFilter, startTs, endTs int64, fn func(UsageExportLogRow) error) error {
	query := LOG_DB.Table("logs").
		Select(usageExportLogBaseColumns + ", COALESCE(actor_user_id,0) AS responsible_user_id")
	query = filter.apply(query)
	query = applySelfUsageLogRowConditions(query, startTs, endTs)
	return streamUsageExportLogs(query, fn)
}
