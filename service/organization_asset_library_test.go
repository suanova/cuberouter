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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOrganizationAssetLibraryTest(t *testing.T) (model.User, model.User, model.User, *model.Organization) {
	t.Helper()
	setupServiceTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.OrganizationAssetLibrary{}, &model.Asset{}, &model.AssetGroup{}, &model.Option{}))
	owner := createServiceTestUser(t, "asset-library-owner", common.RoleCommonUser)
	organization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Asset Library Org"})
	require.NoError(t, err)
	admin := createServiceTestUser(t, "asset-library-admin", common.RoleCommonUser)
	member := createServiceTestUser(t, "asset-library-member", common.RoleCommonUser)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: admin.Id, Role: model.OrganizationRoleAdmin, Status: model.OrganizationMemberStatusActive}).Error)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: member.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)
	return owner, admin, member, organization
}

func organizationAssetLibraryTestInput(libraryId string) OrganizationAssetLibraryInput {
	return OrganizationAssetLibraryInput{
		LibraryId: libraryId,
		AccessKey: "AKLTtestaccesskey1234",
		SecretKey: "secretkeyvalue5678",
	}
}

func storedOrganizationAssetLibrary(t *testing.T, libraryId string) model.OrganizationAssetLibrary {
	t.Helper()
	var stored model.OrganizationAssetLibrary
	require.NoError(t, model.DB.Where("library_id = ?", libraryId).First(&stored).Error)
	return stored
}

func storedOrganizationMemberAssetLibraries(t *testing.T, organizationId, userId int) string {
	t.Helper()
	var stored model.OrganizationMember
	require.NoError(t, model.DB.Select("id", "asset_libraries").Where("organization_id = ? AND user_id = ?", organizationId, userId).First(&stored).Error)
	return stored.AssetLibraries
}

func countOrganizationAssetLibraryAudits(t *testing.T, organizationId int, action string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, model.DB.Model(&model.OrganizationAuditLog{}).Where("organization_id = ? AND action_type = ?", organizationId, action).Count(&count).Error)
	return count
}

func configurePersistedPlatformAssetLibraries(t *testing.T, raw string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{setting.AssetProviderChannelsKey: raw}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, model.DB.Save(&model.Option{
		Key:   setting.AssetProviderChannelsKey,
		Value: raw,
	}).Error)
}

