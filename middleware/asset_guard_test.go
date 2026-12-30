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
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	guardOwnerUser   = 7
	guardForeignUser = 8
)

var guardAssetSeq atomic.Int64

func seedGuardAsset(t *testing.T, db *gorm.DB, userID int, suffix, status string, deletedAt int64) string {
	t.Helper()
	id := fmt.Sprintf("asset-%s-%d", suffix, guardAssetSeq.Add(1))
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: userID, Provider: "ark",
		ProviderAssetId: id, AssetType: "image", Status: status, DeletedAt: deletedAt,
	}).Error)
	return id
}

func seedGuardOrganization(t *testing.T, db *gorm.DB, ownerID int) *model.Organization {
	t.Helper()
	now := time.Now().Unix()
	organization := &model.Organization{
		Name:        "guard-org",
		Slug:        fmt.Sprintf("guard-org-%d", guardAssetSeq.Add(1)),
		Status:      model.OrganizationStatusActive,
		OwnerUserId: ownerID,
		CreatedBy:   ownerID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(organization).Error)
	return organization
}

func seedGuardOrganizationLibrary(t *testing.T, db *gorm.DB, organizationID int, libraryID string) {
	t.Helper()
	now := time.Now().Unix()
	suffix := strings.ToUpper(strings.ReplaceAll(libraryID, "-", ""))
	require.NoError(t, db.Create(&model.OrganizationAssetLibrary{
		OrganizationId: organizationID,
		LibraryId:      libraryID,
		Provider:       model.OrganizationAssetLibraryProviderArk,
		AccessKey:      "AK" + suffix,
		SecretKey:      "SK" + suffix,
		ProjectName:    "proj",
		Endpoint:       "https://ark.cn-beijing.volcengineapi.com",
		Region:         "cn-beijing",
		Qps:            8,
		CreatedAt:      now,
		UpdatedAt:      now,
	}).Error)
}

func seedGuardOrganizationMember(t *testing.T, db *gorm.DB, organizationID, userID int, role string, libraryIDs ...string) {
	t.Helper()
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.OrganizationMember{
		OrganizationId: organizationID,
		UserId:         userID,
		Role:           role,
		Status:         model.OrganizationMemberStatusActive,
		AssetLibraries: model.MarshalMemberAssetLibraries(libraryIDs),
		JoinedAt:       now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}).Error)
}

func guardOrganizationTokenContext(organizationID, responsibleUserID int) func(*gin.Context) {
	return func(c *gin.Context) {
		c.Set("token_id", 1)
		common.SetContextKey(c, constant.ContextKeyScopeType, model.AccountContextTypeOrganization)
		common.SetContextKey(c, constant.ContextKeyOrganizationId, organizationID)
		common.SetContextKey(c, constant.ContextKeyResponsibleUserId, responsibleUserID)
	}
}

func setupAssetGuardDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-guard.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.Asset{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.OrganizationAssetLibrary{},
	))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })
	return db
}

type guardProbeResult struct {
	recorder *httptest.ResponseRecorder
	reached  bool
	body     []byte
}

