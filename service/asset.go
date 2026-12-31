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
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/arkasset"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	assetStatusSubmitted = "submitted"
	assetStatusUploading = "uploading"
	assetStatusActive    = "active"
	assetStatusFailed    = "failed"
	assetGroupTypeAIGC   = "AIGC"
	assetOwnerScopeUser  = "user"

	assetPreflightConcurrencyLimit = 64
)

var (
	assetPreflightSlots    = make(chan struct{}, assetPreflightConcurrencyLimit)
	assetPreflightSlotWait = 2 * time.Second
)

// AssetStatusActive is the only asset status that generation requests may reference.
const AssetStatusActive = assetStatusActive

var (
	assetUpstreamHTTPClient             = newAssetUpstreamHTTPClient()
	organizationAssetUpstreamHTTPClient = newOrganizationAssetUpstreamHTTPClient()
	assetHeadHTTPClient                 = newAssetHeadHTTPClient()
	assetGroupIDPattern                 = regexp.MustCompile(`^group-[A-Za-z0-9-]+$`)
	assetMediaSizeLimit                 = map[string]int64{
		"image": 30 << 20,
		"video": 200 << 20,
		"audio": 15 << 20,
	}
	assetArkTypes = map[string]string{
		"image": "Image",
		"video": "Video",
		"audio": "Audio",
	}
	assetAllowedContentTypes = map[string]map[string]bool{
		"image": {
			"image/jpeg": true,
			"image/png":  true,
			"image/webp": true,
			"image/gif":  true,
			"image/tiff": true,
			"image/heic": true,
			"image/heif": true,
		},
		"video": {
			"video/mp4":       true,
			"video/quicktime": true,
		},
		"audio": {
			"audio/mpeg":  true,
			"audio/wav":   true,
			"audio/x-wav": true,
			"audio/mp4":   true,
			"audio/aac":   true,
			"audio/ogg":   true,
			"audio/flac":  true,
		},
	}
)

type AssetAuthMaterial struct {
	AuthorizationURL string `json:"authorization_url,omitempty"`
	Declarer         string `json:"declarer,omitempty"`
	UsageScope       string `json:"usage_scope,omitempty"`
}

type SubmitAssetInput struct {
	GroupID      string
	URL          string
	AssetType    string
	Name         string
	AuthMaterial *AssetAuthMaterial
}

type AssetGroupView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
}

type SubmitAssetResult struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	AssetURI string `json:"asset_uri"`
}

type assetUpstream struct {
	libraryID   string
	provider    string
	channelID   int
	queueKey    string
	qps         int
	projectName string
	endpoint    string
	region      string
	client      *arkasset.Client
}

func assetChannelQueueKey(channelID int) string {
	return fmt.Sprintf("channel:%d", channelID)
}

func organizationAssetLibraryQueueKey(libraryID string) string {
	return fmt.Sprintf("org_library:%s", libraryID)
}

func parseArkCredential(raw string) (accessKey, secretKey string, err error) {
	parts := strings.Split(strings.TrimSpace(raw), "|")
	if len(parts) == 2 {
		accessKey = strings.TrimSpace(parts[0])
		secretKey = strings.TrimSpace(parts[1])
		if accessKey != "" && secretKey != "" {
			return accessKey, secretKey, nil
		}
	}
	return "", "", errors.New("invalid ark credential, expected AK|SK")
}

func normalizeAssetEndpoint(endpoint string) string {
	trimmed := strings.TrimSpace(endpoint)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return strings.TrimRight(trimmed, "/")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	escapedPath := strings.TrimRight(parsed.EscapedPath(), "/")
	if escapedPath == "" {
		parsed.Path = ""
		parsed.RawPath = ""
		return parsed.String()
	}
	decoded, decodeErr := url.PathUnescape(escapedPath)
	if decodeErr != nil {
		parsed.Path = escapedPath
		parsed.RawPath = ""
		return parsed.String()
	}
	parsed.Path = decoded
	parsed.RawPath = escapedPath
	return parsed.String()
}

type assetRequestScope struct {
	explicitLibraryID string
	groups            []string
	organizationID    int
	responsibleUserID int
}

type assetRequestScopeKey struct{}

// WithAssetRequestScope attaches the caller's asset library selection inputs
// to ctx. explicitLibraryID comes from the request body's library_id field.
func WithAssetRequestScope(ctx context.Context, explicitLibraryID string, callerGroups []string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, assetRequestScopeKey{}, assetRequestScope{
		explicitLibraryID: strings.TrimSpace(explicitLibraryID),
		groups:            append([]string(nil), callerGroups...),
	})
}

// WithOrganizationAssetRequestScope attaches organization API key caller
// inputs to ctx. Assigned libraries are resolved for the responsible member.
func WithOrganizationAssetRequestScope(ctx context.Context, explicitLibraryID string, organizationID, responsibleUserID int) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, assetRequestScopeKey{}, assetRequestScope{
		explicitLibraryID: strings.TrimSpace(explicitLibraryID),
		organizationID:    organizationID,
		responsibleUserID: responsibleUserID,
	})
}

func assetRequestScopeFromContext(ctx context.Context) (assetRequestScope, bool) {
	if ctx == nil {
		return assetRequestScope{}, false
	}
	scope, ok := ctx.Value(assetRequestScopeKey{}).(assetRequestScope)
	return scope, ok
}

// AssetCallerIsOrganizationToken reports whether the gin request is
// authenticated by an organization-scoped API key. Playground organization
// contexts use a temporary token with id 0 and stay on the personal path.
func AssetCallerIsOrganizationToken(c *gin.Context) bool {
	return c.GetInt("token_id") > 0 &&
		common.GetContextKeyString(c, constant.ContextKeyScopeType) == model.AccountContextTypeOrganization
}

func organizationAssetCallerIdentity(c *gin.Context) (organizationID, responsibleUserID int) {
	organizationID = common.GetContextKeyInt(c, constant.ContextKeyOrganizationId)
	responsibleUserID = common.GetContextKeyInt(c, constant.ContextKeyResponsibleUserId)
	if responsibleUserID <= 0 {
		responsibleUserID = c.GetInt("id")
	}
	return organizationID, responsibleUserID
}

// AssetCallerContextFromGin builds the asset request scope from the gin caller.
// Organization API keys resolve against the responsible member's assigned
// organization libraries; all other callers keep the group path.
func AssetCallerContextFromGin(c *gin.Context, explicitLibraryID string) context.Context {
	if AssetCallerIsOrganizationToken(c) {
		organizationID, responsibleUserID := organizationAssetCallerIdentity(c)
		return WithOrganizationAssetRequestScope(c.Request.Context(), explicitLibraryID, organizationID, responsibleUserID)
	}
	return WithAssetRequestScope(c.Request.Context(), explicitLibraryID, AssetCallerGroups(c))
}

// loadOrganizationCallerAssetLibraries returns the live organization asset
// libraries assigned to an active member of an active organization. Deleted
// libraries and stale assignment ids are ignored.
func loadOrganizationCallerAssetLibraries(organizationID, responsibleUserID int) (map[string]model.OrganizationAssetLibrary, error) {
	libraries := make(map[string]model.OrganizationAssetLibrary)
	if organizationID <= 0 || responsibleUserID <= 0 {
		return libraries, nil
	}
	var organization model.Organization
	if err := model.DB.Select("id", "status").Where("id = ?", organizationID).First(&organization).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return libraries, nil
		}
		return nil, err
	}
	if organization.Status != model.OrganizationStatusActive {
		return libraries, nil
	}
	var member model.OrganizationMember
	if err := model.DB.Select("id", "asset_libraries").
		Where("organization_id = ? AND user_id = ? AND status = ?", organizationID, responsibleUserID, model.OrganizationMemberStatusActive).
		First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return libraries, nil
		}
		return nil, err
	}
	assignedIDs := model.ParseMemberAssetLibraries(member.AssetLibraries)
	if len(assignedIDs) == 0 {
		return libraries, nil
	}
	assigned := make(map[string]struct{}, len(assignedIDs))
	for _, libraryID := range assignedIDs {
		assigned[libraryID] = struct{}{}
	}
	organizationLibraries, err := model.ListOrganizationAssetLibraries(organizationID)
	if err != nil {
		return nil, err
	}
	for i := range organizationLibraries {
		library := organizationLibraries[i]
		if _, ok := assigned[library.LibraryId]; ok {
			libraries[library.LibraryId] = library
		}
	}
	return libraries, nil
}

