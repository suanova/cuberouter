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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type assetProviderConfigValidateRequest struct {
	Value string `json:"value"`
}

// ValidateAssetProviderConfig validates a candidate AssetProviderChannels
// option value without saving it and returns the same warnings logged at startup.
func ValidateAssetProviderConfig(c *gin.Context) {
	var request assetProviderConfigValidateRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid request body",
		})
		return
	}
	warnings := service.AssetProviderConfigWarningsJSON(request.Value)
	if warnings == nil {
		warnings = []string{}
	}
	common.ApiSuccess(c, gin.H{"warnings": warnings})
}
