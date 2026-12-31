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
	"regexp"
	"strings"

	"gorm.io/gorm"
)

const (
	// OrganizationAssetLibraryProviderArk is the only provider supported by
	// organization-managed asset libraries.
	OrganizationAssetLibraryProviderArk = "ark"
	// OrganizationAssetLibraryIDMaxLength bounds one organization asset library id.
	OrganizationAssetLibraryIDMaxLength = 64
	// MaxMemberAssetLibrariesEntries bounds the number of libraries assigned to one member.
	MaxMemberAssetLibrariesEntries = 200
)

var organizationAssetLibraryIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// OrganizationAssetLibrary is an asset library configured by an organization
// with its own Ark credentials. A library id is unique across the whole site,
// including soft-deleted rows, so a deleted id is never reused.
//
// The unique index on library_id is declared with an expression spelling: GORM's
// MySQL migrator drops single-column unique indexes that are not declared on the
// model, while glebarez/sqlite treats any visible single-column unique index as
// a column UNIQUE constraint and rebuilds the table on every AutoMigrate. The
// expression below is valid SQL on SQLite, MySQL and PostgreSQL, but its leading
// space keeps it invisible to the SQLite schema parser. The explicit
// ensureOrganizationAssetLibraryIndexes call still creates the index for
// databases that already have the table without it.
type OrganizationAssetLibrary struct {
	Id             int    `json:"id" gorm:"primary_key"`
	OrganizationId int    `json:"organization_id" gorm:"index;not null"`
	LibraryId      string `json:"library_id" gorm:"type:varchar(64);not null;index:uni_org_asset_library_id,unique,expression: library_id"`
	Provider       string `json:"provider" gorm:"type:varchar(32);not null"`
	AccessKey      string `json:"-" gorm:"type:varchar(255);not null"`
	SecretKey      string `json:"-" gorm:"type:varchar(255);not null"`
	ProjectName    string `json:"project_name" gorm:"type:varchar(191)"`
	Endpoint       string `json:"endpoint" gorm:"type:varchar(255)"`
	Region         string `json:"region" gorm:"type:varchar(64)"`
	Qps            int    `json:"qps" gorm:"not null;default:0"`
	CreatedBy      int    `json:"created_by"`
	UpdatedBy      int    `json:"updated_by"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	DeletedAt      int64  `json:"deleted_at" gorm:"index"`
}

// ensureOrganizationAssetLibraryIndexes idempotently creates the site-wide
// unique index on organization_asset_libraries.library_id.
func ensureOrganizationAssetLibraryIndexes(db *gorm.DB) error {
	return ensureModelUniqueIndex(db, "organization_asset_libraries", "library_id", "uni_org_asset_library_id")
}

// ValidateOrganizationAssetLibraryID validates a library id after trimming it.
// Ids are lowercase slugs of at most 64 characters and the reserved provider
// name "ark" cannot be used.
func ValidateOrganizationAssetLibraryID(id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return fmt.Errorf("asset library id must not be empty")
	}
	if len(trimmed) > OrganizationAssetLibraryIDMaxLength {
		return fmt.Errorf("asset library id too long: %d bytes (max %d)", len(trimmed), OrganizationAssetLibraryIDMaxLength)
	}
	if trimmed == OrganizationAssetLibraryProviderArk {
		return fmt.Errorf("asset library id %q is reserved", trimmed)
	}
	if !organizationAssetLibraryIDPattern.MatchString(trimmed) {
		return fmt.Errorf("invalid asset library id %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", trimmed)
	}
	return nil
}

// ListOrganizationAssetLibraries returns the live libraries of one organization.
func ListOrganizationAssetLibraries(organizationId int) ([]OrganizationAssetLibrary, error) {
	var libraries []OrganizationAssetLibrary
	if err := DB.Where("organization_id = ? AND deleted_at = 0", organizationId).
		Order("id ASC").Find(&libraries).Error; err != nil {
		return nil, err
	}
	return libraries, nil
}

// GetOrganizationAssetLibrary returns one live library of one organization.
func GetOrganizationAssetLibrary(organizationId int, libraryId string) (*OrganizationAssetLibrary, error) {
	var library OrganizationAssetLibrary
	if err := DB.Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).
		First(&library).Error; err != nil {
		return nil, err
	}
	return &library, nil
}

// ExistsOrganizationAssetLibraryID reports whether a library id is taken in any
// state, including soft-deleted rows, so ids cannot be reused after deletion.
func ExistsOrganizationAssetLibraryID(libraryId string) (bool, error) {
	var count int64
	if err := DB.Model(&OrganizationAssetLibrary{}).Where("library_id = ?", libraryId).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ListOrganizationAssetLibraryIDsAnyState returns every library id, including
// soft-deleted rows, so callers can exclude or reject those ids.
func ListOrganizationAssetLibraryIDsAnyState() ([]string, error) {
	return ListOrganizationAssetLibraryIDsAnyStateWithTx(DB)
}

// ListOrganizationAssetLibraryIDsAnyStateWithTx is the transaction-scoped
// variant used by write paths that coordinate with platform configuration.
func ListOrganizationAssetLibraryIDsAnyStateWithTx(tx *gorm.DB) ([]string, error) {
	if tx == nil {
		tx = DB
	}
	var ids []string
	if err := tx.Model(&OrganizationAssetLibrary{}).Order("id ASC").Pluck("library_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func CreateOrganizationAssetLibrary(library *OrganizationAssetLibrary) error {
	return DB.Create(library).Error
}

// UpdateOrganizationAssetLibrary updates a live library of one organization and
// stamps updated_at with updatedAt.
func UpdateOrganizationAssetLibrary(organizationId int, libraryId string, updates map[string]any, updatedAt int64) (bool, error) {
	payload := make(map[string]any, len(updates)+1)
	for key, value := range updates {
		payload[key] = value
	}
	payload["updated_at"] = updatedAt
	result := DB.Model(&OrganizationAssetLibrary{}).
		Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).
		Updates(payload)
	return result.RowsAffected > 0, result.Error
}

// SoftDeleteOrganizationAssetLibrary soft-deletes a live library and stamps
// updated_at with now.
func SoftDeleteOrganizationAssetLibrary(organizationId int, libraryId string, now int64) (bool, error) {
	result := DB.Model(&OrganizationAssetLibrary{}).
		Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).
		Updates(map[string]any{
			"deleted_at": now,
			"updated_at": now,
		})
	return result.RowsAffected > 0, result.Error
}

// CountLiveAssetsByLibrary counts assets in the library that are not soft-deleted.
func CountLiveAssetsByLibrary(libraryId string) (int64, error) {
	var count int64
	if err := DB.Model(&Asset{}).Where("library_id = ? AND deleted_at = 0", libraryId).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}