// AssetCallerGroups resolves the caller groups used to select and authorize
// asset libraries, matching the channel distribution using_group口径.
func AssetCallerGroups(c *gin.Context) []string {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if usingGroup == "" {
		usingGroup = userGroup
	}
	if usingGroup == "auto" {
		return GetRequestAutoGroups(c, userGroup)
	}
	if usingGroup == "" {
		return nil
	}
	return []string{usingGroup}
}

func effectiveAssetLibraryKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return setting.AssetProviderArk
	}
	return key
}

func assetLibraryAllowedGroups(channelConfig setting.AssetProviderChannel) ([]string, bool) {
	groups := channelConfig.Groups
	if len(groups) == 0 {
		if channelConfig.ChannelId <= 0 {
			return nil, false
		}
		channel, err := model.CacheGetChannel(channelConfig.ChannelId)
		if err != nil || channel == nil {
			return nil, false
		}
		groups = channel.GetGroups()
	}
	normalized := make([]string, 0, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group != "" {
			normalized = append(normalized, group)
		}
	}
	return normalized, true
}

func assetGroupsMatch(callerGroups, allowed []string) bool {
	if len(callerGroups) == 0 || len(allowed) == 0 {
		return false
	}
	for _, caller := range callerGroups {
		if caller == "" {
			continue
		}
		for _, group := range allowed {
			if group != "" && caller == group {
				return true
			}
		}
	}
	return false
}

func assetLibraryAllowsGroups(channelConfig setting.AssetProviderChannel, callerGroups []string) (allowed bool, resolved bool) {
	groups, resolved := assetLibraryAllowedGroups(channelConfig)
	if !resolved {
		return true, false
	}
	return assetGroupsMatch(callerGroups, groups), true
}

// AssetLibraryCallerAccess reports whether the caller's groups may access the
// given library. resolved is false when the library config or its inherited
// channel groups cannot be resolved (callers keep legacy fail-open behavior).
// Organization tokens and organization library ids are fail-closed.
func AssetLibraryCallerAccess(c *gin.Context, libraryID string) (allowed bool, resolved bool) {
	if AssetCallerIsOrganizationToken(c) {
		organizationID, responsibleUserID := organizationAssetCallerIdentity(c)
		libraries, err := loadOrganizationCallerAssetLibraries(organizationID, responsibleUserID)
		if err != nil {
			logger.LogError(c.Request.Context(), "load organization asset libraries failed: "+err.Error())
			return false, true
		}
		_, ok := libraries[strings.TrimSpace(libraryID)]
		return ok, true
	}
	exists, err := model.ExistsOrganizationAssetLibraryID(effectiveAssetLibraryKey(libraryID))
	if err != nil {
		logger.LogError(c.Request.Context(), "check organization asset library id failed: "+err.Error())
		return false, true
	}
	if exists {
		return false, true
	}
	channelConfig, ok := setting.GetAssetProviderChannel(effectiveAssetLibraryKey(libraryID))
	if !ok {
		return true, false
	}
	return assetLibraryAllowsGroups(channelConfig, AssetCallerGroups(c))
}

// AssetCallerHasAnyLibrary reports whether any configured library is
// accessible to the caller. It returns true when no library is configured so
// handlers can surface the existing "not configured" error themselves.
// Organization tokens require at least one assigned live organization library.
func AssetCallerHasAnyLibrary(c *gin.Context) bool {
	if AssetCallerIsOrganizationToken(c) {
		organizationID, responsibleUserID := organizationAssetCallerIdentity(c)
		libraries, err := loadOrganizationCallerAssetLibraries(organizationID, responsibleUserID)
		if err != nil {
			logger.LogError(c.Request.Context(), "load organization asset libraries failed: "+err.Error())
			return false
		}
		return len(libraries) > 0
	}
	configs := setting.GetAssetProviderChannels()
	if len(configs) == 0 {
		return true
	}
	callerGroups := AssetCallerGroups(c)
	for _, channelConfig := range configs {
		if allowed, resolved := assetLibraryAllowsGroups(channelConfig, callerGroups); !resolved || allowed {
			return true
		}
	}
	return false
}

// AssetLibraryAllowedGroups returns the allowed groups for a library config.
func AssetLibraryAllowedGroups(libraryID string) ([]string, bool) {
	channelConfig, ok := setting.GetAssetProviderChannel(effectiveAssetLibraryKey(libraryID))
	if !ok {
		return nil, false
	}
	return assetLibraryAllowedGroups(channelConfig)
}

type assetLibrarySelection struct {
	libraryID           string
	channelConfig       setting.AssetProviderChannel
	organizationLibrary *model.OrganizationAssetLibrary
}

func selectedAssetLibrary(ctx context.Context) (*assetLibrarySelection, *AssetAPIError) {
	scope, hasScope := assetRequestScopeFromContext(ctx)
	if hasScope && scope.organizationID > 0 {
		return selectedOrganizationAssetLibrary(ctx, scope)
	}
	explicitLibraryID := scope.explicitLibraryID
	if explicitLibraryID != "" {
		exists, err := model.ExistsOrganizationAssetLibraryID(explicitLibraryID)
		if err != nil {
			logger.LogError(ctx, "check organization asset library id failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if exists {
			return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
		}
	}
	configs := setting.GetAssetProviderChannels()
	if len(configs) > 0 {
		organizationLibraryIDs, err := model.ListOrganizationAssetLibraryIDsAnyState()
		if err != nil {
			logger.LogError(ctx, "list organization asset library ids failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		for _, libraryID := range organizationLibraryIDs {
			delete(configs, libraryID)
		}
	}
	if len(configs) == 0 {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider is not configured")
	}
	checkProvider := func(libraryID string, channelConfig setting.AssetProviderChannel) *AssetAPIError {
		if channelConfig.Provider != "" && channelConfig.Provider != setting.AssetProviderArk {
			return NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "unsupported asset provider")
		}
		if hasScope {
			allowed, _ := assetLibraryAllowsGroups(channelConfig, scope.groups)
			if !allowed {
				return NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this group")
			}
		}
		return nil
	}
	if explicitLibraryID != "" {
		channelConfig, ok := configs[explicitLibraryID]
		if !ok {
			return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
		}
		if apiErr := checkProvider(explicitLibraryID, channelConfig); apiErr != nil {
			return nil, apiErr
		}
		return &assetLibrarySelection{libraryID: explicitLibraryID, channelConfig: channelConfig}, nil
	}
	if hasScope {
		matches := make([]string, 0, len(configs))
		for libraryID, channelConfig := range configs {
			if allowed, resolved := assetLibraryAllowsGroups(channelConfig, scope.groups); !resolved || allowed {
				matches = append(matches, libraryID)
			}
		}
		sort.Strings(matches)
		if len(matches) == 0 {
			return nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this group")
		}
		if len(matches) > 1 {
			return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "library_id", "multiple asset libraries match this group; specify library_id")
		}
		channelConfig := configs[matches[0]]
		if apiErr := checkProvider(matches[0], channelConfig); apiErr != nil {
			return nil, apiErr
		}
		return &assetLibrarySelection{libraryID: matches[0], channelConfig: channelConfig}, nil
	}
	if channelConfig, ok := configs[setting.AssetProviderArk]; ok {
		return &assetLibrarySelection{libraryID: setting.AssetProviderArk, channelConfig: channelConfig}, nil
	}
	if len(configs) == 1 {
		for libraryID, channelConfig := range configs {
			return &assetLibrarySelection{libraryID: libraryID, channelConfig: channelConfig}, nil
		}
	}
	return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "library_id", "library_id is required")
}

