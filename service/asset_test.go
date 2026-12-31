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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	testAssetUserA  = 7
	testAssetUserB  = 8
	testAssetTokenA = 11
	testAssetTokenB = 12
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type mockArkCall struct {
	Action        string
	Body          map[string]any
	Raw           []byte
	Authorization string
}

type mockArkServer struct {
	server    *httptest.Server
	mu        sync.Mutex
	calls     []mockArkCall
	responder map[string]func(body map[string]any) (int, string)
}

func newMockArkServer(t *testing.T) *mockArkServer {
	t.Helper()
	mock := &mockArkServer{responder: make(map[string]func(body map[string]any) (int, string))}
	mock.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = common.Unmarshal(raw, &body)
		action := r.URL.Query().Get("Action")
		mock.mu.Lock()
		mock.calls = append(mock.calls, mockArkCall{Action: action, Body: body, Raw: raw, Authorization: r.Header.Get("Authorization")})
		responder := mock.responder[action]
		mock.mu.Unlock()
		if responder == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"Code":"UnknownAction","Message":"no mock responder"}}}`))
			return
		}
		status, envelope := responder(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(envelope))
	}))
	t.Cleanup(mock.server.Close)
	return mock
}

func (m *mockArkServer) on(action string, responder func(body map[string]any) (int, string)) {
	m.mu.Lock()
	m.responder[action] = responder
	m.mu.Unlock()
}

func (m *mockArkServer) callsFor(action string) []mockArkCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	matched := make([]mockArkCall, 0)
	for _, call := range m.calls {
		if call.Action == action {
			matched = append(matched, call)
		}
	}
	return matched
}

type assetServiceFixture struct {
	db      *gorm.DB
	ark     *mockArkServer
	channel *model.Channel
}

func configureAssetProvider(t *testing.T, endpoint string, channelID int) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{
		setting.AssetProviderChannelsKey: fmt.Sprintf(
			`{"ark":{"channel_id":%d,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":10000}}`,
			channelID, endpoint,
		),
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func setupAssetServiceTest(t *testing.T) *assetServiceFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-service.db?_pragma=busy_timeout(30000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Asset{}, &model.AssetGroup{}, &model.Channel{}, &model.User{}, &model.Token{}, &model.OrganizationAssetLibrary{}))

	previousDB := model.DB
	previousMemoryCache := common.MemoryCacheEnabled
	previousRedisEnabled := common.RedisEnabled
	previousRedisClient := common.RDB
	previousHeadClient := assetHeadHTTPClient
	previousUpstreamClient := assetUpstreamHTTPClient
	previousOrganizationUpstreamClient := organizationAssetUpstreamHTTPClient
	previousQueue := assetQueue
	previousCache := assetAccessCache
	model.DB = db
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	common.RDB = nil
	assetQueue = newAssetQueue(assetQueueCapacity, assetQueueWaitTimeout)
	assetAccessCache = newAssetAccessCacheStore(assetAccessCacheCapacity, assetAccessCacheTTL, time.Now)
	assetHeadHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Content-Type": []string{"image/png"}},
			ContentLength: 10,
			Body:          io.NopCloser(strings.NewReader("")),
			Request:       request,
		}, nil
	})}
	t.Cleanup(func() {
		model.DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCache
		common.RedisEnabled = previousRedisEnabled
		common.RDB = previousRedisClient
		assetHeadHTTPClient = previousHeadClient
		assetUpstreamHTTPClient = previousUpstreamClient
		organizationAssetUpstreamHTTPClient = previousOrganizationUpstreamClient
		assetQueue = previousQueue
		assetAccessCache = previousCache
		_ = sqlDB.Close()
	})

	require.NoError(t, db.Create(&model.User{
		Id: testAssetUserA, Username: "asset-user-a", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Quota: 1000, Group: "default", AuthVersion: 1, AffCode: "asset-aff-a",
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id: testAssetUserB, Username: "asset-user-b", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Quota: 1000, Group: "default", AuthVersion: 1, AffCode: "asset-aff-b",
	}).Error)
	channel := &model.Channel{
		Id: 54, Type: constant.ChannelTypeVolcEngine, Key: "AKTEST|SKTEST",
		Status: common.ChannelStatusEnabled, Name: "ark-asset", Models: "doubao-seedance-2-5-260628", Group: "default",
	}
	require.NoError(t, db.Create(channel).Error)

	ark := newMockArkServer(t)
	assetUpstreamHTTPClient = ark.server.Client()
	organizationAssetUpstreamHTTPClient = ark.server.Client()
	configureAssetProvider(t, ark.server.URL, channel.Id)
	return &assetServiceFixture{db: db, ark: ark, channel: channel}
}

func (f *assetServiceFixture) seedAssetGroup(t *testing.T, userID int, providerGroupID, name string) *model.AssetGroup {
	t.Helper()
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: userID, Provider: "ark",
		ProviderGroupId: providerGroupID, Name: name, GroupType: "AIGC",
		ProjectName: "proj", Endpoint: f.ark.server.URL, Region: "cn-beijing", ChannelId: 54,
	}
	require.NoError(t, model.CreateAssetGroup(group))
	return group
}

func (f *assetServiceFixture) seedAsset(t *testing.T, userID int, providerAssetID string, groupID int64, assetType, status string) *model.Asset {
	t.Helper()
	now := time.Now().Unix()
	asset := &model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: userID, CreatedTokenId: testAssetTokenA,
		OwnerScope: "user", Provider: "ark", ProviderAssetId: providerAssetID,
		GroupId: groupID, AssetType: assetType, Status: status,
		SourceUrl: "https://files.example/" + providerAssetID,
	}
	require.NoError(t, model.CreateAsset(asset))
	return asset
}

func (f *assetServiceFixture) forceLastSynced(t *testing.T, assetID int64, lastSyncedAt int64) {
	t.Helper()
	require.NoError(t, f.db.Model(&model.Asset{}).Where("id = ?", assetID).Update("last_synced_at", lastSyncedAt).Error)
}

