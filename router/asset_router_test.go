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
	"crypto/tls"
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
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	routerAssetUserA  = 101
	routerAssetUserB  = 102
	routerAssetTokenA = "assettokena"
	routerAssetTokenB = "assettokenb"
)

var routerAssetSeq atomic.Int64

type routerMockArk struct {
	server    *httptest.Server
	mu        sync.Mutex
	responses map[string]func(body map[string]any) (int, string)
	calls     map[string]int
}

func newRouterMockArk(t *testing.T) *routerMockArk {
	t.Helper()
	mock := &routerMockArk{
		responses: make(map[string]func(body map[string]any) (int, string)),
		calls:     make(map[string]int),
	}
	mock.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = common.Unmarshal(raw, &body)
		action := r.URL.Query().Get("Action")
		mock.mu.Lock()
		mock.calls[action]++
		responder := mock.responses[action]
		mock.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if responder == nil {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"Code":"UnknownAction","Message":"no mock responder"}}}`))
			return
		}
		status, envelope := responder(body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(envelope))
	}))
	t.Cleanup(mock.server.Close)
	return mock
}

func (m *routerMockArk) on(action string, responder func(body map[string]any) (int, string)) {
	m.mu.Lock()
	m.responses[action] = responder
	m.mu.Unlock()
}

func (m *routerMockArk) callCount(action string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[action]
}

type routerAssetFixture struct {
	db         *gorm.DB
	engine     *gin.Engine
	ark        *routerMockArk
	fileServer *httptest.Server
	suffix     string
	groupID    string
	assetID    string
}

func setupRouterAssetTest(t *testing.T) *routerAssetFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	previousDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousSQLitePath := common.SQLitePath
	previousMasterNode := common.IsMasterNode
	previousRedisEnabled := common.RedisEnabled
	previousMemoryCache := common.MemoryCacheEnabled
	common.SQLitePath = t.TempDir() + "/router-asset.db"
	common.IsMasterNode = false
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	t.Setenv("SQL_DSN", "")
	require.NoError(t, model.InitDB())
	database := model.DB
	require.NoError(t, database.AutoMigrate(
		&model.User{}, &model.Token{}, &model.Channel{}, &model.Asset{}, &model.AssetGroup{}, &model.Task{},
	))
	fileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		fileServer.Close()
		sqlDB, closeErr := database.DB()
		require.NoError(t, closeErr)
		require.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.SetDatabaseTypes(previousDatabaseType, previousLogDatabaseType)
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousMasterNode
		common.RedisEnabled = previousRedisEnabled
		common.MemoryCacheEnabled = previousMemoryCache
	})

	require.NoError(t, database.Create(&model.User{
		Id: routerAssetUserA, Username: "router-asset-a", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Quota: 1000, Group: "default", AffCode: "router-asset-aff-a", AuthVersion: 1,
	}).Error)
	require.NoError(t, database.Create(&model.User{
		Id: routerAssetUserB, Username: "router-asset-b", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Quota: 1000, Group: "default", AffCode: "router-asset-aff-b", AuthVersion: 1,
	}).Error)
	require.NoError(t, database.Create(&model.Token{
		Id: 1, UserId: routerAssetUserA, Key: routerAssetTokenA, Status: common.TokenStatusEnabled,
		Name: "asset-a", ExpiredTime: -1, UnlimitedQuota: true,
	}).Error)
	require.NoError(t, database.Create(&model.Token{
		Id: 2, UserId: routerAssetUserB, Key: routerAssetTokenB, Status: common.TokenStatusEnabled,
		Name: "asset-b", ExpiredTime: -1, UnlimitedQuota: true,
	}).Error)
	require.NoError(t, database.Create(&model.Channel{
		Id: 54, Type: constant.ChannelTypeVolcEngine, Key: "AKTEST|SKTEST",
		Status: common.ChannelStatusEnabled, Name: "ark-asset", Models: "doubao-seedance-2-5-260628", Group: "default",
	}).Error)

	ark := newRouterMockArk(t)
	fetchSetting := system_setting.GetFetchSetting()
	originalFetchSetting := *fetchSetting
	fetchSetting.EnableSSRFProtection = true
	fetchSetting.AllowPrivateIp = true
	fetchSetting.DomainFilterMode = false
	fetchSetting.IpFilterMode = false
	fetchSetting.DomainList = nil
	fetchSetting.IpList = nil
	fetchSetting.AllowedPorts = []string{"1-65535"}
	fetchSetting.ApplyIPFilterForDomain = true
	previousTLSInsecure := common.TLSInsecureSkipVerify
	previousInsecureTLSConfig := common.InsecureTLSConfig
	common.TLSInsecureSkipVerify = true
	common.InsecureTLSConfig = &tls.Config{InsecureSkipVerify: true}
	t.Cleanup(func() {
		*fetchSetting = originalFetchSetting
		common.TLSInsecureSkipVerify = previousTLSInsecure
		common.InsecureTLSConfig = previousInsecureTLSConfig
	})
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{
		setting.AssetProviderChannelsKey: fmt.Sprintf(
			`{"ark":{"channel_id":54,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":10000}}`,
			ark.server.URL,
		),
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})

	engine := gin.New()
	SetAssetRouter(engine)
	suffix := fmt.Sprintf("r%d", routerAssetSeq.Add(1))
	return &routerAssetFixture{
		db:         database,
		engine:     engine,
		ark:        ark,
		fileServer: fileServer,
		suffix:     suffix,
		groupID:    "group-" + suffix,
		assetID:    "asset-" + suffix,
	}
}