func selectedOrganizationAssetLibrary(ctx context.Context, scope assetRequestScope) (*assetLibrarySelection, *AssetAPIError) {
	if scope.explicitLibraryID != "" {
		library, err := model.GetOrganizationAssetLibrary(scope.organizationID, scope.explicitLibraryID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
			}
			logger.LogError(ctx, "load organization asset library failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		libraries, err := loadOrganizationCallerAssetLibraries(scope.organizationID, scope.responsibleUserID)
		if err != nil {
			logger.LogError(ctx, "load organization asset libraries failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if _, assigned := libraries[scope.explicitLibraryID]; !assigned {
			return nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this member")
		}
		return &assetLibrarySelection{libraryID: scope.explicitLibraryID, organizationLibrary: library}, nil
	}
	libraries, err := loadOrganizationCallerAssetLibraries(scope.organizationID, scope.responsibleUserID)
	if err != nil {
		logger.LogError(ctx, "load organization asset libraries failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if len(libraries) == 0 {
		return nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this member")
	}
	if len(libraries) > 1 {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "library_id", "multiple asset libraries match this group; specify library_id")
	}
	var libraryID string
	for id := range libraries {
		libraryID = id
		break
	}
	library := libraries[libraryID]
	return &assetLibrarySelection{libraryID: libraryID, organizationLibrary: &library}, nil
}

func authorizeAssetLibraryAccess(ctx context.Context, libraryID string) *AssetAPIError {
	scope, hasScope := assetRequestScopeFromContext(ctx)
	if !hasScope {
		return nil
	}
	if scope.organizationID > 0 {
		libraries, err := loadOrganizationCallerAssetLibraries(scope.organizationID, scope.responsibleUserID)
		if err != nil {
			logger.LogError(ctx, "load organization asset libraries failed: "+err.Error())
			return NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if _, ok := libraries[strings.TrimSpace(libraryID)]; !ok {
			return NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this member")
		}
		return nil
	}
	exists, err := model.ExistsOrganizationAssetLibraryID(effectiveAssetLibraryKey(libraryID))
	if err != nil {
		logger.LogError(ctx, "check organization asset library id failed: "+err.Error())
		return NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if exists {
		return NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this key")
	}
	channelConfig, ok := setting.GetAssetProviderChannel(effectiveAssetLibraryKey(libraryID))
	if !ok {
		return nil
	}
	allowed, resolved := assetLibraryAllowsGroups(channelConfig, scope.groups)
	if !resolved {
		return nil
	}
	if !allowed {
		return NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this group")
	}
	return nil
}

func resolveSelectedAssetUpstream(ctx context.Context) (*assetUpstream, *AssetAPIError) {
	selection, apiErr := selectedAssetLibrary(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if selection.organizationLibrary != nil {
		library := selection.organizationLibrary
		return buildOrganizationAssetUpstream(library, library.ProjectName, library.Endpoint, library.Region)
	}
	if selection.channelConfig.ChannelId <= 0 {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider is not configured")
	}
	return resolveAssetUpstreamForTarget(selection.libraryID, selection.channelConfig, selection.channelConfig.ChannelId, selection.channelConfig.ProjectName, selection.channelConfig.Endpoint, selection.channelConfig.Region)
}

func resolveAssetUpstream() (*assetUpstream, *AssetAPIError) {
	return resolveSelectedAssetUpstream(context.Background())
}

func resolveAssetUpstreamForGroup(ctx context.Context, group *model.AssetGroup) (*assetUpstream, *AssetAPIError) {
	if scope, hasScope := assetRequestScopeFromContext(ctx); hasScope && scope.organizationID > 0 {
		library, err := model.GetOrganizationAssetLibrary(scope.organizationID, strings.TrimSpace(group.LibraryId))
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "organization asset library is unavailable")
			}
			logger.LogError(ctx, "load organization asset library failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		return buildOrganizationAssetUpstream(library, group.ProjectName, group.Endpoint, group.Region)
	}
	libraryID := effectiveAssetLibraryKey(group.LibraryId)
	channelConfig, ok := setting.GetAssetProviderChannel(libraryID)
	if !ok || channelConfig.ChannelId <= 0 {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider is not configured")
	}
	channelID := group.ChannelId
	if channelID <= 0 {
		channelID = channelConfig.ChannelId
	}
	projectName := group.ProjectName
	if projectName == "" {
		projectName = channelConfig.ProjectName
	}
	endpoint := group.Endpoint
	if endpoint == "" {
		endpoint = channelConfig.Endpoint
	}
	endpoint = normalizeAssetEndpoint(endpoint)
	region := strings.TrimSpace(group.Region)
	if region == "" {
		region = strings.TrimSpace(channelConfig.Region)
	}
	return resolveAssetUpstreamForTarget(libraryID, channelConfig, channelID, projectName, endpoint, region)
}

func resolveAssetUpstreamForTarget(libraryID string, channelConfig setting.AssetProviderChannel, channelID int, projectName, endpoint, region string) (*assetUpstream, *AssetAPIError) {
	endpoint = normalizeAssetEndpoint(endpoint)
	region = strings.TrimSpace(region)
	channel, err := model.CacheGetChannel(channelID)
	if err != nil {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider channel is unavailable")
	}
	if channel.Status != common.ChannelStatusEnabled {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider channel is disabled")
	}
	accessKey, secretKey, err := parseArkCredential(channel.Key)
	if err != nil {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "invalid ark channel credential")
	}
	client := arkasset.NewClient(
		endpoint,
		region,
		projectName,
		accessKey,
		secretKey,
		assetUpstreamHTTPClient,
	)
	provider := channelConfig.Provider
	if provider == "" {
		provider = setting.AssetProviderArk
	}
	return &assetUpstream{
		libraryID:   libraryID,
		provider:    provider,
		channelID:   channelID,
		queueKey:    assetChannelQueueKey(channelID),
		qps:         channelConfig.Qps,
		projectName: projectName,
		endpoint:    endpoint,
		region:      region,
		client:      client,
	}, nil
}

func buildOrganizationAssetUpstream(library *model.OrganizationAssetLibrary, projectName, endpoint, region string) (*assetUpstream, *AssetAPIError) {
	if library == nil {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "organization asset library is unavailable")
	}
	accessKey := strings.TrimSpace(library.AccessKey)
	secretKey := strings.TrimSpace(library.SecretKey)
	if accessKey == "" || secretKey == "" {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "organization asset library credential is invalid")
	}
	projectName = strings.TrimSpace(projectName)
	if projectName == "" {
		projectName = strings.TrimSpace(library.ProjectName)
	}
	if projectName == "" {
		projectName = setting.DefaultAssetProjectName
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(library.Endpoint)
	}
	if endpoint == "" {
		endpoint = setting.DefaultAssetEndpoint
	}
	endpoint = normalizeAssetEndpoint(endpoint)
	region = strings.TrimSpace(region)
	if region == "" {
		region = strings.TrimSpace(library.Region)
	}
	if region == "" {
		region = setting.DefaultAssetRegion
	}
	qps := library.Qps
	if qps <= 0 {
		qps = setting.DefaultAssetQPS
	}
	client := arkasset.NewClient(
		endpoint,
		region,
		projectName,
		accessKey,
		secretKey,
		organizationAssetUpstreamHTTPClient,
	)
	return &assetUpstream{
		libraryID:   library.LibraryId,
		provider:    setting.AssetProviderArk,
		channelID:   0,
		queueKey:    organizationAssetLibraryQueueKey(library.LibraryId),
		qps:         qps,
		projectName: projectName,
		endpoint:    endpoint,
		region:      region,
		client:      client,
	}, nil
}

func callAssetUpstream(ctx context.Context, up *assetUpstream, call func(context.Context) error) *AssetAPIError {
	err := assetQueue.Run(ctx, up.queueKey, up.qps, call)
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrAssetQueueTimeout) {
		return NewAssetAPIError(http.StatusTooManyRequests, AssetCodeRateLimitExceeded, "", "asset service is busy, please retry later")
	}
	var apiErr *arkasset.APIError
	if errors.As(err, &apiErr) {
		logger.LogError(ctx, fmt.Sprintf(
			"ark asset api error request_id=%s status=%d code=%s message=%s",
			apiErr.RequestID, apiErr.HTTPStatus, apiErr.Code, apiErr.Message,
		))
	} else {
		logger.LogError(ctx, "ark asset upstream call failed: "+err.Error())
	}
	return mapUpstreamAssetError(err)
}

