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
package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type legacyAssetGroupWithoutLibrary struct {
	ID              int64 `gorm:"primary_key"`
	CreatedAt       int64 `gorm:"index"`
	UpdatedAt       int64
	UserId          int     `gorm:"index"`
	Provider        string  `gorm:"type:varchar(32);index"`
	ProviderGroupId string  `gorm:"type:varchar(191);uniqueIndex:uni_asset_group_provider_id"`
	DefaultGroupKey *string `gorm:"type:varchar(64);uniqueIndex:uni_asset_group_default_key"`
	Provisioning    bool
	Name            string `gorm:"type:varchar(191)"`
	GroupType       string `gorm:"type:varchar(32)"`
	ProjectName     string `gorm:"type:varchar(191)"`
	Endpoint        string `gorm:"type:varchar(255)"`
	Region          string `gorm:"type:varchar(64)"`
	ChannelId       int    `gorm:"index"`
	DeletedAt       int64  `gorm:"index"`
}

func (legacyAssetGroupWithoutLibrary) TableName() string { return "asset_groups" }

type legacyAssetWithoutLibrary struct {
	ID              int64 `gorm:"primary_key"`
	CreatedAt       int64 `gorm:"index"`
	UpdatedAt       int64
	UserId          int    `gorm:"index"`
	CreatedTokenId  int    `gorm:"index"`
	OwnerScope      string `gorm:"type:varchar(16)"`
	Provider        string `gorm:"type:varchar(32);index"`
	ProviderAssetId string `gorm:"type:varchar(191);uniqueIndex:uni_asset_provider_id"`
	GroupId         int64  `gorm:"index"`
	AssetType       string `gorm:"type:varchar(16);index"`
	Name            string `gorm:"type:varchar(191)"`
	SourceUrl       string `gorm:"type:text"`
	Status          string `gorm:"type:varchar(32);index"`
	FailCode        string `gorm:"type:varchar(64)"`
	FailMessage     string `gorm:"type:text"`
	AuthMaterial    string `gorm:"type:text"`
	LastSyncedAt    int64  `gorm:"index"`
	DeletedAt       int64  `gorm:"index"`
}

func (legacyAssetWithoutLibrary) TableName() string { return "assets" }

func openAssetMigrationTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	if dialect == "sqlite" {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "asset-migration.db")), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	return openOrganizationNameMigrationConfiguredDB(t, dialect)
}

func TestAssetLibraryMigrationConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openAssetMigrationTestDB(t, dialect)
			require.NoError(t, db.Migrator().DropTable(&Asset{}, &AssetGroup{}))

			t.Run("fresh migrations are idempotent", func(t *testing.T) {
				for i := 0; i < 2; i++ {
					require.NoError(t, db.AutoMigrate(&AssetGroup{}, &Asset{}))
				}
				require.True(t, db.Migrator().HasColumn(&AssetGroup{}, "library_id"))
				require.True(t, db.Migrator().HasColumn(&Asset{}, "library_id"))
				now := time.Now().Unix()
				require.NoError(t, db.Create(&AssetGroup{
					CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
					LibraryId: "yiguang", ProviderGroupId: "group-fresh",
					Name: "fresh", GroupType: "AIGC", ProjectName: "sf",
				}).Error)
				require.NoError(t, db.Create(&Asset{
					CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
					LibraryId: "yiguang", ProviderAssetId: "asset-fresh",
					GroupId: 1, AssetType: "image", Status: "active",
				}).Error)
				var stored Asset
				require.NoError(t, db.Where("provider_asset_id = ?", "asset-fresh").First(&stored).Error)
				assert.Equal(t, "yiguang", stored.LibraryId)
			})

			t.Run("legacy tables gain library_id and keep rows", func(t *testing.T) {
				require.NoError(t, db.Migrator().DropTable(&Asset{}, &AssetGroup{}))
				require.NoError(t, db.AutoMigrate(&legacyAssetGroupWithoutLibrary{}, &legacyAssetWithoutLibrary{}))
				require.False(t, db.Migrator().HasColumn(&Asset{}, "library_id"))
				now := time.Now().Unix()
				require.NoError(t, db.Create(&legacyAssetGroupWithoutLibrary{
					CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
					ProviderGroupId: "group-legacy", Name: "legacy", GroupType: "AIGC",
					ProjectName: "sf", ChannelId: 54,
				}).Error)
				require.NoError(t, db.Create(&legacyAssetWithoutLibrary{
					CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
					ProviderAssetId: "asset-legacy", GroupId: 1, AssetType: "image", Status: "active",
				}).Error)

				for i := 0; i < 2; i++ {
					require.NoError(t, db.AutoMigrate(&AssetGroup{}, &Asset{}))
				}
				require.True(t, db.Migrator().HasColumn(&AssetGroup{}, "library_id"))
				require.True(t, db.Migrator().HasColumn(&Asset{}, "library_id"))

				var stored Asset
				require.NoError(t, db.Where("provider_asset_id = ?", "asset-legacy").First(&stored).Error)
				assert.Equal(t, "", stored.LibraryId)
				assert.Equal(t, 7, stored.UserId)
				assert.Equal(t, "active", stored.Status)

				previousDB := DB
				DB = db
				t.Cleanup(func() { DB = previousDB })
				legacyList, total, err := ListAssetsByUser(7, AssetListFilter{Provider: "ark", LibraryIds: []string{"ark"}})
				require.NoError(t, err)
				require.Equal(t, int64(1), total)
				require.Len(t, legacyList, 1)
				assert.Equal(t, "asset-legacy", legacyList[0].ProviderAssetId)

				require.NoError(t, db.Model(&stored).Update("library_id", "yiguang").Error)
				var updated Asset
				require.NoError(t, db.Where("provider_asset_id = ?", "asset-legacy").First(&updated).Error)
				assert.Equal(t, "yiguang", updated.LibraryId)
			})
		})
	}
}

func TestListAssetsByUserIncludesLegacyNullLibraryID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "asset-legacy-null.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&Asset{}))

	now := time.Now().Unix()
	legacy := &Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		ProviderAssetId: "asset-legacy-null", AssetType: "image", Status: "active",
	}
	require.NoError(t, db.Create(legacy).Error)
	require.NoError(t, db.Exec("UPDATE assets SET library_id = NULL WHERE id = ?", legacy.ID).Error)

	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	legacyAssets, total, err := ListAssetsByUser(7, AssetListFilter{Provider: "ark", LibraryIds: []string{"ark"}})
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, legacyAssets, 1)
	assert.Equal(t, "asset-legacy-null", legacyAssets[0].ProviderAssetId)

	scoped, scopedTotal, err := ListAssetsByUser(7, AssetListFilter{Provider: "ark", LibraryIds: []string{"yiguang"}})
	require.NoError(t, err)
	assert.Zero(t, scopedTotal)
	assert.Empty(t, scoped)
}