func (f *routerAssetFixture) request(t *testing.T, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if token != "" {
		request.Header.Set("Authorization", "Bearer sk-"+token)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

func decodeRouterAssetError(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantCode, wantType, wantParam string) {
	t.Helper()
	assert.Equal(t, wantStatus, recorder.Code, recorder.Body.String())
	var raw map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &raw))
	require.Len(t, raw, 1)
	errorObject, ok := raw["error"].(map[string]any)
	require.True(t, ok)
	assert.Len(t, errorObject, 4)
	assert.Equal(t, wantCode, errorObject["code"])
	assert.Equal(t, wantType, errorObject["type"])
	assert.Equal(t, wantParam, errorObject["param"])
	assert.NotEmpty(t, errorObject["message"])
	assert.NotContains(t, recorder.Body.String(), "request_id")
	assert.NotContains(t, recorder.Body.String(), "new_api_error")
}

func TestAssetRouterEndToEndFlow(t *testing.T) {
	fixture := setupRouterAssetTest(t)

	unauthorized := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", "", `{"name":"my_figures"}`)
	decodeRouterAssetError(t, unauthorized, http.StatusUnauthorized, "Unauthorized", "authentication_error", "")

	invalidToken := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", "invalidtoken", `{"name":"my_figures"}`)
	decodeRouterAssetError(t, invalidToken, http.StatusUnauthorized, "Unauthorized", "authentication_error", "")

	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q}}`, fixture.groupID)
	})
	fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q}}`, fixture.assetID)
	})
	upstreamStatus := "Processing"
	fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q,"Status":%q}}`, fixture.assetID, upstreamStatus)
	})
	fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
		return http.StatusOK, `{"ResponseMetadata":{},"Result":{}}`
	})

	groupRecorder := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", routerAssetTokenA, `{"name":"my_figures"}`)
	require.Equal(t, http.StatusOK, groupRecorder.Code, groupRecorder.Body.String())
	var groupResponse struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CreatedAt int64  `json:"created_at"`
	}
	require.NoError(t, common.Unmarshal(groupRecorder.Body.Bytes(), &groupResponse))
	assert.Equal(t, fixture.groupID, groupResponse.ID)
	assert.Equal(t, "my_figures", groupResponse.Name)
	assert.Greater(t, groupResponse.CreatedAt, int64(0))

	submitBody := fmt.Sprintf(`{"group_id":%q,"url":%q,"asset_type":"image","name":"pic"}`, fixture.groupID, fixture.fileServer.URL+"/a.png")
	submitRecorder := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets", routerAssetTokenA, submitBody)
	require.Equal(t, http.StatusOK, submitRecorder.Code, submitRecorder.Body.String())
	var submitRaw map[string]any
	require.NoError(t, common.Unmarshal(submitRecorder.Body.Bytes(), &submitRaw))
	assert.Len(t, submitRaw, 3)
	assert.Equal(t, fixture.assetID, submitRaw["id"])
	assert.Equal(t, "submitted", submitRaw["status"])
	assert.Equal(t, "asset://"+fixture.assetID, submitRaw["asset_uri"])

	getRecorder := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, getRecorder.Code, getRecorder.Body.String())
	var getResponse map[string]any
	require.NoError(t, common.Unmarshal(getRecorder.Body.Bytes(), &getResponse))
	assert.Equal(t, "uploading", getResponse["status"])
	for _, key := range []string{"id", "status", "asset_uri", "asset_type", "group_id", "fail_code", "fail_reason", "created_at", "updated_at"} {
		_, ok := getResponse[key]
		assert.True(t, ok, "missing key %s", key)
	}
	assert.Equal(t, "asset://"+fixture.assetID, getResponse["asset_uri"])

	require.NoError(t, fixture.db.Model(&model.Asset{}).
		Where("provider_asset_id = ?", fixture.assetID).
		Update("last_synced_at", time.Now().Unix()-3).Error)
	upstreamStatus = "Active"
	getRecorder = fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, getRecorder.Code, getRecorder.Body.String())
	require.NoError(t, common.Unmarshal(getRecorder.Body.Bytes(), &getResponse))
	assert.Equal(t, "active", getResponse["status"])

	listRecorder := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, listRecorder.Code, listRecorder.Body.String())
	var listResponse struct {
		Total     int64            `json:"total"`
		Items     []map[string]any `json:"items"`
		NextToken string           `json:"next_token"`
	}
	require.NoError(t, common.Unmarshal(listRecorder.Body.Bytes(), &listResponse))
	assert.Equal(t, int64(1), listResponse.Total)
	require.Len(t, listResponse.Items, 1)
	assert.Equal(t, fixture.assetID, listResponse.Items[0]["id"])
	assert.Equal(t, "", listResponse.NextToken)

	badMax := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets?max_results=abc", routerAssetTokenA, "")
	decodeRouterAssetError(t, badMax, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "max_results")
	zeroMax := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets?max_results=0", routerAssetTokenA, "")
	decodeRouterAssetError(t, zeroMax, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "max_results")

	deleteRecorder := fixture.request(t, http.MethodDelete, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, deleteRecorder.Code, deleteRecorder.Body.String())
	var deleteResponse map[string]any
	require.NoError(t, common.Unmarshal(deleteRecorder.Body.Bytes(), &deleteResponse))
	assert.Equal(t, fixture.assetID, deleteResponse["id"])
	assert.Equal(t, true, deleteResponse["deleted"])

	afterDelete := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenA, "")
	decodeRouterAssetError(t, afterDelete, http.StatusNotFound, "AssetNotFound", "not_found_error", "")
	emptyList := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, emptyList.Code)
	require.NoError(t, common.Unmarshal(emptyList.Body.Bytes(), &listResponse))
	assert.Equal(t, int64(0), listResponse.Total)
	assert.NotNil(t, listResponse.Items)
	assert.Empty(t, listResponse.Items)
}

func TestAssetRouterCrossTenantIsolation(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderGroupId: fixture.groupID, Name: "g", GroupType: "AIGC", ProjectName: "proj",
		Endpoint: fixture.ark.server.URL, Region: "cn-beijing", ChannelId: 54,
	}
	require.NoError(t, fixture.db.Create(group).Error)
	asset := &model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderAssetId: fixture.assetID, GroupId: group.ID, AssetType: "image", Status: "active",
	}
	require.NoError(t, fixture.db.Create(asset).Error)

	foreignGet := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenB, "")
	decodeRouterAssetError(t, foreignGet, http.StatusNotFound, "AssetNotFound", "not_found_error", "")

	foreignDelete := fixture.request(t, http.MethodDelete, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenB, "")
	decodeRouterAssetError(t, foreignDelete, http.StatusNotFound, "AssetNotFound", "not_found_error", "")

	foreignList := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenB, "")
	require.Equal(t, http.StatusOK, foreignList.Code)
	var listResponse struct {
		Total int64            `json:"total"`
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, common.Unmarshal(foreignList.Body.Bytes(), &listResponse))
	assert.Equal(t, int64(0), listResponse.Total)
	assert.Empty(t, listResponse.Items)

	ownerGet := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/"+fixture.assetID, routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, ownerGet.Code, ownerGet.Body.String())

	foreignSubmit := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets", routerAssetTokenB,
		fmt.Sprintf(`{"group_id":%q,"url":%q,"asset_type":"image"}`, fixture.groupID, fixture.fileServer.URL+"/a.png"))
	decodeRouterAssetError(t, foreignSubmit, http.StatusNotFound, "AssetGroupNotFound", "not_found_error", "")
	assert.Equal(t, 0, fixture.ark.callCount("CreateAsset"))
}

func TestAssetRouterErrorResponseContract(t *testing.T) {
	fixture := setupRouterAssetTest(t)

	badJSON := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", routerAssetTokenA, "{")
	decodeRouterAssetError(t, badJSON, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "")

	trailingGroupJSON := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", routerAssetTokenA, `{"name":"my_figures"}garbage`)
	decodeRouterAssetError(t, trailingGroupJSON, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "")
	assert.Equal(t, 0, fixture.ark.callCount("CreateAssetGroup"))

	trailingSubmitJSON := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets", routerAssetTokenA,
		fmt.Sprintf(`{"url":%q,"asset_type":"image"}garbage`, fixture.fileServer.URL+"/a.png"))
	decodeRouterAssetError(t, trailingSubmitJSON, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "")
	assert.Equal(t, 0, fixture.ark.callCount("CreateAsset"))

	badAssetType := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets", routerAssetTokenA,
		fmt.Sprintf(`{"url":%q,"asset_type":"text"}`, fixture.fileServer.URL+"/a.png"))
	decodeRouterAssetError(t, badAssetType, http.StatusBadRequest, "InvalidParameter", "invalid_request_error", "asset_type")

	unknownAsset := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets/asset-missing-"+fixture.suffix, routerAssetTokenA, "")
	decodeRouterAssetError(t, unknownAsset, http.StatusNotFound, "AssetNotFound", "not_found_error", "")
}

func TestAssetRouterRestrictedIPUsesAssetErrorEnvelope(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	ipRestricted := "10.0.0.0/8"
	require.NoError(t, fixture.db.Create(&model.Token{
		Id: 3, UserId: routerAssetUserA, Key: "assetiprestricted", Status: common.TokenStatusEnabled,
		Name: "asset-ip-restricted", ExpiredTime: -1, UnlimitedQuota: true, AllowIps: &ipRestricted,
	}).Error)

	restricted := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", "assetiprestricted", `{"name":"my_figures"}`)
	decodeRouterAssetError(t, restricted, http.StatusForbidden, "AccessDenied", "permission_error", "")
	assert.Equal(t, 0, fixture.ark.callCount("CreateAssetGroup"))
}

func TestAssetRouterGuardBlocksCrossTenantVideoGeneration(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	now := time.Now().Unix()
	group := &model.AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderGroupId: fixture.groupID, Name: "g", GroupType: "AIGC", ProjectName: "proj",
		Endpoint: fixture.ark.server.URL, Region: "cn-beijing", ChannelId: 54,
	}
	require.NoError(t, fixture.db.Create(group).Error)
	require.NoError(t, fixture.db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderAssetId: fixture.assetID, GroupId: group.ID, AssetType: "image", Status: "active",
	}).Error)

	videoEngine := gin.New()
	SetVideoRouter(videoEngine)

	body := fmt.Sprintf(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"image_url","image_url":{"url":"asset://%s"}}]}`, fixture.assetID)
	request := httptest.NewRequest(http.MethodPost, "/v1/videos/generations/tasks", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer sk-"+routerAssetTokenB)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	videoEngine.ServeHTTP(recorder, request)
	decodeRouterAssetError(t, recorder, http.StatusNotFound, "AssetNotFound", "not_found_error", "")

	promptBody := fmt.Sprintf(`{"model":"doubao-seedance-2-5-260628","prompt":"use asset://%s"}`, fixture.assetID)
	promptRequest := httptest.NewRequest(http.MethodPost, "/v1/videos/generations/tasks", strings.NewReader(promptBody))
	promptRequest.Header.Set("Authorization", "Bearer sk-"+routerAssetTokenB)
	promptRequest.Header.Set("Content-Type", "application/json")
	promptRecorder := httptest.NewRecorder()
	videoEngine.ServeHTTP(promptRecorder, promptRequest)
	decodeRouterAssetError(t, promptRecorder, http.StatusBadRequest, "AssetReferenceInPrompt", "invalid_request_error", "prompt")

	escapedBody := fmt.Sprintf(`{"model":"doubao-seedance-2-5-260628","content":[{"type":"image_url","image_url":{"url":"asset:\/\/%s"}}]}`, fixture.assetID)
	escapedRequest := httptest.NewRequest(http.MethodPost, "/v1/videos/generations/tasks", strings.NewReader(escapedBody))
	escapedRequest.Header.Set("Authorization", "Bearer sk-"+routerAssetTokenB)
	escapedRequest.Header.Set("Content-Type", "application/json")
	escapedRecorder := httptest.NewRecorder()
	videoEngine.ServeHTTP(escapedRecorder, escapedRequest)
	decodeRouterAssetError(t, escapedRecorder, http.StatusNotFound, "AssetNotFound", "not_found_error", "")

	var userB model.User
	require.NoError(t, fixture.db.First(&userB, routerAssetUserB).Error)
	assert.Equal(t, 1000, userB.Quota)
	var taskCount int64
	require.NoError(t, fixture.db.Model(&model.Task{}).Count(&taskCount).Error)
	assert.Equal(t, int64(0), taskCount)
}