func newAssetHeadHTTPClient() *http.Client {
	client := newProtectedFetchHTTPClientWithProxy(nil, nil, nil, nil)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	client.Timeout = 5 * time.Second
	return client
}

func newAssetUpstreamHTTPClient() *http.Client {
	client := newProtectedFetchHTTPClientWithProxy(nil, nil, nil, nil)
	client.Timeout = 30 * time.Second
	return client
}

func organizationAssetUpstreamEndpointProtection() (*common.SSRFProtection, bool, error) {
	protection := organizationAssetEndpointProtection()
	fetchSetting := system_setting.GetFetchSetting()
	protection.AllowPrivateIp = fetchSetting.EnableSSRFProtection && fetchSetting.AllowPrivateIp
	return protection, true, nil
}

type organizationAssetEndpointRoundTripper struct {
	next http.RoundTripper
}

func (t *organizationAssetEndpointRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("invalid request")
	}
	protection, _, err := organizationAssetUpstreamEndpointProtection()
	if err != nil {
		return nil, err
	}
	if err := protection.ValidateURLContext(req.Context(), req.URL.String()); err != nil {
		return nil, err
	}
	return t.next.RoundTrip(req)
}

// newOrganizationAssetUpstreamHTTPClient 为组织素材库提供不依赖全局 Fetch 开关的目标校验：
// 即使全局关闭 SSRF 防护也会校验 URL 与解析后的 IP；仅当平台管理员显式开启 SSRF 防护并
// 允许私网时放行私网目标（保存接口仍无条件拒绝私网 endpoint）。
func newOrganizationAssetUpstreamHTTPClient() *http.Client {
	client := newProtectedFetchHTTPClientWithDialer(nil, nil, organizationAssetUpstreamEndpointProtection)
	client.Timeout = 30 * time.Second
	client.Transport = &organizationAssetEndpointRoundTripper{
		next: client.Transport,
	}
	return client
}

func preflightAssetURL(ctx context.Context, rawURL, assetType string) *AssetAPIError {
	waitTimer := time.NewTimer(assetPreflightSlotWait)
	defer waitTimer.Stop()
	select {
	case assetPreflightSlots <- struct{}{}:
		defer func() { <-assetPreflightSlots }()
	case <-waitTimer.C:
		return nil
	case <-ctx.Done():
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return nil
	}
	response, err := assetHeadHTTPClient.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, parseErr := mime.ParseMediaType(contentType)
		if parseErr == nil {
			allowed := assetAllowedContentTypes[assetType]
			if !allowed[strings.ToLower(mediaType)] {
				return NewAssetAPIError(http.StatusBadRequest, AssetCodeUnsupportedMedia, "url", "unsupported media type for asset_type "+assetType)
			}
		}
	}
	if response.ContentLength > assetMediaSizeLimit[assetType] {
		return NewAssetAPIError(http.StatusBadRequest, AssetCodeUnsupportedMedia, "url", "asset file exceeds size limit for asset_type "+assetType)
	}
	return nil
}

func AssetProviderConfigWarningsJSON(raw string) []string {
	channels, err := setting.ParseAssetProviderChannels(raw)
	if err != nil {
		return []string{fmt.Sprintf("AssetProviderChannels is invalid: %v", err)}
	}
	warnings := assetProviderConfigWarningsForChannels(channels)
	return append(warnings, AssetProviderConfigOrganizationWarnings(raw)...)
}

func assetProviderConfigWarnings() []string {
	channels := setting.GetAssetProviderChannels()
	warnings := assetProviderConfigWarningsForChannels(channels)
	return append(warnings, assetProviderOrganizationWarningsForChannels(channels)...)
}

// ValidateAssetProviderChannelsForStorage parses a candidate
// AssetProviderChannels value and rejects library ids that collide with an
// organization asset library id, including soft-deleted ones.
func parseAssetProviderChannelsForStorage(raw string) (map[string]setting.AssetProviderChannel, error) {
	channels, err := setting.ParseAssetProviderChannels(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid AssetProviderChannels: %w", err)
	}
	for libraryID := range channels {
		if err := setting.ValidateAssetProviderChannelID(libraryID); err != nil {
			return nil, fmt.Errorf("invalid AssetProviderChannels: %w", err)
		}
	}
	return channels, nil
}

func parseAssetProviderChannels(raw string) (map[string]setting.AssetProviderChannel, error) {
	channels, err := setting.ParseAssetProviderChannels(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid AssetProviderChannels: %w", err)
	}
	return channels, nil
}

func ValidateAssetProviderChannelsForStorage(raw string) error {
	channels, err := parseAssetProviderChannelsForStorage(raw)
	if err != nil {
		return err
	}
	conflicts, err := organizationAssetLibraryIDConflicts(channels)
	if err != nil {
		return fmt.Errorf("failed to check organization asset library id conflicts: %w", err)
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("AssetProviderChannels conflicts with organization asset library ids: %s", strings.Join(conflicts, ", "))
	}
	return nil
}

// SaveAssetProviderChannels persists a validated platform asset library map
// while holding the AssetProviderChannels option row lock, so concurrent
// organization library creation (which locks the same row) cannot reserve a
// conflicting id on another instance. Platform ids that already exist in the
// persisted configuration keep their legacy spelling; only newly added ids must
// use the canonical lowercase format.
func SaveAssetProviderChannels(raw string) error {
	channels, err := parseAssetProviderChannels(raw)
	if err != nil {
		return err
	}
	return model.UpdateOptionWithRowLock(setting.AssetProviderChannelsKey, raw, func(tx *gorm.DB, currentValue string) error {
		persistedChannels, err := setting.ParseAssetProviderChannels(currentValue)
		if err != nil {
			// A corrupt legacy value must not prevent the administrator from
			// replacing it; treat it as having no preserved ids.
			persistedChannels = map[string]setting.AssetProviderChannel{}
		}
		for libraryID := range channels {
			if _, existed := persistedChannels[libraryID]; existed {
				continue
			}
			if err := setting.ValidateAssetProviderChannelID(libraryID); err != nil {
				return fmt.Errorf("invalid AssetProviderChannels: %w", err)
			}
		}
		organizationLibraryIDs, err := model.ListOrganizationAssetLibraryIDsAnyStateWithTx(tx)
		if err != nil {
			return fmt.Errorf("failed to check organization asset library id conflicts: %w", err)
		}
		conflicts := organizationAssetLibraryIDConflictsFromIDs(channels, organizationLibraryIDs)
		if len(conflicts) > 0 {
			return fmt.Errorf("AssetProviderChannels conflicts with organization asset library ids: %s", strings.Join(conflicts, ", "))
		}
		return nil
	})
}

