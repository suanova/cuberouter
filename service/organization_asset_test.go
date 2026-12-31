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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOrganizationAssetServiceTest(t *testing.T) (*assetServiceFixture, *model.Organization) {
	t.Helper()
	fixture := setupAssetServiceTest(t)
	require.NoError(t, fixture.db.AutoMigrate(&model.Organization{}, &model.OrganizationMember{}))
	organization := seedOrgForAssetTest(t, fixture.db, "Org Alpha", "org-alpha", testAssetUserA)
	seedOrgAssetMember(t, fixture.db, organization.Id, testAssetUserA, model.OrganizationRoleOwner, model.OrganizationMemberStatusActive)
	return fixture, organization
}

func seedOrgForAssetTest(t *testing.T, db *gorm.DB, name, slug string, ownerID int) *model.Organization {
	t.Helper()
	now := time.Now().Unix()
	organization := &model.Organization{
		Name:        name,
		Slug:        slug,
		Status:      model.OrganizationStatusActive,
		OwnerUserId: ownerID,
		CreatedBy:   ownerID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(organization).Error)
	return organization
}

func seedOrgAssetLibrary(t *testing.T, db *gorm.DB, organizationID int, libraryID, projectName, endpoint, region string) *model.OrganizationAssetLibrary {
	t.Helper()
	now := time.Now().Unix()
	suffix := strings.ToUpper(strings.ReplaceAll(libraryID, "-", ""))
	library := &model.OrganizationAssetLibrary{
		OrganizationId: organizationID,
		LibraryId:      libraryID,
		Provider:       model.OrganizationAssetLibraryProviderArk,
		AccessKey:      "AK" + suffix,
		SecretKey:      "SK" + suffix,
		ProjectName:    projectName,
		Endpoint:       endpoint,
		Region:         region,
		Qps:            10000,
		CreatedBy:      testAssetUserA,
		UpdatedBy:      testAssetUserA,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(library).Error)
	return library
}

func seedOrgAssetMember(t *testing.T, db *gorm.DB, organizationID, userID int, role, status string, libraryIDs ...string) *model.OrganizationMember {
	t.Helper()
	now := time.Now().Unix()
	member := &model.OrganizationMember{
		OrganizationId: organizationID,
		UserId:         userID,
		Role:           role,
		Status:         status,
		AssetLibraries: model.MarshalMemberAssetLibraries(libraryIDs),
		JoinedAt:       now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(member).Error)
	return member
}

func setOrgMemberAssetLibraries(t *testing.T, db *gorm.DB, organizationID, userID int, libraryIDs ...string) {
	t.Helper()
	require.NoError(t, db.Model(&model.OrganizationMember{}).
		Where("organization_id = ? AND user_id = ?", organizationID, userID).
		Update("asset_libraries", model.MarshalMemberAssetLibraries(libraryIDs)).Error)
}

func orgAssetRequestContext(explicitLibraryID string, organizationID, responsibleUserID int) context.Context {
	return WithOrganizationAssetRequestScope(context.Background(), explicitLibraryID, organizationID, responsibleUserID)
}

func orgAssetGinContext(t *testing.T, tokenID, userID int, scopeType string, organizationID, responsibleUserID int, userGroup string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set("token_id", tokenID)
	c.Set("id", userID)
	common.SetContextKey(c, constant.ContextKeyScopeType, scopeType)
	common.SetContextKey(c, constant.ContextKeyOrganizationId, organizationID)
	common.SetContextKey(c, constant.ContextKeyResponsibleUserId, responsibleUserID)
	common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
	return c
}

