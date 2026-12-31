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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAssetLibraryConflictTest(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-library-conflict.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.OrganizationAssetLibrary{}, &model.Option{}))
	previousDB := model.DB
	model.DB = db
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB = previousDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func seedOrganizationAssetLibrary(t *testing.T, db *gorm.DB, libraryID string, deletedAt int64) {
	t.Helper()
	require.NoError(t, db.Create(&model.OrganizationAssetLibrary{
		OrganizationId: 1,
		LibraryId:      libraryID,
		Provider:       model.OrganizationAssetLibraryProviderArk,
		AccessKey:      "AKLTtestaccesskey1234",
		SecretKey:      "secretkeyvalue5678",
		DeletedAt:      deletedAt,
	}).Error)
}

func TestValidateAssetProviderChannelsForStorage(t *testing.T) {
	t.Run("accepts non-conflicting configuration", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

		require.NoError(t, ValidateAssetProviderChannelsForStorage(`{"yiguang":{"channel_id":54}}`))
		require.NoError(t, ValidateAssetProviderChannelsForStorage(""))
	})

	t.Run("rejects non-canonical platform library ids", func(t *testing.T) {
		setupAssetLibraryConflictTest(t)

		err := ValidateAssetProviderChannelsForStorage(`{"WUMI-ARK":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid AssetProviderChannels")
		assert.Contains(t, err.Error(), "invalid asset library id")
	})

	t.Run("rejects live organization library ids", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)
		seedOrganizationAssetLibrary(t, db, "other-lib", 0)

		err := ValidateAssetProviderChannelsForStorage(`{"wumi-ark":{"channel_id":54},"other-lib":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "organization asset library")
		assert.Contains(t, err.Error(), "other-lib, wumi-ark")
	})

	t.Run("rejects soft-deleted organization library ids", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 1767000000)

		err := ValidateAssetProviderChannelsForStorage(`{"wumi-ark":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "wumi-ark")
	})

	t.Run("rejects invalid json", func(t *testing.T) {
		setupAssetLibraryConflictTest(t)

		err := ValidateAssetProviderChannelsForStorage(`{"wumi-ark":`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid AssetProviderChannels")
	})

	t.Run("fails when the conflict check query fails", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		require.NoError(t, db.Migrator().DropTable(&model.OrganizationAssetLibrary{}))

		err := ValidateAssetProviderChannelsForStorage(`{"wumi-ark":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to check organization asset library id conflicts")
	})
}

func TestAssetProviderConfigOrganizationWarnings(t *testing.T) {
	t.Run("returns nothing without a database", func(t *testing.T) {
		previousDB := model.DB
		model.DB = nil
		t.Cleanup(func() { model.DB = previousDB })

		assert.Empty(t, AssetProviderConfigOrganizationWarnings(`{"wumi-ark":{"channel_id":54}}`))
	})

	t.Run("reports conflicts including soft-deleted libraries", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)
		seedOrganizationAssetLibrary(t, db, "deleted-lib", 1767000000)

		warnings := AssetProviderConfigOrganizationWarnings(`{"wumi-ark":{"channel_id":54},"deleted-lib":{"channel_id":54},"yiguang":{"channel_id":54}}`)
		require.Equal(t, []string{
			`asset library "deleted-lib" conflicts with an organization asset library`,
			`asset library "wumi-ark" conflicts with an organization asset library`,
		}, warnings)
	})

	t.Run("compares ids case-insensitively", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

		warnings := AssetProviderConfigOrganizationWarnings(`{"WUMI-ARK":{"channel_id":54}}`)
		require.Equal(t, []string{
			`asset library "wumi-ark" conflicts with an organization asset library`,
		}, warnings)
	})

	t.Run("reports one warning when the conflict check fails", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		require.NoError(t, db.Migrator().DropTable(&model.OrganizationAssetLibrary{}))

		warnings := AssetProviderConfigOrganizationWarnings(`{"wumi-ark":{"channel_id":54}}`)
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "failed to check organization asset library id conflicts")
	})

	t.Run("returns nothing for invalid json", func(t *testing.T) {
		setupAssetLibraryConflictTest(t)

		assert.Empty(t, AssetProviderConfigOrganizationWarnings(`{"wumi-ark":`))
	})
}

