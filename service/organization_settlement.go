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
	"errors"
	"math"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// OrganizationExchangeRatePoint 是结算汇率时间轴上的一个生效点。
// Rate 为 nil 表示从该时刻起跟随站点汇率。
type OrganizationExchangeRatePoint struct {
	EffectiveAt int64    `json:"effective_at"`
	Rate        *float64 `json:"rate"`
}

// organizationExchangeRateSegment 是 [Start, End) 窗口内汇率恒定的一段。
type organizationExchangeRateSegment struct {
	Start int64
	End   int64
	Rate  float64
}

// organizationSettlementQuotaRow 是一个成员在一个汇率分段内的用量聚合：
// USDQuota 按该段汇率结算，CNYQuota 按站点汇率结算。
type organizationSettlementQuotaRow struct {
	ResponsibleUserId int
	USDQuota          int64
	CNYQuota          int64
}

// organizationExchangeRateResolver 把组织汇率历史解析成「任意时刻的汇率」。
// 只加载 effective_at <= endAt 的行，结算窗口之外的未来行不参与解析。
type organizationExchangeRateResolver struct {
	rows     []model.OrganizationExchangeRate
	siteRate float64
}

func newOrganizationExchangeRateResolver(db *gorm.DB, organizationId int, endAt int64, siteRate float64) (*organizationExchangeRateResolver, error) {
	var rows []model.OrganizationExchangeRate
	if err := db.
		Where("organization_id = ? AND effective_at <= ?", organizationId, endAt).
		Order("effective_at ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return &organizationExchangeRateResolver{rows: rows, siteRate: siteRate}, nil
}

// rateAt 返回 at 时刻生效的汇率：effective_at <= at 的最新一行；
// 没有行或该行 rate 为 NULL 时回落站点汇率。
func (resolver *organizationExchangeRateResolver) rateAt(at int64) float64 {
	if rate := resolver.configuredRateAt(at); rate != nil {
		return *rate
	}
	return resolver.siteRate
}

// configuredRateAt 返回 at 时刻生效行的配置汇率；nil 表示跟随站点汇率。
func (resolver *organizationExchangeRateResolver) configuredRateAt(at int64) *float64 {
	index := sort.Search(len(resolver.rows), func(i int) bool {
		return resolver.rows[i].EffectiveAt > at
	})
	if index == 0 {
		return nil
	}
	return resolver.rows[index-1].Rate
}

// timeline 返回 [start, end) 内的汇率时间轴：起点合成一个点，再逐行列出
// 区间内（不含起点）的每个生效行。恰好落在起点的行已由合成点代表。
func (resolver *organizationExchangeRateResolver) timeline(start, end int64) []OrganizationExchangeRatePoint {
	points := []OrganizationExchangeRatePoint{{EffectiveAt: start, Rate: resolver.configuredRateAt(start)}}
	for _, row := range resolver.rows {
		if row.EffectiveAt <= start || row.EffectiveAt >= end {
			continue
		}
		points = append(points, OrganizationExchangeRatePoint{EffectiveAt: row.EffectiveAt, Rate: row.Rate})
	}
	return points
}

// segmentsUntil 把 [0, end) 切成汇率恒定的分段：首段从 0 开吃到第一条
// 生效行、按站点汇率，每行在 effective_at 处切开，最后一段收在 end。
func (resolver *organizationExchangeRateResolver) segmentsUntil(end int64) []organizationExchangeRateSegment {
	segments := []organizationExchangeRateSegment{{Start: 0, End: end, Rate: resolver.siteRate}}
	for _, row := range resolver.rows {
		if row.EffectiveAt >= end {
			break
		}
		last := &segments[len(segments)-1]
		if row.EffectiveAt == last.Start {
			// 同一时刻只可能有一行（唯一索引），防御性处理为就地改写。
			last.Rate = resolver.rowRate(row)
			continue
		}
		last.End = row.EffectiveAt
		segments = append(segments, organizationExchangeRateSegment{Start: row.EffectiveAt, End: end, Rate: resolver.rowRate(row)})
	}
	return segments
}

func (resolver *organizationExchangeRateResolver) rowRate(row model.OrganizationExchangeRate) float64 {
	if row.Rate == nil {
		return resolver.siteRate
	}
	return *row.Rate
}

// aggregateOrganizationSettlementQuota 聚合组织在一个汇率分段内的账本用量，
// 口径与 organizationBillingRecordUsageQuery 完全一致（settle + 已结算会话的
// refund），再按 rate_at 归段：rate_at = 0 的历史行落到首段 [0, firstEffectiveAt)。
func aggregateOrganizationSettlementQuota(db *gorm.DB, organizationId int, windowStart, windowEnd int64, segment organizationExchangeRateSegment) ([]organizationSettlementQuotaRow, error) {
	var rows []organizationSettlementQuotaRow
	err := organizationBillingRecordUsageQuery(db.Model(&model.OrganizationBillingRecord{}), organizationId).
		Where("created_at >= ? AND created_at < ?", windowStart, windowEnd).
		Where("rate_at >= ? AND rate_at < ?", segment.Start, segment.End).
		Select("responsible_user_id, SUM(CASE WHEN price_anchor = ? THEN usage_quota ELSE 0 END) AS usd_quota, SUM(CASE WHEN price_anchor <> ? THEN usage_quota ELSE 0 END) AS cny_quota", model.VendorPriceAnchorUSD, model.VendorPriceAnchorUSD).
		Group("responsible_user_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// organizationSettlementQuotaPerUnit 返回校验过的额度换算单位。QuotaPerUnit 为
// 0/负数/NaN/Inf 时 decimal 除法会 panic 或产出非法金额，先转成错误向上返回。
func organizationSettlementQuotaPerUnit() (decimal.Decimal, error) {
	// 校验与转换必须使用同一个快照；并发 option 重载可能在两次读取之间把值改掉。
	common.OptionMapRWMutex.RLock()
	quotaPerUnit := common.QuotaPerUnit
	common.OptionMapRWMutex.RUnlock()
	if math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) || quotaPerUnit <= 0 {
		return decimal.Zero, errors.New("quota per unit must be a positive finite number")
	}
	return decimal.NewFromFloat(quotaPerUnit), nil
}

// organizationSettlementAmounts 把一段用量换算成金额（CNY，未取整）：
// 平台金额按站点汇率，结算金额中 USD 锚定部分按组织汇率、CNY 锚定部分按站点汇率。
// 取整由调用方在汇总后统一做。
func organizationSettlementAmounts(usdQuota, cnyQuota int64, rate, siteRate float64, quotaPerUnit decimal.Decimal) (platform, settlement decimal.Decimal) {
	site := decimal.NewFromFloat(siteRate)
	platform = decimal.NewFromInt(usdQuota).Add(decimal.NewFromInt(cnyQuota)).Div(quotaPerUnit).Mul(site)
	settlement = decimal.NewFromInt(usdQuota).Div(quotaPerUnit).Mul(decimal.NewFromFloat(rate)).
		Add(decimal.NewFromInt(cnyQuota).Div(quotaPerUnit).Mul(site))
	return platform, settlement
}

// organizationSettlementForWindow 汇总组织在 [start, end) 窗口内的平台金额与
// 结算金额（CNY，最终 2 位小数，四舍五入）以及窗口内的汇率时间轴。
// 站点汇率取 operation_setting.GetUSDExchangeRate()；汇率只用于报表展示，不进入计费。
func organizationSettlementForWindow(organizationId int, start, end int64) (platform, settlement float64, timeline []OrganizationExchangeRatePoint, err error) {
	return organizationSettlementForMember(organizationId, 0, start, end)
}

func organizationSettlementForMemberWithDB(db *gorm.DB, organizationId int, memberUserId int, start, end int64) (platform, settlement float64, timeline []OrganizationExchangeRatePoint, err error) {
	amounts, _, timeline, err := organizationSettlementAmountsByMemberWithDB(db, organizationId, start, end)
	if err != nil {
		return 0, 0, nil, err
	}
	if memberUserId > 0 {
		amount := amounts[memberUserId]
		return amount.PlatformAmount, amount.SettlementAmount, timeline, nil
	}
	platformAmount := decimal.Zero
	settlementAmount := decimal.Zero
	for _, amount := range amounts {
		platformAmount = platformAmount.Add(decimal.NewFromFloat(amount.PlatformAmount))
		settlementAmount = settlementAmount.Add(decimal.NewFromFloat(amount.SettlementAmount))
	}
	platform, _ = platformAmount.Round(2).Float64()
	settlement, _ = settlementAmount.Round(2).Float64()
	return platform, settlement, timeline, nil
}

// organizationSettlementForMember 是 organizationSettlementForWindow 的成员过滤版本：
// memberUserId > 0 时只取该成员名下的金额（成员本人结算视图）；memberUserId = 0
// 时汇总全部成员。组织总额取逐成员 2 位小数金额之和，保证成员合计 = 组织总额。
// 分段查询共享同一个事务快照，避免并发回填/修复在段间提交造成重复或漏计。
func organizationSettlementForMember(organizationId int, memberUserId int, start, end int64) (platform, settlement float64, timeline []OrganizationExchangeRatePoint, err error) {
	readErr := organizationSettlementReadTransaction(func(tx *gorm.DB) error {
		var innerErr error
		platform, settlement, timeline, innerErr = organizationSettlementForMemberWithDB(tx, organizationId, memberUserId, start, end)
		return innerErr
	})
	if readErr != nil {
		return 0, 0, nil, readErr
	}
	return platform, settlement, timeline, nil
}