func clearAssetProviderChannelsOption(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func TestOrganizationAssetLibrarySelection(t *testing.T) {
	t.Run("no assigned libraries is denied", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")

		_, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		assert.Equal(t, "asset library is not available for this member", apiErr.Message)
		assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	})

	t.Run("single assigned library is selected automatically", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-auto"}}`
		})

		view, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-auto")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "group-auto", view.ID)
		calls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, calls, 1)
		assert.Equal(t, "proj-a", calls[0].Body["ProjectName"])
		assert.Contains(t, calls[0].Authorization, "Credential=AKORGLIBA/")
		assert.Contains(t, calls[0].Authorization, "/cn-beijing/ark/request")

		group, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-auto")
		require.NoError(t, err)
		assert.Equal(t, "org-lib-a", group.LibraryId)
		assert.Equal(t, 0, group.ChannelId)
		assert.Equal(t, "proj-a", group.ProjectName)
		assert.Equal(t, normalizeAssetEndpoint(fixture.ark.server.URL), group.Endpoint)
		assert.Equal(t, "cn-beijing", group.Region)
	})

	t.Run("multiple assigned libraries require explicit library id", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a", "org-lib-b")

		_, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)
		assert.Equal(t, "library_id", apiErr.Param)
		assert.Equal(t, "multiple asset libraries match this group; specify library_id", apiErr.Message)
		assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	})

	t.Run("explicit assigned library is selected", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a", "org-lib-b")
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-explicit"}}`
		})

		view, apiErr := CreateAssetGroup(orgAssetRequestContext("org-lib-b", org.Id, testAssetUserA), testAssetUserA, "g-explicit")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "group-explicit", view.ID)
		group, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-explicit")
		require.NoError(t, err)
		assert.Equal(t, "org-lib-b", group.LibraryId)
		assert.Equal(t, "proj-b", group.ProjectName)
		calls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, calls, 1)
		assert.Equal(t, "proj-b", calls[0].Body["ProjectName"])
		assert.Contains(t, calls[0].Authorization, "Credential=AKORGLIBB/")
	})

	t.Run("explicit unassigned library is denied", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")

		_, apiErr := CreateAssetGroup(orgAssetRequestContext("org-lib-b", org.Id, testAssetUserA), testAssetUserA, "g")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	})

	t.Run("explicit library from another organization or unknown is not found", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		otherOrg := seedOrgForAssetTest(t, fixture.db, "Org Beta", "org-beta", testAssetUserB)
		seedOrgAssetLibrary(t, fixture.db, otherOrg.Id, "other-lib", "proj-other", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")

		for _, libraryID := range []string{"other-lib", "ghost-lib", "ark"} {
			_, apiErr := CreateAssetGroup(orgAssetRequestContext(libraryID, org.Id, testAssetUserA), testAssetUserA, "g")
			require.NotNil(t, apiErr, libraryID)
			assert.Equal(t, http.StatusNotFound, apiErr.Status, libraryID)
			assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code, libraryID)
		}
		assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	})

	t.Run("organization selection works with empty platform config", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
		clearAssetProviderChannelsOption(t)
		seq := 0
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			seq++
			return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"group-empty-%d"}}`, seq)
		})

		_, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-none")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		view, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-auto")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "group-empty-1", view.ID)
		group, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-empty-1")
		require.NoError(t, err)
		assert.Equal(t, "org-lib-a", group.LibraryId)
		calls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, calls, 1)
		assert.Contains(t, calls[0].Authorization, "Credential=AKORGLIBA/")

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a", "org-lib-b")
		_, apiErr = CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-multi")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		assert.Equal(t, AssetCodeInvalidParameter, apiErr.Code)

		explicitView, apiErr := CreateAssetGroup(orgAssetRequestContext("org-lib-b", org.Id, testAssetUserA), testAssetUserA, "g-explicit")
		require.Nil(t, apiErr)
		require.NotNil(t, explicitView)
		explicitGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-empty-2")
		require.NoError(t, err)
		assert.Equal(t, "org-lib-b", explicitGroup.LibraryId)
	})

	t.Run("stale assigned library ids resolve to live libraries only", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		retired := seedOrgAssetLibrary(t, fixture.db, org.Id, "retired-lib", "proj-r", fixture.ark.server.URL, "cn-beijing")
		require.NoError(t, fixture.db.Model(&model.OrganizationAssetLibrary{}).Where("id = ?", retired.Id).
			Update("deleted_at", time.Now().Unix()).Error)
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-live"}}`
		})

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "retired-lib", "ghost-lib", "org-lib-a")
		view, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-stale-plus-live")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "group-live", view.ID)
		calls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, calls, 1)
		assert.Contains(t, calls[0].Authorization, "Credential=AKORGLIBA/")

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "retired-lib", "ghost-lib")
		_, apiErr = CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g-only-stale")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		assert.Len(t, fixture.ark.callsFor("CreateAssetGroup"), 1)
	})
}

