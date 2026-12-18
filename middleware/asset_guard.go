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
package middleware

import (
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func isOrganizationScopedToken(c *gin.Context) bool {
	return c.GetInt("token_id") > 0 &&
		common.GetContextKeyString(c, constant.ContextKeyScopeType) == model.AccountContextTypeOrganization
}

// AssetPersonalScopeOnly rejects organization-scoped API tokens on the asset
// lifecycle API: assets belong to a personal user ID and must not be reachable
// through shared or delegated organization keys.
func AssetPersonalScopeOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isOrganizationScopedToken(c) {
			service.WriteAssetError(c, service.NewAssetAPIError(
				http.StatusForbidden,
				service.AssetCodeAccessDenied,
				"",
				"asset library requires a personal API key",
			))
			return
		}
		c.Next()
	}
}

func callerMatchesAssetGroups(c *gin.Context, allowed []string) bool {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, group := range allowed {
		allowedSet[group] = struct{}{}
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if usingGroup == "" {
		usingGroup = userGroup
	}
	if usingGroup == "auto" {
		for _, group := range service.GetRequestAutoGroups(c, userGroup) {
			if _, ok := allowedSet[group]; ok {
				return true
			}
		}
		return false
	}
	_, ok := allowedSet[usingGroup]
	return ok
}

// AssetGroupAccess restricts the asset lifecycle API to callers whose group
// matches the configured provider allow-list or its channel groups.
func AssetGroupAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, ok := service.AssetAccessGroups()
		if !ok {
			c.Next()
			return
		}
		if !callerMatchesAssetGroups(c, allowed) {
			service.WriteAssetError(c, service.NewAssetAPIError(
				http.StatusForbidden,
				service.AssetCodeAccessDenied,
				"",
				"asset library is not available for this group",
			))
			return
		}
		c.Next()
	}
}

// AssetReferenceGuard rejects generation requests that reference assets the
// caller does not own or that are not active, before channel distribution and
// billing are entered.
func AssetReferenceGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		refs, promptReference, proceed, apiErr := extractAssetGuardReferences(c)
		if apiErr != nil {
			service.WriteAssetError(c, apiErr)
			return
		}
		if !proceed {
			c.Next()
			return
		}
		if promptReference {
			service.WriteAssetError(c, service.NewAssetAPIError(
				http.StatusBadRequest,
				service.AssetCodeReferenceInPrompt,
				"prompt",
				"asset:// references must be passed as media URLs, not in prompt text",
			))
			return
		}
		if len(refs) == 0 {
			c.Next()
			return
		}
		if isOrganizationScopedToken(c) {
			service.WriteAssetError(c, service.NewAssetAPIError(
				http.StatusForbidden,
				service.AssetCodeAccessDenied,
				"",
				"asset references require a personal API key",
			))
			return
		}
		allowed, resolved := service.AssetAccessGroups()
		if !resolved {
			logger.LogWarn(c.Request.Context(), "asset access groups unresolved; skipping asset reference group check")
		} else if !callerMatchesAssetGroups(c, allowed) {
			service.WriteAssetError(c, service.NewAssetAPIError(
				http.StatusForbidden,
				service.AssetCodeAccessDenied,
				"",
				"asset references are not available for this group",
			))
			return
		}
		userID := c.GetInt("id")
		seen := make(map[string]struct{}, len(refs))
		for _, ref := range refs {
			if _, ok := seen[ref]; ok {
				continue
			}
			seen[ref] = struct{}{}
			ownerID, status, found, err := service.LookupAssetAccess(c.Request.Context(), ref)
			if err != nil {
				logger.LogError(c.Request.Context(), "asset guard lookup failed: "+err.Error())
				service.WriteAssetError(c, service.NewAssetAPIError(
					http.StatusInternalServerError,
					service.AssetCodeInternalError,
					"",
					"internal server error",
				))
				return
			}
			if !found || ownerID != userID {
				service.WriteAssetError(c, service.NewAssetAPIError(
					http.StatusNotFound,
					service.AssetCodeNotFound,
					"",
					"asset not found",
				))
				return
			}
			if status != service.AssetStatusActive {
				service.WriteAssetError(c, service.NewAssetAPIError(
					http.StatusBadRequest,
					service.AssetCodeNotReady,
					"",
					"asset is not active",
				))
				return
			}
		}
		c.Next()
	}
}