func probeAssetGuard(t *testing.T, userID int, contentType, body string, contextSetup func(*gin.Context)) guardProbeResult {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	result := guardProbeResult{}
	router.POST("/probe", func(c *gin.Context) {
		c.Set("id", userID)
		if contextSetup != nil {
			contextSetup(c)
		}
		c.Next()
	}, AssetReferenceGuard(), func(c *gin.Context) {
		result.reached = true
		result.body, _ = io.ReadAll(c.Request.Body)
		c.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodPost, "/probe", strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	result.recorder = httptest.NewRecorder()
	router.ServeHTTP(result.recorder, request)
	return result
}

func probeAssetGroupAccess(t *testing.T, userID int, contextSetup func(*gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/probe", func(c *gin.Context) {
		c.Set("id", userID)
		if contextSetup != nil {
			contextSetup(c)
		}
		c.Next()
	}, AssetGroupAccess(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/probe", nil))
	return recorder
}

func assertGuardError(t *testing.T, result guardProbeResult, wantStatus int, wantCode string) {
	t.Helper()
	assert.Equal(t, wantStatus, result.recorder.Code)
	assert.False(t, result.reached, "handler must not be reached")
	var payload map[string]map[string]any
	require.NoError(t, common.Unmarshal(result.recorder.Body.Bytes(), &payload))
	require.Len(t, payload, 1)
	errorObject, ok := payload["error"]
	require.True(t, ok)
	assert.Len(t, errorObject, 4)
	assert.Equal(t, wantCode, errorObject["code"])
	assert.NotContains(t, result.recorder.Body.String(), "request_id")
	assert.NotContains(t, result.recorder.Body.String(), "new_api_error")
}

func buildGuardMultipartBody(t *testing.T, fields map[string]string) (string, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for name, value := range fields {
		require.NoError(t, writer.WriteField(name, value))
	}
	require.NoError(t, writer.Close())
	return buffer.String(), writer.FormDataContentType()
}

func TestAssetReferenceGuardPassesWithoutReferences(t *testing.T) {
	setupAssetGuardDB(t)
	body := `{"model":"m","prompt":"hello","content":[{"type":"text","text":"hi"}]}`
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
	assert.Equal(t, body, string(result.body))
}

func TestAssetReferenceGuardAllowsOwnedActiveReference(t *testing.T) {
	db := setupAssetGuardDB(t)
	assetID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)
	body := fmt.Sprintf(`{"model":"m","content":[{"type":"image_url","image_url":{"url":"asset://%s"}}]}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
	assert.Equal(t, body, string(result.body))
}

func TestAssetReferenceGuardRejectsUnavailableReferences(t *testing.T) {
	db := setupAssetGuardDB(t)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign", "active", 0)
	deletedID := seedGuardAsset(t, db, guardOwnerUser, "deleted", "active", time.Now().Unix())
	unknownID := "asset-unknown-" + strings.Repeat("9", 8)
	for name, assetID := range map[string]string{
		"foreign": foreignID,
		"unknown": unknownID,
		"deleted": deletedID,
	} {
		t.Run(name, func(t *testing.T) {
			body := fmt.Sprintf(`{"model":"m","content":[{"type":"image_url","image_url":{"url":"asset://%s"}}]}`, assetID)
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
			assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
		})
	}
}

func TestAssetReferenceGuardRejectsNotActive(t *testing.T) {
	db := setupAssetGuardDB(t)
	for _, status := range []string{"uploading", "failed"} {
		t.Run(status, func(t *testing.T) {
			assetID := seedGuardAsset(t, db, guardOwnerUser, status, status, 0)
			body := fmt.Sprintf(`{"model":"m","content":[{"type":"image_url","image_url":{"url":"asset://%s"}}]}`, assetID)
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
			assertGuardError(t, result, http.StatusBadRequest, "AssetNotReady")
		})
	}
}

func TestAssetReferenceGuardRejectsPromptReference(t *testing.T) {
	db := setupAssetGuardDB(t)
	assetID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)
	bodies := map[string]string{
		"prompt field":  fmt.Sprintf(`{"model":"m","prompt":"use asset://%s"}`, assetID),
		"content text":  fmt.Sprintf(`{"model":"m","content":[{"type":"text","text":"use asset://%s"}]}`, assetID),
		"unknown field": fmt.Sprintf(`{"model":"m","name":"asset://%s"}`, assetID),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
			assertGuardError(t, result, http.StatusBadRequest, "AssetReferenceInPrompt")
		})
	}
}

func TestAssetReferenceGuardScansTopLevelAndNestedFields(t *testing.T) {
	db := setupAssetGuardDB(t)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign", "active", 0)
	shapes := map[string]string{
		"video_url":        fmt.Sprintf(`{"model":"m","content":[{"type":"video_url","video_url":{"url":"asset://%s"}}]}`, foreignID),
		"audio_url":        fmt.Sprintf(`{"model":"m","content":[{"type":"audio_url","audio_url":{"url":"asset://%s"}}]}`, foreignID),
		"top image":        fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, foreignID),
		"images array":     fmt.Sprintf(`{"model":"m","images":["asset://%s"]}`, foreignID),
		"input_reference":  fmt.Sprintf(`{"model":"m","input_reference":"asset://%s"}`, foreignID),
		"metadata.content": fmt.Sprintf(`{"model":"m","metadata":{"content":[{"image_url":{"url":"asset://%s"}}]}}`, foreignID),
	}
	for name, body := range shapes {
		t.Run(name, func(t *testing.T) {
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
			assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
		})
	}
}

func TestAssetReferenceGuardUsesTaskRequestPayload(t *testing.T) {
	db := setupAssetGuardDB(t)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign", "active", 0)
	activeID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)

	rejected := probeAssetGuard(t, guardOwnerUser, "application/json", "{}", func(c *gin.Context) {
		c.Set("task_request", map[string]any{
			"model": "m",
			"metadata": map[string]any{
				"content": []any{
					map[string]any{"image_url": map[string]any{"url": "asset://" + foreignID}},
				},
			},
		})
	})
	assertGuardError(t, rejected, http.StatusNotFound, "AssetNotFound")

	allowed := probeAssetGuard(t, guardOwnerUser, "application/json", "{}", func(c *gin.Context) {
		c.Set("task_request", map[string]any{
			"model": "m",
			"content": []any{
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "asset://" + activeID}},
			},
		})
	})
	assert.Equal(t, http.StatusOK, allowed.recorder.Code)
	assert.True(t, allowed.reached)
}

func TestAssetReferenceGuardMultipartMetadataReference(t *testing.T) {
	db := setupAssetGuardDB(t)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign", "active", 0)
	metadata := fmt.Sprintf(`{"content":[{"image_url":{"url":"asset://%s"}}]}`, foreignID)
	body, contentType := buildGuardMultipartBody(t, map[string]string{
		"model":    "m",
		"metadata": metadata,
	})
	result := probeAssetGuard(t, guardOwnerUser, contentType, body, nil)
	assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
}

func TestAssetReferenceGuardFailsClosedOnDBError(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-guard-broken.db"), &gorm.Config{})
	require.NoError(t, err)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	assetID := fmt.Sprintf("asset-dberror-%d", guardAssetSeq.Add(1))
	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
	assertGuardError(t, result, http.StatusInternalServerError, "InternalError")
}

func TestAssetReferenceGuardRejectsEscapedJSONReferences(t *testing.T) {
	db := setupAssetGuardDB(t)
	now := time.Now().Unix()
	foreignRef := fmt.Sprintf("ref-%d", guardAssetSeq.Add(1))
	require.NoError(t, db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: guardForeignUser, Provider: "ark",
		ProviderAssetId: foreignRef, AssetType: "image", Status: "active",
	}).Error)
	activeRef := fmt.Sprintf("own-%d", guardAssetSeq.Add(1))
	require.NoError(t, db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: guardOwnerUser, Provider: "ark",
		ProviderAssetId: activeRef, AssetType: "image", Status: "active",
	}).Error)

	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "escaped slashes",
			body:       fmt.Sprintf(`{"model":"m","content":[{"type":"image_url","image_url":{"url":"asset:\/\/%s"}}]}`, foreignRef),
			wantStatus: http.StatusNotFound,
			wantCode:   "AssetNotFound",
		},
		{
			name:       "unicode escaped letters",
			body:       fmt.Sprintf(`{"model":"m","image":"\u0061sset://%s"}`, foreignRef),
			wantStatus: http.StatusNotFound,
			wantCode:   "AssetNotFound",
		},
		{
			name:       "escaped prompt",
			body:       fmt.Sprintf(`{"model":"m","prompt":"use asset:\/\/%s"}`, activeRef),
			wantStatus: http.StatusBadRequest,
			wantCode:   "AssetReferenceInPrompt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := probeAssetGuard(t, guardOwnerUser, "application/json", tc.body, nil)
			assertGuardError(t, result, tc.wantStatus, tc.wantCode)
		})
	}
}

func TestAssetReferenceGuardScansEncodedForms(t *testing.T) {
	db := setupAssetGuardDB(t)
	now := time.Now().Unix()
	foreignRef := fmt.Sprintf("ref-%d", guardAssetSeq.Add(1))
	require.NoError(t, db.Create(&model.Asset{
		CreatedAt: now, UpdatedAt: now, UserId: guardForeignUser, Provider: "ark",
		ProviderAssetId: foreignRef, AssetType: "image", Status: "active",
	}).Error)

	formResult := probeAssetGuard(t, guardOwnerUser, "application/x-www-form-urlencoded",
		"model=m&image=%61sset%3a%2f%2f"+foreignRef, nil)
	assertGuardError(t, formResult, http.StatusNotFound, "AssetNotFound")

	for name, metadata := range map[string]string{
		"escaped metadata": fmt.Sprintf(`{"content":[{"image_url":{"url":"asset:\/\/%s"}}]}`, foreignRef),
		"unicode metadata": fmt.Sprintf(`{"content":[{"image_url":{"url":"\u0061sset://%s"}}]}`, foreignRef),
	} {
		t.Run(name, func(t *testing.T) {
			body, contentType := buildGuardMultipartBody(t, map[string]string{
				"model":    "m",
				"metadata": metadata,
			})
			result := probeAssetGuard(t, guardOwnerUser, contentType, body, nil)
			assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
		})
	}

	for name, body := range map[string]string{
		"json metadata string escaped slashes": fmt.Sprintf(
			`{"model":"m","metadata":"{\"content\":[{\"image_url\":{\"url\":\"asset:\\/\\/%s\"}}]}"}`, foreignRef),
		"json metadata string unicode": fmt.Sprintf(
			`{"model":"m","metadata":"{\"content\":[{\"image_url\":{\"url\":\"\\u0061sset://%s\"}}]}"}`, foreignRef),
	} {
		t.Run(name, func(t *testing.T) {
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, nil)
			assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
		})
	}
}

func TestAssetReferenceGuardRemovesMultipartTempFiles(t *testing.T) {
	setupAssetGuardDB(t)
	previousLimit := constant.MaxFileDownloadMB
	constant.MaxFileDownloadMB = 1
	t.Cleanup(func() { constant.MaxFileDownloadMB = previousLimit })
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	require.NoError(t, writer.WriteField("model", "m"))
	part, err := writer.CreateFormFile("file", "large.bin")
	require.NoError(t, err)
	_, err = part.Write(bytes.Repeat([]byte("x"), 2<<20))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	result := probeAssetGuard(t, guardOwnerUser, writer.FormDataContentType(), buffer.String(), nil)
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
	entries, err := os.ReadDir(tempDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "multipart temp files must be removed after guard parsing")
}

func TestAssetReferenceGuardFailsClosedOnInvalidBodies(t *testing.T) {
	setupAssetGuardDB(t)
	cases := []struct {
		name        string
		contentType string
		body        string
	}{
		{
			name:        "trailing JSON with asset reference",
			contentType: "application/json",
			body:        `{"model":"m","image":"asset://foreign"}garbage`,
		},
		{
			name:        "malformed JSON with asset reference",
			contentType: "application/json",
			body:        `{"model":"m","image":"asset://foreign"`,
		},
		{
			name:        "malformed form with asset reference",
			contentType: "application/x-www-form-urlencoded",
			body:        `model=m&image=asset://foreign&bad=%zz`,
		},
		{
			name:        "malformed multipart with asset reference",
			contentType: "multipart/form-data; boundary=missing",
			body:        `{"model":"m","image":"asset://foreign"}`,
		},
		{
			name:        "unknown content type with asset reference",
			contentType: "text/plain",
			body:        `{"model":"m","image":"asset://foreign"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := probeAssetGuard(t, guardOwnerUser, tc.contentType, tc.body, nil)
			assertGuardError(t, result, http.StatusBadRequest, "InvalidParameter")
		})
	}
}

func TestAssetReferenceGuardSkipsEmptyBody(t *testing.T) {
	setupAssetGuardDB(t)
	result := probeAssetGuard(t, guardOwnerUser, "", "", nil)
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
}

func TestAssetGroupAccessUsesMemberMessageForOrganizationToken(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner)

	t.Run("organization token with zero assigned libraries", func(t *testing.T) {
		result := probeAssetGroupAccess(t, guardOwnerUser, guardOrganizationTokenContext(organization.Id, guardOwnerUser))
		assert.Equal(t, http.StatusForbidden, result.Code)
		var payload map[string]map[string]any
		require.NoError(t, common.Unmarshal(result.Body.Bytes(), &payload))
		require.Len(t, payload, 1)
		assert.Equal(t, "AccessDenied", payload["error"]["code"])
		assert.Equal(t, "permission_error", payload["error"]["type"])
		assert.Equal(t, "asset library is not available for this member", payload["error"]["message"])
	})

	t.Run("personal token with unmatched group keeps group message", func(t *testing.T) {
		setAssetGuardProviderOption(t, `{"ark":{"channel_id":54,"groups":["other"]}}`)
		result := probeAssetGroupAccess(t, guardOwnerUser, func(c *gin.Context) {
			c.Set("token_id", 2)
			common.SetContextKey(c, constant.ContextKeyScopeType, model.AccountContextTypePersonal)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assert.Equal(t, http.StatusForbidden, result.Code)
		var payload map[string]map[string]any
		require.NoError(t, common.Unmarshal(result.Body.Bytes(), &payload))
		require.Len(t, payload, 1)
		assert.Equal(t, "AccessDenied", payload["error"]["code"])
		assert.Equal(t, "asset library is not available for this group", payload["error"]["message"])
	})
}

func TestAssetReferenceGuardAllowsOrganizationTokenAssignedLibrary(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner, "org-lib-a")
	assetID := seedGuardAsset(t, db, guardOwnerUser, "org-assigned", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", "org-lib-a").Error)

	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, guardOrganizationTokenContext(organization.Id, guardOwnerUser))
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
	assert.Equal(t, body, string(result.body))
}

func TestAssetReferenceGuardRejectsOrganizationTokenUnassignedLibrary(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-b")
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner, "org-lib-a")
	assetID := seedGuardAsset(t, db, guardOwnerUser, "org-unassigned", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", "org-lib-b").Error)

	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, guardOrganizationTokenContext(organization.Id, guardOwnerUser))
	assertGuardError(t, result, http.StatusForbidden, "AccessDenied")
}

func TestAssetReferenceGuardRejectsOrganizationTokenForPlatformLibraryAsset(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner, "org-lib-a")
	setAssetGuardProviderOption(t, `{"yiguang":{"channel_id":54,"groups":["default"]}}`)

	cases := map[string]string{
		"explicit platform library": "yiguang",
		"default platform library":  "ark",
	}
	for name, libraryID := range cases {
		t.Run(name, func(t *testing.T) {
			assetID := seedGuardAsset(t, db, guardOwnerUser, "platform-owned", "active", 0)
			require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", libraryID).Error)
			body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, guardOrganizationTokenContext(organization.Id, guardOwnerUser))
			assertGuardError(t, result, http.StatusForbidden, "AccessDenied")
		})
	}
}

func TestAssetReferenceGuardHidesOtherMemberOrganizationAsset(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner, "org-lib-a")
	seedGuardOrganizationMember(t, db, organization.Id, guardForeignUser, model.OrganizationRoleMember, "org-lib-a")
	assetID := seedGuardAsset(t, db, guardForeignUser, "org-foreign", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", "org-lib-a").Error)

	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, guardOrganizationTokenContext(organization.Id, guardOwnerUser))
	assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
}

func TestAssetReferenceGuardRejectsPersonalCallerForOrganizationLibraryAsset(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	assetID := seedGuardAsset(t, db, guardOwnerUser, "org-personal", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", "org-lib-a").Error)

	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	personalContext := func(c *gin.Context) {
		c.Set("token_id", 2)
		common.SetContextKey(c, constant.ContextKeyScopeType, model.AccountContextTypePersonal)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	}
	cases := []struct {
		name      string
		optionRaw string
	}{
		{name: "platform config empty", optionRaw: `{}`},
		{name: "platform config collides", optionRaw: `{"org-lib-a":{"channel_id":54,"groups":["default"]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setAssetGuardProviderOption(t, tc.optionRaw)
			result := probeAssetGuard(t, guardOwnerUser, "application/json", body, personalContext)
			assertGuardError(t, result, http.StatusForbidden, "AccessDenied")
		})
	}
}

func TestAssetReferenceGuardKeepsPlaygroundOrganizationContextPath(t *testing.T) {
	db := setupAssetGuardDB(t)
	organization := seedGuardOrganization(t, db, guardOwnerUser)
	seedGuardOrganizationLibrary(t, db, organization.Id, "org-lib-a")
	seedGuardOrganizationMember(t, db, organization.Id, guardOwnerUser, model.OrganizationRoleOwner, "org-lib-a")
	assetID := seedGuardAsset(t, db, guardOwnerUser, "playground", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", assetID).Update("library_id", "yiguang").Error)
	setAssetGuardProviderOption(t, `{"yiguang":{"channel_id":54,"groups":["yiguang"]}}`)

	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, assetID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, func(c *gin.Context) {
		c.Set("token_id", 0)
		common.SetContextKey(c, constant.ContextKeyScopeType, model.AccountContextTypeOrganization)
		common.SetContextKey(c, constant.ContextKeyOrganizationId, organization.Id)
		common.SetContextKey(c, constant.ContextKeyResponsibleUserId, guardOwnerUser)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "yiguang")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	})
	assert.Equal(t, http.StatusOK, result.recorder.Code)
	assert.True(t, result.reached)
	assert.Equal(t, body, string(result.body))
}

func setAssetGuardProviderOption(t *testing.T, raw string) {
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

func configureGuardAutoGroupSettings(t *testing.T) {
	t.Helper()
	originalMax := setting.GetMaxTokenAutoGroups()
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("2"))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["yiguang"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","yiguang":"Yiguang"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"yiguang":1}`))
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(strconv.Itoa(originalMax)))
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})
}

