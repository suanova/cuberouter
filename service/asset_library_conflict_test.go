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

	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAssetLibraryConflictTest(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-library-conflict.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.OrganizationAssetLibrary{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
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

func TestAssetProviderConfigWarningsIncludesOrganizationConflicts(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	seedOrganizationAssetLibrary(t, fixture.db, "yiguang", 0)
	configureAssetLibrariesRaw(t, `{"yiguang":{"channel_id":54,"project_name":"proj","endpoint":"https://ark.cn-beijing.volcengineapi.com","groups":["yiguang"]}}`)

	warnings := assetProviderConfigWarnings()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "organization asset library")
	assert.Contains(t, warnings[0], "yiguang")
}