// AssetProviderConfigOrganizationWarnings reports platform asset library ids
// that collide with organization asset library ids. It returns no warnings
// when there is no database or the value cannot be parsed, and one warning
// when the conflict check itself fails.
func AssetProviderConfigOrganizationWarnings(raw string) []string {
	channels, err := setting.ParseAssetProviderChannels(raw)
	if err != nil {
		return nil
	}
	return assetProviderOrganizationWarningsForChannels(channels)
}

func assetProviderOrganizationWarningsForChannels(channels map[string]setting.AssetProviderChannel) []string {
	conflicts, err := organizationAssetLibraryIDConflicts(channels)
	if err != nil {
		return []string{fmt.Sprintf("failed to check organization asset library id conflicts: %v", err)}
	}
	warnings := make([]string, 0, len(conflicts))
	for _, libraryID := range conflicts {
		warnings = append(warnings, fmt.Sprintf("asset library %q conflicts with an organization asset library", libraryID))
	}
	return warnings
}

func organizationAssetLibraryIDConflicts(channels map[string]setting.AssetProviderChannel) ([]string, error) {
	if model.DB == nil || len(channels) == 0 {
		return nil, nil
	}
	organizationLibraryIDs, err := model.ListOrganizationAssetLibraryIDsAnyState()
	if err != nil {
		return nil, err
	}
	return organizationAssetLibraryIDConflictsFromIDs(channels, organizationLibraryIDs), nil
}

