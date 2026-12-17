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
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func seedOrganizationExchangeRateRow(t *testing.T, organizationId int, effectiveAt int64, rate *float64) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.OrganizationExchangeRate{
		OrganizationId: organizationId,
		EffectiveAt:    effectiveAt,
		Rate:           rate,
		CreatedAt:      effectiveAt,
		UpdatedAt:      effectiveAt,
	}).Error)
}

func insertOrganizationSettlementRecord(t *testing.T, organizationId, responsibleUserId, sessionId int, recordKey, recordType, priceAnchor string, usageQuota int, rateAt, createdAt int64) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.OrganizationBillingRecord{
		OrganizationId:    organizationId,
		SessionId:         sessionId,
		RecordKey:         recordKey,
		RecordType:        recordType,
		UsageQuota:        usageQuota,
		ResponsibleUserId: responsibleUserId,
		ModelName:         "gpt-settlement",
		PriceAnchor:       priceAnchor,
		RateAt:            rateAt,
		CreatedAt:         createdAt,
	}).Error)
}

// TestOrganizationExchangeRateResolverRateAt 覆盖汇率解析边界：首行之前回落站点汇率、
// 生效时刻当秒即按新行、NULL 行阻断继承回到站点汇率、endAt 之后的行不加载。
func TestOrganizationExchangeRateResolverRateAt(t *testing.T) {
	_, _, _, organization := createExchangeRateTestOrg(t)
	seedOrganizationExchangeRateRow(t, organization.Id, 100, exchangeRatePtr(8.0))
	seedOrganizationExchangeRateRow(t, organization.Id, 200, nil)
	seedOrganizationExchangeRateRow(t, organization.Id, 300, exchangeRatePtr(8.2))

	resolver, err := newOrganizationExchangeRateResolver(model.DB, organization.Id, 1000, 7.3)

	require.NoError(t, err)
	require.EqualValues(t, 7.3, resolver.rateAt(50), "首行之前必须回落站点汇率")
	require.EqualValues(t, 7.3, resolver.rateAt(99), "生效前一刻仍是站点汇率")
	require.EqualValues(t, 8.0, resolver.rateAt(100), "生效时刻当秒即按新汇率")
	require.EqualValues(t, 8.0, resolver.rateAt(199))
	require.EqualValues(t, 7.3, resolver.rateAt(250), "NULL 行阻断继承，回到站点汇率")
	require.EqualValues(t, 8.2, resolver.rateAt(300))
	require.EqualValues(t, 8.2, resolver.rateAt(1000))

	require.Nil(t, resolver.configuredRateAt(50))
	require.Equal(t, 8.0, *resolver.configuredRateAt(100))
	require.Nil(t, resolver.configuredRateAt(250))
	require.Equal(t, 8.2, *resolver.configuredRateAt(300))

	// endAt 之后的行不加载，解析结果停留在 endAt 之前最后一行。
	trimmed, err := newOrganizationExchangeRateResolver(model.DB, organization.Id, 150, 7.3)
	require.NoError(t, err)
	require.EqualValues(t, 7.3, trimmed.rateAt(0))
	require.EqualValues(t, 8.0, trimmed.rateAt(500))
}

