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
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openOrganizationAssetLibraryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "organization-asset-library.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	require.NoError(t, db.AutoMigrate(&OrganizationAssetLibrary{}, &Asset{}))
	require.NoError(t, ensureOrganizationAssetLibraryIndexes(db))
	return db
}

func TestOrganizationAssetLibraryModel(t *testing.T) {
	db := openOrganizationAssetLibraryTestDB(t)
	now := int64(1767000000)

	library := &OrganizationAssetLibrary{
		OrganizationId: 11,
		LibraryId:      "wumi-ark",
		Provider:       OrganizationAssetLibraryProviderArk,
		AccessKey:      "AK-test",
		SecretKey:      "SK-test",
		ProjectName:    "default",
		Endpoint:       "https://ark.cn-beijing.volcengineapi.com",
		Region:         "cn-beijing",
		Qps:            8,
		CreatedBy:      1001,
		UpdatedBy:      1001,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, CreateOrganizationAssetLibrary(library))
	assert.NotZero(t, library.Id)

	libraries, err := ListOrganizationAssetLibraries(11)
	require.NoError(t, err)
	require.Len(t, libraries, 1)
	assert.Equal(t, "wumi-ark", libraries[0].LibraryId)
	assert.Equal(t, 8, libraries[0].Qps)

	otherOrgLibraries, err := ListOrganizationAssetLibraries(12)
	require.NoError(t, err)
	assert.Empty(t, otherOrgLibraries)

	duplicate := &OrganizationAssetLibrary{
		OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
	}
	err = CreateOrganizationAssetLibrary(duplicate)
	require.Error(t, err)
	assert.True(t, IsDuplicateKeyError(db, err), "duplicate library_id must be a duplicate key error: %v", err)

	crossOrgDuplicate := &OrganizationAssetLibrary{
		OrganizationId: 12, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
	}
	err = CreateOrganizationAssetLibrary(crossOrgDuplicate)
	require.Error(t, err)
	assert.True(t, IsDuplicateKeyError(db, err), "library_id must be unique across organizations: %v", err)

	exists, err := ExistsOrganizationAssetLibraryID("wumi-ark")
	require.NoError(t, err)
	assert.True(t, exists)
	exists, err = ExistsOrganizationAssetLibraryID("missing")
	require.NoError(t, err)
	assert.False(t, exists)

	fetched, err := GetOrganizationAssetLibrary(11, "wumi-ark")
	require.NoError(t, err)
	assert.Equal(t, library.Id, fetched.Id)
	assert.Equal(t, "AK-test", fetched.AccessKey)
	assert.Equal(t, "SK-test", fetched.SecretKey)

	_, err = GetOrganizationAssetLibrary(12, "wumi-ark")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	updated, err := UpdateOrganizationAssetLibrary(11, "wumi-ark", map[string]any{
		"project_name": "proj-2",
		"qps":          16,
		"updated_by":   1002,
	}, now+10)
	require.NoError(t, err)
	assert.True(t, updated)
	fetched, err = GetOrganizationAssetLibrary(11, "wumi-ark")
	require.NoError(t, err)
	assert.Equal(t, "proj-2", fetched.ProjectName)
	assert.Equal(t, 16, fetched.Qps)
	assert.Equal(t, 1002, fetched.UpdatedBy)
	assert.Equal(t, now+10, fetched.UpdatedAt)

	updated, err = UpdateOrganizationAssetLibrary(12, "wumi-ark", map[string]any{"qps": 1}, now+20)
	require.NoError(t, err)
	assert.False(t, updated)

	require.NoError(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		LibraryId: "wumi-ark", ProviderAssetId: "asset-live",
		AssetType: "image", Status: "active",
	}))
	require.NoError(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		LibraryId: "wumi-ark", ProviderAssetId: "asset-deleted",
		AssetType: "image", Status: "active", DeletedAt: now + 1,
	}))
	require.NoError(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		LibraryId: "other-org-lib", ProviderAssetId: "asset-other",
		AssetType: "image", Status: "active",
	}))

	count, err := CountLiveAssetsByLibrary("wumi-ark")
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
	count, err = CountLiveAssetsByLibrary("other-org-lib")
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
	count, err = CountLiveAssetsByLibrary("missing")
	require.NoError(t, err)
	assert.Zero(t, count)

	require.NoError(t, CreateOrganizationAssetLibrary(&OrganizationAssetLibrary{
		OrganizationId: 12, LibraryId: "other-org-lib", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
	}))

	deletedOK, err := SoftDeleteOrganizationAssetLibrary(11, "wumi-ark", now+30)
	require.NoError(t, err)
	assert.True(t, deletedOK)
	deletedAgain, err := SoftDeleteOrganizationAssetLibrary(11, "wumi-ark", now+31)
	require.NoError(t, err)
	assert.False(t, deletedAgain)
	deletedOtherOrg, err := SoftDeleteOrganizationAssetLibrary(12, "wumi-ark", now+32)
	require.NoError(t, err)
	assert.False(t, deletedOtherOrg)

	var stored OrganizationAssetLibrary
	require.NoError(t, db.Where("library_id = ?", "wumi-ark").First(&stored).Error)
	assert.Equal(t, now+30, stored.DeletedAt)
	assert.Equal(t, now+30, stored.UpdatedAt)

	_, err = GetOrganizationAssetLibrary(11, "wumi-ark")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	exists, err = ExistsOrganizationAssetLibraryID("wumi-ark")
	require.NoError(t, err)
	assert.True(t, exists, "soft-deleted library ids must still be reported as existing")

	libraries, err = ListOrganizationAssetLibraries(11)
	require.NoError(t, err)
	assert.Empty(t, libraries)
	libraries, err = ListOrganizationAssetLibraries(12)
	require.NoError(t, err)
	require.Len(t, libraries, 1)
	assert.Equal(t, "other-org-lib", libraries[0].LibraryId)

	ids, err := ListOrganizationAssetLibraryIDsAnyState()
	require.NoError(t, err)
	assert.Equal(t, []string{"wumi-ark", "other-org-lib"}, ids)

	updated, err = UpdateOrganizationAssetLibrary(11, "wumi-ark", map[string]any{"qps": 2}, now+40)
	require.NoError(t, err)
	assert.False(t, updated)

	err = CreateOrganizationAssetLibrary(&OrganizationAssetLibrary{
		OrganizationId: 11, LibraryId: "wumi-ark", Provider: OrganizationAssetLibraryProviderArk,
		AccessKey: "a", SecretKey: "s", CreatedAt: now, UpdatedAt: now,
	})
	require.Error(t, err)
	assert.True(t, IsDuplicateKeyError(db, err), "soft-deleted library ids must not be reusable: %v", err)
}

