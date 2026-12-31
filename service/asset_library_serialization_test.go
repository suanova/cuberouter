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
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func prepareAssetLibrarySerializationTestDB(t *testing.T, db *gorm.DB, tag string) (model.User, model.Organization) {
	t.Helper()
	models := []any{
		&model.User{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.OrganizationDisableRecord{},
		&model.OrganizationAuditLog{},
		&model.OrganizationAssetLibrary{},
		&model.Option{},
	}
	for _, value := range models {
		require.NoError(t, db.Migrator().DropTable(value))
	}
	require.NoError(t, db.AutoMigrate(models...))

	now := time.Now().Unix()
	owner := model.User{
		Username: "ser-" + tag, Password: "x", DisplayName: "ser-" + tag,
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		AffCode: "ser-" + tag, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(&owner).Error)
	org := model.Organization{
		Name: "Ser " + tag, NameNormalized: "ser " + tag, Slug: "ser-" + tag,
		Group: "default", Status: model.OrganizationStatusActive,
		OwnerUserId: owner.Id, CreatedBy: owner.Id, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, db.Create(&org).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{
		OrganizationId: org.Id, UserId: owner.Id, Role: model.OrganizationRoleOwner,
		Status: model.OrganizationMemberStatusActive, CreatedAt: now, UpdatedAt: now,
	}).Error)
	return owner, org
}