func TestCreateAssetGroupPersistsAndReturnsView(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{"RequestId":"req-1"},"Result":{"Id":"group-1"}}`
	})

	view, apiErr := CreateAssetGroup(context.Background(), testAssetUserA, "my_figures")
	require.Nil(t, apiErr)
	require.NotNil(t, view)
	assert.Equal(t, "group-1", view.ID)
	assert.Equal(t, "my_figures", view.Name)
	assert.Greater(t, view.CreatedAt, int64(0))

	calls := fixture.ark.callsFor("CreateAssetGroup")
	require.Len(t, calls, 1)
	assert.Equal(t, "my_figures", calls[0].Body["Name"])
	assert.Equal(t, "proj", calls[0].Body["ProjectName"])

	groups, err := model.ListAssetGroupsByUser(testAssetUserA, "ark")
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Equal(t, "group-1", groups[0].ProviderGroupId)
	assert.Equal(t, "AIGC", groups[0].GroupType)
	assert.Equal(t, "proj", groups[0].ProjectName)
	assert.Equal(t, 54, groups[0].ChannelId)

	for _, name := range []string{"", strings.Repeat("a", 65), "   "} {
		_, apiErr := CreateAssetGroup(context.Background(), testAssetUserA, name)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)
		assert.Equal(t, "name", apiErr.Param)
	}
	assert.Len(t, fixture.ark.callsFor("CreateAssetGroup"), 1)
}

func TestSubmitAssetWithExplicitGroup(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "my_figures")
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{"RequestId":"req-2"},"Result":{"Id":"asset-1"}}`
	})

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		GroupID:   "group-1",
		URL:       "https://files.example/a.png",
		AssetType: "image",
		Name:      "pic",
		AuthMaterial: &AssetAuthMaterial{
			AuthorizationURL: "https://auth.example/doc",
			Declarer:         "me",
			UsageScope:       "all",
		},
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	assert.Equal(t, "asset-1", result.ID)
	assert.Equal(t, "submitted", result.Status)
	assert.Equal(t, "asset://asset-1", result.AssetURI)

	calls := fixture.ark.callsFor("CreateAsset")
	require.Len(t, calls, 1)
	assert.Equal(t, "group-1", calls[0].Body["GroupId"])
	assert.Equal(t, "Image", calls[0].Body["AssetType"])
	assert.Equal(t, "https://files.example/a.png", calls[0].Body["URL"])
	assert.Equal(t, "pic", calls[0].Body["Name"])
	assert.Equal(t, "proj", calls[0].Body["ProjectName"])

	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, testAssetUserA, asset.UserId)
	assert.Equal(t, testAssetTokenA, asset.CreatedTokenId)
	assert.Equal(t, "user", asset.OwnerScope)
	assert.Equal(t, "ark", asset.Provider)
	assert.Equal(t, "asset-1", asset.ProviderAssetId)
	assert.Equal(t, group.ID, asset.GroupId)
	assert.Equal(t, "image", asset.AssetType)
	assert.Equal(t, "pic", asset.Name)
	assert.Equal(t, "https://files.example/a.png", asset.SourceUrl)
	assert.Equal(t, "submitted", asset.Status)
	assert.Equal(t, int64(0), asset.LastSyncedAt)
	var authMaterial map[string]any
	require.NoError(t, common.UnmarshalJsonStr(asset.AuthMaterial, &authMaterial))
	assert.Equal(t, "https://auth.example/doc", authMaterial["authorization_url"])
	assert.Equal(t, "me", authMaterial["declarer"])
	assert.Equal(t, "all", authMaterial["usage_scope"])
}

