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
package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func SetAssetRouter(router *gin.Engine) {
	assetRouter := router.Group("/doubao/api/v3/assets")
	assetRouter.Use(middleware.RouteTag("relay"), middleware.AssetErrorEnvelope(), middleware.TokenAuth(), middleware.AssetPersonalScopeOnly(), middleware.AssetGroupAccess())
	{
		assetRouter.POST("/groups", controller.CreateAssetGroup)
		assetRouter.POST("", controller.SubmitAsset)
		assetRouter.GET("", controller.ListAssets)
		assetRouter.GET("/:id", controller.GetAsset)
		assetRouter.DELETE("/:id", controller.DeleteAsset)
	}
}
