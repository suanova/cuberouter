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
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testAssetPersistenceFlow(t *testing.T, db *gorm.DB) {
	t.Helper()
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	// Simulate upgrading an existing database that predates the asset tables.
	require.NoError(t, db.Exec("CREATE TABLE asset_upgrade_marker (marker VARCHAR(64))").Error)
	require.NoError(t, db.Exec("INSERT INTO asset_upgrade_marker (marker) VALUES (?)", "keep").Error)

	require.NoError(t, db.AutoMigrate(&AssetGroup{}, &Asset{}))
	require.NoError(t, db.AutoMigrate(&AssetGroup{}, &Asset{}), "AutoMigrate must be idempotent")
	assert.True(t, db.Migrator().HasIndex(&Asset{}, "uni_asset_provider_id"))
	assert.True(t, db.Migrator().HasIndex(&AssetGroup{}, "uni_asset_group_provider_id"))
	assert.True(t, db.Migrator().HasIndex(&AssetGroup{}, "uni_asset_group_default_key"))
	var markerCount int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM asset_upgrade_marker WHERE marker = ?", "keep").Scan(&markerCount).Error)
	assert.Equal(t, int64(1), markerCount, "pre-existing tables must survive the asset migration")

	require.NoError(t, db.AutoMigrate(&Channel{}))
	require.NoError(t, db.Create(&Channel{
		Id: 54, Type: constant.ChannelTypeVolcEngine, Key: "AK|SK",
		Status: common.ChannelStatusEnabled, Name: "asset-channel", Models: "m", Group: "default",
	}).Error)
	channel, err := GetChannelById(54, true)
	require.NoError(t, err)
	assert.Equal(t, "AK|SK", channel.Key)

	now := int64(1765689600)
	group1 := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		ProviderGroupId: "group-1", Name: "my_figures", GroupType: "AIGC",
		ProjectName: "default", ChannelId: 54,
	}
	require.NoError(t, CreateAssetGroup(group1))
	require.Greater(t, group1.ID, int64(0))
	require.Error(t, CreateAssetGroup(&AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 8, Provider: "ark",
		ProviderGroupId: "group-1", Name: "dup", GroupType: "AIGC", ProjectName: "default",
	}), "duplicate provider group id must be rejected")

	group2 := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 8, Provider: "ark",
		ProviderGroupId: "group-2", Name: "other", GroupType: "AIGC", ProjectName: "default",
	}
	require.NoError(t, CreateAssetGroup(group2))
	group3 := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		ProviderGroupId: "group-3", Name: "deleted", GroupType: "AIGC", ProjectName: "default",
		DeletedAt: now + 1,
	}
	require.NoError(t, CreateAssetGroup(group3))
	group4 := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark",
		ProviderGroupId: "group-4", Name: "extra", GroupType: "AIGC", ProjectName: "default",
	}
	require.NoError(t, CreateAssetGroup(group4))
	defaultKey := "default-key-1"
	require.NoError(t, CreateAssetGroup(&AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 9, Provider: "ark",
		ProviderGroupId: "group-default-1", Name: "user-9", GroupType: "AIGC",
		ProjectName: "default", DefaultGroupKey: &defaultKey,
	}))
	require.Error(t, CreateAssetGroup(&AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 10, Provider: "ark",
		ProviderGroupId: "group-default-2", Name: "user-10", GroupType: "AIGC",
		ProjectName: "default", DefaultGroupKey: &defaultKey,
	}), "duplicate default group key must be rejected")

	claimKey := "default-key-claim"
	claim := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 9, Provider: "ark",
		ProviderGroupId: "pending-claim", DefaultGroupKey: &claimKey, Provisioning: true,
		Name: "user-9", GroupType: "AIGC", ProjectName: "default",
		Endpoint: "https://ark.example", Region: "cn-beijing",
	}
	require.NoError(t, CreateAssetGroup(claim))
	dbNow, clockErr := CurrentUnixTimestamp(context.Background())
	require.NoError(t, clockErr)
	assert.Greater(t, dbNow, int64(0))
	touched, err := TouchAssetGroupProvisioning(context.Background(), claim.ID, "pending-claim", now+10)
	require.NoError(t, err)
	assert.True(t, touched)
	staleTimestampTakeover, err := TakeoverAssetGroupProvisioning(context.Background(), claim.ID, "pending-claim", now, "pending-claim-2", now+11)
	require.NoError(t, err)
	assert.False(t, staleTimestampTakeover, "takeover must compare the observed heartbeat timestamp")
	taken, err := TakeoverAssetGroupProvisioning(context.Background(), claim.ID, "pending-claim", now+10, "pending-claim-2", now+11)
	require.NoError(t, err)
	assert.True(t, taken)
	staleTakeover, err := TakeoverAssetGroupProvisioning(context.Background(), claim.ID, "pending-claim", now+10, "pending-claim-3", now+12)
	require.NoError(t, err)
	assert.False(t, staleTakeover)
	completed, err := CompleteAssetGroupProvisioning(context.Background(), claim.ID, "pending-claim-2", "group-claimed", now+13)
	require.NoError(t, err)
	assert.True(t, completed)
	storedClaim, err := GetAssetGroupById(claim.ID)
	require.NoError(t, err)
	assert.Equal(t, "group-claimed", storedClaim.ProviderGroupId)
	assert.False(t, storedClaim.Provisioning)
	assert.Equal(t, int64(now+13), storedClaim.UpdatedAt)

	claimKey2 := "default-key-claim-delete"
	deletableClaim := &AssetGroup{
		CreatedAt: now, UpdatedAt: now, UserId: 10, Provider: "ark",
		ProviderGroupId: "pending-delete", DefaultGroupKey: &claimKey2, Provisioning: true,
		Name: "user-10", GroupType: "AIGC", ProjectName: "default",
	}
	require.NoError(t, CreateAssetGroup(deletableClaim))
	require.NoError(t, DeleteAssetGroupClaim(context.Background(), deletableClaim.ID, "pending-delete"))
	_, err = GetAssetGroupById(deletableClaim.ID)
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))

	fetched, err := GetAssetGroupByProviderId(7, "ark", "group-1")
	require.NoError(t, err)
	assert.Equal(t, group1.ID, fetched.ID)
	_, err = GetAssetGroupByProviderId(8, "ark", "group-1")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	_, err = GetAssetGroupByProviderId(7, "ark", "group-3")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	byID, err := GetAssetGroupById(group1.ID)
	require.NoError(t, err)
	assert.Equal(t, "group-1", byID.ProviderGroupId)

	groups, err := ListAssetGroupsByUser(7, "ark")
	require.NoError(t, err)
	require.Len(t, groups, 2)
	assert.Equal(t, "group-1", groups[0].ProviderGroupId)
	assert.Equal(t, "group-4", groups[1].ProviderGroupId)

	assets := []*Asset{
		{CreatedAt: now + 1, UpdatedAt: now + 1, UserId: 7, Provider: "ark", ProviderAssetId: "asset-1", GroupId: group1.ID, AssetType: "image", Status: "active"},
		{CreatedAt: now + 2, UpdatedAt: now + 2, UserId: 7, Provider: "ark", ProviderAssetId: "asset-2", GroupId: group1.ID, AssetType: "video", Status: "active"},
		{CreatedAt: now + 3, UpdatedAt: now + 3, UserId: 7, Provider: "ark", ProviderAssetId: "asset-3", GroupId: group1.ID, AssetType: "image", Status: "uploading"},
		{CreatedAt: now + 4, UpdatedAt: now + 4, UserId: 7, Provider: "ark", ProviderAssetId: "asset-4", GroupId: group1.ID, AssetType: "image", Status: "active"},
		{CreatedAt: now + 5, UpdatedAt: now + 5, UserId: 7, Provider: "ark", ProviderAssetId: "asset-5", GroupId: group4.ID, AssetType: "audio", Status: "active"},
	}
	for _, asset := range assets {
		require.NoError(t, CreateAsset(asset))
	}
	require.NoError(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 8, Provider: "ark", ProviderAssetId: "asset-6", GroupId: group2.ID, AssetType: "image", Status: "active",
	}))
	require.NoError(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 7, Provider: "ark", ProviderAssetId: "asset-7", GroupId: group1.ID, AssetType: "image", Status: "active", DeletedAt: now + 1,
	}))
	require.Error(t, CreateAsset(&Asset{
		CreatedAt: now, UpdatedAt: now, UserId: 8, Provider: "ark", ProviderAssetId: "asset-1", GroupId: group2.ID, AssetType: "image", Status: "active",
	}), "duplicate provider asset id must be rejected")

	got, err := GetAssetByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, int64(now+1), got.CreatedAt)
	_, err = GetAssetByProviderId("asset-7")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound), "soft-deleted asset must be hidden")

	applied, err := UpdateAssetState(assets[2].ID, 0, "failed", "FaceMismatch", "face mismatch", now+100, now+90)
	require.NoError(t, err)
	assert.True(t, applied)
	applied, err = UpdateAssetState(assets[0].ID, 0, "uploading", "", "", now+100, now+100)
	require.NoError(t, err)
	assert.False(t, applied, "terminal asset state must not be overwritten")
	syncAsset := &Asset{
		CreatedAt: now + 6, UpdatedAt: now + 6, UserId: 8, Provider: "ark",
		ProviderAssetId: "asset-8", GroupId: group2.ID, AssetType: "image", Status: "uploading",
	}
	require.NoError(t, CreateAsset(syncAsset))
	applied, err = UpdateAssetState(syncAsset.ID, 0, "uploading", "", "", now+100, now+100)
	require.NoError(t, err)
	assert.True(t, applied)
	applied, err = UpdateAssetState(syncAsset.ID, 0, "active", "", "", now+101, now+101)
	require.NoError(t, err)
	assert.False(t, applied, "stale refresh must not overwrite a newer sync")
	staleSynced, err := GetAssetByProviderId("asset-8")
	require.NoError(t, err)
	assert.Equal(t, "uploading", staleSynced.Status)
	assert.Equal(t, int64(now+100), staleSynced.LastSyncedAt)
	updated, err := GetAssetByProviderId("asset-3")
	require.NoError(t, err)
	assert.Equal(t, "failed", updated.Status)
	assert.Equal(t, "FaceMismatch", updated.FailCode)
	assert.Equal(t, "face mismatch", updated.FailMessage)
	assert.Equal(t, int64(now+100), updated.LastSyncedAt)
	assert.Equal(t, int64(now+90), updated.UpdatedAt)
	assert.Equal(t, "asset-3", updated.ProviderAssetId)

	page, total, err := ListAssetsByUser(7, AssetListFilter{Provider: "ark", Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(5), total)
	require.Len(t, page, 2)
	assert.Equal(t, "asset-5", page[0].ProviderAssetId)
	assert.Equal(t, "asset-4", page[1].ProviderAssetId)

	page, total, err = ListAssetsByUser(7, AssetListFilter{Provider: "ark", CursorId: page[1].ID, Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(5), total)
	require.Len(t, page, 2)
	assert.Equal(t, "asset-3", page[0].ProviderAssetId)
	assert.Equal(t, "asset-2", page[1].ProviderAssetId)

	page, total, err = ListAssetsByUser(7, AssetListFilter{Provider: "ark", Status: "active", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
	require.Len(t, page, 4)
	for _, item := range page {
		assert.Equal(t, "active", item.Status)
		assert.Equal(t, 7, item.UserId)
	}

	page, total, err = ListAssetsByUser(7, AssetListFilter{Provider: "ark", AssetType: "image", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, page, 3)

	page, total, err = ListAssetsByUser(7, AssetListFilter{Provider: "ark", GroupId: group1.ID, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
	require.Len(t, page, 4)

	require.NoError(t, MarkAssetDeleted(assets[0].ID, now+200))
	_, err = GetAssetByProviderId("asset-1")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	tombstone, err := GetAssetRecordByProviderId("asset-1")
	require.NoError(t, err)
	assert.Equal(t, int64(now+200), tombstone.DeletedAt)
	var deleted Asset
	require.NoError(t, db.First(&deleted, assets[0].ID).Error)
	assert.Equal(t, int64(now+200), deleted.DeletedAt)
	assert.Equal(t, int64(now+200), deleted.UpdatedAt)

	_, total, err = ListAssetsByUser(7, AssetListFilter{Provider: "ark", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
}

func TestAssetPersistenceSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/asset-persistence.db"), &gorm.Config{})
	require.NoError(t, err)
	testAssetPersistenceFlow(t, db)
}

func TestAssetPersistenceConfiguredDatabases(t *testing.T) {
	tests := []struct {
		name string
		env  string
		open func(*testing.T, string) *gorm.DB
	}{
		{name: "mysql", env: "TEST_MYSQL_DSN", open: mysqlScratchDatabase},
		{name: "postgres", env: "TEST_POSTGRES_DSN", open: postgresScratchSchema},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(test.env))
			if dsn == "" {
				t.Skip(test.env + " is not configured")
			}
			testAssetPersistenceFlow(t, test.open(t, dsn))
		})
	}
}
