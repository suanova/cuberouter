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
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/arkasset"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAssetAPIErrorDerivesType(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusBadRequest, "invalid_request_error"},
		{http.StatusUnauthorized, "authentication_error"},
		{http.StatusForbidden, "permission_error"},
		{http.StatusNotFound, "not_found_error"},
		{http.StatusConflict, "invalid_request_error"},
		{http.StatusTooManyRequests, "rate_limit_error"},
		{http.StatusInternalServerError, "api_error"},
		{http.StatusBadGateway, "api_error"},
	}
	for _, tc := range cases {
		err := NewAssetAPIError(tc.status, "SomeCode", "field", "message")
		assert.Equal(t, tc.want, err.Type, "status %d", tc.status)
		assert.Equal(t, "message", err.Error())
		assert.Equal(t, "SomeCode", err.Code)
		assert.Equal(t, "field", err.Param)
	}
}

func TestWriteAssetErrorEmitsFourFieldEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	WriteAssetError(c, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found"))
	assert.True(t, c.IsAborted())
	assert.Equal(t, http.StatusNotFound, recorder.Code)

	var payload map[string]map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Len(t, payload, 1)
	errorObject, ok := payload["error"]
	require.True(t, ok)
	assert.Len(t, errorObject, 4)
	assert.Equal(t, "asset not found", errorObject["message"])
	assert.Equal(t, "not_found_error", errorObject["type"])
	assert.Equal(t, "", errorObject["param"])
	assert.Equal(t, AssetCodeNotFound, errorObject["code"])
	assert.NotContains(t, recorder.Body.String(), "request_id")
	assert.NotContains(t, recorder.Body.String(), "new_api_error")
}

func TestMapUpstreamAssetError(t *testing.T) {
	assert.Nil(t, mapUpstreamAssetError(nil))

	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{
			name:       "upstream 409",
			err:        &arkasset.APIError{HTTPStatus: 409, Code: "InvalidAction.RunningTaskDeletion", Message: "used by task"},
			wantStatus: http.StatusConflict,
			wantCode:   AssetCodeRunningTaskDeletion,
			wantMsg:    "used by task",
		},
		{
			name:       "upstream running task code without 409",
			err:        &arkasset.APIError{HTTPStatus: 400, Code: "InvalidAction.RunningTaskDeletion", Message: "used"},
			wantStatus: http.StatusConflict,
			wantCode:   AssetCodeRunningTaskDeletion,
			wantMsg:    "used",
		},
		{
			name:       "upstream 404",
			err:        &arkasset.APIError{HTTPStatus: 404, Code: "NotFound.asset_id", Message: "asset missing"},
			wantStatus: http.StatusNotFound,
			wantCode:   AssetCodeNotFound,
			wantMsg:    "asset missing",
		},
		{
			name:       "gateway 404 without ark not-found code",
			err:        &arkasset.APIError{HTTPStatus: 404, Code: "HTTPError", Message: "404 page not found"},
			wantStatus: http.StatusBadGateway,
			wantCode:   AssetCodeUpstreamUnavailable,
			wantMsg:    "404 page not found",
		},
		{
			name:       "other ark not-found code",
			err:        &arkasset.APIError{HTTPStatus: 404, Code: "NotFound.group_id", Message: "group missing"},
			wantStatus: http.StatusBadGateway,
			wantCode:   AssetCodeUpstreamUnavailable,
			wantMsg:    "group missing",
		},
		{
			name:       "upstream 400",
			err:        &arkasset.APIError{HTTPStatus: 400, Code: "InvalidParameter", Message: "bad url"},
			wantStatus: http.StatusBadRequest,
			wantCode:   AssetCodeInvalidParameter,
			wantMsg:    "bad url",
		},
		{
			name:       "upstream 503",
			err:        &arkasset.APIError{HTTPStatus: 503, Code: "InternalServiceError", Message: ""},
			wantStatus: http.StatusBadGateway,
			wantCode:   AssetCodeUpstreamUnavailable,
			wantMsg:    "upstream asset service unavailable",
		},
		{
			name:       "network error",
			err:        errors.New("dial tcp: i/o timeout"),
			wantStatus: http.StatusBadGateway,
			wantCode:   AssetCodeUpstreamUnavailable,
			wantMsg:    "upstream asset service unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped := mapUpstreamAssetError(tc.err)
			require.NotNil(t, mapped)
			assert.Equal(t, tc.wantStatus, mapped.Status)
			assert.Equal(t, tc.wantCode, mapped.Code)
			assert.Equal(t, tc.wantMsg, mapped.Message)
		})
	}
}
