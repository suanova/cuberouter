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
	"gorm.io/gorm"
)

const (
	assetStatusSubmitted = "submitted"
	assetStatusUploading = "uploading"
	assetStatusActive    = "active"
	assetStatusFailed    = "failed"
	assetGroupTypeAIGC   = "AIGC"
	assetOwnerScopeUser  = "user"
)

// AssetStatusActive is the only asset status that generation requests may reference.
const AssetStatusActive = assetStatusActive

var (
	assetUpstreamHTTPClient = &http.Client{Timeout: 30 * time.Second}
	assetHeadHTTPClient     = newAssetHeadHTTPClient()
	assetGroupIDPattern     = regexp.MustCompile(`^group-[A-Za-z0-9-]+$`)
	assetMediaSizeLimit     = map[string]int64{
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
	provider    string
	channelID   int
	qps         int
	projectName string
	endpoint    string
	region      string
	client      *arkasset.Client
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

func resolveAssetUpstream() (*assetUpstream, *AssetAPIError) {
	channelConfig, ok := setting.GetAssetProviderChannel(setting.AssetProviderArk)
	if !ok || channelConfig.ChannelId <= 0 {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider is not configured")
	}
	return resolveAssetUpstreamForTarget(channelConfig, channelConfig.ChannelId, channelConfig.ProjectName, channelConfig.Endpoint, channelConfig.Region)
}

func resolveAssetUpstreamForGroup(group *model.AssetGroup) (*assetUpstream, *AssetAPIError) {
	channelConfig, ok := setting.GetAssetProviderChannel(setting.AssetProviderArk)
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
	region := group.Region
	if region == "" {
		region = channelConfig.Region
	}
	return resolveAssetUpstreamForTarget(channelConfig, channelID, projectName, endpoint, region)
}

func resolveAssetUpstreamForTarget(channelConfig setting.AssetProviderChannel, channelID int, projectName, endpoint, region string) (*assetUpstream, *AssetAPIError) {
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
	return &assetUpstream{
		provider:    setting.AssetProviderArk,
		channelID:   channelID,
		qps:         channelConfig.Qps,
		projectName: projectName,
		endpoint:    endpoint,
		region:      region,
		client:      client,
	}, nil
}

func callAssetUpstream(ctx context.Context, up *assetUpstream, call func(context.Context) error) *AssetAPIError {
	err := assetQueue.Run(ctx, up.channelID, up.qps, call)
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

func preflightAssetURL(ctx context.Context, rawURL, assetType string) *AssetAPIError {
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

func assetProviderConfigWarnings() []string {
	warnings := make([]string, 0)
	channels := setting.GetAssetProviderChannels()
	if len(channels) == 0 {
		return append(warnings, "asset provider channels are not configured; asset library API is disabled until AssetProviderChannels is set")
	}
	channelConfig, ok := channels[setting.AssetProviderArk]
	if !ok {
		return append(warnings, "asset provider ark is not configured in AssetProviderChannels")
	}
	channel, err := model.GetChannelById(channelConfig.ChannelId, true)
	if err != nil {
		return append(warnings, fmt.Sprintf("asset provider channel #%d is unavailable: %v", channelConfig.ChannelId, err))
	}
	if channel.Status != common.ChannelStatusEnabled {
		warnings = append(warnings, fmt.Sprintf("asset provider channel #%d is disabled (status=%d)", channelConfig.ChannelId, channel.Status))
	}
	if channel.Type != constant.ChannelTypeVolcEngine && channel.Type != constant.ChannelTypeDoubaoVideo {
		warnings = append(warnings, fmt.Sprintf(
			"asset provider channel #%d has unexpected type %d; expected VolcEngine or DoubaoVideo and the same project as the inference key",
			channelConfig.ChannelId, channel.Type,
		))
	}
	if _, _, err := parseArkCredential(channel.Key); err != nil {
		warnings = append(warnings, fmt.Sprintf("asset provider channel #%d credential is invalid: %v", channelConfig.ChannelId, err))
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
	up, apiErr := resolveAssetUpstream()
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

func assetDefaultGroupKey(userID int, provider string, channelID int, projectName, endpoint, region string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%d|%s|%s|%s", userID, provider, channelID, projectName, endpoint, region)))
	return fmt.Sprintf("%x", sum[:])
}

func ensureDefaultAssetGroup(ctx context.Context, userID int, up *assetUpstream) (*model.AssetGroup, *AssetAPIError) {
	defaultName := fmt.Sprintf("user-%d", userID)
	defaultKey := assetDefaultGroupKey(userID, up.provider, up.channelID, up.projectName, up.endpoint, up.region)
	lockKey := fmt.Sprintf("%d|%s|%d|%s|%s|%s", userID, up.provider, up.channelID, up.projectName, up.endpoint, up.region)
	unlock, lockErr := lockAssetDefaultGroup(ctx, lockKey)
	if lockErr != nil {
		if errors.Is(lockErr, context.DeadlineExceeded) {
			return nil, NewAssetAPIError(http.StatusTooManyRequests, AssetCodeRateLimitExceeded, "", "asset service is busy, please retry later")
		}
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset request canceled")
	}
	defer unlock()
	redisUnlock, redisLockErr := acquireAssetDefaultGroupRedisLock(ctx, defaultKey)
	if redisLockErr != nil {
		if errors.Is(redisLockErr, context.DeadlineExceeded) {
			return nil, NewAssetAPIError(http.StatusTooManyRequests, AssetCodeRateLimitExceeded, "", "asset service is busy, please retry later")
		}
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset request canceled")
	}
	if redisUnlock != nil {
		defer redisUnlock()
	}

	findMatching := func() (*model.AssetGroup, *AssetAPIError) {
		groups, listErr := model.ListAssetGroupsByUser(userID, up.provider)
		if listErr != nil {
			logger.LogError(ctx, "list asset groups failed: "+listErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		for i := range groups {
			if groups[i].Name == defaultName && groups[i].ChannelId == up.channelID && groups[i].ProjectName == up.projectName &&
				groups[i].Endpoint == up.endpoint && groups[i].Region == up.region {
				return &groups[i], nil
			}
		}
		return nil, nil
	}

	group, apiErr := findMatching()
	if apiErr != nil || group != nil {
		return group, apiErr
	}
	var providerGroupID string
	if apiErr := callAssetUpstream(ctx, up, func(callCtx context.Context) error {
		id, createErr := up.client.CreateAssetGroup(callCtx, defaultName)
		if createErr != nil {
			return createErr
		}
		providerGroupID = id
		return nil
	}); apiErr != nil {
		return nil, apiErr
	}
	// Re-check after the upstream call so a group created concurrently by
	// another replica is reused instead of duplicated.
	group, apiErr = findMatching()
	if apiErr != nil {
		return nil, apiErr
	}
	if group != nil {
		logger.LogWarn(ctx, fmt.Sprintf(
			"asset default group already exists for user %d; reusing %s and leaving upstream group %s unused",
			userID, group.ProviderGroupId, providerGroupID,
		))
		return group, nil
	}
	now := time.Now().Unix()
	group = &model.AssetGroup{
		CreatedAt:       now,
		UpdatedAt:       now,
		UserId:          userID,
		Provider:        up.provider,
		ProviderGroupId: providerGroupID,
		DefaultGroupKey: &defaultKey,
		Name:            defaultName,
		GroupType:       assetGroupTypeAIGC,
		ProjectName:     up.projectName,
		Endpoint:        up.endpoint,
		Region:          up.region,
		ChannelId:       up.channelID,
	}
	if err := model.CreateAssetGroup(group); err != nil {
		existing, recheckErr := findMatching()
		if recheckErr != nil {
			return nil, recheckErr
		}
		if existing != nil {
			logger.LogWarn(ctx, fmt.Sprintf(
				"asset default group already exists for user %d; reusing %s and leaving upstream group %s unused",
				userID, existing.ProviderGroupId, providerGroupID,
			))
			return existing, nil
		}
		logger.LogError(ctx, "create local default asset group failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	return group, nil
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
	up, apiErr := resolveAssetUpstream()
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
		if group.ChannelId != up.channelID || group.ProjectName != up.projectName ||
			group.Endpoint != up.endpoint || group.Region != up.region {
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

	now := time.Now().Unix()
	terminal := asset.Status == assetStatusActive || asset.Status == assetStatusFailed
	if !terminal && (asset.LastSyncedAt == 0 || now-asset.LastSyncedAt >= 2) {
		up, apiErr := resolveAssetUpstreamForGroup(group)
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
		cursorID = cursorAsset.ID
	}

	rows, total, err := model.ListAssetsByUser(userID, model.AssetListFilter{
		Provider:  provider,
		Status:    query.Status,
		AssetType: query.AssetType,
		GroupId:   groupID,
		CursorId:  cursorID,
		Limit:     maxResults + 1,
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
			if groupErr == nil {
				providerGroupID = group.ProviderGroupId
			} else {
				logger.LogError(ctx, "load asset group failed: "+groupErr.Error())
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
	up, apiErr := resolveAssetUpstreamForGroup(group)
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