func TestSaveAssetProviderChannels(t *testing.T) {
	t.Run("persists value and refreshes the option map", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		raw := `{"yiguang":{"channel_id":54}}`

		require.NoError(t, SaveAssetProviderChannels(raw))

		var stored model.Option
		require.NoError(t, db.Where(&model.Option{Key: setting.AssetProviderChannelsKey}).First(&stored).Error)
		assert.Equal(t, raw, stored.Value)
		common.OptionMapRWMutex.RLock()
		assert.Equal(t, raw, common.OptionMap[setting.AssetProviderChannelsKey])
		common.OptionMapRWMutex.RUnlock()
	})

	t.Run("rejects a conflict and leaves storage untouched", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

		err := SaveAssetProviderChannels(`{"wumi-ark":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "organization asset library")
		assert.Contains(t, err.Error(), "wumi-ark")

		var count int64
		require.NoError(t, db.Model(&model.Option{}).Count(&count).Error)
		assert.Zero(t, count)
		common.OptionMapRWMutex.RLock()
		_, updated := common.OptionMap[setting.AssetProviderChannelsKey]
		common.OptionMapRWMutex.RUnlock()
		assert.False(t, updated)
	})

	t.Run("rejects a non-canonical newly added platform library id", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)

		err := SaveAssetProviderChannels(`{"WUMI-ARK":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid AssetProviderChannels")

		var count int64
		require.NoError(t, db.Model(&model.Option{}).Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("preserves legacy platform library ids on update", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		legacy := `{"lib.v1":{"channel_id":54,"project_name":"legacy","qps":8}}`
		require.NoError(t, db.Create(&model.Option{Key: setting.AssetProviderChannelsKey, Value: legacy}).Error)
		updated := `{"lib.v1":{"channel_id":54,"project_name":"legacy","qps":16}}`

		require.NoError(t, SaveAssetProviderChannels(updated))

		var stored model.Option
		require.NoError(t, db.Where(&model.Option{Key: setting.AssetProviderChannelsKey}).First(&stored).Error)
		assert.Equal(t, updated, stored.Value)
		common.OptionMapRWMutex.RLock()
		assert.Equal(t, updated, common.OptionMap[setting.AssetProviderChannelsKey])
		common.OptionMapRWMutex.RUnlock()
	})

	t.Run("validates newly added ids while keeping legacy conflicts enforced", func(t *testing.T) {
		db := setupAssetLibraryConflictTest(t)
		require.NoError(t, db.Create(&model.Option{
			Key:   setting.AssetProviderChannelsKey,
			Value: `{"WUMI-ARK":{"channel_id":54}}`,
		}).Error)
		seedOrganizationAssetLibrary(t, db, "wumi-ark", 0)

		err := SaveAssetProviderChannels(`{"WUMI-ARK":{"channel_id":54,"qps":9}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "organization asset library")
		assert.Contains(t, err.Error(), "wumi-ark")

		err = SaveAssetProviderChannels(`{"WUMI-ARK":{"channel_id":54},"lib.v2":{"channel_id":54}}`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid AssetProviderChannels")
	})
}

func TestAssetProviderConfigWarningsIncludesOrganizationConflicts(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	seedOrganizationAssetLibrary(t, fixture.db, "yiguang", 0)
	configureAssetLibrariesRaw(t, `{"yiguang":{"channel_id":54,"project_name":"proj","endpoint":"https://ark.cn-beijing.volcengineapi.com","groups":["yiguang"]}}`)

	warnings := assetProviderConfigWarnings()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "organization asset library")
	assert.Contains(t, warnings[0], "yiguang")
}
