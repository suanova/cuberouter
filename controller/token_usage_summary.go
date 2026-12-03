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
package controller

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// maxTokenUsageSummaryIDs bounds the IN list built from the query parameter.
const maxTokenUsageSummaryIDs = 100

// parseTokenUsageSummaryIDs parses the comma-separated token_ids query
// parameter, removes duplicates while keeping the first-seen order, and writes
// the matching i18n error itself when the input is invalid.
func parseTokenUsageSummaryIDs(c *gin.Context) ([]int, bool) {
	parts := strings.Split(c.Query("token_ids"), ",")
	ids := make([]int, 0, len(parts))
	seen := make(map[int]struct{}, len(parts))
	for _, part := range parts {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return nil, false
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) > maxTokenUsageSummaryIDs {
		common.ApiErrorI18n(c, i18n.MsgBatchTooMany, map[string]any{"Max": maxTokenUsageSummaryIDs})
		return nil, false
	}
	return ids, true
}

// GetSelfTokenUsageSummary returns today's and the last 30 days' spend for the
// caller's visible keys.
func GetSelfTokenUsageSummary(c *gin.Context) {
	ids, ok := parseTokenUsageSummaryIDs(c)
	if !ok {
		return
	}
	items, err := service.GetSelfTokenUsageSummary(c.GetInt("id"), ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items})
}

// AdminTokenUsageSummary returns today's and the last 30 days' spend for the
// personal keys visible to the administrator.
func AdminTokenUsageSummary(c *gin.Context) {
	ids, ok := parseTokenUsageSummaryIDs(c)
	if !ok {
		return
	}
	items, err := service.GetAdminTokenUsageSummary(adminTokenOperator(c), ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items})
}