// TestOrganizationExchangeRateSegmentsUntil 覆盖分段：[0, firstEffectiveAt) 吃站点汇率，
// 每行在 effective_at 处切段；没有汇率行时整窗单段站点汇率。
func TestOrganizationExchangeRateSegmentsUntil(t *testing.T) {
	_, _, _, organization := createExchangeRateTestOrg(t)
	seedOrganizationExchangeRateRow(t, organization.Id, 100, exchangeRatePtr(8.0))
	seedOrganizationExchangeRateRow(t, organization.Id, 200, nil)
	seedOrganizationExchangeRateRow(t, organization.Id, 300, exchangeRatePtr(8.2))

	resolver, err := newOrganizationExchangeRateResolver(model.DB, organization.Id, 1000, 7.3)
	require.NoError(t, err)

	require.Equal(t, []organizationExchangeRateSegment{
		{Start: 0, End: 100, Rate: 7.3},
		{Start: 100, End: 200, Rate: 8.0},
		{Start: 200, End: 300, Rate: 7.3},
		{Start: 300, End: 1000, Rate: 8.2},
	}, resolver.segmentsUntil(1000))

	// 窗口在行之间结束：只保留窗口内的分段。
	require.Equal(t, []organizationExchangeRateSegment{
		{Start: 0, End: 100, Rate: 7.3},
		{Start: 100, End: 200, Rate: 8.0},
		{Start: 200, End: 250, Rate: 7.3},
	}, resolver.segmentsUntil(250))

	// 窗口恰好停在第一条行之首：该行不参与切段。
	require.Equal(t, []organizationExchangeRateSegment{
		{Start: 0, End: 100, Rate: 7.3},
	}, resolver.segmentsUntil(100))

	// 没有汇率行：整窗单段站点汇率。
	emptyResolver, err := newOrganizationExchangeRateResolver(model.DB, organization.Id+1, 1000, 7.3)
	require.NoError(t, err)
	require.Equal(t, []organizationExchangeRateSegment{
		{Start: 0, End: 500, Rate: 7.3},
	}, emptyResolver.segmentsUntil(500))
}

// TestOrganizationExchangeRateResolverTimeline 覆盖时间轴：起点合成一个点（含恰好
// 在起点生效的行），区间内每行一个点，起点之前与终点及之后的行不出现。
func TestOrganizationExchangeRateResolverTimeline(t *testing.T) {
	_, _, _, organization := createExchangeRateTestOrg(t)
	seedOrganizationExchangeRateRow(t, organization.Id, 100, exchangeRatePtr(8.0))
	seedOrganizationExchangeRateRow(t, organization.Id, 200, nil)
	seedOrganizationExchangeRateRow(t, organization.Id, 300, exchangeRatePtr(8.2))

	resolver, err := newOrganizationExchangeRateResolver(model.DB, organization.Id, 1000, 7.3)
	require.NoError(t, err)

	points := resolver.timeline(100, 400)
	require.Len(t, points, 3)
	require.EqualValues(t, 100, points[0].EffectiveAt, "起点恰好有行生效时，合成点带该行配置值")
	require.Equal(t, 8.0, *points[0].Rate)
	require.EqualValues(t, 200, points[1].EffectiveAt)
	require.Nil(t, points[1].Rate)
	require.EqualValues(t, 300, points[2].EffectiveAt)
	require.Equal(t, 8.2, *points[2].Rate)

	points = resolver.timeline(50, 250)
	require.Len(t, points, 3)
	require.EqualValues(t, 50, points[0].EffectiveAt)
	require.Nil(t, points[0].Rate, "起点跟随站点汇率时合成点无配置值")
	require.EqualValues(t, 100, points[1].EffectiveAt)
	require.Equal(t, 8.0, *points[1].Rate)
	require.EqualValues(t, 200, points[2].EffectiveAt)
	require.Nil(t, points[2].Rate)
}