func TestAssetReferenceGuardEnforcesAllowedGroups(t *testing.T) {
	db := setupAssetGuardDB(t)
	ownedID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign", "active", 0)
	ownedBody := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, ownedID)
	foreignBody := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, foreignID)
	optionRaw := `{"ark":{"channel_id":54,"groups":["yiguang"]}}`

	t.Run("allowed using group", func(t *testing.T) {
		setAssetGuardProviderOption(t, optionRaw)
		result := probeAssetGuard(t, guardOwnerUser, "application/json", ownedBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "yiguang")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assert.Equal(t, http.StatusOK, result.recorder.Code)
		assert.True(t, result.reached)
	})

	t.Run("denied group", func(t *testing.T) {
		setAssetGuardProviderOption(t, optionRaw)
		result := probeAssetGuard(t, guardOwnerUser, "application/json", ownedBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assertGuardError(t, result, http.StatusForbidden, "AccessDenied")
		var payload map[string]map[string]any
		require.NoError(t, common.Unmarshal(result.recorder.Body.Bytes(), &payload))
		assert.Equal(t, "permission_error", payload["error"]["type"])
	})

	t.Run("no references bypasses group gate", func(t *testing.T) {
		setAssetGuardProviderOption(t, optionRaw)
		result := probeAssetGuard(t, guardOwnerUser, "application/json", `{"model":"m","prompt":"hello"}`, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assert.Equal(t, http.StatusOK, result.recorder.Code)
		assert.True(t, result.reached)
	})

	t.Run("auto group matches allowed", func(t *testing.T) {
		configureGuardAutoGroupSettings(t)
		setAssetGuardProviderOption(t, optionRaw)
		result := probeAssetGuard(t, guardOwnerUser, "application/json", ownedBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"yiguang"})
		})
		assert.Equal(t, http.StatusOK, result.recorder.Code)
		assert.True(t, result.reached)
	})

	t.Run("auto group without allowed match denied", func(t *testing.T) {
		configureGuardAutoGroupSettings(t)
		setAssetGuardProviderOption(t, optionRaw)
		result := probeAssetGuard(t, guardOwnerUser, "application/json", ownedBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"default"})
		})
		assertGuardError(t, result, http.StatusForbidden, "AccessDenied")
	})

	t.Run("unresolved provider keeps ownership check", func(t *testing.T) {
		setAssetGuardProviderOption(t, `{}`)
		owned := probeAssetGuard(t, guardOwnerUser, "application/json", ownedBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assert.Equal(t, http.StatusOK, owned.recorder.Code)
		assert.True(t, owned.reached)

		foreign := probeAssetGuard(t, guardOwnerUser, "application/json", foreignBody, func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		})
		assertGuardError(t, foreign, http.StatusNotFound, "AssetNotFound")
	})
}