func organizationAssetLibraryIDConflictsFromIDs(channels map[string]setting.AssetProviderChannel, organizationLibraryIDs []string) []string {
	if len(channels) == 0 || len(organizationLibraryIDs) == 0 {
		return nil
	}
	platformIDs := make(map[string]struct{}, len(channels))
	for libraryID := range channels {
		platformIDs[strings.ToLower(libraryID)] = struct{}{}
	}
	conflicts := make([]string, 0)
	for _, libraryID := range organizationLibraryIDs {
		if _, ok := platformIDs[strings.ToLower(libraryID)]; ok {
			conflicts = append(conflicts, libraryID)
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func assetProviderConfigWarningsForChannels(channels map[string]setting.AssetProviderChannel) []string {
	warnings := make([]string, 0)
	if len(channels) == 0 {
		return append(warnings, "asset provider channels are not configured; asset library API is disabled until AssetProviderChannels is set")
	}
	libraryIDs := make([]string, 0, len(channels))
	for libraryID := range channels {
		libraryIDs = append(libraryIDs, libraryID)
	}
	sort.Strings(libraryIDs)
	groupOwners := make(map[string][]string)
	for _, libraryID := range libraryIDs {
		channelConfig := channels[libraryID]
		if strings.TrimSpace(libraryID) == "" {
			warnings = append(warnings, "asset library id must not be empty")
			continue
		}
		if err := setting.ValidateAssetProviderChannelID(libraryID); err != nil {
			warnings = append(warnings, err.Error())
		}
		if channelConfig.Provider != "" && channelConfig.Provider != setting.AssetProviderArk {
			warnings = append(warnings, fmt.Sprintf("asset library %q has unsupported provider %q", libraryID, channelConfig.Provider))
		}
		parsedEndpoint, parseEndpointErr := url.Parse(normalizeAssetEndpoint(channelConfig.Endpoint))
		if parseEndpointErr != nil || parsedEndpoint.Scheme != "https" || parsedEndpoint.Host == "" {
			warnings = append(warnings, fmt.Sprintf("asset library %q endpoint %q must be a valid https URL", libraryID, channelConfig.Endpoint))
		}
		channel, err := model.GetChannelById(channelConfig.ChannelId, true)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("asset library %q channel #%d is unavailable: %v", libraryID, channelConfig.ChannelId, err))
			continue
		}
		if channel.Status != common.ChannelStatusEnabled {
			warnings = append(warnings, fmt.Sprintf("asset library %q channel #%d is disabled (status=%d)", libraryID, channelConfig.ChannelId, channel.Status))
		}
		if channel.Type != constant.ChannelTypeVolcEngine && channel.Type != constant.ChannelTypeDoubaoVideo {
			warnings = append(warnings, fmt.Sprintf(
				"asset library %q channel #%d has unexpected type %d; expected VolcEngine or DoubaoVideo and the same project as the inference key",
				libraryID, channelConfig.ChannelId, channel.Type,
			))
		}
		if _, _, err := parseArkCredential(channel.Key); err != nil {
			warnings = append(warnings, fmt.Sprintf("asset library %q channel #%d credential is invalid: %v", libraryID, channelConfig.ChannelId, err))
		}
		allowedGroups, resolved := assetLibraryAllowedGroups(channelConfig)
		if resolved && len(allowedGroups) == 0 {
			warnings = append(warnings, fmt.Sprintf("asset library %q channel #%d has no groups; asset library will deny all callers unless groups is set", libraryID, channelConfig.ChannelId))
			continue
		}
		if resolved {
			for _, group := range allowedGroups {
				if group == "" {
					continue
				}
				groupOwners[group] = append(groupOwners[group], libraryID)
			}
		}
	}
	groups := make([]string, 0, len(groupOwners))
	for group := range groupOwners {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	for _, group := range groups {
		owners := groupOwners[group]
		if len(owners) > 1 {
			warnings = append(warnings, fmt.Sprintf(
				"asset library group %q is allowed by multiple libraries (%s); callers must specify library_id",
				group, strings.Join(owners, ", "),
			))
		}
	}
	return warnings
}

func ValidateAssetProviderConfig() {
	for _, warning := range assetProviderConfigWarnings() {
		common.SysError(warning)
	}
}

func CreateAssetGroup(ctx context.Context, userID int, name string) (*AssetGroupView, *AssetAPIError) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "name", "name is required")
	}
	if utf8.RuneCountInString(name) > 64 {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "name", "name must be at most 64 characters")
	}
	up, apiErr := resolveSelectedAssetUpstream(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	var providerGroupID string
	if apiErr := callAssetUpstream(ctx, up, func(callCtx context.Context) error {
		id, err := up.client.CreateAssetGroup(callCtx, name)
		if err != nil {
			return err
		}
		providerGroupID = id
		return nil
	}); apiErr != nil {
		return nil, apiErr
	}
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt:       now,
		UpdatedAt:       now,
		UserId:          userID,
		Provider:        up.provider,
		LibraryId:       up.libraryID,
		ProviderGroupId: providerGroupID,
		Name:            name,
		GroupType:       assetGroupTypeAIGC,
		ProjectName:     up.projectName,
		Endpoint:        up.endpoint,
		Region:          up.region,
		ChannelId:       up.channelID,
	}
	if err := model.CreateAssetGroup(group); err != nil {
		logger.LogError(ctx, "create local asset group failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	return &AssetGroupView{ID: group.ProviderGroupId, Name: group.Name, CreatedAt: group.CreatedAt}, nil
}

var assetDefaultGroupGates sync.Map

func lockAssetDefaultGroup(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	value, _ := assetDefaultGroupGates.LoadOrStore(key, make(chan struct{}, 1))
	gate := value.(chan struct{})
	select {
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const (
	assetDefaultGroupClaimPrefix           = "pending-"
	assetDefaultGroupClaimLease            = 30 * time.Second
	assetDefaultGroupWaitTimeout           = 10 * time.Second
	assetDefaultGroupPollInterval          = 50 * time.Millisecond
	assetDefaultGroupCompleteTimeout       = 5 * time.Second
	assetDefaultGroupCompleteRetryInterval = 100 * time.Millisecond
)

func assetDefaultGroupKey(userID int, provider, libraryID string, channelID int, projectName, endpoint, region string) string {
	if libraryID == setting.AssetProviderArk {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%d|%s|%s|%s", userID, provider, channelID, projectName, endpoint, region)))
		return fmt.Sprintf("%x", sum[:])
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s|%d|%s|%s|%s", userID, provider, libraryID, channelID, projectName, endpoint, region)))
	return fmt.Sprintf("%x", sum[:])
}

func assetDefaultGroupWaitError(err error) *AssetAPIError {
	if errors.Is(err, context.DeadlineExceeded) {
		return NewAssetAPIError(http.StatusTooManyRequests, AssetCodeRateLimitExceeded, "", "asset service is busy, please retry later")
	}
	return NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset request canceled")
}

func sleepAssetDefaultGroupPoll(ctx context.Context, deadline time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wait := time.Until(deadline)
	if wait <= 0 {
		return nil
	}
	if wait > assetDefaultGroupPollInterval {
		wait = assetDefaultGroupPollInterval
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func completeDefaultAssetGroupProvisioning(ctx context.Context, group *model.AssetGroup, placeholder, providerGroupID string) (bool, int64, error) {
	var lastErr error
	for {
		now, nowErr := model.CurrentUnixTimestamp(ctx)
		if nowErr == nil {
			completed, completeErr := model.CompleteAssetGroupProvisioning(ctx, group.ID, placeholder, providerGroupID, now)
			if completeErr == nil {
				return completed, now, nil
			}
			lastErr = completeErr
		} else {
			lastErr = nowErr
		}
		timer := time.NewTimer(assetDefaultGroupCompleteRetryInterval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			if lastErr != nil {
				return false, 0, lastErr
			}
			return false, 0, ctx.Err()
		}
	}
}

func provisionDefaultAssetGroup(ctx context.Context, up *assetUpstream, group *model.AssetGroup, placeholder string) (*model.AssetGroup, *AssetAPIError) {
	provisionCtx, cancelProvision := context.WithCancel(ctx)
	defer cancelProvision()
	heartbeatCtx, cancelHeartbeat := context.WithCancel(context.Background())
	stopHeartbeat := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(assetDefaultGroupClaimLease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				now, err := model.CurrentUnixTimestamp(heartbeatCtx)
				if err == nil {
					var touched bool
					touched, err = model.TouchAssetGroupProvisioning(heartbeatCtx, group.ID, placeholder, now)
					if err == nil && !touched {
						cancelProvision()
						return
					}
				}
				if err != nil {
					if heartbeatCtx.Err() == nil {
						logger.LogError(ctx, "refresh asset default group claim failed: "+err.Error())
						cancelProvision()
					}
					return
				}
			case <-stopHeartbeat:
				return
			}
		}
	}()
	stopHeartbeatLoop := func() {
		close(stopHeartbeat)
		cancelHeartbeat()
		<-heartbeatDone
	}
	var providerGroupID string
	apiErr := callAssetUpstream(provisionCtx, up, func(callCtx context.Context) error {
		id, createErr := up.client.CreateAssetGroup(callCtx, group.Name)
		if createErr != nil {
			return createErr
		}
		providerGroupID = id
		return nil
	})
	if apiErr != nil {
		stopHeartbeatLoop()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		deleteErr := model.DeleteAssetGroupClaim(cleanupCtx, group.ID, placeholder)
		cancelCleanup()
		if deleteErr != nil {
			logger.LogError(ctx, "delete asset default group claim failed: "+deleteErr.Error())
		}
		return nil, apiErr
	}
	completeCtx, cancelComplete := context.WithTimeout(context.Background(), assetDefaultGroupCompleteTimeout)
	completed, completedAt, completeErr := completeDefaultAssetGroupProvisioning(completeCtx, group, placeholder, providerGroupID)
	cancelComplete()
	stopHeartbeatLoop()
	if completeErr != nil {
		logger.LogError(ctx, "complete asset default group provisioning failed: "+completeErr.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if !completed {
		logger.LogError(ctx, fmt.Sprintf("asset default group claim #%d was taken over before completion", group.ID))
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	group.ProviderGroupId = providerGroupID
	group.Provisioning = false
	group.UpdatedAt = completedAt
	return group, nil
}

func ensureDefaultAssetGroup(ctx context.Context, userID int, up *assetUpstream) (*model.AssetGroup, *AssetAPIError) {
	defaultName := fmt.Sprintf("user-%d", userID)
	defaultKey := assetDefaultGroupKey(userID, up.provider, up.libraryID, up.channelID, up.projectName, up.endpoint, up.region)
	lockKey := fmt.Sprintf("%d|%s|%s|%d|%s|%s|%s", userID, up.provider, up.libraryID, up.channelID, up.projectName, up.endpoint, up.region)
	unlock, lockErr := lockAssetDefaultGroup(ctx, lockKey)
	if lockErr != nil {
		return nil, assetDefaultGroupWaitError(lockErr)
	}
	defer unlock()

	deadline := time.Now().Add(assetDefaultGroupWaitTimeout)
	for {
		if time.Now().After(deadline) {
			return nil, NewAssetAPIError(http.StatusTooManyRequests, AssetCodeRateLimitExceeded, "", "asset service is busy, please retry later")
		}
		groups, listErr := model.ListAssetGroupsByUser(userID, up.provider)
		if listErr != nil {
			logger.LogError(ctx, "list asset groups failed: "+listErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		nowUnix, nowErr := model.CurrentUnixTimestamp(ctx)
		if nowErr != nil {
			logger.LogError(ctx, "read database clock failed: "+nowErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		var pending *model.AssetGroup
		for i := range groups {
			group := &groups[i]
			if group.Name != defaultName || effectiveAssetLibraryKey(group.LibraryId) != up.libraryID || group.ChannelId != up.channelID || group.ProjectName != up.projectName ||
				normalizeAssetEndpoint(group.Endpoint) != up.endpoint || strings.TrimSpace(group.Region) != up.region {
				continue
			}
			if !group.Provisioning {
				return group, nil
			}
			pending = group
			break
		}
		if pending != nil {
			if nowUnix-pending.UpdatedAt >= int64(assetDefaultGroupClaimLease/time.Second) {
				placeholder := assetDefaultGroupClaimPrefix + uuid.NewString()
				taken, takeoverErr := model.TakeoverAssetGroupProvisioning(ctx, pending.ID, pending.ProviderGroupId, pending.UpdatedAt, placeholder, nowUnix)
				if takeoverErr != nil {
					logger.LogError(ctx, "takeover asset default group claim failed: "+takeoverErr.Error())
					return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
				}
				if taken {
					return provisionDefaultAssetGroup(ctx, up, pending, placeholder)
				}
				continue
			}
			if waitErr := sleepAssetDefaultGroupPoll(ctx, deadline); waitErr != nil {
				return nil, assetDefaultGroupWaitError(waitErr)
			}
			continue
		}
		placeholder := assetDefaultGroupClaimPrefix + uuid.NewString()
		claim := &model.AssetGroup{
			CreatedAt:       nowUnix,
			UpdatedAt:       nowUnix,
			UserId:          userID,
			Provider:        up.provider,
			LibraryId:       up.libraryID,
			ProviderGroupId: placeholder,
			DefaultGroupKey: &defaultKey,
			Provisioning:    true,
			Name:            defaultName,
			GroupType:       assetGroupTypeAIGC,
			ProjectName:     up.projectName,
			Endpoint:        up.endpoint,
			Region:          up.region,
			ChannelId:       up.channelID,
		}
		if createErr := model.CreateAssetGroup(claim); createErr == nil {
			return provisionDefaultAssetGroup(ctx, up, claim, placeholder)
		} else if !model.IsDuplicateKeyError(model.DB, createErr) {
			logger.LogError(ctx, "create asset default group claim failed: "+createErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if waitErr := sleepAssetDefaultGroupPoll(ctx, deadline); waitErr != nil {
			return nil, assetDefaultGroupWaitError(waitErr)
		}
	}
}

func SubmitAsset(ctx context.Context, userID, tokenID int, input SubmitAssetInput) (*SubmitAssetResult, *AssetAPIError) {
	parsedURL, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "url", "url must be an http or https URL")
	}
	if _, ok := assetMediaSizeLimit[input.AssetType]; !ok {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "asset_type", "asset_type must be one of image, video, audio")
	}
	if input.GroupID != "" && !assetGroupIDPattern.MatchString(input.GroupID) {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "group_id", "group_id is invalid")
	}
	if utf8.RuneCountInString(input.Name) > 64 {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "name", "name must be at most 64 characters")
	}
	up, apiErr := resolveSelectedAssetUpstream(ctx)
	if apiErr != nil {
		return nil, apiErr
	}

	var group *model.AssetGroup
	if input.GroupID != "" {
		group, err = model.GetAssetGroupByProviderId(userID, up.provider, input.GroupID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeGroupNotFound, "", "asset group not found")
			}
			logger.LogError(ctx, "load asset group failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if effectiveAssetLibraryKey(group.LibraryId) != up.libraryID || group.ChannelId != up.channelID || group.ProjectName != up.projectName ||
			normalizeAssetEndpoint(group.Endpoint) != up.endpoint || strings.TrimSpace(group.Region) != up.region {
			return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeGroupNotFound, "", "asset group not found")
		}
	}
	if apiErr := preflightAssetURL(ctx, parsedURL.String(), input.AssetType); apiErr != nil {
		return nil, apiErr
	}
	if input.GroupID == "" {
		group, apiErr = ensureDefaultAssetGroup(ctx, userID, up)
		if apiErr != nil {
			return nil, apiErr
		}
	}

	var providerAssetID string
	if apiErr := callAssetUpstream(ctx, up, func(callCtx context.Context) error {
		id, err := up.client.CreateAsset(callCtx, arkasset.CreateAssetRequest{
			GroupID:   group.ProviderGroupId,
			AssetType: assetArkTypes[input.AssetType],
			URL:       parsedURL.String(),
			Name:      input.Name,
		})
		if err != nil {
			return err
		}
		providerAssetID = id
		return nil
	}); apiErr != nil {
		return nil, apiErr
	}

	authMaterial := ""
	if input.AuthMaterial != nil {
		encoded, marshalErr := common.Marshal(input.AuthMaterial)
		if marshalErr != nil {
			logger.LogError(ctx, "marshal asset auth material failed: "+marshalErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		authMaterial = string(encoded)
	}
	now := time.Now().Unix()
	asset := &model.Asset{
		CreatedAt:       now,
		UpdatedAt:       now,
		UserId:          userID,
		CreatedTokenId:  tokenID,
		OwnerScope:      assetOwnerScopeUser,
		Provider:        up.provider,
		LibraryId:       up.libraryID,
		ProviderAssetId: providerAssetID,
		GroupId:         group.ID,
		AssetType:       input.AssetType,
		Name:            input.Name,
		SourceUrl:       parsedURL.String(),
		Status:          assetStatusSubmitted,
		AuthMaterial:    authMaterial,
	}
	if err := model.CreateAsset(asset); err != nil {
		logger.LogError(ctx, "persist asset failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	return &SubmitAssetResult{
		ID:       asset.ProviderAssetId,
		Status:   asset.Status,
		AssetURI: "asset://" + asset.ProviderAssetId,
	}, nil
}

type AssetView struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	AssetURI   string `json:"asset_uri"`
	AssetType  string `json:"asset_type"`
	GroupID    string `json:"group_id"`
	FailCode   string `json:"fail_code"`
	FailReason string `json:"fail_reason"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
}

type AssetListView struct {
	Total     int64       `json:"total"`
	Items     []AssetView `json:"items"`
	NextToken string      `json:"next_token"`
}

type ListAssetsQuery struct {
	Status     string
	GroupID    string
	AssetType  string
	NextToken  string
	MaxResults int
	LibraryID  string
}

func assetResourceLibraryID(asset *model.Asset, group *model.AssetGroup) string {
	if strings.TrimSpace(group.LibraryId) != "" {
		return effectiveAssetLibraryKey(group.LibraryId)
	}
	return effectiveAssetLibraryKey(asset.LibraryId)
}

func accessibleAssetLibraryIDs(ctx context.Context) ([]string, map[string]struct{}, *AssetAPIError) {
	scope, hasScope := assetRequestScopeFromContext(ctx)
	if !hasScope {
		return nil, nil, nil
	}
	if scope.organizationID > 0 {
		libraries, err := loadOrganizationCallerAssetLibraries(scope.organizationID, scope.responsibleUserID)
		if err != nil {
			logger.LogError(ctx, "load organization asset libraries failed: "+err.Error())
			return nil, nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if scope.explicitLibraryID != "" {
			if _, assigned := libraries[scope.explicitLibraryID]; assigned {
				return []string{scope.explicitLibraryID}, map[string]struct{}{scope.explicitLibraryID: {}}, nil
			}
			if _, err := model.GetOrganizationAssetLibrary(scope.organizationID, scope.explicitLibraryID); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
				}
				logger.LogError(ctx, "load organization asset library failed: "+err.Error())
				return nil, nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
			}
			return nil, nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this member")
		}
		if len(libraries) == 0 {
			return nil, nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this member")
		}
		ids := make([]string, 0, len(libraries))
		set := make(map[string]struct{}, len(libraries))
		for libraryID := range libraries {
			ids = append(ids, libraryID)
			set[libraryID] = struct{}{}
		}
		sort.Strings(ids)
		return ids, set, nil
	}
	if scope.explicitLibraryID != "" {
		exists, err := model.ExistsOrganizationAssetLibraryID(scope.explicitLibraryID)
		if err != nil {
			logger.LogError(ctx, "check organization asset library id failed: "+err.Error())
			return nil, nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if exists {
			return nil, nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
		}
	}
	configs := setting.GetAssetProviderChannels()
	if len(configs) == 0 {
		return nil, nil, nil
	}
	if explicit := effectiveAssetLibraryKey(scope.explicitLibraryID); scope.explicitLibraryID != "" {
		config, ok := configs[explicit]
		if !ok {
			return nil, nil, NewAssetAPIError(http.StatusNotFound, AssetCodeLibraryNotFound, "library_id", "asset library not found")
		}
		allowed, resolved := assetLibraryAllowsGroups(config, scope.groups)
		if resolved && !allowed {
			return nil, nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this group")
		}
		return []string{explicit}, map[string]struct{}{explicit: {}}, nil
	}
	ids := make([]string, 0, len(configs))
	set := make(map[string]struct{}, len(configs))
	for libraryID, channelConfig := range configs {
		if allowed, resolved := assetLibraryAllowsGroups(channelConfig, scope.groups); !resolved || allowed {
			ids = append(ids, libraryID)
			set[libraryID] = struct{}{}
		}
	}
	if len(ids) == 0 {
		return nil, nil, NewAssetAPIError(http.StatusForbidden, AssetCodeAccessDenied, "", "asset library is not available for this group")
	}
	sort.Strings(ids)
	return ids, set, nil
}

func mapArkAssetStatus(status string) string {
	switch status {
	case "Active":
		return assetStatusActive
	case "Failed":
		return assetStatusFailed
	case "Processing":
		return assetStatusUploading
	default:
		return assetStatusUploading
	}
}

func assetViewFromModel(asset *model.Asset, groupProviderID string) AssetView {
	return AssetView{
		ID:         asset.ProviderAssetId,
		Status:     asset.Status,
		AssetURI:   "asset://" + asset.ProviderAssetId,
		AssetType:  asset.AssetType,
		GroupID:    groupProviderID,
		FailCode:   asset.FailCode,
		FailReason: asset.FailMessage,
		CreatedAt:  asset.CreatedAt,
		UpdatedAt:  asset.UpdatedAt,
	}
}

func GetAsset(ctx context.Context, userID int, providerAssetId string) (*AssetView, *AssetAPIError) {
	asset, err := model.GetAssetByProviderId(providerAssetId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
		}
		logger.LogError(ctx, "load asset failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if asset.UserId != userID {
		return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
	}
	group, err := model.GetAssetGroupById(asset.GroupId)
	if err != nil {
		logger.LogError(ctx, "load asset group failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if group.UserId != userID {
		return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
	}
	if apiErr := authorizeAssetLibraryAccess(ctx, assetResourceLibraryID(asset, group)); apiErr != nil {
		return nil, apiErr
	}

	now := time.Now().Unix()
	terminal := asset.Status == assetStatusActive || asset.Status == assetStatusFailed
	if !terminal && (asset.LastSyncedAt == 0 || now-asset.LastSyncedAt >= 2) {
		up, apiErr := resolveAssetUpstreamForGroup(ctx, group)
		if apiErr != nil {
			return nil, apiErr
		}
		var state arkasset.AssetState
		if apiErr := callAssetUpstream(ctx, up, func(callCtx context.Context) error {
			var fetchErr error
			state, fetchErr = up.client.GetAsset(callCtx, asset.ProviderAssetId)
			return fetchErr
		}); apiErr != nil {
			return nil, apiErr
		}
		newStatus := mapArkAssetStatus(state.Status)
		failCode, failMessage := "", ""
		if newStatus == assetStatusFailed && state.Error != nil {
			failCode = state.Error.Code
			failMessage = state.Error.Message
		}
		updatedAt := asset.UpdatedAt
		if newStatus != asset.Status || failCode != asset.FailCode || failMessage != asset.FailMessage {
			updatedAt = now
		}
		applied, err := model.UpdateAssetState(asset.ID, asset.LastSyncedAt, newStatus, failCode, failMessage, now, updatedAt)
		if err != nil {
			logger.LogError(ctx, "update asset state failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if !applied {
			reloaded, reloadErr := model.GetAssetByProviderId(providerAssetId)
			if reloadErr != nil {
				if errors.Is(reloadErr, gorm.ErrRecordNotFound) {
					return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
				}
				logger.LogError(ctx, "reload asset failed: "+reloadErr.Error())
				return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
			}
			if reloaded.UserId != userID {
				return nil, NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
			}
			if reloaded.GroupId != group.ID {
				reloadGroup, groupErr := model.GetAssetGroupById(reloaded.GroupId)
				if groupErr != nil {
					logger.LogError(ctx, "load asset group failed: "+groupErr.Error())
					return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
				}
				group = reloadGroup
			}
			asset = reloaded
		} else {
			asset.Status = newStatus
			asset.FailCode = failCode
			asset.FailMessage = failMessage
			asset.LastSyncedAt = now
			asset.UpdatedAt = updatedAt
		}
		InvalidateAssetAccess(asset.ProviderAssetId)
	}

	view := assetViewFromModel(asset, group.ProviderGroupId)
	return &view, nil
}

func ListAssets(ctx context.Context, userID int, query ListAssetsQuery) (*AssetListView, *AssetAPIError) {
	maxResults := query.MaxResults
	if maxResults <= 0 {
		maxResults = 20
	}
	if maxResults > 100 {
		maxResults = 100
	}
	emptyList := func() *AssetListView {
		return &AssetListView{Total: 0, Items: []AssetView{}, NextToken: ""}
	}
	provider := setting.AssetProviderArk
	accessibleLibraryIDs, accessibleLibrarySet, accessErr := accessibleAssetLibraryIDs(ctx)
	if accessErr != nil {
		return nil, accessErr
	}
	var excludeLibraryIDs []string
	if scope, hasScope := assetRequestScopeFromContext(ctx); !hasScope || scope.organizationID <= 0 {
		orgLibraryIDs, excludeErr := model.ListOrganizationAssetLibraryIDsAnyState()
		if excludeErr != nil {
			logger.LogError(ctx, "list organization asset library ids failed: "+excludeErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		excludeLibraryIDs = orgLibraryIDs
	}

	var groupID int64
	if query.GroupID != "" {
		group, err := model.GetAssetGroupByProviderId(userID, provider, query.GroupID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return emptyList(), nil
			}
			logger.LogError(ctx, "load asset group failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if accessibleLibrarySet != nil {
			if _, allowed := accessibleLibrarySet[effectiveAssetLibraryKey(group.LibraryId)]; !allowed {
				return emptyList(), nil
			}
		}
		groupID = group.ID
	}

	var cursorID int64
	if query.NextToken != "" {
		cursorAsset, err := model.GetAssetRecordByProviderId(query.NextToken)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return emptyList(), nil
			}
			logger.LogError(ctx, "load asset cursor failed: "+err.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		if cursorAsset.UserId != userID || cursorAsset.Provider != provider {
			return emptyList(), nil
		}
		if accessibleLibrarySet != nil {
			if _, allowed := accessibleLibrarySet[effectiveAssetLibraryKey(cursorAsset.LibraryId)]; !allowed {
				return emptyList(), nil
			}
		}
		cursorID = cursorAsset.ID
	}

	rows, total, err := model.ListAssetsByUser(userID, model.AssetListFilter{
		Provider:          provider,
		Status:            query.Status,
		AssetType:         query.AssetType,
		GroupId:           groupID,
		LibraryIds:        accessibleLibraryIDs,
		ExcludeLibraryIds: excludeLibraryIDs,
		CursorId:          cursorID,
		Limit:             maxResults + 1,
	})
	if err != nil {
		logger.LogError(ctx, "list assets failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	nextToken := ""
	if len(rows) > maxResults {
		nextToken = rows[maxResults-1].ProviderAssetId
		rows = rows[:maxResults]
	}
	views := make([]AssetView, 0, len(rows))
	groupProviderIDs := make(map[int64]string)
	for i := range rows {
		providerGroupID, ok := groupProviderIDs[rows[i].GroupId]
		if !ok {
			group, groupErr := model.GetAssetGroupById(rows[i].GroupId)
			switch {
			case groupErr != nil:
				logger.LogError(ctx, "load asset group failed: "+groupErr.Error())
			case group.UserId != userID:
				logger.LogWarn(ctx, fmt.Sprintf(
					"asset group #%d does not belong to user %d; hiding group id for asset %s",
					rows[i].GroupId, userID, rows[i].ProviderAssetId,
				))
			default:
				providerGroupID = group.ProviderGroupId
			}
			groupProviderIDs[rows[i].GroupId] = providerGroupID
		}
		views = append(views, assetViewFromModel(&rows[i], providerGroupID))
	}
	return &AssetListView{Total: total, Items: views, NextToken: nextToken}, nil
}

func DeleteAsset(ctx context.Context, userID int, providerAssetId string) *AssetAPIError {
	asset, err := model.GetAssetByProviderId(providerAssetId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
		}
		logger.LogError(ctx, "load asset failed: "+err.Error())
		return NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if asset.UserId != userID {
		return NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
	}
	group, err := model.GetAssetGroupById(asset.GroupId)
	if err != nil {
		logger.LogError(ctx, "load asset group failed: "+err.Error())
		return NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	if group.UserId != userID {
		return NewAssetAPIError(http.StatusNotFound, AssetCodeNotFound, "", "asset not found")
	}
	if apiErr := authorizeAssetLibraryAccess(ctx, assetResourceLibraryID(asset, group)); apiErr != nil {
		return apiErr
	}
	up, apiErr := resolveAssetUpstreamForGroup(ctx, group)
	if apiErr != nil {
		return apiErr
	}
	if apiErr := callAssetUpstream(ctx, up, func(callCtx context.Context) error {
		return up.client.DeleteAsset(callCtx, asset.ProviderAssetId)
	}); apiErr != nil && apiErr.Code != AssetCodeNotFound {
		return apiErr
	}
	if err := model.MarkAssetDeleted(asset.ID, time.Now().Unix()); err != nil {
		logger.LogError(ctx, "mark asset deleted failed: "+err.Error())
		return NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	InvalidateAssetAccess(asset.ProviderAssetId)
	return nil
}