func TestSubmitAssetAutoCreatesUserGroupOnce(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-9"}}`
	})
	var assetCalls int
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		assetCalls++
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"asset-%d"}}`, assetCalls)
	})

	for i := 0; i < 2; i++ {
		result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
			URL:       "https://files.example/a.png",
			AssetType: "image",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, result)
	}
	groupCalls := fixture.ark.callsFor("CreateAssetGroup")
	require.Len(t, groupCalls, 1)
	assert.Equal(t, "user-7", groupCalls[0].Body["Name"])
	assert.Equal(t, "proj", groupCalls[0].Body["ProjectName"])

	groups, err := model.ListAssetGroupsByUser(testAssetUserA, "ark")
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Equal(t, "group-9", groups[0].ProviderGroupId)
	first, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	second, err := model.GetAssetByProviderId("asset-2")
	require.NoError(t, err)
	assert.Equal(t, groups[0].ID, first.GroupId)
	assert.Equal(t, groups[0].ID, second.GroupId)
}

func TestSubmitAssetValidation(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	cases := []struct {
		name  string
		input SubmitAssetInput
		param string
	}{
		{name: "ftp url", input: SubmitAssetInput{URL: "ftp://files.example/a.png", AssetType: "image"}, param: "url"},
		{name: "relative url", input: SubmitAssetInput{URL: "/relative.png", AssetType: "image"}, param: "url"},
		{name: "bad asset type", input: SubmitAssetInput{URL: "https://files.example/a.png", AssetType: "text"}, param: "asset_type"},
		{name: "bad group id", input: SubmitAssetInput{URL: "https://files.example/a.png", AssetType: "image", GroupID: "abc"}, param: "group_id"},
		{name: "long name", input: SubmitAssetInput{URL: "https://files.example/a.png", AssetType: "image", Name: strings.Repeat("a", 192)}, param: "name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, tc.input)
			require.NotNil(t, apiErr)
			assert.Equal(t, http.StatusBadRequest, apiErr.Status)
			assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)
			assert.Equal(t, tc.param, apiErr.Param)
			assert.NotEmpty(t, apiErr.Message)
		})
	}
	assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
}

func TestSubmitAssetPreflight(t *testing.T) {
	cases := []struct {
		name       string
		roundTrip  func(*http.Request) (*http.Response, error)
		wantStatus int
		wantCode   string
	}{
		{
			name: "matching content type and length",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"image/png"}}, ContentLength: 10, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
		},
		{
			name: "content type with parameters",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"image/png; charset=utf-8"}}, ContentLength: 10, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
		},
		{
			name: "unsupported content type",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/pdf"}}, ContentLength: 10, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   AssetCodeUnsupportedMedia,
		},
		{
			name: "oversized image",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"image/png"}}, ContentLength: (30 << 20) + 1, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   AssetCodeUnsupportedMedia,
		},
		{
			name: "head 404 continues",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"application/pdf"}}, ContentLength: 1 << 30, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
		},
		{
			name: "head error continues",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("dial failed")
			},
		},
		{
			name: "missing content length continues",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"image/png"}}, ContentLength: -1, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
		},
		{
			name: "malformed content type continues",
			roundTrip: func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{";;;"}}, ContentLength: 10, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := setupAssetServiceTest(t)
			fixture.seedAssetGroup(t, testAssetUserA, "group-1", "my_figures")
			fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
				return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
			})
			assetHeadHTTPClient = &http.Client{Transport: roundTripFunc(tc.roundTrip)}

			_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
				GroupID:   "group-1",
				URL:       "https://files.example/a.png",
				AssetType: "image",
			})
			if tc.wantStatus == 0 {
				require.Nil(t, apiErr)
				assert.Len(t, fixture.ark.callsFor("CreateAsset"), 1)
				return
			}
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.wantStatus, apiErr.Status)
			assert.Equal(t, tc.wantCode, apiErr.Code)
			assert.Equal(t, "url", apiErr.Param)
			assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
		})
	}
}

func TestSubmitAssetGroupNotOwned(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.seedAssetGroup(t, testAssetUserB, "group-b", "other")
	for _, groupID := range []string{"group-b", "group-unknown"} {
		_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
			GroupID:   groupID,
			URL:       "https://files.example/a.png",
			AssetType: "image",
		})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeGroupNotFound, apiErr.Code)
		assert.Equal(t, "asset group not found", apiErr.Message)
	}
	assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
}

func TestResolveAssetUpstreamConfigErrors(t *testing.T) {
	t.Run("missing provider config", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = map[string]string{}
		common.OptionMapRWMutex.Unlock()
		_, apiErr := resolveAssetUpstream()
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.Status)
		assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
		assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
	})

	t.Run("missing channel", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		configureAssetProvider(t, fixture.ark.server.URL, 999)
		_, apiErr := resolveAssetUpstream()
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.Status)
		assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	})

	t.Run("invalid credential", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("key", "badtoken").Error)
		_, apiErr := resolveAssetUpstream()
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.Status)
		assert.Equal(t, "invalid ark channel credential", apiErr.Message)
	})
}

func TestParseArkCredential(t *testing.T) {
	ak, sk, err := parseArkCredential("AKTEST|SKTEST")
	require.NoError(t, err)
	assert.Equal(t, "AKTEST", ak)
	assert.Equal(t, "SKTEST", sk)

	ak, sk, err = parseArkCredential(" AKTEST | SKTEST ")
	require.NoError(t, err)
	assert.Equal(t, "AKTEST", ak)
	assert.Equal(t, "SKTEST", sk)

	for _, raw := range []string{"AKTEST", "", "AK|"} {
		_, _, err = parseArkCredential(raw)
		assert.Error(t, err, "credential %q", raw)
	}
}

func arkGetAssetEnvelope(id, status, failCode, failMessage string) string {
	if failCode != "" {
		return fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q,"Status":%q,"Error":{"Code":%q,"Message":%q}}}`, id, status, failCode, failMessage)
	}
	return fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q,"Status":%q}}`, id, status)
}

func TestGetAssetFailedStatusMapping(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, arkGetAssetEnvelope(asset.ProviderAssetId, "Failed", "FaceMismatch", "face mismatch")
	})

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	require.NotNil(t, view)
	assert.Equal(t, "failed", view.Status)
	assert.Equal(t, "FaceMismatch", view.FailCode)
	assert.Equal(t, "face mismatch", view.FailReason)
	assert.Equal(t, "asset://asset-1", view.AssetURI)
	assert.Equal(t, "group-1", view.GroupID)
	assert.Equal(t, "image", view.AssetType)
	assert.Equal(t, asset.CreatedAt, view.CreatedAt)

	stored, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, "failed", stored.Status)
	assert.Equal(t, "FaceMismatch", stored.FailCode)
	assert.Equal(t, "face mismatch", stored.FailMessage)
	assert.Greater(t, stored.LastSyncedAt, int64(0))
}

func TestGetAssetStatusTransitionsAndTerminalShortCircuit(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	upstreamStatus := "Processing"
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, arkGetAssetEnvelope(asset.ProviderAssetId, upstreamStatus, "", "")
	})

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	assert.Equal(t, "", view.FailCode)
	assert.Equal(t, "", view.FailReason)

	fixture.forceLastSynced(t, asset.ID, time.Now().Unix()-3)
	upstreamStatus = "Active"
	view, apiErr = GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "active", view.Status)
	assert.Equal(t, "", view.FailCode)
	assert.Equal(t, "", view.FailReason)

	fixture.forceLastSynced(t, asset.ID, time.Now().Unix()-3)
	upstreamStatus = "Failed"
	view, apiErr = GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "active", view.Status, "terminal status must not be refreshed")
	assert.Len(t, fixture.ark.callsFor("GetAsset"), 2)
}

func TestGetAssetThrottleWithinWindow(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, arkGetAssetEnvelope(asset.ProviderAssetId, "Processing", "", "")
	})

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	assert.Len(t, fixture.ark.callsFor("GetAsset"), 1)

	view, apiErr = GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	assert.Len(t, fixture.ark.callsFor("GetAsset"), 1)

	fixture.forceLastSynced(t, asset.ID, time.Now().Unix()-3)
	view, apiErr = GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	assert.Len(t, fixture.ark.callsFor("GetAsset"), 2)
}

func TestGetAssetThrottleSnapshotFields(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "uploading")
	fixedUpdatedAt := time.Now().Unix() - 50
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Updates(map[string]any{
		"updated_at": fixedUpdatedAt, "fail_code": "OldCode", "fail_message": "old message",
		"last_synced_at": time.Now().Unix(),
	}).Error)

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	assert.Equal(t, fixedUpdatedAt, view.UpdatedAt)
	assert.Equal(t, "OldCode", view.FailCode)
	assert.Equal(t, "old message", view.FailReason)
	assert.Empty(t, fixture.ark.callsFor("GetAsset"))
}

func TestGetAssetOwnershipBranches(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	deleted := fixture.seedAsset(t, testAssetUserA, "asset-2", group.ID, "image", "active")
	require.NoError(t, model.MarkAssetDeleted(deleted.ID, time.Now().Unix()))

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "active", view.Status)

	foreignErr := func() *AssetAPIError { _, err := GetAsset(context.Background(), testAssetUserB, "asset-1"); return err }()
	unknownErr := func() *AssetAPIError {
		_, err := GetAsset(context.Background(), testAssetUserA, "asset-unknown")
		return err
	}()
	deletedErr := func() *AssetAPIError { _, err := GetAsset(context.Background(), testAssetUserA, "asset-2"); return err }()
	for _, apiErr := range []*AssetAPIError{foreignErr, unknownErr, deletedErr} {
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeNotFound, apiErr.Code)
		assert.Equal(t, "asset not found", apiErr.Message)
	}
	assert.Empty(t, fixture.ark.callsFor("GetAsset"))
}

func TestDeleteAssetConflictAndSuccess(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	_, _, found, err := LookupAssetAccess(context.Background(), "asset-1")
	require.NoError(t, err)
	require.True(t, found)

	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusConflict, `{"ResponseMetadata":{"RequestId":"req-d","Error":{"Code":"InvalidAction.RunningTaskDeletion","Message":"used by task"}}}`
	})
	apiErr := DeleteAsset(context.Background(), testAssetUserA, "asset-1")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusConflict, apiErr.Status)
	assert.Equal(t, AssetCodeRunningTaskDeletion, apiErr.Code)
	assert.Equal(t, "used by task", apiErr.Message)
	_, err = model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)

	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{}}`
	})
	require.Nil(t, DeleteAsset(context.Background(), testAssetUserA, "asset-1"))
	_, err = model.GetAssetByProviderId("asset-1")
	assert.Error(t, err)
	_, apiErr = GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.Status)
	list, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(0), list.Total)
	assert.NotNil(t, list.Items)
	assert.Empty(t, list.Items)
	_, _, found, err = LookupAssetAccess(context.Background(), "asset-1")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestListAssetsPaginationAndScoping(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	groupA := fixture.seedAssetGroup(t, testAssetUserA, "group-a", "gA")
	groupB := fixture.seedAssetGroup(t, testAssetUserB, "group-b", "gB")
	fixture.seedAsset(t, testAssetUserA, "asset-1", groupA.ID, "image", "active")
	fixture.seedAsset(t, testAssetUserA, "asset-2", groupA.ID, "video", "active")
	fixture.seedAsset(t, testAssetUserA, "asset-3", groupA.ID, "image", "uploading")
	fixture.seedAsset(t, testAssetUserA, "asset-4", groupA.ID, "image", "active")
	fixture.seedAsset(t, testAssetUserA, "asset-5", groupA.ID, "audio", "active")
	fixture.seedAsset(t, testAssetUserB, "asset-6", groupB.ID, "image", "active")

	page, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 2})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(5), page.Total)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "asset-5", page.Items[0].ID)
	assert.Equal(t, "asset-4", page.Items[1].ID)
	assert.Equal(t, "asset-4", page.NextToken)

	page2, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 2, NextToken: page.NextToken})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(5), page2.Total)
	require.Len(t, page2.Items, 2)
	assert.Equal(t, "asset-3", page2.Items[0].ID)
	assert.Equal(t, "asset-2", page2.Items[1].ID)
	assert.Equal(t, "asset-2", page2.NextToken)

	page3, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 2, NextToken: page2.NextToken})
	require.Nil(t, apiErr)
	require.Len(t, page3.Items, 1)
	assert.Equal(t, "asset-1", page3.Items[0].ID)
	assert.Equal(t, "", page3.NextToken)
	assert.Equal(t, int64(5), page3.Total)

	activePage, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{Status: "active"})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(4), activePage.Total)
	require.Len(t, activePage.Items, 4)
	for _, item := range activePage.Items {
		assert.Equal(t, "active", item.Status)
	}

	videoPage, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{AssetType: "video"})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(1), videoPage.Total)
	require.Len(t, videoPage.Items, 1)
	assert.Equal(t, "asset-2", videoPage.Items[0].ID)

	groupPage, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{GroupID: "group-a"})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(5), groupPage.Total)
	for _, item := range groupPage.Items {
		assert.Equal(t, "group-a", item.GroupID)
	}

	for _, query := range []ListAssetsQuery{{GroupID: "group-b"}, {GroupID: "group-unknown"}, {NextToken: "asset-6"}} {
		empty, apiErr := ListAssets(context.Background(), testAssetUserA, query)
		require.Nil(t, apiErr)
		assert.Equal(t, int64(0), empty.Total)
		assert.NotNil(t, empty.Items)
		assert.Empty(t, empty.Items)
		assert.Equal(t, "", empty.NextToken)
	}

	defaultPage, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 0})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(5), defaultPage.Total)
	assert.Len(t, defaultPage.Items, 5)

	bulk := make([]model.Asset, 0, 105)
	nowBase := time.Now().Unix()
	for i := 1; i <= 105; i++ {
		bulk = append(bulk, model.Asset{
			CreatedAt: nowBase, UpdatedAt: nowBase, UserId: testAssetUserA, Provider: "ark",
			ProviderAssetId: fmt.Sprintf("bulk-%d", i), GroupId: groupA.ID, AssetType: "image", Status: "active",
		})
	}
	require.NoError(t, fixture.db.Create(&bulk).Error)
	capped, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 200})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(110), capped.Total)
	assert.Len(t, capped.Items, 100)
	assert.NotEmpty(t, capped.NextToken)
}

