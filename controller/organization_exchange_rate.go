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
	"encoding/json"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// updateOrganizationExchangeRateRequest 用 RawMessage 接 rate，才能区分三种形态：
// 字段缺省（400，rate 必填）、显式 null（跟随站点汇率）、数字（校验范围后写入）。
type updateOrganizationExchangeRateRequest struct {
	Rate        json.RawMessage `json:"rate"`
	EffectiveAt *int64          `json:"effective_at"`
}

func writeOrganizationExchangeRateBadRequest(c *gin.Context, key string) {
	c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": common.TranslateMessage(c, key)})
}

// GetOrganizationExchangeRate 读取组织当前的结算汇率与历史时间轴
func GetOrganizationExchangeRate(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	view, err := service.GetOrganizationExchangeRate(c.GetInt("id"), organizationId, organizationAccessMode(c))
	if err != nil {
		writeOrganizationError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

// UpdateOrganizationExchangeRate 写入一条汇率生效记录（rate 为 null 即跟随站点汇率）
func UpdateOrganizationExchangeRate(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	var req updateOrganizationExchangeRateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeOrganizationExchangeRateBadRequest(c, i18n.MsgInvalidParams)
		return
	}
	request := service.UpdateOrganizationExchangeRateRequest{EffectiveAt: req.EffectiveAt}
	switch common.GetJsonType(req.Rate) {
	case "unknown":
		writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRateRequired)
		return
	case "null":
		request.Rate = nil
	case "number":
		var rate float64
		if err := common.Unmarshal(req.Rate, &rate); err != nil {
			writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRateRange)
			return
		}
		request.Rate = &rate
	default:
		writeOrganizationExchangeRateBadRequest(c, i18n.MsgInvalidParams)
		return
	}
	err := service.UpdateOrganizationExchangeRate(c.GetInt("id"), organizationId, organizationAccessMode(c), request, organizationAuditRequestMetadata(c))
	if err != nil {
		switch {
		case errors.Is(err, service.ErrOrganizationExchangeRateRange):
			writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRateRange)
		case errors.Is(err, service.ErrOrganizationExchangeRatePast):
			writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRatePast)
		case errors.Is(err, service.ErrOrganizationExchangeRateTime):
			writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRateTime)
		case errors.Is(err, service.ErrOrganizationExchangeRateEffective):
			writeOrganizationExchangeRateBadRequest(c, i18n.MsgOrganizationExchangeRateEffective)
		default:
			writeOrganizationError(c, err)
		}
		return
	}
	common.ApiSuccess(c, nil)
}