// TestOrganizationSettlementQuotaSegments 覆盖分段聚合：按 rate_at 把记录归入段，
// 退款继承原结算时刻即使 created_at 落在别的段；USD/CNY 锚定分开求和；
// 预扣记录、无结算会话的退款、窗外记录都不参与；分段之和等于整窗聚合。
func TestOrganizationSettlementQuotaSegments(t *testing.T) {
	owner, member, _, organization := createExchangeRateTestOrg(t)
	seedOrganizationExchangeRateRow(t, organization.Id, 100, exchangeRatePtr(8.0))
	seedOrganizationExchangeRateRow(t, organization.Id, 200, nil)
	seedOrganizationExchangeRateRow(t, organization.Id, 300, exchangeRatePtr(8.2))

	// rate_at = 0 的历史行落到首段 [0, 100)。
	insertOrganizationSettlementRecord(t, organization.Id, member.Id, 11, "settle-legacy", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 1_000_000, 0, 50)
	// 会话 12 的结算与退款都按结算时刻 150 归入 [100, 200)；退款 created_at 在 260 也不改变归属。
	insertOrganizationSettlementRecord(t, organization.Id, member.Id, 12, "settle-usd", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 2_000_000, 150, 150)
	insertOrganizationSettlementRecord(t, organization.Id, member.Id, 12, "refund-usd", model.OrganizationBillingRecordTypeRefund, model.VendorPriceAnchorUSD, -500_000, 150, 260)
	// CNY 锚定记录落在 [200, 300)（该段在 NULL 行之后回到站点汇率）。
	insertOrganizationSettlementRecord(t, organization.Id, owner.Id, 13, "settle-cny", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorCNY, 500_000, 250, 250)
	insertOrganizationSettlementRecord(t, organization.Id, owner.Id, 14, "settle-usd-82", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 300_000, 350, 350)
	// 以下三条不参与结算集：预扣记录、没有结算会话的退款、窗口外的记录。
	insertOrganizationSettlementRecord(t, organization.Id, member.Id, 0, "pre-consume", model.OrganizationBillingRecordTypePreConsume, model.VendorPriceAnchorUSD, 999_999, 150, 150)
	insertOrganizationSettlementRecord(t, organization.Id, member.Id, 99, "refund-orphan", model.OrganizationBillingRecordTypeRefund, model.VendorPriceAnchorUSD, -1, 150, 160)
	insertOrganizationSettlementRecord(t, organization.Id, owner.Id, 15, "settle-outside", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 700_000, 350, 1500)

	resolver, err := newOrganizationExchangeRateResolver(model.DB, organization.Id, 1000, 7.3)
	require.NoError(t, err)
	segments := resolver.segmentsUntil(1000)
	require.Len(t, segments, 4)

	expected := map[int64][]organizationSettlementQuotaRow{
		0:   {{ResponsibleUserId: member.Id, USDQuota: 1_000_000, CNYQuota: 0}},
		100: {{ResponsibleUserId: member.Id, USDQuota: 1_500_000, CNYQuota: 0}},
		200: {{ResponsibleUserId: owner.Id, USDQuota: 0, CNYQuota: 500_000}},
		300: {{ResponsibleUserId: owner.Id, USDQuota: 300_000, CNYQuota: 0}},
	}
	totalsByUser := make(map[int]organizationSettlementQuotaRow, 2)
	for _, segment := range segments {
		rows, err := aggregateOrganizationSettlementQuota(model.DB, organization.Id, 0, 1000, segment)
		require.NoError(t, err)
		require.ElementsMatch(t, expected[segment.Start], rows, "segment [%d,%d)", segment.Start, segment.End)
		for _, row := range rows {
			total := totalsByUser[row.ResponsibleUserId]
			total.ResponsibleUserId = row.ResponsibleUserId
			total.USDQuota += row.USDQuota
			total.CNYQuota += row.CNYQuota
			totalsByUser[row.ResponsibleUserId] = total
		}
	}

	whole, err := aggregateOrganizationSettlementQuota(model.DB, organization.Id, 0, 1000, organizationExchangeRateSegment{Start: 0, End: 1000, Rate: 7.3})
	require.NoError(t, err)
	require.Len(t, whole, 2)
	for _, row := range whole {
		require.Equal(t, row, totalsByUser[row.ResponsibleUserId], "分段之和必须等于整窗聚合")
	}
	require.Equal(t, organizationSettlementQuotaRow{ResponsibleUserId: member.Id, USDQuota: 2_500_000, CNYQuota: 0}, totalsByUser[member.Id])
	require.Equal(t, organizationSettlementQuotaRow{ResponsibleUserId: owner.Id, USDQuota: 300_000, CNYQuota: 500_000}, totalsByUser[owner.Id])
}

