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
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func GetModelPricing(c *gin.Context) {
	name := strings.TrimSpace(c.Query("model"))
	if name == "" {
		common.ApiErrorMsg(c, "Model name is required")
		return
	}
	data, err := model.GetModelPricing(name)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

func UpdateModelPricing(c *gin.Context) {
	var change model.ModelPricing
	if err := common.DecodeJsonStrict(c.Request.Body, &change); err != nil {
		common.ApiErrorMsg(c, "Invalid model pricing")
		return
	}
	if err := validateModelPricing(change); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := model.UpdateModelPricing(change)
	if errors.Is(err, model.ErrPricingConflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "option.update", map[string]interface{}{"key": "model-pricing", "model": result.Name})
	common.ApiSuccess(c, result)
}

func validateModelPricing(change model.ModelPricing) error {
	invalid := errors.New("Invalid model pricing")
	if change.Name == "" || change.Name != strings.TrimSpace(change.Name) || change.Version == "" {
		return invalid
	}
	values := change.Values
	// Each submit replaces exactly one pricing mode. An empty price is not
	// a delete action, and an explicit zero is valid for free models.
	if raw, ok := values["billing_setting.billing_expr"]; ok {
		var expr, mode string
		if len(values) != 2 || common.Unmarshal(values["billing_setting.billing_mode"], &mode) != nil ||
			mode != "tiered_expr" || common.Unmarshal(raw, &expr) != nil || strings.TrimSpace(expr) == "" {
			return invalid
		}
		return validateModelBillingExpression(jsplugin.DefaultRegistry.Generation(), change.Name, expr)
	}
	if raw, ok := values["ImagePrice"]; ok {
		var table ratio_setting.ImagePriceTable
		if len(values) != 1 || common.Unmarshal(raw, &table) != nil {
			return invalid
		}
		return ratio_setting.ValidateImagePriceMap(map[string]*ratio_setting.ImagePriceTable{change.Name: &table})
	}
	if raw, ok := values["VideoPrice"]; ok {
		var table ratio_setting.VideoPriceTable
		if len(values) != 1 || common.Unmarshal(raw, &table) != nil {
			return invalid
		}
		return ratio_setting.ValidateVideoPriceMap(map[string]*ratio_setting.VideoPriceTable{change.Name: &table})
	}
	if _, fixed := values["ModelPrice"]; fixed {
		if len(values) != 1 {
			return invalid
		}
	} else if _, base := values["ModelRatio"]; !base {
		return invalid
	}
	for key, raw := range values {
		switch key {
		case "ModelPrice", "ModelRatio", "CompletionRatio", "CacheRatio", "CreateCacheRatio",
			"ImageRatio", "AudioRatio", "AudioCompletionRatio":
			var number *float64
			if common.Unmarshal(raw, &number) != nil || number == nil || *number < 0 {
				return invalid
			}
			if key == "CompletionRatio" {
				if locked := model.LockedCompletionRatio(change.Name); locked != nil && *number != *locked {
					return invalid
				}
			}
		default:
			return invalid
		}
	}
	return nil
}