func TestOrganizationAssetLibraryCRUD(t *testing.T) {
	t.Run("create applies defaults and masks credentials", func(t *testing.T) {
		owner, _, _, organization := setupOrganizationAssetLibraryTest(t)

		view, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
			LibraryId: "  wumi-ark  ",
			AccessKey: "  AKLTtestaccesskey1234  ",
			SecretKey: "  secretkeyvalue5678  ",
		})
		require.NoError(t, err)
		require.NotZero(t, view.Id)
		assert.Equal(t, "wumi-ark", view.LibraryId)
		assert.Equal(t, model.OrganizationAssetLibraryProviderArk, view.Provider)
		assert.Equal(t, "AKLT****1234", view.AccessKeyMasked)
		assert.Equal(t, "secr****5678", view.SecretKeyMasked)
		assert.Equal(t, setting.DefaultAssetProjectName, view.ProjectName)
		assert.Equal(t, setting.DefaultAssetEndpoint, view.Endpoint)
		assert.Equal(t, setting.DefaultAssetRegion, view.Region)
		assert.Equal(t, setting.DefaultAssetQPS, view.Qps)
		assert.NotZero(t, view.CreatedAt)
		assert.Equal(t, view.CreatedAt, view.UpdatedAt)

		stored := storedOrganizationAssetLibrary(t, "wumi-ark")
		assert.Equal(t, "AKLTtestaccesskey1234", stored.AccessKey)
		assert.Equal(t, "secretkeyvalue5678", stored.SecretKey)
		assert.Equal(t, owner.Id, stored.CreatedBy)
		assert.Equal(t, owner.Id, stored.UpdatedBy)

		raw, err := common.Marshal(view)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "AKLTtestaccesskey1234")
		assert.NotContains(t, string(raw), "secretkeyvalue5678")
		assert.Contains(t, string(raw), "AKLT****1234")

		custom, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
			LibraryId:   "custom-lib",
			AccessKey:   "AKLTcustomaccesskey9999",
			SecretKey:   "customsecretvalue9999",
			ProjectName: "  custom-project  ",
			Endpoint:    "  HTTPS://93.184.216.34/  ",
			Region:      "  cn-shanghai  ",
			Qps:         3,
		})
		require.NoError(t, err)
		assert.Equal(t, "custom-project", custom.ProjectName)
		assert.Equal(t, "https://93.184.216.34", custom.Endpoint)
		assert.Equal(t, "cn-shanghai", custom.Region)
		assert.Equal(t, 3, custom.Qps)

		listed, err := ListOrganizationAssetLibrariesForActor(owner.Id, organization.Id, OrganizationAccessModeManagement)
		require.NoError(t, err)
		require.Len(t, listed, 2)
		assert.Equal(t, "wumi-ark", listed[0].LibraryId)
		assert.Equal(t, "custom-lib", listed[1].LibraryId)
		listedRaw, err := common.Marshal(listed)
		require.NoError(t, err)
		assert.NotContains(t, string(listedRaw), "AKLTtestaccesskey1234")
		assert.NotContains(t, string(listedRaw), "secretkeyvalue5678")
		assert.NotContains(t, string(listedRaw), "AKLTcustomaccesskey9999")
		assert.NotContains(t, string(listedRaw), "customsecretvalue9999")
	})

	t.Run("permission matrix", func(t *testing.T) {
		_, admin, member, organization := setupOrganizationAssetLibraryTest(t)

		_, err := CreateOrganizationAssetLibrary(member.Id, organization.Id, OrganizationAccessModeWorkspace, organizationAssetLibraryTestInput("member-lib"))
		require.ErrorContains(t, err, "permission denied")
		_, err = ListOrganizationAssetLibrariesForActor(member.Id, organization.Id, OrganizationAccessModeWorkspace)
		require.ErrorContains(t, err, "permission denied")

		adminView, err := CreateOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("admin-lib"))
		require.NoError(t, err)
		assert.Equal(t, "admin-lib", adminView.LibraryId)

		_, err = UpdateOrganizationAssetLibrary(member.Id, organization.Id, OrganizationAccessModeWorkspace, "admin-lib", OrganizationAssetLibraryInput{ProjectName: "denied"})
		require.ErrorContains(t, err, "permission denied")
		err = DeleteOrganizationAssetLibrary(member.Id, organization.Id, OrganizationAccessModeWorkspace, "admin-lib", true)
		require.ErrorContains(t, err, "permission denied")
		require.NotZero(t, storedOrganizationAssetLibrary(t, "admin-lib").Id)

		platformAdmin := createServiceTestUser(t, "asset-library-platform-admin", common.RoleAdminUser)
		platformView, err := CreateOrganizationAssetLibrary(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, organizationAssetLibraryTestInput("platform-lib"))
		require.NoError(t, err)
		assert.Equal(t, "platform-lib", platformView.LibraryId)

		listed, err := ListOrganizationAssetLibrariesForActor(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin)
		require.NoError(t, err)
		require.Len(t, listed, 2)
		assert.Equal(t, "admin-lib", listed[0].LibraryId)
		assert.Equal(t, "platform-lib", listed[1].LibraryId)
	})

	t.Run("input validation", func(t *testing.T) {
		owner, _, _, organization := setupOrganizationAssetLibraryTest(t)
		fetchSetting := system_setting.GetFetchSetting()
		originalFetchSetting := *fetchSetting
		t.Cleanup(func() { *fetchSetting = originalFetchSetting })
		fetchSetting.EnableSSRFProtection = true
		fetchSetting.AllowPrivateIp = true

		overlongID := strings.Repeat("a", model.OrganizationAssetLibraryIDMaxLength+1)
		overlongSecret := strings.Repeat("s", 256)
		cases := []struct {
			name  string
			input OrganizationAssetLibraryInput
			want  string
		}{
			{name: "reserved ark", input: OrganizationAssetLibraryInput{LibraryId: "ark", AccessKey: "ak", SecretKey: "sk"}, want: "reserved"},
			{name: "invalid format", input: OrganizationAssetLibraryInput{LibraryId: "Bad_Lib", AccessKey: "ak", SecretKey: "sk"}, want: "invalid asset library id"},
			{name: "overlong id", input: OrganizationAssetLibraryInput{LibraryId: overlongID, AccessKey: "ak", SecretKey: "sk"}, want: "too long"},
			{name: "missing access key", input: OrganizationAssetLibraryInput{LibraryId: "no-ak", SecretKey: "sk"}, want: "access key"},
			{name: "missing secret key", input: OrganizationAssetLibraryInput{LibraryId: "no-sk", AccessKey: "ak"}, want: "secret key"},
			{name: "overlong access key", input: OrganizationAssetLibraryInput{LibraryId: "long-ak", AccessKey: strings.Repeat("a", 256), SecretKey: "sk"}, want: "255"},
			{name: "overlong secret key", input: OrganizationAssetLibraryInput{LibraryId: "long-sk", AccessKey: "ak", SecretKey: overlongSecret}, want: "255"},
			{name: "non-https endpoint", input: OrganizationAssetLibraryInput{LibraryId: "http-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "http://ark.example.com"}, want: "https"},
			{name: "endpoint without host", input: OrganizationAssetLibraryInput{LibraryId: "host-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "not a url"}, want: "https"},
			{name: "endpoint with userinfo", input: OrganizationAssetLibraryInput{LibraryId: "userinfo-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "https://user:pass@ark.example.com"}, want: "https"},
			{name: "loopback endpoint", input: OrganizationAssetLibraryInput{LibraryId: "loopback-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "https://127.0.0.1"}, want: "host is not allowed"},
			{name: "private endpoint", input: OrganizationAssetLibraryInput{LibraryId: "private-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "https://10.0.0.1"}, want: "host is not allowed"},
			{name: "link-local endpoint", input: OrganizationAssetLibraryInput{LibraryId: "linklocal-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "https://169.254.169.254"}, want: "host is not allowed"},
			{name: "ipv6 loopback endpoint", input: OrganizationAssetLibraryInput{LibraryId: "v6loopback-lib", AccessKey: "ak", SecretKey: "sk", Endpoint: "https://[::1]"}, want: "host is not allowed"},
			{name: "negative qps", input: OrganizationAssetLibraryInput{LibraryId: "negative-qps", AccessKey: "ak", SecretKey: "sk", Qps: -1}, want: "qps"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, tc.input)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.want)
			})
		}
		var count int64
		require.NoError(t, model.DB.Model(&model.OrganizationAssetLibrary{}).Count(&count).Error)
		assert.Zero(t, count)

		_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("dup-lib"))
		require.NoError(t, err)
		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("dup-lib"))
		require.ErrorContains(t, err, "already exists")
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryConflict)

		otherOwner := createServiceTestUser(t, "asset-library-other-owner", common.RoleCommonUser)
		otherOrganization, err := CreateOrganization(otherOwner.Id, CreateOrganizationRequest{Name: "Other Asset Library Org"})
		require.NoError(t, err)
		_, err = CreateOrganizationAssetLibrary(otherOwner.Id, otherOrganization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("dup-lib"))
		require.ErrorContains(t, err, "already exists")
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryConflict)

		configurePersistedPlatformAssetLibraries(t, `{"platform-lib":{"channel_id":54}}`)
		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("platform-lib"))
		require.ErrorContains(t, err, "platform")
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryConflict)
	})

	t.Run("rejects platform library id persisted by another instance", func(t *testing.T) {
		owner, _, _, organization := setupOrganizationAssetLibraryTest(t)

		// Simulate another instance having saved the platform option: the
		// local OptionMap is stale/empty, but the persisted row has the id.
		require.NoError(t, model.DB.Save(&model.Option{
			Key:   setting.AssetProviderChannelsKey,
			Value: `{"persisted-lib":{"channel_id":54}}`,
		}).Error)
		common.OptionMapRWMutex.Lock()
		previousOptions := common.OptionMap
		common.OptionMap = map[string]string{setting.AssetProviderChannelsKey: `{}`}
		common.OptionMapRWMutex.Unlock()
		t.Cleanup(func() {
			common.OptionMapRWMutex.Lock()
			common.OptionMap = previousOptions
			common.OptionMapRWMutex.Unlock()
		})

		_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("persisted-lib"))
		require.ErrorContains(t, err, "platform")
	})

	t.Run("update credentials and immutable id", func(t *testing.T) {
		owner, admin, _, organization := setupOrganizationAssetLibraryTest(t)
		_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
			LibraryId:   "update-lib",
			AccessKey:   "AKLToldaccesskey1234",
			SecretKey:   "oldsecretvalue5678",
			ProjectName: "custom",
			Endpoint:    "https://93.184.216.34",
			Region:      "cn-shanghai",
			Qps:         3,
		})
		require.NoError(t, err)

		updated, err := UpdateOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			ProjectName: "updated",
			Endpoint:    "https://93.184.216.34",
			Region:      "cn-shanghai",
			Qps:         3,
		})
		require.NoError(t, err)
		assert.Equal(t, "updated", updated.ProjectName)
		assert.Equal(t, "https://93.184.216.34", updated.Endpoint)
		assert.Equal(t, "cn-shanghai", updated.Region)
		assert.Equal(t, 3, updated.Qps)
		assert.Equal(t, "AKLT****1234", updated.AccessKeyMasked)
		assert.Equal(t, "olds****5678", updated.SecretKeyMasked)

		updatedAgain, err := UpdateOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			ProjectName: "updated",
			Endpoint:    "https://93.184.216.34",
			Region:      "cn-shanghai",
			Qps:         3,
		})
		require.NoError(t, err)
		assert.Equal(t, "updated", updatedAgain.ProjectName)

		stored := storedOrganizationAssetLibrary(t, "update-lib")
		assert.Equal(t, "AKLToldaccesskey1234", stored.AccessKey)
		assert.Equal(t, "oldsecretvalue5678", stored.SecretKey)
		assert.Equal(t, owner.Id, stored.CreatedBy)
		assert.Equal(t, admin.Id, stored.UpdatedBy)

		var keptAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionAssetLibraryUpdate).Order("id desc").First(&keptAudit).Error)
		assert.Equal(t, "asset_library", keptAudit.TargetType)
		assert.Equal(t, "update-lib", keptAudit.TargetName)
		assert.Equal(t, model.OrganizationRoleAdmin, keptAudit.OperatorRole)
		assert.Contains(t, keptAudit.BeforeData, `"credentials_changed":false`)
		assert.Contains(t, keptAudit.AfterData, `"credentials_changed":false`)
		assert.Contains(t, keptAudit.AfterData, `"project_name":"updated"`)
		assert.NotContains(t, keptAudit.BeforeData, "AKLToldaccesskey1234")
		assert.NotContains(t, keptAudit.AfterData, "AKLToldaccesskey1234")
		assert.NotContains(t, keptAudit.AfterData, "oldsecretvalue5678")

		auditsBeforeEndpointRejected := countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionAssetLibraryUpdate)
		_, err = UpdateOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			Endpoint: "https://93.184.216.35",
		})
		require.ErrorContains(t, err, "access key and secret key are required when changing endpoint")
		stored = storedOrganizationAssetLibrary(t, "update-lib")
		assert.Equal(t, "https://93.184.216.34", stored.Endpoint)
		assert.Equal(t, "AKLToldaccesskey1234", stored.AccessKey)
		assert.Equal(t, "oldsecretvalue5678", stored.SecretKey)
		assert.Equal(t, auditsBeforeEndpointRejected, countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionAssetLibraryUpdate))

		updated, err = UpdateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			LibraryId:   "update-lib",
			AccessKey:   "AKLTnewaccesskey9999",
			SecretKey:   "newsecretvalue9999",
			ProjectName: "replaced",
			Qps:         5,
		})
		require.NoError(t, err)
		assert.Equal(t, setting.DefaultAssetEndpoint, updated.Endpoint)
		assert.Equal(t, "AKLT****9999", updated.AccessKeyMasked)
		assert.Equal(t, "news****9999", updated.SecretKeyMasked)
		stored = storedOrganizationAssetLibrary(t, "update-lib")
		assert.Equal(t, "AKLTnewaccesskey9999", stored.AccessKey)
		assert.Equal(t, "newsecretvalue9999", stored.SecretKey)
		assert.Equal(t, owner.Id, stored.UpdatedBy)

		var replacedAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionAssetLibraryUpdate).Order("id desc").First(&replacedAudit).Error)
		assert.Contains(t, replacedAudit.AfterData, `"credentials_changed":true`)
		assert.Contains(t, replacedAudit.BeforeData, `"credentials_changed":true`)
		assert.NotContains(t, replacedAudit.BeforeData, "AKLToldaccesskey1234")
		assert.NotContains(t, replacedAudit.AfterData, "AKLTnewaccesskey9999")
		assert.NotContains(t, replacedAudit.AfterData, "newsecretvalue9999")

		auditsBeforeRejected := countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionAssetLibraryUpdate)
		_, err = UpdateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			AccessKey: "AKLTsingleaccesskey1111",
		})
		require.ErrorContains(t, err, "together")
		_, err = UpdateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			SecretKey: "singlesecretvalue1111",
		})
		require.ErrorContains(t, err, "together")
		stored = storedOrganizationAssetLibrary(t, "update-lib")
		assert.Equal(t, "AKLTnewaccesskey9999", stored.AccessKey)
		assert.Equal(t, "newsecretvalue9999", stored.SecretKey)
		assert.Equal(t, auditsBeforeRejected, countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionAssetLibraryUpdate))

		_, err = UpdateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "update-lib", OrganizationAssetLibraryInput{
			LibraryId: "renamed-lib",
		})
		require.ErrorContains(t, err, "cannot be changed")
		require.NotZero(t, storedOrganizationAssetLibrary(t, "update-lib").Id)

		_, err = UpdateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "missing-lib", OrganizationAssetLibraryInput{ProjectName: "nope"})
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryNotFound)
		err = DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "missing-lib", false)
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryNotFound)
	})

	t.Run("delete guards and force semantics", func(t *testing.T) {
		owner, admin, member, organization := setupOrganizationAssetLibraryTest(t)
		_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("in-use-lib"))
		require.NoError(t, err)
		require.NoError(t, model.DB.Create(&model.Asset{
			UserId:          owner.Id,
			Provider:        model.OrganizationAssetLibraryProviderArk,
			LibraryId:       "in-use-lib",
			ProviderAssetId: "asset-in-use-1",
			Name:            "in-use-asset",
			Status:          "active",
		}).Error)

		err = DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "in-use-lib", false)
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryInUse)
		live, err := model.GetOrganizationAssetLibrary(organization.Id, "in-use-lib")
		require.NoError(t, err)
		assert.Zero(t, live.DeletedAt)

		now := common.GetTimestamp()
		require.NoError(t, model.DB.Model(&model.Asset{}).Where("library_id = ?", "in-use-lib").Update("deleted_at", now).Error)
		require.NoError(t, DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "in-use-lib", false))
		_, err = model.GetOrganizationAssetLibrary(organization.Id, "in-use-lib")
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		assert.Greater(t, storedOrganizationAssetLibrary(t, "in-use-lib").DeletedAt, int64(0))
		var asset model.Asset
		require.NoError(t, model.DB.Where("library_id = ?", "in-use-lib").First(&asset).Error)
		assert.NotZero(t, asset.DeletedAt)

		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("soft-only-lib"))
		require.NoError(t, err)
		require.NoError(t, model.DB.Create(&model.Asset{
			UserId:          owner.Id,
			Provider:        model.OrganizationAssetLibraryProviderArk,
			LibraryId:       "soft-only-lib",
			ProviderAssetId: "asset-soft-only-1",
			Name:            "soft-only-asset",
			Status:          "active",
			DeletedAt:       now,
		}).Error)
		require.NoError(t, DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "soft-only-lib", false))

		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("assigned-empty-lib"))
		require.NoError(t, err)
		require.NoError(t, model.DB.Model(&model.OrganizationMember{}).Where("organization_id = ? AND user_id = ?", organization.Id, member.Id).
			Update("asset_libraries", model.MarshalMemberAssetLibraries([]string{"assigned-empty-lib", "keep-lib"})).Error)
		require.NoError(t, DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "assigned-empty-lib", false))
		assert.Greater(t, storedOrganizationAssetLibrary(t, "assigned-empty-lib").DeletedAt, int64(0))
		assert.Equal(t, []string{"keep-lib"}, model.ParseMemberAssetLibraries(storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id)))

		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
			LibraryId: "force-lib",
			AccessKey: "AKLTforceaccesskey1234",
			SecretKey: "forcesecretvalue5678",
		})
		require.NoError(t, err)
		require.NoError(t, model.DB.Create(&model.Asset{
			UserId:          owner.Id,
			Provider:        model.OrganizationAssetLibraryProviderArk,
			LibraryId:       "force-lib",
			ProviderAssetId: "asset-force-1",
			Name:            "force-asset",
			Status:          "active",
		}).Error)
		require.NoError(t, model.DB.Create(&model.AssetGroup{
			UserId:          owner.Id,
			Provider:        model.OrganizationAssetLibraryProviderArk,
			LibraryId:       "force-lib",
			ProviderGroupId: "group-force-1",
			Name:            "force-group",
		}).Error)
		require.NoError(t, model.DB.Model(&model.OrganizationMember{}).Where("organization_id = ? AND user_id = ?", organization.Id, member.Id).
			Update("asset_libraries", model.MarshalMemberAssetLibraries([]string{"force-lib", "keep-lib"})).Error)
		require.NoError(t, model.DB.Model(&model.OrganizationMember{}).Where("organization_id = ? AND user_id = ?", organization.Id, admin.Id).
			Update("asset_libraries", model.MarshalMemberAssetLibraries([]string{"force-lib"})).Error)
		// 早于该列升级的成员行是 NULL，清理时必须能正常扫描并跳过。
		require.NoError(t, model.DB.Exec("UPDATE organization_members SET asset_libraries = NULL WHERE organization_id = ? AND user_id = ?", organization.Id, owner.Id).Error)

		require.NoError(t, DeleteOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, "force-lib", true))
		assert.Greater(t, storedOrganizationAssetLibrary(t, "force-lib").DeletedAt, int64(0))

		memberAssignments := model.ParseMemberAssetLibraries(storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id))
		assert.Equal(t, []string{"keep-lib"}, memberAssignments)
		adminAssignments := model.ParseMemberAssetLibraries(storedOrganizationMemberAssetLibraries(t, organization.Id, admin.Id))
		assert.Empty(t, adminAssignments)

		var retainedAsset model.Asset
		require.NoError(t, model.DB.Where("library_id = ?", "force-lib").First(&retainedAsset).Error)
		assert.Zero(t, retainedAsset.DeletedAt)
		var retainedGroup model.AssetGroup
		require.NoError(t, model.DB.Where("library_id = ?", "force-lib").First(&retainedGroup).Error)
		assert.Equal(t, "group-force-1", retainedGroup.ProviderGroupId)

		var deleteAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionAssetLibraryDelete).Order("id desc").First(&deleteAudit).Error)
		assert.Equal(t, "asset_library", deleteAudit.TargetType)
		assert.Equal(t, "force-lib", deleteAudit.TargetName)
		assert.Contains(t, deleteAudit.BeforeData, `"force":true`)
		assert.Contains(t, deleteAudit.BeforeData, `"asset_count":1`)
		assert.Contains(t, deleteAudit.TargetMetadata, `"force":true`)
		assert.Contains(t, deleteAudit.TargetMetadata, `"asset_count":1`)
		assert.Empty(t, deleteAudit.AfterData)
		assert.NotContains(t, deleteAudit.BeforeData, "AKLTforceaccesskey1234")
		assert.NotContains(t, deleteAudit.TargetMetadata, "forcesecretvalue5678")

		_, err = CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("force-lib"))
		require.ErrorContains(t, err, "already exists")

		otherOwner := createServiceTestUser(t, "asset-library-delete-other-owner", common.RoleCommonUser)
		otherOrganization, err := CreateOrganization(otherOwner.Id, CreateOrganizationRequest{Name: "Other Delete Org"})
		require.NoError(t, err)
		_, err = CreateOrganizationAssetLibrary(otherOwner.Id, otherOrganization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("other-org-lib"))
		require.NoError(t, err)
		err = DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "other-org-lib", true)
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryNotFound)
	})

	t.Run("audit records actions without credentials", func(t *testing.T) {
		owner, admin, _, organization := setupOrganizationAssetLibraryTest(t)

		created, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
			LibraryId:   "audit-lib",
			AccessKey:   "AKLTauditaccesskey1234",
			SecretKey:   "auditsecretvalue5678",
			ProjectName: "audit-project",
		})
		require.NoError(t, err)
		require.NotZero(t, created.Id)

		_, err = UpdateOrganizationAssetLibrary(admin.Id, organization.Id, OrganizationAccessModeManagement, "audit-lib", OrganizationAssetLibraryInput{
			AccessKey:   "AKLTauditnewkey9999",
			SecretKey:   "auditnewsecret9999",
			ProjectName: "audit-updated",
		})
		require.NoError(t, err)

		require.NoError(t, DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "audit-lib", false))

		var logs []model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_type = ?", organization.Id, "asset_library").Order("id ASC").Find(&logs).Error)
		require.Len(t, logs, 3)

		createLog := logs[0]
		assert.Equal(t, organizationAuditActionAssetLibraryCreate, createLog.ActionType)
		assert.Equal(t, "asset_library", createLog.TargetType)
		assert.Equal(t, created.Id, createLog.TargetId)
		assert.Equal(t, "audit-lib", createLog.TargetName)
		assert.Equal(t, owner.Id, createLog.OperatorUserId)
		assert.Equal(t, model.OrganizationRoleOwner, createLog.OperatorRole)
		assert.Empty(t, createLog.BeforeData)
		assert.Contains(t, createLog.AfterData, `"library_id":"audit-lib"`)
		assert.Contains(t, createLog.AfterData, `"provider":"ark"`)
		assert.Contains(t, createLog.AfterData, `"project_name":"audit-project"`)
		assert.Contains(t, createLog.TargetMetadata, `"library_id":"audit-lib"`)
		assert.Contains(t, createLog.TargetMetadata, `"endpoint":"`+setting.DefaultAssetEndpoint+`"`)
		assert.Contains(t, createLog.TargetMetadata, `"region":"`+setting.DefaultAssetRegion+`"`)
		assert.Contains(t, createLog.TargetMetadata, `"qps":`+common.Interface2String(setting.DefaultAssetQPS))

		updateLog := logs[1]
		assert.Equal(t, organizationAuditActionAssetLibraryUpdate, updateLog.ActionType)
		assert.Equal(t, created.Id, updateLog.TargetId)
		assert.Equal(t, admin.Id, updateLog.OperatorUserId)
		assert.Equal(t, model.OrganizationRoleAdmin, updateLog.OperatorRole)
		assert.Contains(t, updateLog.BeforeData, `"project_name":"audit-project"`)
		assert.Contains(t, updateLog.AfterData, `"project_name":"audit-updated"`)
		assert.Contains(t, updateLog.AfterData, `"credentials_changed":true`)

		deleteLog := logs[2]
		assert.Equal(t, organizationAuditActionAssetLibraryDelete, deleteLog.ActionType)
		assert.Equal(t, created.Id, deleteLog.TargetId)
		assert.Equal(t, owner.Id, deleteLog.OperatorUserId)
		assert.Contains(t, deleteLog.BeforeData, `"library_id":"audit-lib"`)
		assert.Contains(t, deleteLog.BeforeData, `"force":false`)
		assert.Contains(t, deleteLog.BeforeData, `"asset_count":0`)
		assert.Empty(t, deleteLog.AfterData)

		secrets := []string{
			"AKLTauditaccesskey1234", "auditsecretvalue5678",
			"AKLTauditnewkey9999", "auditnewsecret9999",
			"AKLT****1234", "audi****5678", "AKLT****9999", "audi****9999",
		}
		for _, log := range logs {
			for _, secret := range secrets {
				assert.NotContains(t, log.BeforeData, secret)
				assert.NotContains(t, log.AfterData, secret)
				assert.NotContains(t, log.TargetMetadata, secret)
				assert.NotContains(t, log.Reason, secret)
			}
			assert.NotContains(t, log.BeforeData, "access_key")
			assert.NotContains(t, log.AfterData, "access_key")
			assert.NotContains(t, log.TargetMetadata, "secret_key")
		}
	})
}

