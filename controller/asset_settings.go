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
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

type assetLibraryConfigRequest struct {
	AssetProviderChannels string `json:"AssetProviderChannels"`
}

// GetAssetLibraryConfig returns the raw AssetProviderChannels option for the
// administrator asset library settings page.
func GetAssetLibraryConfig(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	raw := ""
	if common.OptionMap != nil {
		raw = common.OptionMap[setting.AssetProviderChannelsKey]
	}
	common.OptionMapRWMutex.RUnlock()
	common.ApiSuccess(c, gin.H{"AssetProviderChannels": raw})
}

// UpdateAssetLibraryConfig persists a validated AssetProviderChannels value.
func UpdateAssetLibraryConfig(c *gin.Context) {
	var request assetLibraryConfigRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid request body",
		})
		return
	}
	if _, err := setting.ParseAssetProviderChannels(request.AssetProviderChannels); err != nil {
		common.ApiErrorMsg(c, "invalid AssetProviderChannels: "+err.Error())
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{
		setting.AssetProviderChannelsKey: request.AssetProviderChannels,
	}); err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	common.ApiSuccess(c, gin.H{"AssetProviderChannels": request.AssetProviderChannels})
}

// ValidateAssetLibraryConfig validates a candidate AssetProviderChannels value
// without saving it and returns the same warnings logged at startup.
func ValidateAssetLibraryConfig(c *gin.Context) {
	var request assetLibraryConfigRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid request body",
		})
		return
	}
	warnings := service.AssetProviderConfigWarningsJSON(request.AssetProviderChannels)
	if warnings == nil {
		warnings = []string{}
	}
	common.ApiSuccess(c, gin.H{"warnings": warnings})
}