func TestLookupAssetAccessCacheLRUAndTTL(t *testing.T) {
	t.Run("cache hit and invalidation", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
		asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
		userID, status, found, err := LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, testAssetUserA, userID)
		assert.Equal(t, "active", status)

		require.NoError(t, fixture.db.Where("id = ?", asset.ID).Delete(&model.Asset{}).Error)
		userID, status, found, err = LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		assert.True(t, found, "cache hit must not hit DB")
		assert.Equal(t, testAssetUserA, userID)
		assert.Equal(t, "active", status)

		InvalidateAssetAccess("asset-1")
		_, _, found, err = LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		assert.False(t, found)
	})

	t.Run("lru eviction", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
		assetA := fixture.seedAsset(t, testAssetUserA, "asset-a", group.ID, "image", "active")
		assetB := fixture.seedAsset(t, testAssetUserA, "asset-b", group.ID, "image", "active")
		assetC := fixture.seedAsset(t, testAssetUserA, "asset-c", group.ID, "image", "active")
		previousCache := assetAccessCache
		assetAccessCache = newAssetAccessCacheStore(2, time.Minute, time.Now)
		t.Cleanup(func() { assetAccessCache = previousCache })

		for _, id := range []string{"asset-a", "asset-b", "asset-c"} {
			_, _, found, err := LookupAssetAccess(context.Background(), id)
			require.NoError(t, err)
			require.True(t, found)
		}
		require.NoError(t, fixture.db.Where("id IN ?", []int64{assetA.ID, assetB.ID, assetC.ID}).Delete(&model.Asset{}).Error)
		_, _, found, err := LookupAssetAccess(context.Background(), "asset-a")
		require.NoError(t, err)
		assert.False(t, found, "least recently used entry must be evicted")
		_, _, found, err = LookupAssetAccess(context.Background(), "asset-b")
		require.NoError(t, err)
		assert.True(t, found, "remaining entry must stay cached")
	})

	t.Run("ttl expiry", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
		asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
		current := time.Now()
		previousCache := assetAccessCache
		assetAccessCache = newAssetAccessCacheStore(4, time.Minute, func() time.Time { return current })
		t.Cleanup(func() { assetAccessCache = previousCache })

		_, _, found, err := LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		require.True(t, found)
		require.NoError(t, fixture.db.Where("id = ?", asset.ID).Delete(&model.Asset{}).Error)
		_, _, found, err = LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		assert.True(t, found)
		current = current.Add(2 * time.Minute)
		_, _, found, err = LookupAssetAccess(context.Background(), "asset-1")
		require.NoError(t, err)
		assert.False(t, found, "expired entry must miss")
	})
}

func TestPreflightAssetURLSlotWaitIsBounded(t *testing.T) {
	previousSlots := assetPreflightSlots
	previousWait := assetPreflightSlotWait
	previousClient := assetHeadHTTPClient
	assetPreflightSlots = make(chan struct{}, 1)
	assetPreflightSlots <- struct{}{}
	assetPreflightSlotWait = 20 * time.Millisecond
	var called atomic.Bool
	assetHeadHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		called.Store(true)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, ContentLength: 0, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	})}
	t.Cleanup(func() {
		assetPreflightSlots = previousSlots
		assetPreflightSlotWait = previousWait
		assetHeadHTTPClient = previousClient
	})

	start := time.Now()
	apiErr := preflightAssetURL(context.Background(), "https://files.example/a.png", "image")
	assert.Nil(t, apiErr)
	assert.Less(t, time.Since(start), time.Second)
	assert.False(t, called.Load(), "saturated preflight slots must time out without sending HEAD")
}

func TestPreflightAssetURLFollowsFetchSetting(t *testing.T) {
	previous := assetHeadHTTPClient
	assetHeadHTTPClient = newAssetHeadHTTPClient()
	t.Cleanup(func() { assetHeadHTTPClient = previous })
	fetchSetting := system_setting.GetFetchSetting()
	original := *fetchSetting
	t.Cleanup(func() { *fetchSetting = original })

	run := func(t *testing.T, configure func(), wantCalled bool) {
		t.Helper()
		var called atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called.Store(true)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)
		*fetchSetting = original
		configure()
		apiErr := preflightAssetURL(context.Background(), server.URL+"/a.png", "image")
		assert.Nil(t, apiErr)
		assert.Equal(t, wantCalled, called.Load())
	}

	t.Run("default policy blocks private loopback", func(t *testing.T) {
		run(t, func() { *fetchSetting = original }, false)
	})
	t.Run("allow private and port permits request", func(t *testing.T) {
		run(t, func() {
			*fetchSetting = original
			fetchSetting.EnableSSRFProtection = true
			fetchSetting.AllowPrivateIp = true
			fetchSetting.AllowedPorts = []string{"1-65535"}
		}, true)
	})
	t.Run("allowed ports policy blocks disallowed port", func(t *testing.T) {
		run(t, func() {
			*fetchSetting = original
			fetchSetting.EnableSSRFProtection = true
			fetchSetting.AllowPrivateIp = true
			fetchSetting.AllowedPorts = []string{"443"}
		}, false)
	})

	redirectRequest, err := http.NewRequest(http.MethodHead, "https://93.184.216.34/a.png", nil)
	require.NoError(t, err)
	assert.ErrorIs(t, assetHeadHTTPClient.CheckRedirect(redirectRequest, nil), http.ErrUseLastResponse)
}

