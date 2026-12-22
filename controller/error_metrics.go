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
	"net/http"
	"strconv"
	"strings"

	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/gin-gonic/gin"
)

// GetErrorMetrics returns the error monitoring series and breakdown
// (GET /api/error-metrics?hours=&node=&channel_id=&model=, AdminAuth).
func GetErrorMetrics(c *gin.Context) {
	hours := parseHoursParam(c.Query("hours"), 24)
	var channelId int64
	if raw := strings.TrimSpace(c.Query("channel_id")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			channelId = parsed
		}
	}
	result, err := perfmetrics.QueryErrors(perfmetrics.ErrorQueryParams{
		Hours:     hours,
		Node:      strings.TrimSpace(c.Query("node")),
		ChannelId: channelId,
		Model:     strings.TrimSpace(c.Query("model")),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}
