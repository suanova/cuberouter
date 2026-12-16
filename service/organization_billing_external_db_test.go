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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestOrganizationBillingExternalDatabase 在真实 MySQL/PostgreSQL 上走一遍
// 组织计费锚定快照：预扣 → 结算写快照 → 跨锚定变更退款继承 settle 快照 →
// 结算报表聚合按 rate_at 分段并互相抵消。沿用组织外部用例的开关
// （TEST_MYSQL_DSN / TEST_POSTGRES_DSN + ORGANIZATION_TEST_ALLOW_DESTRUCTIVE=1）。
func TestOrganizationBillingExternalDatabase(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.OrganizationDisableRecord{},
		&model.OrganizationAuditLog{},
		&model.OrganizationBillingSession{},
		&model.OrganizationBillingRecord{},
		&model.OrganizationExchangeRate{},
		&model.Vendor{},
		&model.Model{},
		&model.Channel{},
		&model.Ability{},
	))
	pinOrganizationSettlementSiteRate(t, 7.3)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	suffix := strings.ReplaceAll(common.GetUUID(), "-", "")[:8]
	owner := createServiceTestUser(t, "ext-billing-owner-"+suffix, common.RoleCommonUser)
	member := createServiceTestUser(t, "ext-billing-member-"+suffix, common.RoleCommonUser)
	organization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "External Billing " + suffix})
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.Organization{}).Where("id = ?", organization.Id).Update("quota", 10_000_000).Error)
	organization.Quota = 10_000_000
	require.NoError(t, db.Create(&model.OrganizationMember{
		OrganizationId: organization.Id,
		UserId:         member.Id,
		Role:           model.OrganizationRoleMember,
		Status:         model.OrganizationMemberStatusActive,
	}).Error)

	vendor := model.Vendor{Name: "ext-billing-vendor-" + suffix, PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, db.Create(&vendor).Error)
	channel := model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Key:    "ext-billing-channel-key-" + suffix,
		Status: common.ChannelStatusEnabled,
		Name:   "ext-billing-channel-" + suffix,
	}
	require.NoError(t, db.Create(&channel).Error)
	modelName := "ext-billing-usd-model-" + suffix
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: modelName, ChannelId: channel.Id, Enabled: true}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: modelName, VendorID: vendor.Id, Status: 1, NameRule: model.NameRuleExact}).Error)
	model.InvalidatePricingCache()
	require.Equal(t, model.VendorPriceAnchorUSD, resolveOrganizationBillingPriceAnchor(modelName))

	token, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "ext-billing-key-" + suffix, ExpiredTime: -1, RemainQuota: 10_000_000})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Where("organization_id = ?", organization.Id).Delete(&model.OrganizationBillingRecord{}).Error)
		require.NoError(t, db.Where("organization_id = ?", organization.Id).Delete(&model.OrganizationBillingSession{}).Error)
		require.NoError(t, db.Where("organization_id = ?", organization.Id).Delete(&model.OrganizationExchangeRate{}).Error)
		require.NoError(t, db.Where("organization_id = ?", organization.Id).Delete(&model.OrganizationMember{}).Error)
		require.NoError(t, db.Where("organization_id = ?", organization.Id).Delete(&model.OrganizationAuditLog{}).Error)
		require.NoError(t, db.Where("id = ?", token.Id).Delete(&model.Token{}).Error)
		require.NoError(t, db.Where("id = ?", organization.Id).Delete(&model.Organization{}).Error)
		require.NoError(t, db.Unscoped().Delete(&model.User{}, []int{owner.Id, member.Id}).Error)
		require.NoError(t, db.Where("id = ?", vendor.Id).Delete(&model.Vendor{}).Error)
		require.NoError(t, db.Where("model_name = ?", modelName).Delete(&model.Model{}).Error)
		require.NoError(t, db.Where("channel_id = ?", channel.Id).Delete(&model.Ability{}).Error)
		require.NoError(t, db.Where("id = ?", channel.Id).Delete(&model.Channel{}).Error)
	})

	relayInfo := organizationBillingRelayInfo(token, organization.Id)
	relayInfo.RequestId = "ext-billing-session-" + suffix
	relayInfo.OriginModelName = modelName
	relayInfo.UsingGroup = "default"
	funding := &OrganizationFunding{relayInfo: relayInfo}

	require.NoError(t, funding.PreConsumeWithToken(1_000_000))
	require.NoError(t, funding.SettleWithTokenActual(2_000_000))

	var session model.OrganizationBillingSession
	require.NoError(t, db.First(&session, funding.session.Id).Error)
	var settleRecord model.OrganizationBillingRecord
	require.NoError(t, db.Where("session_id = ? AND record_type = ?", session.Id, model.OrganizationBillingRecordTypeSettle).First(&settleRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, settleRecord.PriceAnchor)
	require.Equal(t, session.SettledAt, settleRecord.RateAt)
	require.Equal(t, 2_000_000, settleRecord.UsageQuota)

	rate := 8.0
	require.NoError(t, db.Create(&model.OrganizationExchangeRate{
		OrganizationId: organization.Id,
		EffectiveAt:    session.SettledAt - 10,
		Rate:           &rate,
		CreatedAt:      session.SettledAt - 10,
		UpdatedAt:      session.SettledAt - 10,
	}).Error)
	windowStart := session.SettledAt - 100
	windowEnd := session.SettledAt + 100
	platform, settlement, _, err := organizationSettlementForWindow(organization.Id, windowStart, windowEnd)
	require.NoError(t, err)
	require.Equal(t, 29.2, platform)
	require.Equal(t, 32.0, settlement)

	// 供应商切回 CNY 后退款：必须继承 settle 的 USD 锚定与 rate_at，报表互相抵消。
	require.NoError(t, db.Model(&model.Vendor{}).Where("id = ?", vendor.Id).Update("price_anchor", model.VendorPriceAnchorCNY).Error)
	model.InvalidatePricingCache()
	require.NoError(t, funding.RefundWithToken())

	var refundRecord model.OrganizationBillingRecord
	require.NoError(t, db.Where("session_id = ? AND record_type = ?", session.Id, model.OrganizationBillingRecordTypeRefund).First(&refundRecord).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, refundRecord.PriceAnchor)
	require.Equal(t, settleRecord.RateAt, refundRecord.RateAt)
	require.Equal(t, -2_000_000, refundRecord.UsageQuota)

	platform, settlement, _, err = organizationSettlementForWindow(organization.Id, windowStart, windowEnd)
	require.NoError(t, err)
	require.Equal(t, 0.0, platform)
	require.Equal(t, 0.0, settlement)
	require.NoError(t, hydrateOrganizationBillingRecordSettlement([]*model.OrganizationBillingRecord{&settleRecord, &refundRecord}))
	require.Equal(t, 32.0, settleRecord.SettlementAmount)
	require.Equal(t, -32.0, refundRecord.SettlementAmount)

	// 报表分段查询必须读同一快照：若第一段查询后退款被原子修复到后面的汇率段，
	// 后续段查询不能再把同一笔退款算一次。
	reportBase := session.SettledAt + 10_000
	reportEffectiveAt := reportBase + 100
	reportRate := 8.0
	require.NoError(t, db.Create(&model.OrganizationExchangeRate{
		OrganizationId: organization.Id,
		EffectiveAt:    reportEffectiveAt,
		Rate:           &reportRate,
		CreatedAt:      reportEffectiveAt,
		UpdatedAt:      reportEffectiveAt,
	}).Error)
	reportSession := model.OrganizationBillingSession{
		OrganizationId: organization.Id,
		IdempotencyKey: "ext-report-session-" + suffix,
		ModelName:      modelName,
		Status:         model.OrganizationBillingSessionStatusSettled,
		SettledAt:      reportBase + 150,
	}
	require.NoError(t, db.Create(&reportSession).Error)
	reportSettle := model.OrganizationBillingRecord{
		OrganizationId:    organization.Id,
		SessionId:         reportSession.Id,
		RecordKey:         "ext-report-settle-" + suffix,
		RecordType:        model.OrganizationBillingRecordTypeSettle,
		ModelName:         modelName,
		PriceAnchor:       model.VendorPriceAnchorUSD,
		RateAt:            reportBase + 150,
		ResponsibleUserId: member.Id,
		UsageQuota:        2_000_000,
		CreatedAt:         reportBase + 150,
	}
	require.NoError(t, db.Create(&reportSettle).Error)
	reportRefund := model.OrganizationBillingRecord{
		OrganizationId:    organization.Id,
		SessionId:         reportSession.Id,
		RecordKey:         "ext-report-refund-" + suffix,
		RecordType:        model.OrganizationBillingRecordTypeRefund,
		ModelName:         modelName,
		RateAt:            0,
		ResponsibleUserId: member.Id,
		UsageQuota:        -2_000_000,
		CreatedAt:         reportBase + 60,
	}
	require.NoError(t, db.Create(&reportRefund).Error)

	updateRefundOnce := true
	updatedBetweenSegments := false
	var betweenSegmentsErr error
	callbackName := "test:update_report_refund_between_segments"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !updateRefundOnce || tx.Statement.Table != "organization_billing_records" {
			return
		}
		updateRefundOnce = false
		updatedBetweenSegments = true
		betweenSegmentsErr = db.Session(&gorm.Session{NewDB: true}).
			Model(&model.OrganizationBillingRecord{}).
			Where("id = ?", reportRefund.Id).
			UpdateColumns(map[string]any{
				"price_anchor": model.VendorPriceAnchorUSD,
				"rate_at":      reportBase + 150,
				"created_at":   reportBase + 150,
			}).Error
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	platform, settlement, _, err = organizationSettlementForWindow(organization.Id, reportBase, reportBase+200)
	require.NoError(t, err)
	require.True(t, updatedBetweenSegments, "test must update the refund between segment queries")
	require.NoError(t, betweenSegmentsErr)
	require.Equal(t, 0.0, platform, "同一笔退款不能因为分段间修复被重复计入")
	require.Equal(t, 2.8, settlement, "快照应保持分段读取前的退款快照口径")
}