func TestOrganizationAssetLifecycleAndIsolation(t *testing.T) {
	t.Run("lifecycle and member isolation", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		seedOrgAssetMember(t, fixture.db, org.Id, testAssetUserB, model.OrganizationRoleAdmin, model.OrganizationMemberStatusActive, "org-lib-a")
		groupSeq := 0
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			groupSeq++
			return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"group-org-%d"}}`, groupSeq)
		})
		assetSeq := 0
		fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
			assetSeq++
			return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"asset-org-%d"}}`, assetSeq)
		})
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, arkGetAssetEnvelope(fmt.Sprint(body["Id"]), "Active", "", "")
		})
		fixture.ark.on("DeleteAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{}}`
		})

		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		groupView, apiErr := CreateAssetGroup(ctxA, testAssetUserA, "explicit-group")
		require.Nil(t, apiErr)
		require.NotNil(t, groupView)
		assert.Equal(t, "group-org-1", groupView.ID)
		explicitGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-org-1")
		require.NoError(t, err)
		assert.Equal(t, testAssetUserA, explicitGroup.UserId)
		assert.Equal(t, "org-lib-a", explicitGroup.LibraryId)
		assert.Equal(t, 0, explicitGroup.ChannelId)
		assert.Equal(t, "proj-a", explicitGroup.ProjectName)
		assert.Equal(t, normalizeAssetEndpoint(fixture.ark.server.URL), explicitGroup.Endpoint)
		assert.Equal(t, "cn-beijing", explicitGroup.Region)

		submitResult, apiErr := SubmitAsset(ctxA, testAssetUserA, testAssetTokenA, SubmitAssetInput{
			GroupID: groupView.ID, URL: "https://files.example/a.png", AssetType: "image", Name: "explicit-asset",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, submitResult)
		assert.Equal(t, "asset-org-1", submitResult.ID)
		explicitAsset, err := model.GetAssetByProviderId("asset-org-1")
		require.NoError(t, err)
		assert.Equal(t, testAssetUserA, explicitAsset.UserId)
		assert.Equal(t, "org-lib-a", explicitAsset.LibraryId)
		assert.Equal(t, explicitGroup.ID, explicitAsset.GroupId)
		assert.Equal(t, testAssetTokenA, explicitAsset.CreatedTokenId)
		assert.Equal(t, "submitted", explicitAsset.Status)

		defaultResult, apiErr := SubmitAsset(ctxA, testAssetUserA, testAssetTokenA, SubmitAssetInput{
			URL: "https://files.example/b.png", AssetType: "image", Name: "default-asset",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, defaultResult)
		assert.Equal(t, "asset-org-2", defaultResult.ID)
		defaultGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-org-2")
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("user-%d", testAssetUserA), defaultGroup.Name)
		assert.Equal(t, "org-lib-a", defaultGroup.LibraryId)
		assert.Equal(t, 0, defaultGroup.ChannelId)
		assert.Equal(t, "proj-a", defaultGroup.ProjectName)
		require.NotNil(t, defaultGroup.DefaultGroupKey)

		reusedResult, apiErr := SubmitAsset(ctxA, testAssetUserA, testAssetTokenA, SubmitAssetInput{
			URL: "https://files.example/c.png", AssetType: "image", Name: "reused-default-asset",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, reusedResult)
		assert.Equal(t, "asset-org-3", reusedResult.ID)
		reusedAsset, err := model.GetAssetByProviderId("asset-org-3")
		require.NoError(t, err)
		assert.Equal(t, defaultGroup.ID, reusedAsset.GroupId)

		require.Len(t, fixture.ark.callsFor("CreateAssetGroup"), 2)
		require.Len(t, fixture.ark.callsFor("CreateAsset"), 3)
		for _, call := range fixture.ark.callsFor("CreateAssetGroup") {
			assert.Contains(t, call.Authorization, "Credential=AKORGLIBA/")
			assert.Contains(t, call.Authorization, "/cn-beijing/ark/request")
		}
		for _, call := range fixture.ark.callsFor("CreateAsset") {
			assert.Equal(t, "proj-a", call.Body["ProjectName"])
			assert.Contains(t, call.Authorization, "Credential=AKORGLIBA/")
		}

		view, apiErr := GetAsset(ctxA, testAssetUserA, "asset-org-1")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "active", view.Status)
		getCalls := fixture.ark.callsFor("GetAsset")
		require.Len(t, getCalls, 1)
		assert.Equal(t, "proj-a", getCalls[0].Body["ProjectName"])
		assert.Contains(t, getCalls[0].Authorization, "Credential=AKORGLIBA/")

		list, apiErr := ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(3), list.Total)
		ids := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			ids = append(ids, item.ID)
		}
		assert.ElementsMatch(t, []string{"asset-org-1", "asset-org-2", "asset-org-3"}, ids)

		ctxB := orgAssetRequestContext("", org.Id, testAssetUserB)
		_, apiErr = GetAsset(ctxB, testAssetUserB, "asset-org-1")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeNotFound, apiErr.Code)
		apiErr = DeleteAsset(ctxB, testAssetUserB, "asset-org-1")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeNotFound, apiErr.Code)
		assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))
		listB, apiErr := ListAssets(ctxB, testAssetUserB, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, listB)
		assert.Equal(t, int64(0), listB.Total)
		assert.Empty(t, listB.Items)

		apiErr = DeleteAsset(ctxA, testAssetUserA, "asset-org-1")
		require.Nil(t, apiErr)
		deleteCalls := fixture.ark.callsFor("DeleteAsset")
		require.Len(t, deleteCalls, 1)
		assert.Equal(t, "asset-org-1", deleteCalls[0].Body["Id"])
		assert.Contains(t, deleteCalls[0].Authorization, "Credential=AKORGLIBA/")
		_, err = model.GetAssetByProviderId("asset-org-1")
		require.Error(t, err)
		_, apiErr = GetAsset(ctxA, testAssetUserA, "asset-org-1")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
	})

	t.Run("shared key attributes assets to responsible admin member", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetMember(t, fixture.db, org.Id, testAssetUserB, model.OrganizationRoleAdmin, model.OrganizationMemberStatusActive, "org-lib-a")
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-shared-1"}}`
		})
		fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-shared-1"}}`
		})
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, arkGetAssetEnvelope(fmt.Sprint(body["Id"]), "Active", "", "")
		})

		ctxB := orgAssetRequestContext("", org.Id, testAssetUserB)
		groupView, apiErr := CreateAssetGroup(ctxB, testAssetUserB, "shared-group")
		require.Nil(t, apiErr)
		require.NotNil(t, groupView)
		submitResult, apiErr := SubmitAsset(ctxB, testAssetUserB, 22, SubmitAssetInput{
			GroupID: groupView.ID, URL: "https://files.example/shared.png", AssetType: "image",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, submitResult)
		asset, err := model.GetAssetByProviderId(submitResult.ID)
		require.NoError(t, err)
		assert.Equal(t, testAssetUserB, asset.UserId)
		assert.Equal(t, 22, asset.CreatedTokenId)
		assert.Equal(t, "org-lib-a", asset.LibraryId)

		view, apiErr := GetAsset(ctxB, testAssetUserB, asset.ProviderAssetId)
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "active", view.Status)

		ownerCtx := orgAssetRequestContext("", org.Id, testAssetUserA)
		_, apiErr = GetAsset(ownerCtx, testAssetUserA, asset.ProviderAssetId)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeNotFound, apiErr.Code)
	})

	t.Run("assignment changes apply immediately", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		seq := 0
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			seq++
			return http.StatusOK, fmt.Sprintf(`{"ResponseMetadata":{},"Result":{"Id":"group-switch-%d"}}`, seq)
		})
		fixture.ark.on("CreateAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-switch-1"}}`
		})
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, arkGetAssetEnvelope(fmt.Sprint(body["Id"]), "Active", "", "")
		})

		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		groupView, apiErr := CreateAssetGroup(ctxA, testAssetUserA, "before-switch")
		require.Nil(t, apiErr)
		require.NotNil(t, groupView)
		submitResult, apiErr := SubmitAsset(ctxA, testAssetUserA, testAssetTokenA, SubmitAssetInput{
			GroupID: groupView.ID, URL: "https://files.example/a.png", AssetType: "image",
		})
		require.Nil(t, apiErr)
		require.NotNil(t, submitResult)

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-b")
		switchedView, apiErr := CreateAssetGroup(ctxA, testAssetUserA, "after-switch")
		require.Nil(t, apiErr)
		require.NotNil(t, switchedView)
		switchedGroup, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", switchedView.ID)
		require.NoError(t, err)
		assert.Equal(t, "org-lib-b", switchedGroup.LibraryId)
		groupCalls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, groupCalls, 2)
		assert.Equal(t, "proj-b", groupCalls[1].Body["ProjectName"])
		assert.Contains(t, groupCalls[1].Authorization, "Credential=AKORGLIBB/")

		_, apiErr = GetAsset(ctxA, testAssetUserA, submitResult.ID)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		apiErr = DeleteAsset(ctxA, testAssetUserA, submitResult.ID)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))

		list, apiErr := ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(0), list.Total)
		_, apiErr = ListAssets(orgAssetRequestContext("org-lib-a", org.Id, testAssetUserA), testAssetUserA, ListAssetsQuery{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA)
		_, apiErr = CreateAssetGroup(ctxA, testAssetUserA, "no-assignment")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		_, apiErr = ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		callerCtx := orgAssetGinContext(t, 21, testAssetUserA, model.AccountContextTypeOrganization, org.Id, testAssetUserA, "default")
		assert.False(t, AssetCallerHasAnyLibrary(callerCtx))

		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		view, apiErr := GetAsset(ctxA, testAssetUserA, submitResult.ID)
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "active", view.Status)
	})

	t.Run("inactive membership and disabled organization deny access", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-org", "g")
		require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", group.ID).Updates(map[string]any{
			"library_id": "org-lib-a", "channel_id": 0, "project_name": "proj-a",
		}).Error)
		asset := fixture.seedAsset(t, testAssetUserA, "asset-org", group.ID, "image", "active")
		require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Update("library_id", "org-lib-a").Error)

		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		callerCtx := orgAssetGinContext(t, 21, testAssetUserA, model.AccountContextTypeOrganization, org.Id, testAssetUserA, "default")
		list, apiErr := ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(1), list.Total)
		assert.True(t, AssetCallerHasAnyLibrary(callerCtx))
		allowed, resolved := AssetLibraryCallerAccess(callerCtx, "org-lib-a")
		assert.True(t, allowed)
		assert.True(t, resolved)

		for _, status := range []string{model.OrganizationMemberStatusDisabled, model.OrganizationMemberStatusExited, model.OrganizationMemberStatusRemoved} {
			require.NoError(t, fixture.db.Model(&model.OrganizationMember{}).
				Where("organization_id = ? AND user_id = ?", org.Id, testAssetUserA).
				Update("status", status).Error)
			_, apiErr = ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
			require.NotNil(t, apiErr, status)
			assert.Equal(t, http.StatusForbidden, apiErr.Status, status)
			assert.Equal(t, AssetCodeAccessDenied, apiErr.Code, status)
			_, apiErr = GetAsset(ctxA, testAssetUserA, "asset-org")
			require.NotNil(t, apiErr, status)
			assert.Equal(t, http.StatusForbidden, apiErr.Status, status)
			assert.Equal(t, AssetCodeAccessDenied, apiErr.Code, status)
			_, apiErr = CreateAssetGroup(ctxA, testAssetUserA, "g-"+status)
			require.NotNil(t, apiErr, status)
			assert.Equal(t, http.StatusForbidden, apiErr.Status, status)
			assert.Equal(t, AssetCodeAccessDenied, apiErr.Code, status)
			assert.False(t, AssetCallerHasAnyLibrary(callerCtx), status)
			allowed, resolved = AssetLibraryCallerAccess(callerCtx, "org-lib-a")
			assert.False(t, allowed, status)
			assert.True(t, resolved, status)
		}

		require.NoError(t, fixture.db.Model(&model.OrganizationMember{}).
			Where("organization_id = ? AND user_id = ?", org.Id, testAssetUserA).
			Update("status", model.OrganizationMemberStatusActive).Error)
		list, apiErr = ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(1), list.Total)

		require.NoError(t, fixture.db.Model(&model.Organization{}).Where("id = ?", org.Id).
			Update("status", model.OrganizationStatusDisabled).Error)
		_, apiErr = ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		_, apiErr = GetAsset(ctxA, testAssetUserA, "asset-org")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		_, apiErr = CreateAssetGroup(ctxA, testAssetUserA, "g-org-disabled")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.False(t, AssetCallerHasAnyLibrary(callerCtx))
		allowed, resolved = AssetLibraryCallerAccess(callerCtx, "org-lib-a")
		assert.False(t, allowed)
		assert.True(t, resolved)

		require.NoError(t, fixture.db.Model(&model.Organization{}).Where("id = ?", org.Id).
			Update("status", model.OrganizationStatusActive).Error)
		list, apiErr = ListAssets(ctxA, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(1), list.Total)
	})
}

func TestPersonalCallerCannotAccessOrganizationLibraryAssets(t *testing.T) {
	fixture, org := setupOrganizationAssetServiceTest(t)
	seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
	retired := seedOrgAssetLibrary(t, fixture.db, org.Id, "retired-lib", "proj-r", fixture.ark.server.URL, "cn-beijing")
	require.NoError(t, fixture.db.Model(&model.OrganizationAssetLibrary{}).Where("id = ?", retired.Id).
		Update("deleted_at", time.Now().Unix()).Error)

	orgGroup := fixture.seedAssetGroup(t, testAssetUserA, "group-org", "g-org")
	require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", orgGroup.ID).Updates(map[string]any{
		"library_id": "org-lib-a", "channel_id": 0, "project_name": "proj-a",
	}).Error)
	orgAsset := fixture.seedAsset(t, testAssetUserA, "asset-org", orgGroup.ID, "image", "active")
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", orgAsset.ID).Update("library_id", "org-lib-a").Error)

	retiredGroup := fixture.seedAssetGroup(t, testAssetUserA, "group-retired", "g-retired")
	require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", retiredGroup.ID).Updates(map[string]any{
		"library_id": "retired-lib", "channel_id": 0, "project_name": "proj-r",
	}).Error)
	retiredAsset := fixture.seedAsset(t, testAssetUserA, "asset-retired", retiredGroup.ID, "image", "active")
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", retiredAsset.ID).Update("library_id", "retired-lib").Error)

	legacyGroup := fixture.seedAssetGroup(t, testAssetUserA, "group-legacy", "g-legacy")
	fixture.seedAsset(t, testAssetUserA, "asset-legacy", legacyGroup.ID, "image", "active")

	platformGroup := fixture.seedAssetGroup(t, testAssetUserA, "group-platform", "g-platform")
	require.NoError(t, fixture.db.Model(&model.AssetGroup{}).Where("id = ?", platformGroup.ID).Update("library_id", "ark").Error)
	platformAsset := fixture.seedAsset(t, testAssetUserA, "asset-platform", platformGroup.ID, "image", "active")
	require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", platformAsset.ID).Update("library_id", "ark").Error)

	personalCtx := WithAssetRequestScope(context.Background(), "", []string{"default"})

	t.Run("get and delete are denied while personal assets stay accessible", func(t *testing.T) {
		for _, assetID := range []string{"asset-org", "asset-retired"} {
			_, apiErr := GetAsset(personalCtx, testAssetUserA, assetID)
			require.NotNil(t, apiErr, assetID)
			assert.Equal(t, http.StatusForbidden, apiErr.Status, assetID)
			assert.Equal(t, AssetCodeAccessDenied, apiErr.Code, assetID)
			apiErr = DeleteAsset(personalCtx, testAssetUserA, assetID)
			require.NotNil(t, apiErr, assetID)
			assert.Equal(t, http.StatusForbidden, apiErr.Status, assetID)
			assert.Equal(t, AssetCodeAccessDenied, apiErr.Code, assetID)
		}
		assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))

		for _, assetID := range []string{"asset-legacy", "asset-platform"} {
			view, apiErr := GetAsset(personalCtx, testAssetUserA, assetID)
			require.Nil(t, apiErr, assetID)
			require.NotNil(t, view, assetID)
		}
	})

	t.Run("list excludes organization library assets", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ctx  context.Context
		}{
			{name: "with platform config", ctx: personalCtx},
			{name: "without scope", ctx: context.Background()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				list, apiErr := ListAssets(tc.ctx, testAssetUserA, ListAssetsQuery{})
				require.Nil(t, apiErr)
				require.NotNil(t, list)
				assert.Equal(t, int64(2), list.Total)
				ids := make([]string, 0, len(list.Items))
				for _, item := range list.Items {
					ids = append(ids, item.ID)
				}
				assert.ElementsMatch(t, []string{"asset-legacy", "asset-platform"}, ids)
			})
		}
	})

	t.Run("empty platform config still excludes organization library assets", func(t *testing.T) {
		clearAssetProviderChannelsOption(t)
		for _, tc := range []struct {
			name string
			ctx  context.Context
		}{
			{name: "personal scope", ctx: personalCtx},
			{name: "without scope", ctx: context.Background()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				list, apiErr := ListAssets(tc.ctx, testAssetUserA, ListAssetsQuery{})
				require.Nil(t, apiErr)
				require.NotNil(t, list)
				assert.Equal(t, int64(2), list.Total)
				ids := make([]string, 0, len(list.Items))
				for _, item := range list.Items {
					ids = append(ids, item.ID)
				}
				assert.ElementsMatch(t, []string{"asset-legacy", "asset-platform"}, ids)
			})
		}
	})

	t.Run("explicit organization library id returns not found", func(t *testing.T) {
		for _, libraryID := range []string{"org-lib-a", "retired-lib"} {
			_, apiErr := ListAssets(WithAssetRequestScope(context.Background(), libraryID, []string{"default"}), testAssetUserA, ListAssetsQuery{})
			require.NotNil(t, apiErr, libraryID)
			assert.Equal(t, http.StatusNotFound, apiErr.Status, libraryID)
			assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code, libraryID)
			assert.Equal(t, "library_id", apiErr.Param, libraryID)
		}
		clearAssetProviderChannelsOption(t)
		_, apiErr := ListAssets(WithAssetRequestScope(context.Background(), "org-lib-a", []string{"default"}), testAssetUserA, ListAssetsQuery{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code)
	})

	t.Run("platform config collision with organization library id stays denied", func(t *testing.T) {
		configureAssetLibrariesRaw(t, fmt.Sprintf(
			`{"ark":{"channel_id":54,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["default"]},"org-lib-a":{"channel_id":54,"project_name":"proj-a","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["default"]}}`,
			fixture.ark.server.URL, fixture.ark.server.URL,
		))
		_, apiErr := GetAsset(personalCtx, testAssetUserA, "asset-org")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		apiErr = DeleteAsset(personalCtx, testAssetUserA, "asset-org")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, AssetCodeAccessDenied, apiErr.Code)
		_, apiErr = ListAssets(WithAssetRequestScope(context.Background(), "org-lib-a", []string{"default"}), testAssetUserA, ListAssetsQuery{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code)
		list, apiErr := ListAssets(personalCtx, testAssetUserA, ListAssetsQuery{})
		require.Nil(t, apiErr)
		require.NotNil(t, list)
		assert.Equal(t, int64(2), list.Total)
		ids := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			ids = append(ids, item.ID)
		}
		assert.ElementsMatch(t, []string{"asset-legacy", "asset-platform"}, ids)

		callerCtx := orgAssetGinContext(t, 12, testAssetUserA, model.AccountContextTypePersonal, 0, 0, "default")
		allowed, resolved := AssetLibraryCallerAccess(callerCtx, "org-lib-a")
		assert.False(t, allowed)
		assert.True(t, resolved)
		allowed, resolved = AssetLibraryCallerAccess(callerCtx, "ark")
		assert.True(t, allowed)
		assert.True(t, resolved)
		assert.Empty(t, fixture.ark.callsFor("DeleteAsset"))
	})
}

