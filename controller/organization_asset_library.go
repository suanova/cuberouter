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
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

type organizationAssetLibraryRequest struct {
	LibraryId   string `json:"library_id"`
	AccessKey   string `json:"access_key"`
	SecretKey   string `json:"secret_key"`
	ProjectName string `json:"project_name"`
	Endpoint    string `json:"endpoint"`
	Region      string `json:"region"`
	Qps         int    `json:"qps"`
}

type organizationMemberAssetLibrariesRequest struct {
	LibraryIds *[]string `json:"library_ids"`
}

// ListOrganizationAssetLibraries 列出组织配置的素材库（凭据只返回掩码）
func ListOrganizationAssetLibraries(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	libraries, err := service.ListOrganizationAssetLibrariesForActor(c.GetInt("id"), organizationId, organizationAccessMode(c))
	if err != nil {
		writeOrganizationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": libraries})
}

// CreateOrganizationAssetLibrary 创建组织素材库
func CreateOrganizationAssetLibrary(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	var req organizationAssetLibraryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	library, err := service.CreateOrganizationAssetLibrary(c.GetInt("id"), organizationId, organizationAccessMode(c), organizationAssetLibraryInputFromRequest(req), organizationAuditRequestMetadata(c))
	if err != nil {
		writeOrganizationAssetLibraryError(c, err)
		return
	}
	common.ApiSuccess(c, library)
}

// UpdateOrganizationAssetLibrary 更新组织素材库（库 ID 不可改，凭据留空表示保留）
func UpdateOrganizationAssetLibrary(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	libraryId := strings.TrimSpace(c.Param("libraryId"))
	if libraryId == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid asset library id"})
		return
	}
	var req organizationAssetLibraryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	library, err := service.UpdateOrganizationAssetLibrary(c.GetInt("id"), organizationId, organizationAccessMode(c), libraryId, organizationAssetLibraryInputFromRequest(req), organizationAuditRequestMetadata(c))
	if err != nil {
		writeOrganizationAssetLibraryError(c, err)
		return
	}
	common.ApiSuccess(c, library)
}

// DeleteOrganizationAssetLibrary 删除组织素材库（软删；force=true 允许删除仍有素材的库）
func DeleteOrganizationAssetLibrary(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	libraryId := strings.TrimSpace(c.Param("libraryId"))
	if libraryId == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid asset library id"})
		return
	}
	force, _ := strconv.ParseBool(c.Query("force"))
	if err := service.DeleteOrganizationAssetLibrary(c.GetInt("id"), organizationId, organizationAccessMode(c), libraryId, force, organizationAuditRequestMetadata(c)); err != nil {
		writeOrganizationAssetLibraryError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// GetOrganizationMemberAssetLibraries 读取成员已分配的组织素材库与本组织可用库摘要
func GetOrganizationMemberAssetLibraries(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	targetUserId, ok := parseOrganizationUserId(c)
	if !ok {
		return
	}
	view, err := service.GetOrganizationMemberAssetLibraries(c.GetInt("id"), organizationId, organizationAccessMode(c), targetUserId)
	if err != nil {
		writeOrganizationError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

// UpdateOrganizationMemberAssetLibraries 全量替换成员的组织素材库分配（空数组即取消全部权限）
func UpdateOrganizationMemberAssetLibraries(c *gin.Context) {
	organizationId, ok := parseOrganizationId(c)
	if !ok {
		return
	}
	targetUserId, ok := parseOrganizationUserId(c)
	if !ok {
		return
	}
	var req organizationMemberAssetLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if req.LibraryIds == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "library_ids is required"})
		return
	}
	if err := service.UpdateOrganizationMemberAssetLibraries(c.GetInt("id"), organizationId, organizationAccessMode(c), targetUserId, *req.LibraryIds, organizationAuditRequestMetadata(c)); err != nil {
		writeOrganizationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func organizationAssetLibraryInputFromRequest(req organizationAssetLibraryRequest) service.OrganizationAssetLibraryInput {
	return service.OrganizationAssetLibraryInput{
		LibraryId:   req.LibraryId,
		AccessKey:   req.AccessKey,
		SecretKey:   req.SecretKey,
		ProjectName: req.ProjectName,
		Endpoint:    req.Endpoint,
		Region:      req.Region,
		Qps:         req.Qps,
	}
}

func writeOrganizationAssetLibraryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrOrganizationAssetLibraryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": service.ErrOrganizationAssetLibraryNotFound.Error()})
	case errors.Is(err, service.ErrOrganizationAssetLibraryInUse):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": service.ErrOrganizationAssetLibraryInUse.Error()})
	case errors.Is(err, service.ErrOrganizationAssetLibraryConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	default:
		writeOrganizationError(c, err)
	}
}
