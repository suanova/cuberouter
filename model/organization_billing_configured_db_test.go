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
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// legacyOrganizationBillingRecord 是 #306 之前 organization_billing_records 的列集合，
// 用来在真实 SQLite / MySQL / PostgreSQL 上验证升级迁移会补齐新列且保留旧数据。
type legacyOrganizationBillingRecord struct {
	Id                int    `json:"id"`
	OrganizationId    int    `json:"organization_id" gorm:"index;not null"`
	SessionId         int    `json:"session_id" gorm:"index;default:0"`
	RecordKey         string `json:"record_key" gorm:"type:varchar(191);uniqueIndex;not null"`
	RequestId         string `json:"request_id" gorm:"type:varchar(64);index;default:''"`
	TaskId            string `json:"task_id" gorm:"type:varchar(191);index;default:''"`
	RecordType        string `json:"record_type" gorm:"type:varchar(16);index;not null"`
	QuotaDelta        int    `json:"quota_delta" gorm:"not null;default:0"`
	UsedQuotaDelta    int    `json:"used_quota_delta" gorm:"not null;default:0"`
	UsageQuota        int    `json:"usage_quota" gorm:"not null;default:0"`
	QuotaBefore       int    `json:"quota_before" gorm:"not null;default:0"`
	QuotaAfter        int    `json:"quota_after" gorm:"not null;default:0"`
	UsedQuotaBefore   int    `json:"used_quota_before" gorm:"not null;default:0"`
	UsedQuotaAfter    int    `json:"used_quota_after" gorm:"not null;default:0"`
	TokenId           int    `json:"token_id" gorm:"index;default:0"`
	TokenName         string `json:"token_name" gorm:"type:varchar(255);default:''"`
	ResponsibleUserId int    `json:"responsible_user_id" gorm:"index;default:0"`
	CreatorUserId     int    `json:"creator_user_id" gorm:"index;default:0"`
	ModelName         string `json:"model_name" gorm:"type:varchar(255);index;default:''"`
	Group             string `json:"group" gorm:"column:group_name;type:varchar(64);index;default:''"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"not null;default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"not null;default:0"`
	TokenCount        int    `json:"token_count" gorm:"not null;default:0"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index"`
}

func (legacyOrganizationBillingRecord) TableName() string {
	return "organization_billing_records"
}

func openConfiguredBillingTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	if dialect == "sqlite" {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "billing.db")), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	return openOrganizationNameMigrationConfiguredDB(t, dialect)
}

func organizationBillingDeclaredIndexes(t *testing.T, db *gorm.DB, dst any) map[string]struct{} {
	t.Helper()
	stmt := &gorm.Statement{DB: db}
	require.NoError(t, stmt.Parse(dst))
	names := make(map[string]struct{})
	for name := range stmt.Schema.ParseIndexes() {
		names[name] = struct{}{}
	}
	require.NotEmpty(t, names)
	return names
}

func TestOrganizationBillingSnapshotMigrationConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)

			t.Run("fresh_schema_and_repeated_migrations", func(t *testing.T) {
				require.NoError(t, db.AutoMigrate(&OrganizationBillingRecord{}))
				require.NoError(t, db.AutoMigrate(&OrganizationBillingRecord{}))
				require.True(t, db.Migrator().HasColumn(&OrganizationBillingRecord{}, "price_anchor"))
				require.True(t, db.Migrator().HasColumn(&OrganizationBillingRecord{}, "rate_at"))

				fresh := OrganizationBillingRecord{
					OrganizationId: 1,
					RecordKey:      "fresh-" + dialect,
					RecordType:     OrganizationBillingRecordTypeSettle,
					PriceAnchor:    VendorPriceAnchorUSD,
					RateAt:         123,
					CreatedAt:      456,
				}
				require.NoError(t, db.Create(&fresh).Error)
				var stored OrganizationBillingRecord
				require.NoError(t, db.Where("record_key = ?", fresh.RecordKey).First(&stored).Error)
				require.Equal(t, VendorPriceAnchorUSD, stored.PriceAnchor)
				require.Equal(t, int64(123), stored.RateAt)

				duplicate := OrganizationBillingRecord{
					OrganizationId: 2,
					RecordKey:      fresh.RecordKey,
					RecordType:     OrganizationBillingRecordTypeSettle,
					CreatedAt:      457,
				}
				err := db.Create(&duplicate).Error
				require.Error(t, err)
				require.True(t, IsDuplicateKeyError(db, err), "fresh schema must enforce record_key uniqueness")
			})

			t.Run("representative_upgrade_and_repeated_migrations", func(t *testing.T) {
				require.NoError(t, db.Migrator().DropTable(&OrganizationBillingRecord{}))
				require.NoError(t, db.AutoMigrate(&legacyOrganizationBillingRecord{}))
				legacy := legacyOrganizationBillingRecord{
					OrganizationId: 7,
					RecordKey:      "legacy-" + dialect,
					RecordType:     OrganizationBillingRecordTypeSettle,
					UsageQuota:     100,
					ModelName:      "legacy-model",
					CreatedAt:      789,
				}
				require.NoError(t, db.Create(&legacy).Error)
				legacyIndexes := organizationBillingDeclaredIndexes(t, db, &legacyOrganizationBillingRecord{})
				for name := range legacyIndexes {
					require.True(t, db.Migrator().HasIndex(&legacyOrganizationBillingRecord{}, name), "legacy schema missing index %s", name)
				}

				require.NoError(t, db.AutoMigrate(&OrganizationBillingRecord{}))
				require.NoError(t, db.AutoMigrate(&OrganizationBillingRecord{}))

				for name := range legacyIndexes {
					require.True(t, db.Migrator().HasIndex(&OrganizationBillingRecord{}, name), "migration dropped index %s", name)
				}

				var stored OrganizationBillingRecord
				require.NoError(t, db.Where("record_key = ?", legacy.RecordKey).First(&stored).Error)
				require.Equal(t, 100, stored.UsageQuota)
				require.Equal(t, "legacy-model", stored.ModelName)
				require.Empty(t, stored.PriceAnchor)
				require.Zero(t, stored.RateAt)
				require.True(t, db.Migrator().HasColumn(&OrganizationBillingRecord{}, "price_anchor"))
				require.True(t, db.Migrator().HasColumn(&OrganizationBillingRecord{}, "rate_at"))

				duplicate := OrganizationBillingRecord{
					OrganizationId: 7,
					RecordKey:      legacy.RecordKey,
					RecordType:     OrganizationBillingRecordTypeSettle,
					CreatedAt:      790,
				}
				err := db.Create(&duplicate).Error
				require.Error(t, err)
				require.True(t, IsDuplicateKeyError(db, err), "upgraded schema must enforce record_key uniqueness")
			})
		})
	}
}

func TestOrganizationBillingBackfillConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)

			originalDB, originalLogDB := DB, LOG_DB
			originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			switch dialect {
			case "mysql":
				common.SetDatabaseTypes(common.DatabaseTypeMySQL, common.DatabaseTypeMySQL)
			case "postgres":
				common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
			default:
				common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
			}
			initCol()
			InvalidatePricingCache()
			t.Cleanup(func() {
				DB, LOG_DB = originalDB, originalLogDB
				common.SetDatabaseTypes(originalMainType, originalLogType)
				initCol()
				InvalidatePricingCache()
			})

			require.NoError(t, db.AutoMigrate(
				&OrganizationBillingSession{},
				&OrganizationBillingRecord{},
				&Vendor{},
				&Model{},
				&Channel{},
				&Ability{},
			))
			vendor := Vendor{Name: "backfill-usd-vendor-" + dialect, PriceAnchor: VendorPriceAnchorUSD, Status: 1}
			require.NoError(t, db.Create(&vendor).Error)
			channel := Channel{
				Type:   constant.ChannelTypeOpenAI,
				Key:    "backfill-channel-key-" + dialect,
				Status: common.ChannelStatusEnabled,
				Name:   "backfill-channel-" + dialect,
			}
			require.NoError(t, db.Create(&channel).Error)
			modelName := "backfill-usd-model-" + dialect
			require.NoError(t, db.Create(&Ability{Group: "default", Model: modelName, ChannelId: channel.Id, Enabled: true}).Error)
			require.NoError(t, db.Create(&Model{ModelName: modelName, VendorID: vendor.Id, Status: 1, NameRule: NameRuleExact}).Error)
			InvalidatePricingCache()
			anchor, err := GetModelPriceAnchorForSnapshot(modelName)
			require.NoError(t, err)
			require.Equal(t, VendorPriceAnchorUSD, anchor)

			// 停用模型/停用能力后，快照查询仍按元数据回退到 vendor 锚定；
			// 后面的消费日志回填也会走这条 fallback 路径。
			disabledModelName := "backfill-disabled-model-" + dialect
			require.NoError(t, db.Create(&Model{
				ModelName: disabledModelName, VendorID: vendor.Id, Status: 0, NameRule: NameRuleExact,
			}).Error)
			disabledPrefix := "backfill-disabled-prefix-" + dialect + "-"
			require.NoError(t, db.Create(&Model{
				ModelName: disabledPrefix, VendorID: vendor.Id, Status: 0, NameRule: NameRulePrefix,
			}).Error)
			require.NoError(t, db.Model(&Ability{}).Where("model = ?", modelName).Update("enabled", false).Error)
			InvalidatePricingCache()
			for _, fallbackModelName := range []string{modelName, disabledModelName, disabledPrefix + "model"} {
				anchor, err := GetModelPriceAnchorForSnapshot(fallbackModelName)
				require.NoError(t, err, fallbackModelName)
				require.Equal(t, VendorPriceAnchorUSD, anchor, fallbackModelName)
			}

			session := OrganizationBillingSession{
				OrganizationId: 1,
				IdempotencyKey: "backfill-session-" + dialect,
				ModelName:      "missing-at-settle",
				Status:         OrganizationBillingSessionStatusSettled,
				SettledAt:      555,
			}
			require.NoError(t, db.Create(&session).Error)
			settle := OrganizationBillingRecord{
				OrganizationId: 1,
				SessionId:      session.Id,
				RecordKey:      "settle:" + strconv.Itoa(session.Id),
				RecordType:     OrganizationBillingRecordTypeSettle,
				ModelName:      session.ModelName,
				RateAt:         session.SettledAt,
				CreatedAt:      600,
			}
			require.NoError(t, db.Create(&settle).Error)
			refund := OrganizationBillingRecord{
				OrganizationId: 1,
				SessionId:      session.Id,
				RecordKey:      "refund:" + strconv.Itoa(session.Id),
				RecordType:     OrganizationBillingRecordTypeRefund,
				ModelName:      session.ModelName,
				UsageQuota:     -100,
				RateAt:         session.SettledAt,
				CreatedAt:      100,
			}
			require.NoError(t, db.Create(&refund).Error)

			syncOrganizationBillingRecordUsageFromConsumeLog(&RecordConsumeLogParams{
				ModelName:                    modelName,
				PromptTokens:                 7,
				CompletionTokens:             11,
				BillingAccountType:           AccountContextTypeOrganization,
				OrganizationId:               1,
				OrganizationBillingSessionId: session.Id,
			})

			var storedSettle, storedRefund OrganizationBillingRecord
			require.NoError(t, db.First(&storedSettle, settle.Id).Error)
			require.Equal(t, VendorPriceAnchorUSD, storedSettle.PriceAnchor)
			require.Equal(t, modelName, storedSettle.ModelName)
			require.Equal(t, 7, storedSettle.PromptTokens)
			require.NoError(t, db.First(&storedRefund, refund.Id).Error)
			require.Equal(t, VendorPriceAnchorUSD, storedRefund.PriceAnchor)
			require.Equal(t, int64(555), storedRefund.RateAt)
			require.Equal(t, int64(555), storedRefund.CreatedAt, "refund created_at before inherited rate_at must be raised")

			historicalSession := OrganizationBillingSession{
				OrganizationId: 1,
				IdempotencyKey: "historical-session-" + dialect,
				ModelName:      "missing-at-settle",
				Status:         OrganizationBillingSessionStatusSettled,
				SettledAt:      700,
			}
			require.NoError(t, db.Create(&historicalSession).Error)
			historicalSettle := OrganizationBillingRecord{
				OrganizationId: 1,
				SessionId:      historicalSession.Id,
				RecordKey:      "settle:" + strconv.Itoa(historicalSession.Id),
				RecordType:     OrganizationBillingRecordTypeSettle,
				ModelName:      historicalSession.ModelName,
				CreatedAt:      701,
			}
			require.NoError(t, db.Create(&historicalSettle).Error)
			historicalRefund := OrganizationBillingRecord{
				OrganizationId: 1,
				SessionId:      historicalSession.Id,
				RecordKey:      "refund:" + strconv.Itoa(historicalSession.Id),
				RecordType:     OrganizationBillingRecordTypeRefund,
				ModelName:      historicalSession.ModelName,
				UsageQuota:     -100,
				CreatedAt:      702,
			}
			require.NoError(t, db.Create(&historicalRefund).Error)

			syncOrganizationBillingRecordUsageFromConsumeLog(&RecordConsumeLogParams{
				ModelName:                    modelName,
				BillingAccountType:           AccountContextTypeOrganization,
				OrganizationId:               1,
				OrganizationBillingSessionId: historicalSession.Id,
			})
			var historicalStoredSettle, historicalStoredRefund OrganizationBillingRecord
			require.NoError(t, db.First(&historicalStoredSettle, historicalSettle.Id).Error)
			require.Empty(t, historicalStoredSettle.PriceAnchor)
			require.Zero(t, historicalStoredSettle.RateAt)
			require.NoError(t, db.First(&historicalStoredRefund, historicalRefund.Id).Error)
			require.Empty(t, historicalStoredRefund.PriceAnchor)
			require.Zero(t, historicalStoredRefund.RateAt)
		})
	}
}