func TestQueueTimeoutMapsToRateLimited(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, arkGetAssetEnvelope(asset.ProviderAssetId, "Active", "", "")
	})
	assetQueue = newAssetQueue(4, 30*time.Millisecond)
	blockStarted := make(chan struct{})
	release := make(chan struct{})
	blockDone := make(chan error, 1)
	released := false
	releaseWorker := func() {
		if !released {
			released = true
			close(release)
		}
	}
	defer releaseWorker()
	go func() {
		blockDone <- assetQueue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			close(blockStarted)
			<-release
			return nil
		})
	}()
	select {
	case <-blockStarted:
	case err := <-blockDone:
		if err != nil {
			t.Fatalf("blocking queue job failed before starting: %v", err)
		}
		t.Fatal("blocking queue job ended before starting")
	case <-time.After(2 * time.Second):
		t.Fatal("blocking queue job did not start in time")
	}

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	assert.Nil(t, view)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.Status)
	assert.Equal(t, AssetCodeRateLimitExceeded, apiErr.Code)
	assert.Equal(t, "asset service is busy, please retry later", apiErr.Message)
	assert.Empty(t, fixture.ark.callsFor("GetAsset"))

	releaseWorker()
	select {
	case <-blockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("blocking queue job did not finish in time")
	}
}

func TestResolveAssetUpstreamRejectsDisabledChannel(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("status", common.ChannelStatusManuallyDisabled).Error)
	_, apiErr := resolveAssetUpstream()
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.Status)
	assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	assert.Equal(t, "asset provider channel is disabled", apiErr.Message)
}

func TestValidateAssetProviderConfigUsesDatabaseWithMemoryCacheEnabled(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	previous := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = previous })

	assert.Empty(t, assetProviderConfigWarnings())
	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("status", common.ChannelStatusManuallyDisabled).Error)
	warnings := assetProviderConfigWarnings()
	require.NotEmpty(t, warnings)
	assert.Contains(t, strings.Join(warnings, "\n"), "is disabled")
}

func TestDeleteAssetNotFoundRetiresLocalRow(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusNotFound, `{"ResponseMetadata":{"Error":{"Code":"NotFound.asset_id","Message":"asset missing"}}}`
	})
	require.Nil(t, DeleteAsset(context.Background(), testAssetUserA, "asset-1"))
	_, err := model.GetAssetByProviderId("asset-1")
	assert.Error(t, err)
}

func TestDeleteAssetGateway404DoesNotRetireLocalRow(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusNotFound, "404 page not found"
	})
	apiErr := DeleteAsset(context.Background(), testAssetUserA, "asset-1")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.Status)
	assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	_, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err, "gateway 404 must not retire the local asset")
}

func TestDeleteAssetOtherNotFoundCodeDoesNotRetireLocalRow(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusNotFound, `{"ResponseMetadata":{"Error":{"Code":"NotFound.group_id","Message":"group missing"}}}`
	})
	apiErr := DeleteAsset(context.Background(), testAssetUserA, "asset-1")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.Status)
	assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	_, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err, "only NotFound.asset_id may retire the local asset")
}

func TestSubmitAssetScopesDefaultGroupToActiveConfig(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	now := time.Now().Unix()
	oldGroup := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
		ProviderGroupId: "group-old", Name: "user-7", GroupType: "AIGC",
		ProjectName: "proj-old", Endpoint: "https://old-endpoint.example", Region: "cn-old", ChannelId: 54,
	}
	require.NoError(t, model.CreateAssetGroup(oldGroup))
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-new"}}`
	})
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-new"}}`
	})

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	groupCalls := fixture.ark.callsFor("CreateAssetGroup")
	require.Len(t, groupCalls, 1)
	assert.Equal(t, "user-7", groupCalls[0].Body["Name"])
	assert.Equal(t, "proj", groupCalls[0].Body["ProjectName"])

	asset, err := model.GetAssetByProviderId("asset-new")
	require.NoError(t, err)
	assert.NotEqual(t, oldGroup.ID, asset.GroupId)
	newGroup, err := model.GetAssetGroupById(asset.GroupId)
	require.NoError(t, err)
	assert.Equal(t, "group-new", newGroup.ProviderGroupId)
	assert.Equal(t, "proj", newGroup.ProjectName)
	assert.Equal(t, fixture.ark.server.URL, newGroup.Endpoint)
	assert.Equal(t, "cn-beijing", newGroup.Region)

	_, apiErr = SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		GroupID:   "group-old",
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.Status)
	assert.Equal(t, AssetCodeGroupNotFound, apiErr.Code)
}