func TestListOrganizationAssetLibrariesForActorAllowsPlatformAdminDissolvedRead(t *testing.T) {
	owner, _, _, organization := setupOrganizationAssetLibraryTest(t)
	_, err := CreateOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, organizationAssetLibraryTestInput("wumi-ark"))
	require.NoError(t, err)
	platformAdmin := createServiceTestUser(t, "asset-library-dissolved-platform-admin", common.RoleAdminUser)
	require.NoError(t, model.DB.Model(&model.Organization{}).Where("id = ?", organization.Id).
		Update("status", model.OrganizationStatusDissolved).Error)

	listed, err := ListOrganizationAssetLibrariesForActor(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "wumi-ark", listed[0].LibraryId)

	_, err = ListOrganizationAssetLibrariesForActor(owner.Id, organization.Id, OrganizationAccessModeManagement)
	require.ErrorContains(t, err, "organization dissolved")
	_, err = ListOrganizationAssetLibrariesForActor(platformAdmin.Id, organization.Id, OrganizationAccessModeReadOnly)
	require.ErrorContains(t, err, "organization dissolved")
}

func TestOrganizationAssetLibraryMask(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{name: "empty", value: "", want: "****"},
		{name: "short", value: "abc", want: "****"},
		{name: "eight characters boundary", value: "12345678", want: "****"},
		{name: "nine characters", value: "123456789", want: "1234****6789"},
		{name: "access key", value: "AKLTtestaccesskey9f2c", want: "AKLT****9f2c"},
		{name: "secret key", value: "verylongsecretvalue", want: "very****alue"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, MaskAssetCredential(tc.value))
		})
	}
}

