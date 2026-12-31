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
	"context"
	"fmt"

	"gorm.io/gorm"
)

// CurrentUnixTimestamp returns the database server's current unix time so
// lease checks use a single clock across replicas.
func CurrentUnixTimestamp(ctx context.Context) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var now int64
	var query string
	switch DB.Dialector.Name() {
	case "sqlite":
		query = "SELECT CAST(strftime('%s','now') AS INTEGER)"
	case "mysql":
		query = "SELECT UNIX_TIMESTAMP()"
	case "postgres":
		query = "SELECT EXTRACT(EPOCH FROM NOW())::bigint"
	default:
		return 0, fmt.Errorf("unsupported database dialect for current timestamp: %s", DB.Dialector.Name())
	}
	if err := DB.WithContext(ctx).Raw(query).Scan(&now).Error; err != nil {
		return 0, err
	}
	return now, nil
}

type AssetGroup struct {
	ID              int64   `json:"id" gorm:"primary_key"`
	CreatedAt       int64   `json:"created_at" gorm:"index"`
	UpdatedAt       int64   `json:"updated_at"`
	UserId          int     `json:"user_id" gorm:"index"`
	Provider        string  `json:"provider" gorm:"type:varchar(32);index"`
	LibraryId       string  `json:"library_id" gorm:"type:varchar(64);index"`
	ProviderGroupId string  `json:"provider_group_id" gorm:"type:varchar(191);uniqueIndex:uni_asset_group_provider_id"`
	DefaultGroupKey *string `json:"-" gorm:"type:varchar(64);uniqueIndex:uni_asset_group_default_key"`
	Provisioning    bool    `json:"-"`
	Name            string  `json:"name" gorm:"type:varchar(191)"`
	GroupType       string  `json:"group_type" gorm:"type:varchar(32)"`
	ProjectName     string  `json:"project_name" gorm:"type:varchar(191)"`
	Endpoint        string  `json:"endpoint" gorm:"type:varchar(255)"`
	Region          string  `json:"region" gorm:"type:varchar(64)"`
	ChannelId       int     `json:"channel_id" gorm:"index"`
	DeletedAt       int64   `json:"deleted_at" gorm:"index"`
}

type Asset struct {
	ID              int64  `json:"id" gorm:"primary_key"`
	CreatedAt       int64  `json:"created_at" gorm:"index"`
	UpdatedAt       int64  `json:"updated_at"`
	UserId          int    `json:"user_id" gorm:"index"`
	CreatedTokenId  int    `json:"created_token_id" gorm:"index"`
	OwnerScope      string `json:"owner_scope" gorm:"type:varchar(16)"` // user（默认）/ token
	Provider        string `json:"provider" gorm:"type:varchar(32);index"`
	LibraryId       string `json:"library_id" gorm:"type:varchar(64);index"`
	ProviderAssetId string `json:"provider_asset_id" gorm:"type:varchar(191);uniqueIndex:uni_asset_provider_id"`
	GroupId         int64  `json:"group_id" gorm:"index"`
	AssetType       string `json:"asset_type" gorm:"type:varchar(16);index"`
	Name            string `json:"name" gorm:"type:varchar(191)"`
	SourceUrl       string `json:"source_url" gorm:"type:text"`
	Status          string `json:"status" gorm:"type:varchar(32);index"`
	FailCode        string `json:"fail_code" gorm:"type:varchar(64)"`
	FailMessage     string `json:"fail_message" gorm:"type:text"`
	AuthMaterial    string `json:"auth_material" gorm:"type:text"`
	LastSyncedAt    int64  `json:"last_synced_at" gorm:"index"`
	DeletedAt       int64  `json:"deleted_at" gorm:"index"`
}

type AssetListFilter struct {
	Provider          string
	Status            string
	AssetType         string
	GroupId           int64
	LibraryIds        []string
	ExcludeLibraryIds []string
	CursorId          int64
	Limit             int
}

func CreateAssetGroup(group *AssetGroup) error {
	return DB.Create(group).Error
}

func GetAssetGroupById(id int64) (*AssetGroup, error) {
	var group AssetGroup
	if err := DB.Where("id = ? AND deleted_at = 0", id).First(&group).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

func TouchAssetGroupProvisioning(ctx context.Context, id int64, placeholder string, updatedAt int64) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := DB.WithContext(ctx).Model(&AssetGroup{}).
		Where("id = ? AND provider_group_id = ? AND provisioning = ? AND deleted_at = 0", id, placeholder, true).
		Update("updated_at", updatedAt)
	return result.RowsAffected > 0, result.Error
}

func TakeoverAssetGroupProvisioning(ctx context.Context, id int64, oldPlaceholder string, expectedUpdatedAt int64, newPlaceholder string, updatedAt int64) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := DB.WithContext(ctx).Model(&AssetGroup{}).
		Where("id = ? AND provider_group_id = ? AND provisioning = ? AND updated_at = ? AND deleted_at = 0", id, oldPlaceholder, true, expectedUpdatedAt).
		Updates(map[string]any{
			"provider_group_id": newPlaceholder,
			"updated_at":        updatedAt,
		})
	return result.RowsAffected > 0, result.Error
}