// TestOrganizationSettlementReportReadsSegmentsInOneTransaction 锁定分段报表的
// 读取一致性：所有分段聚合必须复用同一个只读事务连接（MySQL/PostgreSQL 使用
// REPEATABLE READ 快照），不能各查各的导致同一笔退款在段间修复时被重复/漏计。
func TestOrganizationSettlementReportReadsSegmentsInOneTransaction(t *testing.T) {
	_, _, _, organization := createExchangeRateTestOrg(t)
	seedOrganizationExchangeRateRow(t, organization.Id, 100, exchangeRatePtr(8.0))
	seedOrganizationExchangeRateRow(t, organization.Id, 200, exchangeRatePtr(8.2))

	var segmentTxs []gorm.ConnPool
	nonTransactionalQueries := 0
	callbackName := "test:record_settlement_segment_transactions"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema == nil || tx.Statement.Schema.Name != "OrganizationBillingRecord" {
			return
		}
		if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
			nonTransactionalQueries++
		}
		segmentTxs = append(segmentTxs, tx.Statement.ConnPool)
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	_, _, _, err := organizationSettlementForWindow(organization.Id, 0, 300)
	require.NoError(t, err)
	require.Zero(t, nonTransactionalQueries, "分段查询不能在事务外执行")
	require.Len(t, segmentTxs, 3)
	require.Same(t, segmentTxs[0], segmentTxs[1])
	require.Same(t, segmentTxs[0], segmentTxs[2])
}

// TestOrganizationSettlementAmounts 锁定额度换算金额的精确算术（不取整）：
// usd=1,000,000 cny=68,493 rate=8.0 site=7.3 → 平台 15.5999978 / 结算 16.9999978，
// 两位小数取整后为 15.60 / 17.00；负数退款原样反向；只有 CNY 时两者相等。
func TestOrganizationSettlementAmounts(t *testing.T) {
	quotaPerUnit := decimal.NewFromInt(500_000)
	platform, settlement := organizationSettlementAmounts(1_000_000, 68_493, 8.0, 7.3, quotaPerUnit)
	require.True(t, platform.Equal(decimal.RequireFromString("15.5999978")), "platform: %s", platform)
	require.True(t, settlement.Equal(decimal.RequireFromString("16.9999978")), "settlement: %s", settlement)
	require.Equal(t, "15.60", platform.StringFixed(2))
	require.Equal(t, "17.00", settlement.StringFixed(2))

	refundPlatform, refundSettlement := organizationSettlementAmounts(-1_000_000, -68_493, 8.0, 7.3, quotaPerUnit)
	require.True(t, refundPlatform.Equal(platform.Neg()), "refund platform: %s", refundPlatform)
	require.True(t, refundSettlement.Equal(settlement.Neg()), "refund settlement: %s", refundSettlement)

	cnyPlatform, cnySettlement := organizationSettlementAmounts(0, 500_000, 8.0, 7.3, quotaPerUnit)
	require.True(t, cnyPlatform.Equal(cnySettlement), "CNY 锚定部分恒按站点汇率，平台与结算相同: %s vs %s", cnyPlatform, cnySettlement)
	require.True(t, cnySettlement.Equal(decimal.RequireFromString("7.3")))

	zeroPlatform, zeroSettlement := organizationSettlementAmounts(0, 0, 8.0, 7.3, quotaPerUnit)
	require.True(t, zeroPlatform.IsZero())
	require.True(t, zeroSettlement.IsZero())
}

func TestOrganizationSettlementRejectsInvalidQuotaPerUnit(t *testing.T) {
	previous := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = previous })
	_, _, _, organization := createExchangeRateTestOrg(t)

	for _, quotaPerUnit := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		common.QuotaPerUnit = quotaPerUnit
		_, _, _, err := organizationSettlementForWindow(organization.Id, 0, 1000)
		require.Error(t, err, "quotaPerUnit=%v", quotaPerUnit)
		_, _, _, err = organizationSettlementAmountsByMember(organization.Id, 0, 1000)
		require.Error(t, err, "quotaPerUnit=%v", quotaPerUnit)
		records := []*model.OrganizationBillingRecord{{OrganizationId: organization.Id, RecordKey: "invalid-quota-per-unit", CreatedAt: 100, UsageQuota: 100}}
		require.Error(t, hydrateOrganizationBillingRecordSettlement(records), "quotaPerUnit=%v", quotaPerUnit)
	}
}