func TestAssetReferenceGuardUsesAssetLibraryGroups(t *testing.T) {
	db := setupAssetGuardDB(t)
	ygID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)
	sbID := seedGuardAsset(t, db, guardOwnerUser, "active", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", ygID).Update("library_id", "yiguang").Error)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", sbID).Update("library_id", "supplier_b").Error)
	setAssetGuardProviderOption(t, `{"yiguang":{"channel_id":54,"groups":["yiguang"]},"supplier_b":{"channel_id":54,"groups":["supplier_b"]}}`)

	sbCtx := func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "supplier_b")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	}
	ybBody := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, ygID)
	sbBody := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, sbID)

	denied := probeAssetGuard(t, guardOwnerUser, "application/json", ybBody, sbCtx)
	assertGuardError(t, denied, http.StatusForbidden, "AccessDenied")

	allowed := probeAssetGuard(t, guardOwnerUser, "application/json", sbBody, sbCtx)
	assert.Equal(t, http.StatusOK, allowed.recorder.Code)
	assert.True(t, allowed.reached)
}

func TestAssetReferenceGuardHidesForeignAssetsInDeniedLibrary(t *testing.T) {
	db := setupAssetGuardDB(t)
	foreignID := seedGuardAsset(t, db, guardForeignUser, "foreign-denied", "active", 0)
	require.NoError(t, db.Model(&model.Asset{}).Where("provider_asset_id = ?", foreignID).Update("library_id", "yiguang").Error)
	setAssetGuardProviderOption(t, `{"yiguang":{"channel_id":54,"groups":["yiguang"]}}`)
	body := fmt.Sprintf(`{"model":"m","image":"asset://%s"}`, foreignID)
	result := probeAssetGuard(t, guardOwnerUser, "application/json", body, func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "supplier_b")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	})
	assertGuardError(t, result, http.StatusNotFound, "AssetNotFound")
}