func TestGetAndDeleteUseStoredGroupProjectAndChannel(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	oldArk := newMockArkServer(t)
	oldChannel := &model.Channel{
		Id: 55, Type: constant.ChannelTypeVolcEngine, Key: "OLDKEY|OLDSK",
		Status: common.ChannelStatusEnabled, Name: "ark-old", Models: "doubao-seedance-2-5-260628", Group: "default",
	}
	require.NoError(t, fixture.db.Create(oldChannel).Error)
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
		ProviderGroupId: "group-old-proj", Name: "g", GroupType: "AIGC",
		ProjectName: "proj-old", Endpoint: oldArk.server.URL, Region: "cn-old", ChannelId: 55,
	}
	require.NoError(t, model.CreateAssetGroup(group))
	require.NoError(t, model.CreateAsset(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
		ProviderAssetId: "asset-old", GroupId: group.ID, AssetType: "image", Status: "submitted",
	}))
	oldArk.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, arkGetAssetEnvelope("asset-old", "Processing", "", "")
	})
	oldArk.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{}}`
	})

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-old")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	getCalls := oldArk.callsFor("GetAsset")
	require.Len(t, getCalls, 1)
	assert.Equal(t, "proj-old", getCalls[0].Body["ProjectName"])
	assert.Contains(t, getCalls[0].Authorization, "Credential=OLDKEY/")
	assert.Contains(t, getCalls[0].Authorization, "/cn-old/ark/request")
	assert.Empty(t, fixture.ark.callsFor("GetAsset"))

	require.Nil(t, DeleteAsset(context.Background(), testAssetUserA, "asset-old"))
	deleteCalls := oldArk.callsFor("DeleteAsset")
	require.Len(t, deleteCalls, 1)
	assert.Equal(t, "proj-old", deleteCalls[0].Body["ProjectName"])
	assert.Contains(t, deleteCalls[0].Authorization, "Credential=OLDKEY/")
	assert.Contains(t, deleteCalls[0].Authorization, "/cn-old/ark/request")
	assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))
}

func TestSubmitAssetNameLimit(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.seedAssetGroup(t, testAssetUserA, "group-1", "my_figures")
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
	})
	_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		GroupID:   "group-1",
		URL:       "https://files.example/a.png",
		AssetType: "image",
		Name:      strings.Repeat("a", 64),
	})
	require.Nil(t, apiErr)

	_, apiErr = SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		GroupID:   "group-1",
		URL:       "https://files.example/a.png",
		AssetType: "image",
		Name:      strings.Repeat("b", 65),
	})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)
	assert.Equal(t, "name", apiErr.Param)
	assert.Equal(t, "name must be at most 64 characters", apiErr.Message)
}

func TestSubmitAssetPreflightBeforeDefaultGroupCreation(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	assetHeadHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Content-Type": []string{"text/html"}},
			ContentLength: 10,
			Body:          io.NopCloser(strings.NewReader("")),
			Request:       request,
		}, nil
	})}
	_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	assert.Equal(t, AssetCodeUnsupportedMedia, apiErr.Code)
	assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
}

func TestSubmitAssetConcurrentDefaultGroupCreation(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	var groupCalls int32
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		atomic.AddInt32(&groupCalls, 1)
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-default"}}`
	})
	var assetSeq int32
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		next := atomic.AddInt32(&assetSeq, 1)
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"asset-c%d"}}`, next)
	})
	var wg sync.WaitGroup
	results := make([]*SubmitAssetResult, 2)
	errs := make([]*AssetAPIError, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
				URL:       "https://files.example/a.png",
				AssetType: "image",
			})
		}(i)
	}
	wg.Wait()
	for i := range results {
		require.Nil(t, errs[i])
		require.NotNil(t, results[i])
	}
	assert.Equal(t, int32(1), atomic.LoadInt32(&groupCalls), "default group must be created once")
	assets, total, err := model.ListAssetsByUser(testAssetUserA, model.AssetListFilter{Provider: "ark", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, assets, 2)
	assert.Equal(t, assets[0].GroupId, assets[1].GroupId)
}

func TestSubmitAssetWaitsForAnotherReplicaProvisioningDefaultGroup(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	now := time.Now().Unix()
	key := assetDefaultGroupKey(testAssetUserA, "ark", "ark", 54, "proj", fixture.ark.server.URL, "cn-beijing")
	pending := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
		ProviderGroupId: "pending-other", DefaultGroupKey: &key, Provisioning: true,
		Name: "user-7", GroupType: "AIGC", ProjectName: "proj",
		Endpoint: fixture.ark.server.URL, Region: "cn-beijing", ChannelId: 54,
	}
	require.NoError(t, fixture.db.Create(pending).Error)
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
	})

	observed := make(chan struct{})
	var observedOnce sync.Once
	callbackName := "test:observe_pending_group_read"
	require.NoError(t, fixture.db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "asset_groups" {
			observedOnce.Do(func() { close(observed) })
		}
	}))
	t.Cleanup(func() { _ = fixture.db.Callback().Query().Remove(callbackName) })

	type submitOutcome struct {
		result *SubmitAssetResult
		err    *AssetAPIError
	}
	resultCh := make(chan submitOutcome, 1)
	go func() {
		result, err := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
			URL:       "https://files.example/a.png",
			AssetType: "image",
		})
		resultCh <- submitOutcome{result: result, err: err}
	}()
	select {
	case <-observed:
	case <-time.After(2 * time.Second):
		t.Fatal("submission did not read the pending default group claim")
	}
	require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", pending.ID).Updates(map[string]any{
		"provider_group_id": "group-winner",
		"provisioning":      false,
	}).Error)
	var outcome submitOutcome
	select {
	case outcome = <-resultCh:
	case <-time.After(2 * time.Second):
		t.Fatal("submission did not finish after the claim completed")
	}
	require.Nil(t, outcome.err)
	require.NotNil(t, outcome.result)
	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, pending.ID, asset.GroupId)
	createCalls := fixture.ark.callsFor("CreateAsset")
	require.Len(t, createCalls, 1)
	assert.Equal(t, "group-winner", createCalls[0].Body["GroupId"])
	assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
}

func TestNormalizeAssetEndpointPreservesEscapedPath(t *testing.T) {
	assert.Equal(t, "https://ark.example", normalizeAssetEndpoint("https://ark.example/"))
	assert.Equal(t, "https://ark.example/team%2Fblue", normalizeAssetEndpoint("https://ark.example/team%2Fblue/"))
	assert.NotEqual(t, normalizeAssetEndpoint("https://ark.example/team%2Fblue"), normalizeAssetEndpoint("https://ark.example/team/blue"))
}

func TestSubmitAssetNonDuplicateClaimInsertErrorFailsFast(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	callbackName := "test:fail_claim_insert"
	require.NoError(t, fixture.db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "asset_groups" {
			_ = tx.AddError(errors.New("disk full"))
		}
	}))
	t.Cleanup(func() { _ = fixture.db.Callback().Create().Remove(callbackName) })
	start := time.Now()
	_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestSubmitAssetRetriesCompletionWithReturnedGroupID(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-1"}}`
	})
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
	})
	var failed atomic.Bool
	callbackName := "test:fail_first_complete"
	require.NoError(t, fixture.db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "asset_groups" {
			return
		}
		updates, ok := tx.Statement.Dest.(map[string]any)
		if !ok {
			return
		}
		if _, hasProvisioning := updates["provisioning"]; !hasProvisioning {
			return
		}
		if failed.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("transient completion failure"))
		}
	}))
	t.Cleanup(func() { _ = fixture.db.Callback().Update().Remove(callbackName) })

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	assert.True(t, failed.Load(), "completion failure must be injected")
	assert.Len(t, fixture.ark.callsFor("CreateAssetGroup"), 1)
	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	group, err := model.GetAssetGroupById(asset.GroupId)
	require.NoError(t, err)
	assert.Equal(t, "group-1", group.ProviderGroupId)
	assert.False(t, group.Provisioning)
}

func TestSubmitAssetTakesOverExpiredDefaultGroupClaim(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	now := time.Now().Unix()
	key := assetDefaultGroupKey(testAssetUserA, "ark", "ark", 54, "proj", fixture.ark.server.URL, "cn-beijing")
	expiredAt := time.Now().Add(-2 * assetDefaultGroupClaimLease).Unix()
	stale := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: expiredAt, UserId: testAssetUserA, Provider: "ark",
		ProviderGroupId: "pending-stale", DefaultGroupKey: &key, Provisioning: true,
		Name: "user-7", GroupType: "AIGC", ProjectName: "proj",
		Endpoint: fixture.ark.server.URL, Region: "cn-beijing", ChannelId: 54,
	}
	require.NoError(t, fixture.db.Create(stale).Error)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-recovered"}}`
	})
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
	})

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	assert.Len(t, fixture.ark.callsFor("CreateAssetGroup"), 1)
	group, err := model.GetAssetGroupById(stale.ID)
	require.NoError(t, err)
	assert.Equal(t, "group-recovered", group.ProviderGroupId)
	assert.False(t, group.Provisioning)
	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, stale.ID, asset.GroupId)
	assert.Equal(t, "group-recovered", fixture.ark.callsFor("CreateAsset")[0].Body["GroupId"])
}