func TestOpenAIVideoProtocolRouteGuardMounted(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	now := time.Now().Unix()
	require.NoError(t, fixture.db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderAssetId: fixture.assetID, AssetType: "image", Status: "active",
	}).Error)

	handlers, err := taskPluginProtocolHandlers("openai_video", "create")
	require.NoError(t, err)
	probeEngine := gin.New()
	probeEngine.POST("/v1/videos", handlers...)

	body := fmt.Sprintf(`{"model":"doubao-seedance-2-5-260628","prompt":"x","image":"asset://%s"}`, fixture.assetID)
	request := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer sk-"+routerAssetTokenB)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	probeEngine.ServeHTTP(recorder, request)
	decodeRouterAssetError(t, recorder, http.StatusNotFound, "AssetNotFound", "not_found_error", "")
}

func TestProductionPluginRouteGuardMounted(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	now := time.Now().Unix()
	require.NoError(t, fixture.db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserA, Provider: "ark",
		ProviderAssetId: fixture.assetID, AssetType: "image", Status: "active",
	}).Error)

	plugin := compileRouterPlugin(t, "asset-guard-plugin", "1.0.0", `[{method: "POST", path: "/vendor/asset-submit", type: "submit"}]`)
	outer, registry := newPluginRouterTest(t, []*jsplugin.LoadedPlugin{plugin}, productionPluginRouteHandlers)
	outer.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch)

	body := fmt.Sprintf(`{"model":"model","image":"asset://%s"}`, fixture.assetID)
	request := httptest.NewRequest(http.MethodPost, "/vendor/asset-submit", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer sk-"+routerAssetTokenB)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	outer.ServeHTTP(recorder, request)
	decodeRouterAssetError(t, recorder, http.StatusNotFound, "AssetNotFound", "not_found_error", "")
}

