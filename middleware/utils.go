package middleware

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const assetErrorEnvelopeContextKey = "asset_error_envelope"

// AssetErrorEnvelope switches auth middleware failures on this route to the
// asset API four-field error contract.
func AssetErrorEnvelope() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(assetErrorEnvelopeContextKey, true)
		c.Next()
	}
}

func abortWithOpenAiMessage(c *gin.Context, statusCode int, message string, code ...types.ErrorCode) {
	codeStr := ""
	if len(code) > 0 {
		codeStr = string(code[0])
	}
	SetRequestErrorCode(c, codeStr)
	userId := c.GetInt("id")
	if c.GetBool(assetErrorEnvelopeContextKey) {
		if codeStr == string(types.ErrorCodeAccessDenied) {
			codeStr = service.AssetCodeAccessDenied
		}
		if codeStr == "" {
			switch statusCode {
			case http.StatusBadRequest:
				codeStr = service.AssetCodeInvalidParameter
			case http.StatusUnauthorized:
				codeStr = service.AssetCodeUnauthorized
			case http.StatusForbidden:
				codeStr = service.AssetCodeAccessDenied
			case http.StatusTooManyRequests:
				codeStr = service.AssetCodeRateLimitExceeded
			case http.StatusInternalServerError:
				codeStr = service.AssetCodeInternalError
			}
		}
		service.WriteAssetError(c, service.NewAssetAPIError(statusCode, codeStr, "", message))
		logger.LogError(c.Request.Context(), fmt.Sprintf("user %d | %s", userId, message))
		return
	}
	_, preparedPluginRoute := c.Get(pluginruntime.ContextKeyRouteRequest)
	if !preparedPluginRoute || !RespondTaskPluginError(c, &dto.TaskError{
		Code:       codeStr,
		Message:    message,
		StatusCode: statusCode,
	}) {
		c.JSON(statusCode, gin.H{
			"error": gin.H{
				"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
				"type":    "new_api_error",
				"code":    codeStr,
			},
		})
	}
	c.Abort()
	logger.LogError(c.Request.Context(), fmt.Sprintf("user %d | %s", userId, message))
}

func abortWithMidjourneyMessage(c *gin.Context, statusCode int, code int, description string) {
	c.JSON(statusCode, gin.H{
		"description": description,
		"type":        "new_api_error",
		"code":        code,
	})
	c.Abort()
	logger.LogError(c.Request.Context(), description)
}
