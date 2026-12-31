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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// organizationAssetLibraryDDL returns the CREATE/ALTER/DROP statements that
// touch the organization_asset_libraries table. A restart must leave this
// table completely untouched.
func organizationAssetLibraryDDL(statements []string) []string {
	var matches []string
	for _, statement := range statements {
		upper := strings.ToUpper(strings.TrimSpace(statement))
		if !strings.HasPrefix(upper, "CREATE") && !strings.HasPrefix(upper, "ALTER") && !strings.HasPrefix(upper, "DROP") {
			continue
		}
		if strings.Contains(statement, "organization_asset_libraries") {
			matches = append(matches, statement)
		}
	}
	return matches
}

// memberAssetLibrariesColumnDDL returns the ALTER TABLE statements for
// organization_members that touch the asset_libraries column.
func memberAssetLibrariesColumnDDL(statements []string) []string {
	var matches []string
	for _, statement := range statements {
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "ALTER TABLE") {
			continue
		}
		lower := strings.ToLower(statement)
		if strings.Contains(lower, "organization_members") && strings.Contains(lower, "asset_libraries") {
			matches = append(matches, statement)
		}
	}
	return matches
}

// A database that already has organization_asset_libraries without the unique
// index must gain it through ensureOrganizationAssetLibraryIndexes, and
// repeating the call must stay idempotent.
func TestOrganizationAssetLibraryEnsureUniqueIndex(t *testing.T) {
	recorder := &migrationSQLRecorder{}
	db := openAssetMigrationTestDB(t, "sqlite")
	db.Logger = recorder
	require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}))
	require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

	require.NoError(t, db.Migrator().DropIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))
	require.False(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

	require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
	require.NoError(t, ensureOrganizationAssetLibraryIndexes(db), "repeating the explicit index creation must be idempotent")
	require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

	// An index created by the helper must not trigger a SQLite table rebuild on
	// the next startup either.
	recorder.reset()
	require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}))
	assert.Empty(t, organizationAssetLibraryDDL(recorder.snapshot()),
		"AutoMigrate after the explicit index must not create, alter or drop organization_asset_libraries")

	now := int64(1767000000)
	require.NoError(t, db.Create(&OrganizationAssetLibrary{
		OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "AK-test", SecretKey: "SK-test", CreatedAt: now, UpdatedAt: now,
	}).Error)
	err := db.Create(&OrganizationAssetLibrary{
		OrganizationId: 12, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
	}).Error
	require.Error(t, err)
	assert.True(t, IsDuplicateKeyError(db, err), "explicit unique index must reject duplicate library ids: %v", err)
}

func TestOrganizationAssetLibraryMigration(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			testOrganizationAssetLibraryMigration(t, dialect)
		})
	}
}