func TestPersonalCallerCannotCreateAssetsUnderOrganizationLibrary(t *testing.T) {
	setupFixture := func(t *testing.T) *assetServiceFixture {
		t.Helper()
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
		retired := seedOrgAssetLibrary(t, fixture.db, org.Id, "retired-lib", "proj-r", fixture.ark.server.URL, "cn-beijing")
		require.NoError(t, fixture.db.Model(&model.OrganizationAssetLibrary{}).Where("id = ?", retired.Id).
			Update("deleted_at", time.Now().Unix()).Error)
		return fixture
	}
	configureColliding := func(t *testing.T, fixture *assetServiceFixture) {
		t.Helper()
		configureAssetLibrariesRaw(t, fmt.Sprintf(
			`{"ark":{"channel_id":54,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":10000,"groups":["default"]},"org-lib-a":{"channel_id":54,"project_name":"proj-a","endpoint":%q,"region":"cn-beijing","qps":10000,"groups":["default"]}}`,
			fixture.ark.server.URL, fixture.ark.server.URL,
		))
	}
	configs := []struct {
		name  string
		setup func(t *testing.T, fixture *assetServiceFixture)
	}{
		{
			name: "empty platform config",
			setup: func(t *testing.T, _ *assetServiceFixture) {
				clearAssetProviderChannelsOption(t)
			},
		},
		{
			name:  "colliding platform config",
			setup: configureColliding,
		},
	}
	for _, config := range configs {
		t.Run(config.name, func(t *testing.T) {
			fixture := setupFixture(t)
			config.setup(t, fixture)
			for _, libraryID := range []string{"org-lib-a", "retired-lib"} {
				t.Run("create group with explicit "+libraryID, func(t *testing.T) {
					_, apiErr := CreateAssetGroup(WithAssetRequestScope(context.Background(), libraryID, []string{"default"}), testAssetUserA, "g")
					require.NotNil(t, apiErr)
					assert.Equal(t, http.StatusNotFound, apiErr.Status)
					assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code)
					assert.Equal(t, "library_id", apiErr.Param)
				})
				t.Run("submit asset with explicit "+libraryID, func(t *testing.T) {
					_, apiErr := SubmitAsset(WithAssetRequestScope(context.Background(), libraryID, []string{"default"}), testAssetUserA, testAssetTokenA, SubmitAssetInput{
						URL: "https://files.example/a.png", AssetType: "image", Name: "a",
					})
					require.NotNil(t, apiErr)
					assert.Equal(t, http.StatusNotFound, apiErr.Status)
					assert.Equal(t, AssetCodeLibraryNotFound, apiErr.Code)
					assert.Equal(t, "library_id", apiErr.Param)
				})
			}
			assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
			assert.Empty(t, fixture.ark.callsFor("CreateAsset"))
		})
	}

	t.Run("colliding platform config auto-match skips organization library ids", func(t *testing.T) {
		fixture := setupFixture(t)
		configureColliding(t, fixture)
		fixture.ark.on("CreateAssetGroup", func(body map[string]any) (int, string) {
			return http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-platform"}}`
		})

		view, apiErr := CreateAssetGroup(WithAssetRequestScope(context.Background(), "", []string{"default"}), testAssetUserA, "g-auto")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "group-platform", view.ID)
		group, err := model.GetAssetGroupByProviderId(testAssetUserA, "ark", "group-platform")
		require.NoError(t, err)
		assert.Equal(t, "ark", group.LibraryId)
		calls := fixture.ark.callsFor("CreateAssetGroup")
		require.Len(t, calls, 1)
		assert.Contains(t, calls[0].Authorization, "Credential=AKTEST/")
	})

	t.Run("colliding platform config with no remaining platform library fails closed", func(t *testing.T) {
		fixture := setupFixture(t)
		configureAssetLibrariesRaw(t, fmt.Sprintf(
			`{"org-lib-a":{"channel_id":54,"project_name":"proj-a","endpoint":%q,"region":"cn-beijing","qps":10000,"groups":["default"]}}`,
			fixture.ark.server.URL,
		))

		_, apiErr := CreateAssetGroup(WithAssetRequestScope(context.Background(), "", []string{"default"}), testAssetUserA, "g-collision")
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.Status)
		assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
		assert.Empty(t, fixture.ark.callsFor("CreateAssetGroup"))
	})
}