func TestSubmitAssetDefaultGroupFailureReleasesClaim(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusInternalServerError, `{"ResponseMetadata":{"Error":{"Code":"InternalServiceError","Message":"boom"}}}`
	})
	_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.Status)
	assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	groups, err := model.ListAssetGroupsByUser(testAssetUserA, "ark")
	require.NoError(t, err)
	assert.Empty(t, groups)
}

func TestSubmitAssetNormalizesEndpointTrailingSlash(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "user-7")
	require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", group.ID).
		Update("endpoint", fixture.ark.server.URL+"/").Error)
	var assetSeq int32
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		next := atomic.AddInt32(&assetSeq, 1)
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"asset-%d"}}`, next)
	})

	_, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		GroupID:   "group-1",
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, group.ID, asset.GroupId)

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	defaultAsset, err := model.GetAssetByProviderId("asset-2")
	require.NoError(t, err)
	assert.Equal(t, group.ID, defaultAsset.GroupId)
	assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
}

func TestSubmitAssetRecoversFromDefaultGroupInsertConflict(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	now := time.Now().Unix()
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-loser"}}`
	})
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`
	})
	key := assetDefaultGroupKey(testAssetUserA, "ark", "ark", 54, "proj", fixture.ark.server.URL, "cn-beijing")
	var injected atomic.Bool
	callbackName := "test:insert_competing_default_group"
	err := fixture.db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "asset_groups" || !injected.CompareAndSwap(false, true) {
			return
		}
		insertErr := fixture.db.Exec(
			"INSERT INTO asset_groups (created_at, updated_at, user_id, provider, provider_group_id, default_group_key, provisioning, name, group_type, project_name, endpoint, region, channel_id, deleted_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			now, now, testAssetUserA, "ark", "group-winner", key, false, "user-7", "AIGC", "proj", fixture.ark.server.URL, "cn-beijing", 54, 0,
		).Error
		if insertErr != nil {
			t.Logf("insert competing default group failed: %v", insertErr)
		}
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = fixture.db.Callback().Create().Remove(callbackName) })

	result, apiErr := SubmitAsset(context.Background(), testAssetUserA, testAssetTokenA, SubmitAssetInput{
		URL:       "https://files.example/a.png",
		AssetType: "image",
	})
	require.Nil(t, apiErr)
	require.NotNil(t, result)
	assert.True(t, injected.Load())
	asset, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	winner, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-winner")
	require.NoError(t, err)
	assert.Equal(t, winner.ID, asset.GroupId)
	assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	createCalls := fixture.ark.callsFor("CreateAsset")
	require.Len(t, createCalls, 1)
	assert.Equal(t, "group-winner", createCalls[0].Body["GroupId"])
}

func TestLockAssetDefaultGroupWaitIsCancelable(t *testing.T) {
	unlock, err := lockAssetDefaultGroup(context.Background(), "cancelable-gate-key")
	require.NoError(t, err)
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = lockAssetDefaultGroup(ctx, "cancelable-gate-key")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestLockAssetDefaultGroupRejectsCanceledContextWhenAvailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	unlock, err := lockAssetDefaultGroup(ctx, "already-canceled-gate-key")
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, unlock)
	unlock, err = lockAssetDefaultGroup(context.Background(), "already-canceled-gate-key")
	require.NoError(t, err)
	unlock()
}

func TestGetAssetReloadsWhenRefreshWriteIsStale(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	newerSyncedAt := time.Now().Unix() - 1
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		if err := fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Updates(map[string]any{
			"status": "uploading", "last_synced_at": newerSyncedAt,
		}).Error; err != nil {
			return http.StatusInternalServerError, `{"ResponseMetadata":{"Error":{"Code":"MockDbError","Message":"update failed"}}}`
		}
		return http.StatusOK, arkGetAssetEnvelope("asset-1", "Processing", "", "")
	})
	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	require.Nil(t, apiErr)
	assert.Equal(t, "uploading", view.Status)
	stored, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, newerSyncedAt, stored.LastSyncedAt, "stale refresh must not move last_synced_at backwards")
}

func TestGetAssetDoesNotOverwriteNewerTerminalState(t *testing.T) {
	t.Run("terminal state wins", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
		asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Update("status", "active").Error)
			return http.StatusOK, arkGetAssetEnvelope("asset-1", "Processing", "", "")
		})
		view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
		require.Nil(t, apiErr)
		assert.Equal(t, "active", view.Status)
		stored, err := model.GetAssetByProviderId("asset-1")
		require.NoError(t, err)
		assert.Equal(t, "active", stored.Status)
	})

	t.Run("delete wins", func(t *testing.T) {
		fixture := setupAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
		asset := fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			require.NoError(t, model.MarkAssetDeleted(asset.ID, time.Now().Unix()))
			return http.StatusOK, arkGetAssetEnvelope("asset-1", "Processing", "", "")
		})
		view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
		assert.Nil(t, view)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeNotFound, apiErr.Code)
	})
}

func TestGetAssetInvalidUpstreamResultLeavesStateUnchanged(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "submitted")
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{}}`
	})
	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	assert.Nil(t, view)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.Status)
	assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	stored, err := model.GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, "submitted", stored.Status)
	assert.Equal(t, int64(0), stored.LastSyncedAt)
}

func TestListAssetsCursorSurvivesDeletedCursor(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")
	fixture.seedAsset(t, testAssetUserA, "asset-1", group.ID, "image", "active")
	fixture.seedAsset(t, testAssetUserA, "asset-2", group.ID, "image", "active")
	newest := fixture.seedAsset(t, testAssetUserA, "asset-3", group.ID, "image", "active")

	first, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 1})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(3), first.Total)
	require.Len(t, first.Items, 1)
	assert.Equal(t, "asset-3", first.NextToken)

	require.NoError(t, model.MarkAssetDeleted(newest.ID, time.Now().Unix()))
	second, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{MaxResults: 1, NextToken: "asset-3"})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(2), second.Total)
	require.Len(t, second.Items, 1)
	assert.Equal(t, "asset-2", second.Items[0].ID)
	assert.Equal(t, "asset-2", second.NextToken)

	foreign, apiErr := ListAssets(context.Background(), testAssetUserB, ListAssetsQuery{MaxResults: 1, NextToken: "asset-3"})
	require.Nil(t, apiErr)
	assert.Equal(t, int64(0), foreign.Total)
	assert.Empty(t, foreign.Items)
}

func TestAssetUpstreamHTTPClientUsesProtectedTransport(t *testing.T) {
	client := newAssetUpstreamHTTPClient()
	_, ok := client.Transport.(*ssrfProtectedRoundTripper)
	assert.True(t, ok)
	assert.Equal(t, 30*time.Second, client.Timeout)
}

func TestAssetGroupOwnershipMismatchIsHidden(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	foreignGroup := fixture.seedAssetGroup(t, testAssetUserB, "group-foreign", "foreign")
	fixture.seedAsset(t, testAssetUserA, "asset-1", foreignGroup.ID, "image", "active")

	view, apiErr := GetAsset(context.Background(), testAssetUserA, "asset-1")
	assert.Nil(t, view)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.Status)
	assert.Equal(t, AssetCodeNotFound, apiErr.Code)

	deleteErr := DeleteAsset(context.Background(), testAssetUserA, "asset-1")
	require.NotNil(t, deleteErr)
	assert.Equal(t, http.StatusNotFound, deleteErr.Status)
	assert.Equal(t, AssetCodeNotFound, deleteErr.Code)

	list, apiErr := ListAssets(context.Background(), testAssetUserA, ListAssetsQuery{})
	require.Nil(t, apiErr)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "", list.Items[0].GroupID, "group id from another owner must not leak")
}

