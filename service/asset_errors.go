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
package service

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/arkasset"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	AssetCodeInvalidParameter    = "InvalidParameter"
	AssetCodeUnauthorized        = "Unauthorized"
	AssetCodeAccessDenied        = "AccessDenied"
	AssetCodeNotFound            = "AssetNotFound"
	AssetCodeGroupNotFound       = "AssetGroupNotFound"
	AssetCodeLibraryNotFound     = "AssetLibraryNotFound"
	AssetCodeNotReady            = "AssetNotReady"
	AssetCodeReferenceInPrompt   = "AssetReferenceInPrompt"
	AssetCodeUnsupportedMedia    = "UnsupportedMedia"
	AssetCodeRunningTaskDeletion = "InvalidAction.RunningTaskDeletion"
	AssetCodeRateLimitExceeded   = "RateLimitExceeded"
	AssetCodeUpstreamUnavailable = "UpstreamUnavailable"
	AssetCodeInternalError       = "InternalError"
)

type AssetAPIError struct {
	Status  int
	Code    string
	Type    string
	Param   string
	Message string
}

func (e *AssetAPIError) Error() string {
	return e.Message
}

func NewAssetAPIError(status int, code, param, message string) *AssetAPIError {
	errorType := "api_error"
	switch status {
	case http.StatusBadRequest, http.StatusConflict:
		errorType = "invalid_request_error"
	case http.StatusUnauthorized:
		errorType = "authentication_error"
	case http.StatusForbidden:
		errorType = "permission_error"
	case http.StatusNotFound:
		errorType = "not_found_error"
	case http.StatusTooManyRequests:
		errorType = "rate_limit_error"
	}
	return &AssetAPIError{
		Status:  status,
		Code:    code,
		Type:    errorType,
		Param:   param,
		Message: message,
	}
}

func WriteAssetError(c *gin.Context, err *AssetAPIError) {
	if err == nil {
		return
	}
	payload := struct {
		Error types.OpenAIError `json:"error"`
	}{
		Error: types.OpenAIError{
			Message: err.Message,
			Type:    err.Type,
			Param:   err.Param,
			Code:    err.Code,
		},
	}
	encoded, marshalErr := common.Marshal(payload)
	if marshalErr != nil {
		common.SysError("marshal asset error failed: " + marshalErr.Error())
		c.Status(err.Status)
		c.Abort()
		return
	}
	c.Data(err.Status, "application/json; charset=utf-8", encoded)
	c.Abort()
}

func mapUpstreamAssetError(err error) *AssetAPIError {
	if err == nil {
		return nil
	}
	var apiErr *arkasset.APIError
	if errors.As(err, &apiErr) {
		if apiErr.HTTPStatus == http.StatusConflict || apiErr.Code == AssetCodeRunningTaskDeletion {
			message := apiErr.Message
			if message == "" {
				message = "asset is referenced by a running task"
			}
			return NewAssetAPIError(http.StatusConflict, AssetCodeRunningTaskDeletion, "", message)
		}
		if apiErr.Code == "NotFound.asset_id" {
			message := apiErr.Message
			if message == "" {
				message = "asset not found"
			}
			return NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", message)
		}
		if apiErr.HTTPStatus == http.StatusBadRequest || apiErr.Code == "InvalidParameter" || apiErr.Code == "MissingParameter" {
			message := apiErr.Message
			if message == "" {
				message = "invalid asset request"
			}
			return NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "", message)
		}
		message := apiErr.Message
		if message == "" {
			message = "upstream asset service unavailable"
		}
		return NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", message)
	}
	return NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "upstream asset service unavailable")
}
