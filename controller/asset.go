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
	"context"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type createAssetGroupRequest struct {
	Name      string `json:"name"`
	LibraryID string `json:"library_id"`
}

type submitAssetRequest struct {
	GroupID      string                     `json:"group_id"`
	URL          string                     `json:"url"`
	AssetType    string                     `json:"asset_type"`
	Name         string                     `json:"name"`
	LibraryID    string                     `json:"library_id"`
	AuthMaterial *service.AssetAuthMaterial `json:"auth_material"`
}

func assetScopedContext(c *gin.Context, explicitLibraryID string) context.Context {
	return service.WithAssetRequestScope(c.Request.Context(), explicitLibraryID, service.AssetCallerGroups(c))
}

func CreateAssetGroup(c *gin.Context) {
	var request createAssetGroupRequest
	if err := common.DecodeJsonStrict(c.Request.Body, &request); err != nil {
		service.WriteAssetError(c, service.NewAssetAPIError(http.StatusBadRequest, service.AssetCodeInvalidParameter, "", "invalid request body"))
		return
	}
	view, apiErr := service.CreateAssetGroup(assetScopedContext(c, request.LibraryID), c.GetInt("id"), request.Name)
	if apiErr != nil {
		service.WriteAssetError(c, apiErr)
		return
	}
	c.JSON(http.StatusOK, view)
}

func SubmitAsset(c *gin.Context) {
	var request submitAssetRequest
	if err := common.DecodeJsonStrict(c.Request.Body, &request); err != nil {
		service.WriteAssetError(c, service.NewAssetAPIError(http.StatusBadRequest, service.AssetCodeInvalidParameter, "", "invalid request body"))
		return
	}
	result, apiErr := service.SubmitAsset(assetScopedContext(c, request.LibraryID), c.GetInt("id"), c.GetInt("token_id"), service.SubmitAssetInput{
		GroupID:      request.GroupID,
		URL:          request.URL,
		AssetType:    request.AssetType,
		Name:         request.Name,
		AuthMaterial: request.AuthMaterial,
	})
	if apiErr != nil {
		service.WriteAssetError(c, apiErr)
		return
	}
	c.JSON(http.StatusOK, result)
}

func GetAsset(c *gin.Context) {
	view, apiErr := service.GetAsset(assetScopedContext(c, ""), c.GetInt("id"), c.Param("id"))
	if apiErr != nil {
		service.WriteAssetError(c, apiErr)
		return
	}
	c.JSON(http.StatusOK, view)
}

func ListAssets(c *gin.Context) {
	maxResults := 0
	if raw := c.Query("max_results"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			service.WriteAssetError(c, service.NewAssetAPIError(http.StatusBadRequest, service.AssetCodeInvalidParameter, "max_results", "max_results must be a positive integer"))
			return
		}
		maxResults = parsed
	}
	view, apiErr := service.ListAssets(assetScopedContext(c, c.Query("library_id")), c.GetInt("id"), service.ListAssetsQuery{
		Status:     c.Query("status"),
		GroupID:    c.Query("group_id"),
		AssetType:  c.Query("asset_type"),
		NextToken:  c.Query("next_token"),
		MaxResults: maxResults,
	})
	if apiErr != nil {
		service.WriteAssetError(c, apiErr)
		return
	}
	c.JSON(http.StatusOK, view)
}

func DeleteAsset(c *gin.Context) {
	id := c.Param("id")
	if apiErr := service.DeleteAsset(assetScopedContext(c, ""), c.GetInt("id"), id); apiErr != nil {
		service.WriteAssetError(c, apiErr)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "deleted": true})
}