func TestOrganizationAssetCallerAccess(t *testing.T) {
	fixture, org := setupOrganizationAssetServiceTest(t)
	seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "proj-a", fixture.ark.server.URL, "cn-beijing")
	seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-b", "proj-b", fixture.ark.server.URL, "cn-beijing")
	otherOrg := seedOrgForAssetTest(t, fixture.db, "Org Beta", "org-beta", testAssetUserB)
	seedOrgAssetLibrary(t, fixture.db, otherOrg.Id, "other-lib", "proj-other", fixture.ark.server.URL, "cn-beijing")
	setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
	configureAssetLibrariesRaw(t, fmt.Sprintf(
		`{"ark":{"channel_id":54,"project_name":"proj","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["default"]},"org-lib-a":{"channel_id":54,"project_name":"proj-a","endpoint":%q,"region":"cn-beijing","qps":5,"groups":["default"]}}`,
		fixture.ark.server.URL, fixture.ark.server.URL,
	))

	t.Run("organization token resolves assigned libraries only", func(t *testing.T) {
		c := orgAssetGinContext(t, 21, testAssetUserA, model.AccountContextTypeOrganization, org.Id, testAssetUserA, "default")
		assert.True(t, AssetCallerIsOrganizationToken(c))
		assert.True(t, AssetCallerHasAnyLibrary(c))
		allowed, resolved := AssetLibraryCallerAccess(c, "org-lib-a")
		assert.True(t, allowed)
		assert.True(t, resolved)
		for _, libraryID := range []string{"org-lib-b", "other-lib", "ark", "missing-lib"} {
			allowed, resolved = AssetLibraryCallerAccess(c, libraryID)
			assert.False(t, allowed, libraryID)
			assert.True(t, resolved, libraryID)
		}
		scope, ok := assetRequestScopeFromContext(AssetCallerContextFromGin(c, "org-lib-a"))
		require.True(t, ok)
		assert.Equal(t, "org-lib-a", scope.explicitLibraryID)
		assert.Equal(t, org.Id, scope.organizationID)
		assert.Equal(t, testAssetUserA, scope.responsibleUserID)
		assert.Empty(t, scope.groups)
	})

	t.Run("organization token falls back to token user id for responsible member", func(t *testing.T) {
		c := orgAssetGinContext(t, 21, testAssetUserA, model.AccountContextTypeOrganization, org.Id, 0, "default")
		assert.True(t, AssetCallerHasAnyLibrary(c))
		scope, ok := assetRequestScopeFromContext(AssetCallerContextFromGin(c, ""))
		require.True(t, ok)
		assert.Equal(t, org.Id, scope.organizationID)
		assert.Equal(t, testAssetUserA, scope.responsibleUserID)
		allowed, resolved := AssetLibraryCallerAccess(c, "org-lib-a")
		assert.True(t, allowed)
		assert.True(t, resolved)
	})

	t.Run("personal token stays on platform group path and rejects organization libraries", func(t *testing.T) {
		c := orgAssetGinContext(t, 12, testAssetUserA, model.AccountContextTypePersonal, 0, 0, "default")
		assert.False(t, AssetCallerIsOrganizationToken(c))
		assert.True(t, AssetCallerHasAnyLibrary(c))
		for _, libraryID := range []string{"org-lib-a", "org-lib-b"} {
			allowed, resolved := AssetLibraryCallerAccess(c, libraryID)
			assert.False(t, allowed, libraryID)
			assert.True(t, resolved, libraryID)
		}
		allowed, resolved := AssetLibraryCallerAccess(c, "ark")
		assert.True(t, allowed)
		assert.True(t, resolved)
		allowed, resolved = AssetLibraryCallerAccess(c, "unconfigured-lib")
		assert.True(t, allowed)
		assert.False(t, resolved)
		scope, ok := assetRequestScopeFromContext(AssetCallerContextFromGin(c, ""))
		require.True(t, ok)
		assert.Equal(t, 0, scope.organizationID)
		assert.Equal(t, []string{"default"}, scope.groups)
	})

	t.Run("playground organization context with zero token id uses personal path", func(t *testing.T) {
		c := orgAssetGinContext(t, 0, testAssetUserA, model.AccountContextTypeOrganization, org.Id, testAssetUserA, "default")
		assert.False(t, AssetCallerIsOrganizationToken(c))
		assert.True(t, AssetCallerHasAnyLibrary(c))
		allowed, resolved := AssetLibraryCallerAccess(c, "ark")
		assert.True(t, allowed)
		assert.True(t, resolved)
		allowed, resolved = AssetLibraryCallerAccess(c, "org-lib-a")
		assert.False(t, allowed)
		assert.True(t, resolved)
		scope, ok := assetRequestScopeFromContext(AssetCallerContextFromGin(c, ""))
		require.True(t, ok)
		assert.Equal(t, 0, scope.organizationID)
		assert.Equal(t, []string{"default"}, scope.groups)
	})
}