func TestAssetAccessCacheSkipsFillAfterInvalidation(t *testing.T) {
	store := newAssetAccessCacheStore(4, time.Minute, time.Now)
	staleGeneration := store.generationSnapshot()
	store.delete("unrelated-key")
	store.putIfUnchanged("asset-stale", assetAccessEntry{userID: 7, status: "active"}, staleGeneration)
	_, ok := store.get("asset-stale")
	assert.False(t, ok, "fill started before invalidation must be dropped")

	freshGeneration := store.generationSnapshot()
	store.putIfUnchanged("asset-fresh", assetAccessEntry{userID: 7, status: "active"}, freshGeneration)
	entry, ok := store.get("asset-fresh")
	require.True(t, ok)
	assert.Equal(t, 7, entry.userID)
	assert.Equal(t, "active", entry.status)
}

func TestAssetProviderConfigWarningsJSON(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	valid := fmt.Sprintf(`{"ark":{"channel_id":54,"endpoint":%q,"project_name":"proj","groups":["yiguang"]}}`, fixture.ark.server.URL)
	assert.Empty(t, AssetProviderConfigWarningsJSON(valid))

	require.NoError(t, fixture.db.Create(&model.OrganizationAssetLibrary{
		OrganizationId: 1, LibraryId: "yiguang", Provider: model.OrganizationAssetLibraryProviderArk,
		AccessKey: "AKLTtestaccesskey1234", SecretKey: "secretkeyvalue5678",
	}).Error)
	conflict := fmt.Sprintf(`{"yiguang":{"channel_id":54,"endpoint":%q,"project_name":"proj","groups":["yiguang"]}}`, fixture.ark.server.URL)
	assert.Contains(t, strings.Join(AssetProviderConfigWarningsJSON(conflict), "\n"), "organization asset library")

	invalidJSON := AssetProviderConfigWarningsJSON(`{`)
	require.Len(t, invalidJSON, 1)
	assert.Contains(t, invalidJSON[0], "AssetProviderChannels is invalid")

	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("status", common.ChannelStatusManuallyDisabled).Error)
	disabled := fmt.Sprintf(`{"ark":{"channel_id":54,"endpoint":%q,"project_name":"proj","groups":["yiguang"]}}`, fixture.ark.server.URL)
	assert.Contains(t, strings.Join(AssetProviderConfigWarningsJSON(disabled), "\n"), "is disabled")

	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Updates(map[string]any{
		"status": common.ChannelStatusEnabled,
		"group":  "",
	}).Error)
	emptyGroups := fmt.Sprintf(`{"ark":{"channel_id":54,"endpoint":%q,"project_name":"proj"}}`, fixture.ark.server.URL)
	assert.Contains(t, strings.Join(AssetProviderConfigWarningsJSON(emptyGroups), "\n"), "has no groups")

	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("group", " , ").Error)
	blankGroups := fmt.Sprintf(`{"ark":{"channel_id":54,"endpoint":%q,"project_name":"proj"}}`, fixture.ark.server.URL)
	assert.Contains(t, strings.Join(AssetProviderConfigWarningsJSON(blankGroups), "\n"), "has no groups")
}

func configureAssetLibrariesRaw(t *testing.T, raw string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{setting.AssetProviderChannelsKey: raw}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func TestAssetMultiLibrarySelectionAndIsolation(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	configureAssetLibrariesRaw(t, fmt.Sprintf(
		`{"yiguang":{"channel_id":54,"project_name":"proj_yg","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["yiguang"]},"supplier_b":{"channel_id":54,"project_name":"proj_sb","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["supplier_b"]}}`,
		fixture.ark.server.URL, fixture.ark.server.URL,
	))
	callSeq := 0
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		callSeq++
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"group-multi-%d"}}`, callSeq)
	})

	ygCtx := WithAssetRequestScope(context.Background(), "", []string{"yiguang"})
	ygView, apiErr := CreateAssetGroup(ygCtx, testAssetUserA, "g-yg")
	require.Nil(t, apiErr)
	ygGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", ygView.ID)
	require.NoError(t, err)
	assert.Equal(t, "yiguang", ygGroup.LibraryId)
	assert.Equal(t, "proj_yg", ygGroup.ProjectName)

	sbCtx := WithAssetRequestScope(context.Background(), "", []string{"supplier_b"})
	sbView, apiErr := CreateAssetGroup(sbCtx, testAssetUserA, "g-sb")
	require.Nil(t, apiErr)
	sbGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", sbView.ID)
	require.NoError(t, err)
	assert.Equal(t, "supplier_b", sbGroup.LibraryId)
	assert.Equal(t, "proj_sb", sbGroup.ProjectName)

	_, apiErr = CreateAssetGroup(WithAssetRequestScope(context.Background(), "", []string{"default"}), testAssetUserA, "g-denied")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.Status)
	assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)

	_, apiErr = CreateAssetGroup(WithAssetRequestScope(context.Background(), "", []string{"yiguang", "supplier_b"}), testAssetUserA, "g-ambiguous")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)
	assert.Equal(t, "library_id", apiErr.Param)

	_, apiErr = CreateAssetGroup(WithAssetRequestScope(context.Background(), "ghost", []string{"yiguang"}), testAssetUserA, "g-missing")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.Status)
	assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code)

	explicitView, apiErr := CreateAssetGroup(WithAssetRequestScope(context.Background(), "supplier_b", []string{"yiguang", "supplier_b"}), testAssetUserA, "g-explicit")
	require.Nil(t, apiErr)
	explicitGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", explicitView.ID)
	require.NoError(t, err)
	assert.Equal(t, "supplier_b", explicitGroup.LibraryId)

	assetYg := fixture.seedAsset(t, testAssetUserA, "asset-yg", ygGroup.ID, "image", "active")
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", assetYg.ID).Update("library_id", "yiguang").Error)
	assetSb := fixture.seedAsset(t, testAssetUserA, "asset-sb", sbGroup.ID, "image", "active")
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", assetSb.ID).Update("library_id", "supplier_b").Error)

	ygList, apiErr := ListAssets(ygCtx, testAssetUserA, ListAssetsQuery{})
	require.Nil(t, apiErr)
	require.Equal(t, int64(1), ygList.Total)
	require.Len(t, ygList.Items, 1)
	assert.Equal(t, "asset-yg", ygList.Items[0].ID)

	sbList, apiErr := ListAssets(sbCtx, testAssetUserA, ListAssetsQuery{})
	require.Nil(t, apiErr)
	require.Equal(t, int64(1), sbList.Total)
	require.Len(t, sbList.Items, 1)
	assert.Equal(t, "asset-sb", sbList.Items[0].ID)

	_, apiErr = GetAsset(sbCtx, testAssetUserA, "asset-yg")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.Status)
	assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)

	apiErr = DeleteAsset(sbCtx, testAssetUserA, "asset-yg")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.Status)
	assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))
}