func TestValidateOrganizationAssetLibraryID(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{name: "hyphenated id", id: "wumi-ark"},
		{name: "single character", id: "a"},
		{name: "trimmed id", id: "  wumi-ark  "},
		{name: "digits underscores and hyphens", id: "a1_b-2"},
		{name: "maximum length", id: strings.Repeat("a", OrganizationAssetLibraryIDMaxLength)},
		{name: "empty", id: "", wantErr: true},
		{name: "blank", id: "   ", wantErr: true},
		{name: "reserved ark", id: "ark", wantErr: true},
		{name: "reserved ark with padding", id: " ark ", wantErr: true},
		{name: "uppercase", id: "WUMI", wantErr: true},
		{name: "leading hyphen", id: "-a", wantErr: true},
		{name: "leading underscore", id: "_a", wantErr: true},
		{name: "inner space", id: "a b", wantErr: true},
		{name: "dot", id: "wumi.ark", wantErr: true},
		{name: "too long", id: strings.Repeat("a", OrganizationAssetLibraryIDMaxLength+1), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateOrganizationAssetLibraryID(tt.id)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func memberAssetLibraryEntries(count int) []string {
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		ids = append(ids, fmt.Sprintf("library-%03d", i))
	}
	return ids
}

func TestMemberAssetLibrariesParseMarshal(t *testing.T) {
	overlong := strings.Repeat("a", OrganizationAssetLibraryIDMaxLength+1)

	t.Run("parse", func(t *testing.T) {
		tests := []struct {
			name string
			raw  string
			want []string
		}{
			{name: "empty string", raw: "", want: nil},
			{name: "blank string", raw: "   ", want: nil},
			{name: "json null", raw: "null", want: nil},
			{name: "empty array", raw: "[]", want: nil},
			{name: "invalid json", raw: "[bad", want: nil},
			{name: "wrong json type", raw: `{"a":1}`, want: nil},
			{name: "array of numbers", raw: `[1,2]`, want: nil},
			{name: "trims drops blanks and dedupes keeping order", raw: `[" b ","a","a",""]`, want: []string{"b", "a"}},
			{name: "keeps stored order", raw: `["z","m","a"]`, want: []string{"z", "m", "a"}},
			{name: "skips overlong id", raw: `["wumi-ark","` + overlong + `","other-lib"]`, want: []string{"wumi-ark", "other-lib"}},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := ParseMemberAssetLibraries(tt.raw)
				if tt.want == nil {
					require.Nil(t, got)
					return
				}
				assert.Equal(t, tt.want, got)
			})
		}

		t.Run("truncates entries beyond the cap", func(t *testing.T) {
			entries := memberAssetLibraryEntries(MaxMemberAssetLibrariesEntries + 5)
			raw, err := common.Marshal(entries)
			require.NoError(t, err)

			got := ParseMemberAssetLibraries(string(raw))
			require.Len(t, got, MaxMemberAssetLibrariesEntries)
			assert.Equal(t, entries[0], got[0])
			assert.Equal(t, entries[MaxMemberAssetLibrariesEntries-1], got[len(got)-1])
		})
	})

	t.Run("marshal", func(t *testing.T) {
		tests := []struct {
			name string
			ids  []string
			want string
		}{
			{name: "nil list", ids: nil, want: ""},
			{name: "empty list", ids: []string{}, want: ""},
			{name: "blank entries only", ids: []string{"", "  "}, want: ""},
			{name: "single id", ids: []string{"wumi-ark"}, want: `["wumi-ark"]`},
			{name: "trims entries", ids: []string{" wumi-ark "}, want: `["wumi-ark"]`},
			{name: "dedupes and sorts", ids: []string{"b", "a", "b", " a "}, want: `["a","b"]`},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				assert.Equal(t, tt.want, MarshalMemberAssetLibraries(tt.ids))
			})
		}
	})

	t.Run("validate", func(t *testing.T) {
		tests := []struct {
			name            string
			ids             []string
			wantErrContains string
		}{
			{name: "nil list is valid", ids: nil},
			{name: "empty list is valid", ids: []string{}},
			{name: "small list is valid", ids: []string{"wumi-ark", "other-lib"}},
			{name: "padded id is valid", ids: []string{" wumi-ark "}},
			{name: "duplicate ids are valid", ids: []string{"wumi-ark", "wumi-ark"}},
			{name: "accepts id at the length limit", ids: []string{strings.Repeat("a", OrganizationAssetLibraryIDMaxLength)}},
			{name: "accepts the entry count limit", ids: memberAssetLibraryEntries(MaxMemberAssetLibrariesEntries)},
			{name: "rejects empty entry", ids: []string{""}, wantErrContains: "must not be empty"},
			{name: "rejects blank entry", ids: []string{"wumi-ark", "   "}, wantErrContains: "must not be empty"},
			{name: "rejects overlong entry and names it", ids: []string{overlong}, wantErrContains: "too long"},
			{name: "rejects too many entries", ids: memberAssetLibraryEntries(MaxMemberAssetLibrariesEntries + 1), wantErrContains: "too many"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				err := ValidateMemberAssetLibraries(tt.ids)
				if tt.wantErrContains == "" {
					require.NoError(t, err)
					return
				}
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrContains)
			})
		}
	})
}