func runAssetLibraryNamespaceSerializationOrders(t *testing.T, db *gorm.DB, owner model.User, org model.Organization) {
	t.Helper()

	// Order 1: platform save holds the option row lock and commits first;
	// organization creation waits and then rejects the duplicate id.
	t.Run("platform-first", func(t *testing.T) {
		const libraryID = "platform-first-lib"
		platformRaw := fmt.Sprintf(`{%q:{"channel_id":54}}`, libraryID)
		locked := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releasePlatform := func() {
			releaseOnce.Do(func() { close(release) })
		}
		var txWG sync.WaitGroup
		platformErr := make(chan error, 1)
		txWG.Add(1)
		go func() {
			defer txWG.Done()
			platformErr <- db.Transaction(func(tx *gorm.DB) error {
				if _, err := model.LockOptionValue(tx, setting.AssetProviderChannelsKey); err != nil {
					return err
				}
				if err := tx.Model(&model.Option{}).Where(&model.Option{Key: setting.AssetProviderChannelsKey}).Update("value", platformRaw).Error; err != nil {
					return err
				}
				close(locked)
				<-release
				return nil
			})
		}()
		t.Cleanup(func() {
			releasePlatform()
			txWG.Wait()
		})
		select {
		case <-locked:
		case err := <-platformErr:
			t.Fatalf("platform transaction failed before lock: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for platform lock")
		}
		createErr := make(chan error, 1)
		txWG.Add(1)
		go func() {
			defer txWG.Done()
			_, err := CreateOrganizationAssetLibrary(owner.Id, org.Id, OrganizationAccessModeManagement, OrganizationAssetLibraryInput{
				LibraryId: libraryID, AccessKey: "AKLTtestaccesskey1234", SecretKey: "secretkeyvalue5678",
			})
			createErr <- err
		}()
		select {
		case err := <-createErr:
			t.Fatalf("organization creation returned before platform commit: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
		releasePlatform()
		require.NoError(t, <-platformErr)
		err := <-createErr
		require.ErrorIs(t, err, ErrOrganizationAssetLibraryConflict)
		require.ErrorContains(t, err, "platform")
		var count int64
		require.NoError(t, db.Model(&model.OrganizationAssetLibrary{}).Where("library_id = ?", libraryID).Count(&count).Error)
		require.Zero(t, count)
		t.Logf("%s platform-first => %s", db.Dialector.Name(), err.Error())
	})

	// Order 2: organization creation holds the option row lock and commits
	// first; the platform save waits and then rejects the duplicate id.
	t.Run("organization-first", func(t *testing.T) {
		const libraryID = "organization-first-lib"
		platformRaw := fmt.Sprintf(`{%q:{"channel_id":54}}`, libraryID)
		locked := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseOrganization := func() {
			releaseOnce.Do(func() { close(release) })
		}
		var txWG sync.WaitGroup
		createErr := make(chan error, 1)
		txWG.Add(1)
		go func() {
			defer txWG.Done()
			createErr <- db.Transaction(func(tx *gorm.DB) error {
				if _, err := model.LockOptionValue(tx, setting.AssetProviderChannelsKey); err != nil {
					return err
				}
				now := time.Now().Unix()
				lib := &model.OrganizationAssetLibrary{
					OrganizationId: org.Id,
					LibraryId:      libraryID,
					Provider:       model.OrganizationAssetLibraryProviderArk,
					AccessKey:      "AKLTtestaccesskey1234",
					SecretKey:      "secretkeyvalue5678",
					ProjectName:    setting.DefaultAssetProjectName,
					Endpoint:       setting.DefaultAssetEndpoint,
					Region:         setting.DefaultAssetRegion,
					Qps:            setting.DefaultAssetQPS,
					CreatedBy:      owner.Id,
					UpdatedBy:      owner.Id,
					CreatedAt:      now,
					UpdatedAt:      now,
				}
				if err := tx.Create(lib).Error; err != nil {
					return err
				}
				close(locked)
				<-release
				return nil
			})
		}()
		t.Cleanup(func() {
			releaseOrganization()
			txWG.Wait()
		})
		select {
		case <-locked:
		case err := <-createErr:
			t.Fatalf("organization transaction failed before lock: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for organization lock")
		}
		saveErr := make(chan error, 1)
		txWG.Add(1)
		go func() {
			defer txWG.Done()
			saveErr <- SaveAssetProviderChannels(platformRaw)
		}()
		select {
		case err := <-saveErr:
			t.Fatalf("platform save returned before organization commit: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
		releaseOrganization()
		require.NoError(t, <-createErr)
		err := <-saveErr
		require.Error(t, err)
		require.ErrorContains(t, err, "organization asset library")
		var optionCount int64
		require.NoError(t, db.Model(&model.Option{}).
			Where(&model.Option{Key: setting.AssetProviderChannelsKey}).
			Where("value LIKE ?", "%organization-first-lib%").
			Count(&optionCount).Error)
		require.Zero(t, optionCount)
		t.Logf("%s organization-first => %s", db.Dialector.Name(), err.Error())
	})
}

func TestAssetLibraryNamespaceSerialization(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		serviceTestDBMu.Lock()
		t.Cleanup(serviceTestDBMu.Unlock)
		path := filepath.Join(t.TempDir(), "asset-library-serialization.db")
		dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate", path)
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(4)
		sqlDB.SetMaxIdleConns(4)

		previousDB, previousLogDB := model.DB, model.LOG_DB
		previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
		previousRedis, previousMemoryCache := common.RedisEnabled, common.MemoryCacheEnabled
		common.OptionMapRWMutex.Lock()
		previousOptions := common.OptionMap
		common.OptionMap = map[string]string{}
		common.OptionMapRWMutex.Unlock()
		model.DB, model.LOG_DB = db, db
		common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
		common.RedisEnabled = false
		common.MemoryCacheEnabled = false
		t.Cleanup(func() {
			model.DB, model.LOG_DB = previousDB, previousLogDB
			common.SetDatabaseTypes(previousMainType, previousLogType)
			common.RedisEnabled = previousRedis
			common.MemoryCacheEnabled = previousMemoryCache
			common.OptionMapRWMutex.Lock()
			common.OptionMap = previousOptions
			common.OptionMapRWMutex.Unlock()
			_ = sqlDB.Close()
		})

		owner, org := prepareAssetLibrarySerializationTestDB(t, db, "sqlite")
		runAssetLibraryNamespaceSerializationOrders(t, db, owner, org)
	})

	t.Run("external", func(t *testing.T) {
		if os.Getenv("TEST_MYSQL_DSN") == "" && os.Getenv("TEST_POSTGRES_DSN") == "" {
			t.Skip("set TEST_MYSQL_DSN or TEST_POSTGRES_DSN and ORGANIZATION_TEST_ALLOW_DESTRUCTIVE=1 to run the external concurrency test")
		}
		db, databaseType := setupOrganizationExternalConcurrencyDB(t)
		common.OptionMapRWMutex.Lock()
		previousOptions := common.OptionMap
		common.OptionMap = map[string]string{}
		common.OptionMapRWMutex.Unlock()
		t.Cleanup(func() {
			common.OptionMapRWMutex.Lock()
			common.OptionMap = previousOptions
			common.OptionMapRWMutex.Unlock()
		})
		owner, org := prepareAssetLibrarySerializationTestDB(t, db, databaseType)
		runAssetLibraryNamespaceSerializationOrders(t, db, owner, org)
	})
}