func testOrganizationAssetLibraryMigration(t *testing.T, dialect string) {
	t.Helper()

	t.Run("fresh", func(t *testing.T) {
		recorder := &migrationSQLRecorder{}
		db := openAssetMigrationTestDB(t, dialect)
		db.Logger = recorder
		require.False(t, db.Migrator().HasTable(&OrganizationAssetLibrary{}))
		require.False(t, db.Migrator().HasTable(&OrganizationMember{}))

		recorder.reset()
		require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}, &OrganizationMember{}))
		require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
		assert.NotEmpty(t, organizationAssetLibraryDDL(recorder.snapshot()),
			"a fresh database must create the organization_asset_libraries table")
		require.True(t, db.Migrator().HasTable(&OrganizationAssetLibrary{}))
		require.True(t, db.Migrator().HasTable(&OrganizationMember{}))
		require.True(t, db.Migrator().HasColumn(&OrganizationMember{}, "asset_libraries"))
		require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

		now := int64(1767000000)
		library := &OrganizationAssetLibrary{
			OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
			AccessKey: "AK-test", SecretKey: "SK-test", CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, db.Create(library).Error)
		member := &OrganizationMember{
			OrganizationId: 11, UserId: 21,
			Role: OrganizationRoleMember, Status: OrganizationMemberStatusActive,
			AssetLibraries: `["wumi-ark"]`,
		}
		require.NoError(t, db.Create(member).Error)

		err := db.Create(&OrganizationAssetLibrary{
			OrganizationId: 12, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
			AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
		}).Error
		require.Error(t, err)
		assert.True(t, IsDuplicateKeyError(db, err), "library_id must be unique across the site: %v", err)

		err = db.Create(&OrganizationMember{
			OrganizationId: 11, UserId: 21,
			Role: OrganizationRoleMember, Status: OrganizationMemberStatusActive,
		}).Error
		require.Error(t, err)
		assert.True(t, IsDuplicateKeyError(db, err), "(organization_id, user_id) must stay unique: %v", err)

		recorder.reset()
		require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}, &OrganizationMember{}))
		require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
		assert.Empty(t, organizationAssetLibraryDDL(recorder.snapshot()),
			"a second startup must not create, alter or drop organization_asset_libraries")
		assert.Empty(t, memberAssetLibrariesColumnDDL(recorder.snapshot()),
			"a second startup must not repeat the member asset_libraries column DDL")
		require.True(t, db.Migrator().HasColumn(&OrganizationMember{}, "asset_libraries"))
		require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

		var storedLibrary OrganizationAssetLibrary
		require.NoError(t, db.Where("library_id = ?", "wumi-ark").First(&storedLibrary).Error)
		assert.Equal(t, 11, storedLibrary.OrganizationId)
		assert.Equal(t, "AK-test", storedLibrary.AccessKey)
		var storedMember OrganizationMember
		require.NoError(t, db.Where("organization_id = ? AND user_id = ?", 11, 21).First(&storedMember).Error)
		assert.Equal(t, `["wumi-ark"]`, storedMember.AssetLibraries)

		err = db.Create(&OrganizationAssetLibrary{
			OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
			AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
		}).Error
		require.Error(t, err)
		assert.True(t, IsDuplicateKeyError(db, err), "library_id uniqueness must survive a restart: %v", err)
	})

	t.Run("upgrade_from_previous_release", func(t *testing.T) {
		recorder := &migrationSQLRecorder{}
		db := openAssetMigrationTestDB(t, dialect)
		db.Logger = recorder

		// Build organization_members the way the release that predates
		// asset_libraries had it: the same columns minus asset_libraries.
		require.NoError(t, db.AutoMigrate(&OrganizationMember{}))
		require.NoError(t, db.Migrator().DropColumn(&OrganizationMember{}, "AssetLibraries"))
		require.False(t, db.Migrator().HasColumn(&OrganizationMember{}, "asset_libraries"))
		require.False(t, db.Migrator().HasTable(&OrganizationAssetLibrary{}))

		// A row of the previous release, inserted without asset_libraries.
		require.NoError(t, db.Exec(
			"INSERT INTO organization_members (organization_id, user_id, role, status) VALUES (?, ?, ?, ?)",
			11, 21, OrganizationRoleMember, OrganizationMemberStatusActive,
		).Error)
		var legacyId int
		require.NoError(t, db.Raw(
			"SELECT id FROM organization_members WHERE organization_id = ? AND user_id = ?",
			11, 21,
		).Scan(&legacyId).Error)
		require.NotZero(t, legacyId)

		recorder.reset()
		require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}, &OrganizationMember{}))
		require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
		assert.NotEmpty(t, organizationAssetLibraryDDL(recorder.snapshot()),
			"the upgrade must create the organization_asset_libraries table")
		assert.NotEmpty(t, memberAssetLibrariesColumnDDL(recorder.snapshot()),
			"the upgrade must add the member asset_libraries column")
		require.True(t, db.Migrator().HasTable(&OrganizationAssetLibrary{}))
		require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))
		require.True(t, db.Migrator().HasColumn(&OrganizationMember{}, "asset_libraries"))

		// The row that predates the column is preserved, and its NULL
		// asset_libraries reads as "no libraries assigned".
		var upgraded OrganizationMember
		require.NoError(t, db.Where("id = ?", legacyId).First(&upgraded).Error)
		assert.Equal(t, 11, upgraded.OrganizationId)
		assert.Equal(t, 21, upgraded.UserId)
		assert.Equal(t, OrganizationRoleMember, upgraded.Role)
		assert.Equal(t, OrganizationMemberStatusActive, upgraded.Status)
		assert.Empty(t, upgraded.AssetLibraries)
		assert.Nil(t, ParseMemberAssetLibraries(upgraded.AssetLibraries))

		// The upgraded table accepts the column through the model.
		raw := `["wumi-ark","other-lib"]`
		require.NoError(t, db.Model(&OrganizationMember{}).Where("id = ?", legacyId).
			Update("asset_libraries", raw).Error)
		var stored OrganizationMember
		require.NoError(t, db.Select("asset_libraries").Where("id = ?", legacyId).First(&stored).Error)
		assert.Equal(t, raw, stored.AssetLibraries)
		assert.Equal(t, []string{"wumi-ark", "other-lib"}, ParseMemberAssetLibraries(stored.AssetLibraries))

		now := int64(1767000000)
		require.NoError(t, db.Create(&OrganizationAssetLibrary{
			OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
			AccessKey: "AK-test", SecretKey: "SK-test", CreatedAt: now, UpdatedAt: now,
		}).Error)
		err := db.Create(&OrganizationAssetLibrary{
			OrganizationId: 12, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
			AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
		}).Error
		require.Error(t, err)
		assert.True(t, IsDuplicateKeyError(db, err), "library_id uniqueness must be enforced after the upgrade: %v", err)

		recorder.reset()
		require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}, &OrganizationMember{}))
		require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
		assert.Empty(t, organizationAssetLibraryDDL(recorder.snapshot()),
			"a restart after the upgrade must not create, alter or drop organization_asset_libraries")
		assert.Empty(t, memberAssetLibrariesColumnDDL(recorder.snapshot()),
			"a restart after the upgrade must not repeat the member asset_libraries column DDL")
		require.True(t, db.Migrator().HasColumn(&OrganizationMember{}, "asset_libraries"))
		require.True(t, db.Migrator().HasIndex(&OrganizationAssetLibrary{}, "uni_org_asset_library_id"))

		var preserved OrganizationMember
		require.NoError(t, db.Select("asset_libraries").Where("id = ?", legacyId).First(&preserved).Error)
		assert.Equal(t, raw, preserved.AssetLibraries)

		// The uniqueness guarantee of the previous release survives the migration.
		duplicate := db.Exec(
			"INSERT INTO organization_members (organization_id, user_id, role, status) VALUES (?, ?, ?, ?)",
			11, 21, OrganizationRoleMember, OrganizationMemberStatusActive,
		)
		require.Error(t, duplicate.Error)
	})
}