func TestAssetRouterRejectsOrganizationToken(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	require.NoError(t, fixture.db.AutoMigrate(&model.Organization{}, &model.OrganizationMember{}, &model.OrganizationTokenSystemBlocker{}))
	org := &model.Organization{
		Name: "asset-org", Slug: "asset-org-" + fixture.suffix, Group: "default",
		Status: model.OrganizationStatusActive, Quota: 1000,
		OwnerUserId: routerAssetUserA, CreatedBy: routerAssetUserA,
	}
	require.NoError(t, fixture.db.Create(org).Error)
	require.NoError(t, fixture.db.Create(&model.OrganizationMember{
		OrganizationId: org.Id, UserId: routerAssetUserB, Role: model.OrganizationRoleMember,
		Status: model.OrganizationMemberStatusActive,
	}).Error)
	require.NoError(t, fixture.db.Create(&model.Token{
		Id: 4, UserId: routerAssetUserB, Key: "assetorgtoken", Status: common.TokenStatusEnabled,
		Name: "asset-org-token", ExpiredTime: -1, UnlimitedQuota: true,
		ScopeType: model.TokenScopeOrganization, ScopeId: org.Id, OrganizationId: org.Id,
		Visibility: model.TokenVisibilityPrivate, ResponsibleUserId: routerAssetUserB,
		CreatorUserId: routerAssetUserA,
	}).Error)
	now := time.Now().Unix()
	require.NoError(t, fixture.db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: routerAssetUserB, Provider: "ark",
		ProviderAssetId: fixture.assetID, AssetType: "image", Status: "active",
	}).Error)

	groupResp := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", "assetorgtoken", `{"name":"org_group"}`)
	decodeRouterAssetError(t, groupResp, http.StatusForbidden, "AccessDenied", "permission_error", "")

	listResp := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", "assetorgtoken", "")
	decodeRouterAssetError(t, listResp, http.StatusForbidden, "AccessDenied", "permission_error", "")
	assert.Equal(t, 0, fixture.ark.callCount("CreateAssetGroup"))
}