func createMemberAssetLibraryForTest(t *testing.T, ownerId, organizationId int, libraryId, projectName string) {
	t.Helper()
	input := organizationAssetLibraryTestInput(libraryId)
	input.ProjectName = projectName
	_, err := CreateOrganizationAssetLibrary(ownerId, organizationId, OrganizationAccessModeManagement, input)
	require.NoError(t, err)
}

func setStoredMemberAssetLibraries(t *testing.T, organizationId, userId int, raw string) {
	t.Helper()
	require.NoError(t, model.DB.Model(&model.OrganizationMember{}).
		Where("organization_id = ? AND user_id = ?", organizationId, userId).
		Update("asset_libraries", raw).Error)
}

func TestOrganizationMemberAssetLibraries(t *testing.T) {
	t.Run("get returns filtered assignments and available libraries", func(t *testing.T) {
		owner, _, member, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "zeta-lib", "zeta-project")
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		otherOwner := createServiceTestUser(t, "member-asset-lib-other-owner", common.RoleCommonUser)
		otherOrganization, err := CreateOrganization(otherOwner.Id, CreateOrganizationRequest{Name: "Member Asset Library Other Org"})
		require.NoError(t, err)
		createMemberAssetLibraryForTest(t, otherOwner.Id, otherOrganization.Id, "foreign-lib", "foreign-project")
		setStoredMemberAssetLibraries(t, organization.Id, member.Id, `["missing-lib","zeta-lib","zeta-lib"]`)

		view, err := GetOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id)
		require.NoError(t, err)
		require.NotNil(t, view)
		assert.Equal(t, []string{"zeta-lib"}, view.LibraryIds)
		assert.Equal(t, []OrganizationAssetLibrarySummary{
			{LibraryId: "alpha-lib", ProjectName: "alpha-project"},
			{LibraryId: "zeta-lib", ProjectName: "zeta-project"},
		}, view.Available)
	})

	t.Run("get tolerates null stored column", func(t *testing.T) {
		owner, _, member, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		require.NoError(t, model.DB.Exec("UPDATE organization_members SET asset_libraries = NULL WHERE organization_id = ? AND user_id = ?", organization.Id, member.Id).Error)

		view, err := GetOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id)
		require.NoError(t, err)
		require.NotNil(t, view)
		require.NotNil(t, view.LibraryIds)
		assert.Empty(t, view.LibraryIds)
		assert.Equal(t, []OrganizationAssetLibrarySummary{{LibraryId: "alpha-lib", ProjectName: "alpha-project"}}, view.Available)
	})

	t.Run("update rejects invalid and unknown library ids", func(t *testing.T) {
		owner, _, member, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "gone-lib", "gone-project")
		require.NoError(t, DeleteOrganizationAssetLibrary(owner.Id, organization.Id, OrganizationAccessModeManagement, "gone-lib", false))
		otherOwner := createServiceTestUser(t, "member-asset-lib-validation-other-owner", common.RoleCommonUser)
		otherOrganization, err := CreateOrganization(otherOwner.Id, CreateOrganizationRequest{Name: "Member Asset Library Validation Other Org"})
		require.NoError(t, err)
		createMemberAssetLibraryForTest(t, otherOwner.Id, otherOrganization.Id, "foreign-lib", "foreign-project")
		setStoredMemberAssetLibraries(t, organization.Id, member.Id, `["alpha-lib"]`)

		cases := []struct {
			name string
			ids  []string
			want string
		}{
			{name: "unknown id", ids: []string{"alpha-lib", "missing-lib"}, want: "unknown asset library: missing-lib"},
			{name: "foreign organization library", ids: []string{"foreign-lib"}, want: "unknown asset library: foreign-lib"},
			{name: "soft deleted library", ids: []string{"gone-lib"}, want: "unknown asset library: gone-lib"},
			{name: "blank entry", ids: []string{" "}, want: "member asset library entry 0: library id must not be empty"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id, tc.ids)
				require.ErrorContains(t, err, tc.want)
				assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id))
				assert.Zero(t, countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionMemberAssetLibrariesUpdate))
			})
		}
	})

	t.Run("update writes sorted assignments and audits before and after", func(t *testing.T) {
		owner, admin, member, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "zeta-lib", "zeta-project")
		memberRow := memberRowId(t, organization.Id, member.Id)

		require.NoError(t, UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id, []string{" zeta-lib ", "alpha-lib", "alpha-lib"}))
		assert.Equal(t, `["alpha-lib","zeta-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id))

		var audit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_id = ? AND action_type = ?", organization.Id, memberRow, organizationAuditActionMemberAssetLibrariesUpdate).First(&audit).Error)
		assert.Equal(t, "member", audit.TargetType)
		assert.Equal(t, member.Username, audit.TargetName)
		assert.Equal(t, owner.Id, audit.OperatorUserId)
		assert.Equal(t, model.OrganizationRoleOwner, audit.OperatorRole)
		assert.Equal(t, "null", audit.BeforeData)
		assert.Equal(t, `["alpha-lib","zeta-lib"]`, audit.AfterData)
		assert.Contains(t, audit.Reason, "organization asset libraries")

		// 清空即取消全部权限，审计保留旧值，after 为空。
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(admin.Id, organization.Id, OrganizationAccessModeManagement, member.Id, []string{}))
		assert.Empty(t, storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id))
		var cleared model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_id = ? AND action_type = ?", organization.Id, memberRow, organizationAuditActionMemberAssetLibrariesUpdate).Order("id desc").First(&cleared).Error)
		assert.Equal(t, model.OrganizationRoleAdmin, cleared.OperatorRole)
		assert.Equal(t, `["alpha-lib","zeta-lib"]`, cleared.BeforeData)
		assert.Equal(t, "null", cleared.AfterData)

		// 存量值乱序时 before 同样按库 ID 排序，before/after 都是排序后的数组。
		setStoredMemberAssetLibraries(t, organization.Id, member.Id, `["zeta-lib","alpha-lib"]`)
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id, []string{"alpha-lib"}))
		var orderedAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_id = ? AND action_type = ?", organization.Id, memberRow, organizationAuditActionMemberAssetLibrariesUpdate).Order("id desc").First(&orderedAudit).Error)
		assert.Equal(t, `["alpha-lib","zeta-lib"]`, orderedAudit.BeforeData)
		assert.Equal(t, `["alpha-lib"]`, orderedAudit.AfterData)

		view, err := GetOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id)
		require.NoError(t, err)
		assert.Equal(t, []string{"alpha-lib"}, view.LibraryIds)
	})

	t.Run("allows assigning any active member including owner and admins", func(t *testing.T) {
		owner, admin, _, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		ownerRow := memberRowId(t, organization.Id, owner.Id)
		adminRow := memberRowId(t, organization.Id, admin.Id)

		require.NoError(t, UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, owner.Id, []string{"alpha-lib"}))
		assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, owner.Id))
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, admin.Id, []string{"alpha-lib"}))
		assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, admin.Id))
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(admin.Id, organization.Id, OrganizationAccessModeManagement, owner.Id, []string{"alpha-lib"}))
		assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, owner.Id))
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(admin.Id, organization.Id, OrganizationAccessModeManagement, admin.Id, []string{"alpha-lib"}))
		assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, admin.Id))

		var ownerAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_id = ? AND action_type = ?", organization.Id, ownerRow, organizationAuditActionMemberAssetLibrariesUpdate).Order("id desc").First(&ownerAudit).Error)
		assert.Equal(t, model.OrganizationRoleAdmin, ownerAudit.OperatorRole)
		assert.Equal(t, owner.Username, ownerAudit.TargetName)
		var adminAudit model.OrganizationAuditLog
		require.NoError(t, model.DB.Where("organization_id = ? AND target_id = ? AND action_type = ?", organization.Id, adminRow, organizationAuditActionMemberAssetLibrariesUpdate).Order("id desc").First(&adminAudit).Error)
		assert.Equal(t, model.OrganizationRoleAdmin, adminAudit.OperatorRole)
		assert.Equal(t, admin.Username, adminAudit.TargetName)
	})

	t.Run("requires active target member", func(t *testing.T) {
		owner, _, _, organization := setupOrganizationAssetLibraryTest(t)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		outsider := createServiceTestUser(t, "member-asset-lib-outsider-target", common.RoleCommonUser)
		crossOwner := createServiceTestUser(t, "member-asset-lib-cross-owner-target", common.RoleCommonUser)
		crossOrganization, err := CreateOrganization(crossOwner.Id, CreateOrganizationRequest{Name: "Member Asset Library Cross Target Org"})
		require.NoError(t, err)
		crossMember := createServiceTestUser(t, "member-asset-lib-cross-member-target", common.RoleCommonUser)
		require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: crossOrganization.Id, UserId: crossMember.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)
		disabled := createServiceTestUser(t, "member-asset-lib-disabled-target", common.RoleCommonUser)
		require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: disabled.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusDisabled}).Error)
		exited := createServiceTestUser(t, "member-asset-lib-exited-target", common.RoleCommonUser)
		require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: exited.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusExited}).Error)

		cases := []struct {
			name         string
			targetUserId int
		}{
			{name: "outsider", targetUserId: outsider.Id},
			{name: "cross organization member", targetUserId: crossMember.Id},
			{name: "disabled member", targetUserId: disabled.Id},
			{name: "exited member", targetUserId: exited.Id},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := GetOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, tc.targetUserId)
				require.ErrorContains(t, err, "active organization member required")
				err = UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, tc.targetUserId, []string{"alpha-lib"})
				require.ErrorContains(t, err, "active organization member required")
			})
		}
		assert.Zero(t, countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionMemberAssetLibrariesUpdate))
	})

	t.Run("permission matrix", func(t *testing.T) {
		owner, admin, member, organization := setupOrganizationAssetLibraryTest(t)
		outsider := createServiceTestUser(t, "member-asset-lib-perm-outsider", common.RoleCommonUser)
		crossOwner := createServiceTestUser(t, "member-asset-lib-perm-cross-owner", common.RoleCommonUser)
		_, err := CreateOrganization(crossOwner.Id, CreateOrganizationRequest{Name: "Member Asset Library Perm Cross Org"})
		require.NoError(t, err)
		platformAdmin := createServiceTestUser(t, "member-asset-lib-perm-platform-admin", common.RoleAdminUser)
		createMemberAssetLibraryForTest(t, owner.Id, organization.Id, "alpha-lib", "alpha-project")
		require.NoError(t, UpdateOrganizationMemberAssetLibraries(owner.Id, organization.Id, OrganizationAccessModeManagement, member.Id, []string{"alpha-lib"}))

		allowedReads := []struct {
			name       string
			operator   model.User
			accessMode string
		}{
			{name: "owner workspace", operator: owner, accessMode: OrganizationAccessModeWorkspace},
			{name: "owner management", operator: owner, accessMode: OrganizationAccessModeManagement},
			{name: "admin workspace", operator: admin, accessMode: OrganizationAccessModeWorkspace},
			{name: "admin management", operator: admin, accessMode: OrganizationAccessModeManagement},
			{name: "platform admin admin mode", operator: platformAdmin, accessMode: OrganizationAccessModeAdmin},
		}
		for _, tc := range allowedReads {
			t.Run("read "+tc.name, func(t *testing.T) {
				view, err := GetOrganizationMemberAssetLibraries(tc.operator.Id, organization.Id, tc.accessMode, member.Id)
				require.NoError(t, err)
				require.NotNil(t, view)
				assert.Equal(t, []string{"alpha-lib"}, view.LibraryIds)
				assert.Equal(t, []OrganizationAssetLibrarySummary{{LibraryId: "alpha-lib", ProjectName: "alpha-project"}}, view.Available)
			})
		}

		deniedReads := []struct {
			name       string
			operator   model.User
			accessMode string
			wantErr    string
		}{
			{name: "member workspace", operator: member, accessMode: OrganizationAccessModeWorkspace, wantErr: "permission denied"},
			{name: "member management", operator: member, accessMode: OrganizationAccessModeManagement, wantErr: "organization access denied"},
			{name: "outsider workspace", operator: outsider, accessMode: OrganizationAccessModeWorkspace, wantErr: "organization access denied"},
			{name: "cross organization owner", operator: crossOwner, accessMode: OrganizationAccessModeWorkspace, wantErr: "organization access denied"},
			{name: "platform admin workspace", operator: platformAdmin, accessMode: OrganizationAccessModeWorkspace, wantErr: "organization access denied"},
		}
		for _, tc := range deniedReads {
			t.Run("read denied "+tc.name, func(t *testing.T) {
				view, err := GetOrganizationMemberAssetLibraries(tc.operator.Id, organization.Id, tc.accessMode, member.Id)
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, view)
			})
		}

		auditsBefore := countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionMemberAssetLibrariesUpdate)
		deniedWrites := []struct {
			name       string
			operator   model.User
			accessMode string
			wantErr    string
		}{
			{name: "member management", operator: member, accessMode: OrganizationAccessModeManagement, wantErr: "permission denied"},
			{name: "outsider management", operator: outsider, accessMode: OrganizationAccessModeManagement, wantErr: "permission denied"},
			{name: "cross organization owner", operator: crossOwner, accessMode: OrganizationAccessModeManagement, wantErr: "permission denied"},
			{name: "platform admin admin mode", operator: platformAdmin, accessMode: OrganizationAccessModeAdmin, wantErr: "permission denied"},
		}
		for _, tc := range deniedWrites {
			t.Run("write denied "+tc.name, func(t *testing.T) {
				err := UpdateOrganizationMemberAssetLibraries(tc.operator.Id, organization.Id, tc.accessMode, member.Id, []string{"alpha-lib"})
				require.ErrorContains(t, err, tc.wantErr)
				assert.Equal(t, `["alpha-lib"]`, storedOrganizationMemberAssetLibraries(t, organization.Id, member.Id))
				assert.Equal(t, auditsBefore, countOrganizationAssetLibraryAudits(t, organization.Id, organizationAuditActionMemberAssetLibrariesUpdate))
			})
		}
	})
}