func extractAssetGuardReferences(c *gin.Context) (refs []string, promptReference bool, proceed bool, apiErr *service.AssetAPIError) {
	if value, exists := c.Get("task_request"); exists {
		refs, promptReference = collectAssetReferences(value)
		return refs, promptReference, true, nil
	}
	if c.Request.ContentLength == 0 {
		return nil, false, false, nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		logger.LogError(c.Request.Context(), "asset guard body storage failed: "+err.Error())
		return nil, false, false, service.NewAssetAPIError(http.StatusInternalServerError, service.AssetCodeInternalError, "", "internal server error")
	}
	restoreBody := func() {
		_, _ = storage.Seek(0, io.SeekStart)
		c.Request.Body = io.NopCloser(storage)
	}
	restoreBody()
	defer restoreBody()

	invalidBodyErr := func(message string) *service.AssetAPIError {
		return service.NewAssetAPIError(http.StatusBadRequest, service.AssetCodeInvalidParameter, "", message)
	}
	internalError := func(err error) *service.AssetAPIError {
		logger.LogError(c.Request.Context(), "asset guard body read failed: "+err.Error())
		return service.NewAssetAPIError(http.StatusInternalServerError, service.AssetCodeInternalError, "", "internal server error")
	}

	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	var payload any
	switch {
	case strings.Contains(contentType, "application/json") || strings.Contains(contentType, "+json"):
		// Streaming prefilter: skip JSON decoding only when neither the word
		// "asset" (case-insensitive) nor a JSON \u escape can appear. Escaped
		// forms like "asset:\/\/" still contain "asset", and any \u escape
		// can spell it, so neither bypasses the guard.
		needle, scanErr := storageHasJSONAssetNeedle(storage)
		if scanErr != nil {
			return nil, false, false, internalError(scanErr)
		}
		if !needle {
			return nil, false, false, nil
		}
		if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
			return nil, false, false, internalError(seekErr)
		}
		if err := common.DecodeJsonStrict(storage, &payload); err != nil {
			return nil, false, false, invalidBodyErr("invalid request body")
		}
	case strings.Contains(contentType, "multipart/form-data"):
		form, formErr := common.ParseMultipartFormReusable(c)
		if formErr != nil {
			return nil, false, false, invalidBodyErr("invalid request body")
		}
		defer form.RemoveAll()
		payload = formValuesToGuardPayload(form.Value)
	case strings.Contains(contentType, "application/x-www-form-urlencoded"):
		raw, bytesErr := storage.Bytes()
		if bytesErr != nil {
			return nil, false, false, internalError(bytesErr)
		}
		values, parseErr := url.ParseQuery(string(raw))
		if parseErr != nil {
			return nil, false, false, invalidBodyErr("invalid request body")
		}
		payload = formValuesToGuardPayload(values)
	default:
		return nil, false, false, invalidBodyErr("unsupported content type")
	}
	refs, promptReference = collectAssetReferences(payload)
	return refs, promptReference, true, nil
}

func storageHasJSONAssetNeedle(storage common.BodyStorage) (bool, error) {
	reader, err := storage.NewReader()
	if err != nil {
		return false, err
	}
	defer reader.Close()
	const needle = "asset"
	buffer := make([]byte, 32*1024)
	progress := 0
	prevBackslash := false
	for {
		n, readErr := reader.Read(buffer)
		for i := 0; i < n; i++ {
			b := buffer[i]
			if b == '\\' {
				prevBackslash = true
				progress = 0
				continue
			}
			if prevBackslash {
				prevBackslash = false
				if b == 'u' || b == 'U' {
					return true, nil
				}
			}
			lowered := b
			if lowered >= 'A' && lowered <= 'Z' {
				lowered += 'a' - 'A'
			}
			if lowered == needle[progress] {
				progress++
				if progress == len(needle) {
					return true, nil
				}
				continue
			}
			if lowered == needle[0] {
				progress = 1
			} else {
				progress = 0
			}
		}
		if readErr == io.EOF {
			return false, nil
		}
		if readErr != nil {
			return false, readErr
		}
	}
}

func formValuesToGuardPayload(values map[string][]string) map[string]any {
	payload := make(map[string]any, len(values))
	for key, list := range values {
		if len(list) == 0 {
			continue
		}
		if len(list) > 1 {
			items := make([]any, 0, len(list))
			for _, item := range list {
				items = append(items, item)
			}
			payload[key] = items
			continue
		}
		value := list[0]
		if key == "metadata" || key == "content" {
			var parsed any
			if err := common.UnmarshalJsonStr(value, &parsed); err == nil {
				payload[key] = parsed
				continue
			}
		}
		payload[key] = value
	}
	return payload
}

func collectAssetReferences(payload any) (refs []string, promptReference bool) {
	var walk func(value any)
	handleString := func(value string) {
		if strings.HasPrefix(value, "asset://") {
			refs = append(refs, strings.TrimPrefix(value, "asset://"))
			return
		}
		if strings.Contains(value, "asset://") {
			promptReference = true
		}
	}
	handleReferenceValue := func(value any) {
		switch typed := value.(type) {
		case string:
			handleString(typed)
		case map[string]any:
			for subKey, subValue := range typed {
				if strings.EqualFold(subKey, "url") {
					if str, ok := subValue.(string); ok {
						handleString(str)
						continue
					}
				}
				walk(subValue)
			}
		default:
			walk(value)
		}
	}
	walk = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			for key, child := range typed {
				switch strings.ToLower(key) {
				case "image_url", "video_url", "audio_url":
					handleReferenceValue(child)
				case "url", "image", "input_reference":
					if str, ok := child.(string); ok {
						handleString(str)
						continue
					}
					walk(child)
				case "images":
					switch list := child.(type) {
					case []any:
						for _, item := range list {
							if str, ok := item.(string); ok {
								handleString(str)
								continue
							}
							walk(item)
						}
					case []string:
						for _, item := range list {
							handleString(item)
						}
					default:
						walk(child)
					}
				case "metadata":
					if str, ok := child.(string); ok {
						var decoded any
						if err := common.UnmarshalJsonStr(str, &decoded); err == nil {
							walk(decoded)
							continue
						}
					}
					walk(child)
				case "prompt", "text":
					if str, ok := child.(string); ok {
						if strings.Contains(str, "asset://") {
							promptReference = true
						}
						continue
					}
					walk(child)
				default:
					walk(child)
				}
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case []string:
			for _, item := range typed {
				walk(item)
			}
		case string:
			if strings.Contains(typed, "asset://") {
				promptReference = true
			}
		}
	}
	walk(payload)
	return refs, promptReference
}