func TestOrganizationAssetGuardFailClosedOnDatabaseError(t *testing.T) {
	fixture, org := setupOrganizationAssetServiceTest(t)
	setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
	require.NoError(t, fixture.db.Migrator().DropTable(&model.OrganizationAssetLibrary{}))

	orgCaller := orgAssetGinContext(t, 21, testAssetUserA, model.AccountContextTypeOrganization, org.Id, testAssetUserA, "default")
	assert.False(t, AssetCallerHasAnyLibrary(orgCaller))
	allowed, resolved := AssetLibraryCallerAccess(orgCaller, "org-lib-a")
	assert.False(t, allowed)
	assert.True(t, resolved)

	_, apiErr := CreateAssetGroup(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, "g")
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	assert.Equal(t, AssetCodeInternalError, apiErr.Code)
	_, apiErr = ListAssets(orgAssetRequestContext("", org.Id, testAssetUserA), testAssetUserA, ListAssetsQuery{})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	assert.Equal(t, AssetCodeInternalError, apiErr.Code)

	personalCaller := orgAssetGinContext(t, 12, testAssetUserA, model.AccountContextTypePersonal, 0, 0, "default")
	allowed, resolved = AssetLibraryCallerAccess(personalCaller, "org-lib-a")
	assert.False(t, allowed)
	assert.True(t, resolved)
	_, apiErr = ListAssets(WithAssetRequestScope(context.Background(), "", []string{"default"}), testAssetUserA, ListAssetsQuery{})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	assert.Equal(t, AssetCodeInternalError, apiErr.Code)
}