// TestOrganizationSettlementFallsBackToFiniteSiteRate 锁定站点汇率非法值（0/负/NaN/Inf）
// 使用受保护的默认汇率而不是让 decimal 换算失败或 panic。
func TestOrganizationSettlementFallsBackToFiniteSiteRate(t *testing.T) {
	previous := operation_setting.USDExchangeRate
	t.Cleanup(func() { operation_setting.USDExchangeRate = previous })
	pinOrganizationSettlementSiteRate(t, 7.3)
	_, _, _, organization := createExchangeRateTestOrg(t)
	insertOrganizationSettlementRecord(t, organization.Id, 1, 1, "site-rate-usd", model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 500_000, 100, 100)

	for _, invalidRate := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		operation_setting.USDExchangeRate = invalidRate
		platform, settlement, _, err := organizationSettlementForWindow(organization.Id, 0, 200)
		require.NoError(t, err, "siteRate=%v", invalidRate)
		require.InDelta(t, 7.3, platform, 1e-9, "siteRate=%v", invalidRate)
		require.InDelta(t, 7.3, settlement, 1e-9, "siteRate=%v", invalidRate)

		records := []*model.OrganizationBillingRecord{{
			OrganizationId: organization.Id,
			RecordKey:      "site-rate-hydrate",
			RecordType:     model.OrganizationBillingRecordTypeSettle,
			PriceAnchor:    model.VendorPriceAnchorUSD,
			UsageQuota:     500_000,
			RateAt:         100,
			CreatedAt:      100,
		}}
		require.NoError(t, hydrateOrganizationBillingRecordSettlement(records), "siteRate=%v", invalidRate)
		require.Equal(t, 7.3, records[0].SettlementRate, "siteRate=%v", invalidRate)
	}
}

// TestOrganizationSettlementMemberRoundingReconcilesToOrganizationTotal 锁定成员合计 =
// 组织总额的取整口径：先逐成员汇总取整到 2 位小数，再按成员加总得到组织总额；
// 否则三名成员各 0.005 元时逐成员合计 0.03 与组织一次取整 0.02 会差一分钱。
func TestOrganizationSettlementMemberRoundingReconcilesToOrganizationTotal(t *testing.T) {
	pinOrganizationSettlementSiteRate(t, 7.3)
	owner, member, _, organization := createExchangeRateTestOrg(t)
	secondMember := createServiceTestUser(t, "settlement-rounding-member-2", common.RoleCommonUser)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{
		OrganizationId: organization.Id,
		UserId:         secondMember.Id,
		Role:           model.OrganizationRoleMember,
		Status:         model.OrganizationMemberStatusActive,
	}).Error)
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	monthEnd := monthStart.AddDate(0, 1, 0)
	rateAt := monthStart.AddDate(0, 0, 10).Unix()
	seedOrganizationExchangeRateRow(t, organization.Id, monthStart.Unix(), exchangeRatePtr(10.0))

	for index, userId := range []int{owner.Id, member.Id, secondMember.Id} {
		// 250 quota × 10 / 500000 = 0.005 → 每人 0.01，逐成员合计 0.03。
		insertOrganizationSettlementRecord(t, organization.Id, userId, 900+index, "rounding-"+strconv.Itoa(index), model.OrganizationBillingRecordTypeSettle, model.VendorPriceAnchorUSD, 250, rateAt, rateAt)
	}

	platform, settlement, _, err := organizationSettlementForWindow(organization.Id, monthStart.Unix(), monthEnd.Unix())
	require.NoError(t, err)
	require.Equal(t, 0.0, platform)
	require.Equal(t, 0.03, settlement)

	amounts, _, _, err := organizationSettlementAmountsByMember(organization.Id, monthStart.Unix(), monthEnd.Unix())
	require.NoError(t, err)
	require.Len(t, amounts, 3)
	var memberSettlementTotal float64
	for _, amount := range amounts {
		require.Equal(t, 0.0, amount.PlatformAmount)
		require.Equal(t, 0.01, amount.SettlementAmount)
		memberSettlementTotal += amount.SettlementAmount
	}
	require.InDelta(t, settlement, memberSettlementTotal, 1e-9)
}
