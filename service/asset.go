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
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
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

var (
	assetUpstreamHTTPClient = &http.Client{Timeout: 30 * time.Second}
	assetHeadHTTPClient     = &http.Client{Timeout: 5 * time.Second}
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
	channel, err := model.CacheGetChannel(channelConfig.ChannelId)
	if err != nil {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "asset provider channel is unavailable")
	}
	accessKey, secretKey, err := parseArkCredential(channel.Key)
	if err != nil {
		return nil, NewAssetAPIError(http.StatusBadGateway, AssetCodeUpstreamUnavailable, "", "invalid ark channel credential")
	}
	client := arkasset.NewClient(
		channelConfig.Endpoint,
		channelConfig.Region,
		channelConfig.ProjectName,
		accessKey,
		secretKey,
		assetUpstreamHTTPClient,
	)
	return &assetUpstream{
		provider:    setting.AssetProviderArk,
		channelID:   channelConfig.ChannelId,
		qps:         channelConfig.Qps,
		projectName: channelConfig.ProjectName,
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

func ValidateAssetProviderConfig() {
	channels := setting.GetAssetProviderChannels()
	if len(channels) == 0 {
		common.SysError("asset provider channels are not configured; asset library API is disabled until AssetProviderChannels is set")
		return
	}
	channelConfig, ok := channels[setting.AssetProviderArk]
	if !ok {
		common.SysError("asset provider ark is not configured in AssetProviderChannels")
		return
	}
	channel, err := model.CacheGetChannel(channelConfig.ChannelId)
	if err != nil {
		common.SysError(fmt.Sprintf("asset provider channel #%d is unavailable: %v", channelConfig.ChannelId, err))
		return
	}
	if channel.Type != constant.ChannelTypeVolcEngine && channel.Type != constant.ChannelTypeDoubaoVideo {
		common.SysError(fmt.Sprintf(
			"asset provider channel #%d has unexpected type %d; expected VolcEngine or DoubaoVideo and the same project as the inference key",
			channelConfig.ChannelId, channel.Type,
		))
	}
	if _, _, err := parseArkCredential(channel.Key); err != nil {
		common.SysError(fmt.Sprintf("asset provider channel #%d credential is invalid: %v", channelConfig.ChannelId, err))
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
		ChannelId:       up.channelID,
	}
	if err := model.CreateAssetGroup(group); err != nil {
		logger.LogError(ctx, "create local asset group failed: "+err.Error())
		return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
	}
	return &AssetGroupView{ID: group.ProviderGroupId, Name: group.Name, CreatedAt: group.CreatedAt}, nil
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
	if utf8.RuneCountInString(input.Name) > 191 {
		return nil, NewAssetAPIError(http.StatusBadRequest, AssetCodeInvalidParameter, "name", "name must be at most 191 characters")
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
	} else {
		groups, listErr := model.ListAssetGroupsByUser(userID, up.provider)
		if listErr != nil {
			logger.LogError(ctx, "list asset groups failed: "+listErr.Error())
			return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
		}
		defaultName := fmt.Sprintf("user-%d", userID)
		for i := range groups {
			if groups[i].Name == defaultName {
				group = &groups[i]
				break
			}
		}
		if group == nil {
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
			now := time.Now().Unix()
			group = &model.AssetGroup{
				CreatedAt:       now,
				UpdatedAt:       now,
				UserId:          userID,
				Provider:        up.provider,
				ProviderGroupId: providerGroupID,
				Name:            defaultName,
				GroupType:       assetGroupTypeAIGC,
				ProjectName:     up.projectName,
				ChannelId:       up.channelID,
			}
			if err := model.CreateAssetGroup(group); err != nil {
				logger.LogError(ctx, "create local default asset group failed: "+err.Error())
				return nil, NewAssetAPIError(http.StatusInternalServerError, AssetCodeInternalError, "", "internal server error")
			}
		}
	}

	if apiErr := preflightAssetURL(ctx, parsedURL.String(), input.AssetType); apiErr != nil {
		return nil, apiErr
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