func configureRouterAssetProvider(t *testing.T, fixture *routerAssetFixture, groups []string) {
	t.Helper()
	groupsField := ""
	if groups != nil {
		encoded, err := common.Marshal(groups)
		require.NoError(t, err)
		groupsField = fmt.Sprintf(`,"groups":%s`, encoded)
	}
	raw := fmt.Sprintf(
		`{"ark":{"channel_id":54,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":10000%s}}`,
		fixture.ark.server.URL, groupsField,
	)
	common.OptionMapRWMutex.Lock()
	common.OptionMap[setting.AssetProviderChannelsKey] = raw
	common.OptionMapRWMutex.Unlock()
}

func TestAssetRouterExplicitGroupRestriction(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	configureRouterAssetProvider(t, fixture, []string{"yiguang"})

	requests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/doubao/api/v3/assets/groups", `{"name":"my_figures"}`},
		{http.MethodPost, "/doubao/api/v3/assets", `{"url":"https://example.com/a.png","asset_type":"image"}`},
		{http.MethodGet, "/doubao/api/v3/assets", ""},
		{http.MethodGet, "/doubao/api/v3/assets/" + fixture.assetID, ""},
		{http.MethodDelete, "/doubao/api/v3/assets/" + fixture.assetID, ""},
	}
	for _, tc := range requests {
		resp := fixture.request(t, tc.method, tc.path, routerAssetTokenA, tc.body)
		decodeRouterAssetError(t, resp, http.StatusForbidden, "AccessDenied", "permission_error", "")
	}
	assert.Equal(t, 0, fixture.ark.callCount("CreateAssetGroup"))

	require.NoError(t, fixture.db.Model(&model.User{}).Where("id = ?", routerAssetUserA).Update("group", "yiguang").Error)
	fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":%q}}`, fixture.groupID)
	})
	allowed := fixture.request(t, http.MethodPost, "/doubao/api/v3/assets/groups", routerAssetTokenA, `{"name":"my_figures"}`)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
	assert.Equal(t, 1, fixture.ark.callCount("CreateAssetGroup"))
}

func TestAssetRouterInheritsProviderChannelGroup(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("group", "yiguang").Error)

	denied := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	decodeRouterAssetError(t, denied, http.StatusForbidden, "AccessDenied", "permission_error", "")

	require.NoError(t, fixture.db.Model(&model.User{}).Where("id = ?", routerAssetUserA).Update("group", "yiguang").Error)
	allowed := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
}

func TestAssetRouterExplicitGroupsOverrideChannelGroup(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	require.NoError(t, fixture.db.Model(&model.Channel{}).Where("id = ?", 54).Update("group", "yiguang").Error)
	configureRouterAssetProvider(t, fixture, []string{"default"})

	allowed := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
}

func TestAssetRouterUnresolvedProviderSkipsGroupGate(t *testing.T) {
	fixture := setupRouterAssetTest(t)
	common.OptionMapRWMutex.Lock()
	common.OptionMap[setting.AssetProviderChannelsKey] = "{}"
	common.OptionMapRWMutex.Unlock()

	allowed := fixture.request(t, http.MethodGet, "/doubao/api/v3/assets", routerAssetTokenA, "")
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
}