func CompleteAssetGroupProvisioning(ctx context.Context, id int64, placeholder, providerGroupId string, updatedAt int64) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := DB.WithContext(ctx).Model(&AssetGroup{}).
		Where("id = ? AND provider_group_id = ? AND provisioning = ? AND deleted_at = 0", id, placeholder, true).
		Updates(map[string]any{
			"provider_group_id": providerGroupId,
			"provisioning":      false,
			"updated_at":        updatedAt,
		})
	return result.RowsAffected > 0, result.Error
}

func DeleteAssetGroupClaim(ctx context.Context, id int64, placeholder string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return DB.WithContext(ctx).Where("id = ? AND provider_group_id = ? AND provisioning = ?", id, placeholder, true).
		Delete(&AssetGroup{}).Error
}

func GetAssetGroupByProviderId(userId int, provider, providerGroupId string) (*AssetGroup, error) {
	var group AssetGroup
	if err := DB.Where(
		"user_id = ? AND provider = ? AND provider_group_id = ? AND deleted_at = 0",
		userId, provider, providerGroupId,
	).First(&group).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

func ListAssetGroupsByUser(userId int, provider string) ([]AssetGroup, error) {
	var groups []AssetGroup
	if err := DB.Where(
		"user_id = ? AND provider = ? AND deleted_at = 0",
		userId, provider,
	).Order("id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

func CreateAsset(asset *Asset) error {
	return DB.Create(asset).Error
}

func GetAssetByProviderId(providerAssetId string) (*Asset, error) {
	var asset Asset
	if err := DB.Where(
		"provider_asset_id = ? AND deleted_at = 0",
		providerAssetId,
	).First(&asset).Error; err != nil {
		return nil, err
	}
	return &asset, nil
}

// GetAssetRecordByProviderId returns the asset row regardless of soft-delete
// state so list pagination cursors stay usable after the cursor row is deleted.
func GetAssetRecordByProviderId(providerAssetId string) (*Asset, error) {
	var asset Asset
	if err := DB.Where("provider_asset_id = ?", providerAssetId).First(&asset).Error; err != nil {
		return nil, err
	}
	return &asset, nil
}

func ListAssetsByUser(userId int, filter AssetListFilter) ([]Asset, int64, error) {
	applyFilters := func(query *gorm.DB) *gorm.DB {
		query = query.Where("user_id = ? AND provider = ? AND deleted_at = 0", userId, filter.Provider)
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.AssetType != "" {
			query = query.Where("asset_type = ?", filter.AssetType)
		}
		if filter.GroupId > 0 {
			query = query.Where("group_id = ?", filter.GroupId)
		}
		if len(filter.LibraryIds) > 0 {
			includeLegacyDefault := false
			for _, libraryID := range filter.LibraryIds {
				if libraryID == "ark" {
					includeLegacyDefault = true
					break
				}
			}
			if includeLegacyDefault {
				query = query.Where("(library_id IN ? OR library_id = '' OR library_id IS NULL)", filter.LibraryIds)
			} else {
				query = query.Where("library_id IN ?", filter.LibraryIds)
			}
		}
		if len(filter.ExcludeLibraryIds) > 0 {
			query = query.Where("(library_id IS NULL OR library_id NOT IN ?)", filter.ExcludeLibraryIds)
		}
		return query
	}

	var total int64
	if err := applyFilters(DB.Model(&Asset{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query := applyFilters(DB.Model(&Asset{}))
	if filter.CursorId > 0 {
		query = query.Where("id < ?", filter.CursorId)
	}
	if filter.Limit > 0 {
		query = query.Limit(filter.Limit)
	}
	var items []Asset
	if err := query.Order("id DESC").Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func UpdateAssetState(id int64, expectedLastSyncedAt int64, status, failCode, failMessage string, lastSyncedAt, updatedAt int64) (bool, error) {
	result := DB.Model(&Asset{}).
		Where("id = ? AND deleted_at = 0 AND status NOT IN ? AND last_synced_at = ?", id, []string{"active", "failed"}, expectedLastSyncedAt).
		Updates(map[string]any{
			"status":         status,
			"fail_code":      failCode,
			"fail_message":   failMessage,
			"last_synced_at": lastSyncedAt,
			"updated_at":     updatedAt,
		})
	return result.RowsAffected > 0, result.Error
}

func MarkAssetDeleted(id int64, deletedAt int64) error {
	return DB.Model(&Asset{}).Where("id = ? AND deleted_at = 0", id).Updates(map[string]any{
		"deleted_at": deletedAt,
		"updated_at": deletedAt,
	}).Error
}
