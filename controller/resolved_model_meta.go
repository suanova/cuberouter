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
	"github.com/gin-gonic/gin"
)

type modelMetaTarget struct {
	ModelName string `form:"model_name" json:"model_name" binding:"required,max=255"`
	ChannelID int    `form:"channel_id" json:"channel_id" binding:"min=0"`
}

func modelMetaError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrModelMetaConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, model.ErrDuplicateModelMeta):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "duplicate_model_metadata", "message": err.Error()})
	default:
		common.ApiError(c, err)
	}
}

func ResolveModelMeta(c *gin.Context) {
	var input modelMetaTarget
	if err := c.ShouldBindQuery(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	name := strings.TrimSpace(input.ModelName)
	if name == "" || strings.Contains(name, ",") {
		common.ApiErrorMsg(c, "Invalid model name")
		return
	}
	data, err := model.ResolveModelMeta(name, input.ChannelID)
	if err != nil {
		modelMetaError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

func SaveResolvedModelMeta(c *gin.Context) {
	var input struct {
		modelMetaTarget
		Version string                 `json:"version" binding:"required"`
		Changes model.ModelMetaChanges `json:"changes"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	name := strings.TrimSpace(input.ModelName)
	if name == "" || len([]rune(name)) > 128 || strings.Contains(name, ",") {
		common.ApiErrorMsg(c, "Invalid model name")
		return
	}
	if endpoints := input.Changes.Endpoints; endpoints != nil && strings.TrimSpace(*endpoints) != "" {
		var config map[string]any
		if err := common.UnmarshalJsonStr(*endpoints, &config); err != nil || config == nil {
			common.ApiErrorMsg(c, "Invalid endpoint configuration")
			return
		}
		for key, value := range config {
			path, _ := value.(string)
			if entry, ok := value.(map[string]any); ok {
				path, _ = entry["path"].(string)
			}
			if strings.TrimSpace(key) == "" || !strings.HasPrefix(path, "/") {
				common.ApiErrorMsg(c, "Invalid endpoint configuration")
				return
			}
		}
	}
	data, err := model.SaveResolvedModelMeta(name, input.ChannelID, input.Version, input.Changes)
	if err != nil {
		modelMetaError(c, err)
		return
	}
	model.RefreshPricing()
	common.ApiSuccess(c, data)
}
