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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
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
	Action string
	Body   map[string]any
	Raw    []byte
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
	mock.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = common.Unmarshal(raw, &body)
		action := r.URL.Query().Get("Action")
		mock.mu.Lock()
		mock.calls = append(mock.calls, mockArkCall{Action: action, Body: body, Raw: raw})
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
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-service.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Asset{}, &model.AssetGroup{}, &model.Channel{}, &model.User{}, &model.Token{}))

	previousDB := model.DB
	previousMemoryCache := common.MemoryCacheEnabled
	previousRedisEnabled := common.RedisEnabled
	previousRedisClient := common.RDB
	previousHeadClient := assetHeadHTTPClient
	previousQueue := assetQueue
	model.DB = db
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	common.RDB = nil
	assetQueue = newAssetQueue(assetQueueCapacity, assetQueueWaitTimeout)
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
		assetQueue = previousQueue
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
	configureAssetProvider(t, ark.server.URL, channel.Id)
	return &assetServiceFixture{db: db, ark: ark, channel: channel}
}

func (f *assetServiceFixture) seedAssetGroup(t *testing.T, userID int, providerGroupID, name string) *model.AssetGroup {
	t.Helper()
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: userID, Provider: "ark",
		ProviderGroupId: providerGroupID, Name: name, GroupType: "AIGC",
		ProjectName: "proj", ChannelId: 54,
	}
	require.NoError(t, model.CreateAssetGroup(group))
	return group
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