func TestResolveAssetUpstreamForGroupOrganizationLibrary(t *testing.T) {
	t.Run("group snapshot overrides library settings and uses library credentials", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "lib-proj", fixture.ark.server.URL, "cn-lib")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		snapshotArk := newMockArkServer(t)
		now := time.Now().Unix()
		group := &model.AssetGroup{
			CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
			LibraryId: "org-lib-a", ProviderGroupId: "group-org-snap", Name: "g", GroupType: "AIGC",
			ProjectName: "group-proj", Endpoint: snapshotArk.server.URL, Region: "cn-snap", ChannelId: 0,
		}
		require.NoError(t, model.CreateAssetGroup(group))
		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		up, apiErr := resolveAssetUpstreamForGroup(ctxA, group)
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, "org-lib-a", up.libraryID)
		assert.Equal(t, "org_library:org-lib-a", up.queueKey)
		assert.Equal(t, 0, up.channelID)
		assert.Equal(t, setting.AssetProviderArk, up.provider)
		assert.Equal(t, 10000, up.qps)
		assert.Equal(t, "group-proj", up.projectName)
		assert.Equal(t, normalizeAssetEndpoint(snapshotArk.server.URL), up.endpoint)
		assert.Equal(t, "cn-snap", up.region)
		require.NotNil(t, up.client)
		assert.Equal(t, "AKORGLIBA", up.client.AccessKey)
		assert.Equal(t, "SKORGLIBA", up.client.SecretKey)

		asset := fixture.seedAsset(t, testAssetUserA, "asset-org-snap", group.ID, "image", "submitted")
		require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Update("library_id", "org-lib-a").Error)
		snapshotArk.on("GetAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, arkGetAssetEnvelope(fmt.Sprint(body["Id"]), "Active", "", "")
		})
		view, apiErr := GetAsset(ctxA, testAssetUserA, "asset-org-snap")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "active", view.Status)
		calls := snapshotArk.callsFor("GetAsset")
		require.Len(t, calls, 1)
		assert.Equal(t, "group-proj", calls[0].Body["ProjectName"])
		assert.Contains(t, calls[0].Authorization, "Credential=AKORGLIBA/")
		assert.Contains(t, calls[0].Authorization, "/cn-snap/ark/request")
		assert.Empty(t, fixture.ark.callsFor("GetAsset"))
	})

	t.Run("rotated credentials and empty group snapshot fall back to library", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		library := seedOrgAssetLibrary(t, fixture.db, org.Id, "org-lib-a", "lib-proj", fixture.ark.server.URL, "cn-lib")
		setOrgMemberAssetLibraries(t, fixture.db, org.Id, testAssetUserA, "org-lib-a")
		require.NoError(t, fixture.db.Model(&model.OrganizationAssetLibrary{}).Where("id = ?", library.Id).Updates(map[string]any{
			"access_key": "AKROTATED", "secret_key": "SKROTATED", "qps": 7,
		}).Error)
		now := time.Now().Unix()
		group := &model.AssetGroup{
			CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
			LibraryId: "org-lib-a", ProviderGroupId: "group-org-fallback", Name: "g", GroupType: "AIGC",
			ChannelId: 0,
		}
		require.NoError(t, model.CreateAssetGroup(group))
		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		up, apiErr := resolveAssetUpstreamForGroup(ctxA, group)
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, "lib-proj", up.projectName)
		assert.Equal(t, normalizeAssetEndpoint(fixture.ark.server.URL), up.endpoint)
		assert.Equal(t, "cn-lib", up.region)
		assert.Equal(t, 7, up.qps)
		assert.Equal(t, "AKROTATED", up.client.AccessKey)
		assert.Equal(t, "SKROTATED", up.client.SecretKey)

		asset := fixture.seedAsset(t, testAssetUserA, "asset-org-fallback", group.ID, "image", "submitted")
		require.NoError(t, fixture.db.Model(&model.Asset{}).Where("id = ?", asset.ID).Update("library_id", "org-lib-a").Error)
		fixture.ark.on("GetAsset", func(body map[string]any) (int, string) {
			return http.StatusOK, arkGetAssetEnvelope(fmt.Sprint(body["Id"]), "Active", "", "")
		})
		view, apiErr := GetAsset(ctxA, testAssetUserA, "asset-org-fallback")
		require.Nil(t, apiErr)
		require.NotNil(t, view)
		assert.Equal(t, "active", view.Status)
		calls := fixture.ark.callsFor("GetAsset")
		require.Len(t, calls, 1)
		assert.Equal(t, "lib-proj", calls[0].Body["ProjectName"])
		assert.Contains(t, calls[0].Authorization, "Credential=AKROTATED/")
		assert.Contains(t, calls[0].Authorization, "/cn-lib/ark/request")
	})

	t.Run("missing foreign or deleted library returns upstream unavailable", func(t *testing.T) {
		fixture, org := setupOrganizationAssetServiceTest(t)
		otherOrg := seedOrgForAssetTest(t, fixture.db, "Org Beta", "org-beta", testAssetUserB)
		seedOrgAssetLibrary(t, fixture.db, otherOrg.Id, "other-lib", "proj-other", fixture.ark.server.URL, "cn-beijing")
		deleted := seedOrgAssetLibrary(t, fixture.db, org.Id, "deleted-lib", "proj-del", fixture.ark.server.URL, "cn-beijing")
		require.NoError(t, fixture.db.Model(&model.OrganizationAssetLibrary{}).Where("id = ?", deleted.Id).
			Update("deleted_at", time.Now().Unix()).Error)
		ctxA := orgAssetRequestContext("", org.Id, testAssetUserA)
		now := time.Now().Unix()
		for i, libraryID := range []string{"missing-lib", "other-lib", "deleted-lib"} {
			group := &model.AssetGroup{
				CreatedAt: now, UpdatedAt: now, UserId: testAssetUserA, Provider: "ark",
				LibraryId: libraryID, ProviderGroupId: fmt.Sprintf("group-missing-%d", i), Name: "g", GroupType: "AIGC", ChannelId: 0,
			}
			require.NoError(t, model.CreateAssetGroup(group))
			up, apiErr := resolveAssetUpstreamForGroup(ctxA, group)
			assert.Nil(t, up, libraryID)
			require.NotNil(t, apiErr, libraryID)
			assert.Equal(t, http.StatusBadGateway, apiErr.Status, libraryID)
			assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code, libraryID)
		}
	})

	t.Run("personal scope keeps platform channel resolution", func(t *testing.T) {
		fixture, _ := setupOrganizationAssetServiceTest(t)
		group := fixture.seedAssetGroup(t, testAssetUserA, "group-platform", "g")
		for _, ctx := range []context.Context{
			context.Background(),
			WithAssetRequestScope(context.Background(), "", []string{"default"}),
		} {
			up, apiErr := resolveAssetUpstreamForGroup(ctx, group)
			require.Nil(t, apiErr)
			require.NotNil(t, up)
			assert.Equal(t, 54, up.channelID)
			assert.Equal(t, "channel:54", up.queueKey)
			assert.Equal(t, "proj", up.projectName)
			assert.Equal(t, "AKTEST", up.client.AccessKey)
		}
	})
}