func TestAssetFilterExcludesLibraryIDs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "asset-exclude-library.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&Asset{}))

	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	now := int64(1767000000)
	create := func(providerAssetId, libraryId string) *Asset {
		asset := &Asset{
			CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
			LibraryId: libraryId, ProviderAssetId: providerAssetId,
			AssetType: "image", Status: "active",
		}
		require.NoError(t, CreateAsset(asset))
		return asset
	}
	create("asset-empty-library", "")
	legacyNull := create("asset-null-library", "")
	require.NoError(t, db.Exec("UPDATE assets SET library_id = NULL WHERE id = ?", legacyNull.ID).Error)
	create("asset-excluded", "org-lib-a")
	create("asset-kept", "org-lib-b")

	all, allTotal, err := ListAssetsByUser(7, AssetListFilter{Provider: "ark"})
	require.NoError(t, err)
	require.Equal(t, int64(4), allTotal)
	require.Len(t, all, 4)

	items, total, err := ListAssetsByUser(7, AssetListFilter{
		Provider:          "ark",
		ExcludeLibraryIds: []string{"org-lib-a"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, items, 3)
	got := make([]string, 0, len(items))
	for _, item := range items {
		got = append(got, item.ProviderAssetId)
	}
	assert.ElementsMatch(t, []string{"asset-empty-library", "asset-null-library", "asset-kept"}, got)

	items, total, err = ListAssetsByUser(7, AssetListFilter{
		Provider:          "ark",
		ExcludeLibraryIds: []string{"org-lib-a", "org-lib-b"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, items, 2)
	got = got[:0]
	for _, item := range items {
		got = append(got, item.ProviderAssetId)
	}
	assert.ElementsMatch(t, []string{"asset-empty-library", "asset-null-library"}, got)
}
