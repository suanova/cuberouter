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
	"sort"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

type usageExportVariant string

const (
	usageExportVariantPersonal     usageExportVariant = "personal"
	usageExportVariantOrganization usageExportVariant = "organization"
	usageExportVariantSite         usageExportVariant = "site"
)

type usageExportAccumulator struct {
	Quantity      float64
	OriginalQuota decimal.Decimal
	Quota         decimal.Decimal
}

type usageExportTokenGroup struct {
	Lines            map[string]*usageExportAccumulator
	ModelPriceBilled bool
}

func newUsageExportTokenGroup() *usageExportTokenGroup {
	return &usageExportTokenGroup{Lines: make(map[string]*usageExportAccumulator)}
}

func usageExportKeyForLog(log model.UsageExportLogRow, resolver *ModelTypeResolver, bucketSeconds int64) usageRowKey {
	return usageRowKey{
		BucketKey:          model.UsageBucketKey(log.CreatedAt, bucketSeconds),
		Type:               resolver.Resolve(log.ModelName),
		BillingAccountType: normalizeSelfUsageBillingType(log.BillingAccountType),
		OrganizationID:     log.OrganizationID,
		OrganizationName:   log.OrganizationName,
		ResponsibleUserID:  log.ResponsibleUserID,
		TokenID:            log.TokenID,
		TokenName:          log.TokenName,
		ModelName:          log.ModelName,
	}
}

func usageExportRowKey(row usageRow) usageRowKey {
	return usageRowKey{
		BucketKey:          row.BucketKey,
		Type:               row.Type,
		BillingAccountType: row.BillingAccountType,
		OrganizationID:     row.OrganizationID,
		OrganizationName:   row.OrganizationName,
		ResponsibleUserID:  row.ResponsibleUserID,
		TokenID:            row.TokenID,
		TokenName:          row.TokenName,
		ModelName:          row.ModelName,
	}
}

func collectUsageExportTokenGroups(
	stream func(func(model.UsageExportLogRow) error) error,
	resolver *ModelTypeResolver,
	bucketSeconds int64,
) (map[usageRowKey]*usageExportTokenGroup, error) {
	groups := make(map[usageRowKey]*usageExportTokenGroup)
	err := stream(func(log model.UsageExportLogRow) error {
		if log.Type != model.LogTypeConsume || log.UsageSource != model.LogUsageSourceText {
			return nil
		}
		key := usageExportKeyForLog(log, resolver, bucketSeconds)
		group := groups[key]
		if group == nil {
			group = newUsageExportTokenGroup()
			groups[key] = group
		}
		if isSettleFailedLog(log.Other) {
			return nil
		}
		lines, requestBilled := buildTokenExportLines(log)
		if requestBilled {
			group.ModelPriceBilled = true
			return nil
		}
		if len(lines) == 0 {
			return nil
		}
		discount := model.NormalizeDiscountRatio(log.DiscountRatio)
		quota := decimal.NewFromInt(int64(log.Quota))
		original := quota.Div(decimal.NewFromFloat(discount))
		for _, line := range allocateUsageLineQuotas(original, quota, lines) {
			acc := group.Lines[line.Type]
			if acc == nil {
				acc = &usageExportAccumulator{}
				group.Lines[line.Type] = acc
			}
			acc.Quantity += line.Quantity
			acc.OriginalQuota = acc.OriginalQuota.Add(line.OriginalQuota)
			acc.Quota = acc.Quota.Add(line.Quota)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

var usageExportTypeOrder = []string{
	usageItemRequest,
	usageItemInputToken,
	usageItemCacheRead,
	usageItemCacheCreation5m,
	usageItemCacheCreation1h,
	usageItemCacheCreation,
	usageItemOutputToken,
	usageItemImageInput,
	usageItemImageOutput,
	usageItemAudioInput,
	usageItemAudioOutput,
	usageItemFee,
	usageItemOther,
}

func usageExportTypeRank(itemType string) int {
	for i, candidate := range usageExportTypeOrder {
		if candidate == itemType {
			return i
		}
	}
	return len(usageExportTypeOrder)
}

func baseUsageExportItem(row usageRow, granularity string, variant usageExportVariant) dto.SelfUsageExportItem {
	item := dto.SelfUsageExportItem{
		Date:               formatSelfUsageBucket(row.BucketKey, granularity),
		BillingAccountType: row.BillingAccountType,
		OrganizationId:     row.OrganizationID,
		OrganizationName:   row.OrganizationName,
		ResponsibleUserId:  row.ResponsibleUserID,
		ResponsibleName:    row.ResponsibleName,
		TokenId:            row.TokenID,
		TokenName:          row.TokenName,
		ModelName:          row.ModelName,
	}
	if variant == usageExportVariantSite {
		item.UserId = row.ResponsibleUserID
		item.UserName = row.ResponsibleName
		item.ResponsibleUserId = 0
		item.ResponsibleName = ""
	}
	return item
}

func allocateReconciled(
	target decimal.Decimal,
	portions []decimal.Decimal,
	quantities []float64,
	totalQuantity float64,
) []decimal.Decimal {
	result := make([]decimal.Decimal, len(portions))
	totalPortion := decimal.Zero
	for _, portion := range portions {
		totalPortion = totalPortion.Add(portion)
	}
	lastPositive := -1
	assigned := decimal.Zero
	for i := range portions {
		share := decimal.Zero
		if !totalPortion.IsZero() {
			share = portions[i].Div(totalPortion)
		} else if totalQuantity > 0 && quantities[i] > 0 {
			share = decimal.NewFromFloat(quantities[i]).Div(decimal.NewFromFloat(totalQuantity))
		}
		result[i] = target.Mul(share)
		assigned = assigned.Add(result[i])
		if !portions[i].IsZero() || quantities[i] > 0 {
			lastPositive = i
		}
	}
	if lastPositive >= 0 {
		result[lastPositive] = result[lastPositive].Add(target.Sub(assigned))
	} else if len(result) > 0 {
		result[len(result)-1] = target
	}
	return result
}

func buildTokenItemsForRow(
	row usageRow,
	granularity string,
	variant usageExportVariant,
	group *usageExportTokenGroup,
) []dto.SelfUsageExportItem {
	type tokenEntry struct {
		itemType string
		quantity float64
		original decimal.Decimal
		quota    decimal.Decimal
	}
	entries := make([]tokenEntry, 0)
	if group != nil {
		for itemType, acc := range group.Lines {
			if acc.Quantity <= 0 {
				continue
			}
			entries = append(entries, tokenEntry{
				itemType: itemType,
				quantity: acc.Quantity,
				original: acc.OriginalQuota,
				quota:    acc.Quota,
			})
		}
	} else if row.PromptTokens+row.CompletionTokens > 0 {
		if row.PromptTokens > 0 {
			entries = append(entries, tokenEntry{itemType: usageItemInputToken, quantity: float64(row.PromptTokens)})
		}
		if row.CompletionTokens > 0 {
			entries = append(entries, tokenEntry{itemType: usageItemOutputToken, quantity: float64(row.CompletionTokens)})
		}
	}

	if len(entries) > 0 {
		sort.SliceStable(entries, func(i, j int) bool {
			ri, rj := usageExportTypeRank(entries[i].itemType), usageExportTypeRank(entries[j].itemType)
			if ri != rj {
				return ri < rj
			}
			return entries[i].itemType < entries[j].itemType
		})
		quantities := make([]float64, len(entries))
		originalPortions := make([]decimal.Decimal, len(entries))
		quotaPortions := make([]decimal.Decimal, len(entries))
		totalQuantity := 0.0
		for i, entry := range entries {
			quantities[i] = entry.quantity
			originalPortions[i] = entry.original
			quotaPortions[i] = entry.quota
			totalQuantity += entry.quantity
		}
		targetOriginal := decimal.NewFromFloat(row.OriginalQuota)
		targetQuota := decimal.NewFromFloat(float64(row.Quota))
		originalValues := allocateReconciled(targetOriginal, originalPortions, quantities, totalQuantity)
		quotaValues := allocateReconciled(targetQuota, quotaPortions, quantities, totalQuantity)

		items := make([]dto.SelfUsageExportItem, 0, len(entries))
		for i, entry := range entries {
			item := baseUsageExportItem(row, granularity, variant)
			item.Type = entry.itemType
			item.Quantity = entry.quantity
			item.OriginalQuota = originalValues[i].InexactFloat64()
			item.Quota = quotaValues[i].InexactFloat64()
			items = append(items, item)
		}
		return items
	}

	if row.OriginalQuota == 0 && row.Quota == 0 {
		return nil
	}
	item := baseUsageExportItem(row, granularity, variant)
	if row.RequestCount == 0 {
		item.Type = usageItemFee
	} else {
		item.Type = usageItemOther
	}
	item.Quantity = 1
	item.OriginalQuota = row.OriginalQuota
	item.Quota = float64(row.Quota)
	return []dto.SelfUsageExportItem{item}
}

func sortUsageExportItems(items []dto.SelfUsageExportItem) {
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if left.Date != right.Date {
			return left.Date < right.Date
		}
		if left.BillingAccountType != right.BillingAccountType {
			return left.BillingAccountType < right.BillingAccountType
		}
		if left.OrganizationName != right.OrganizationName {
			return left.OrganizationName < right.OrganizationName
		}
		leftUser := left.UserName
		if leftUser == "" {
			leftUser = left.ResponsibleName
		}
		rightUser := right.UserName
		if rightUser == "" {
			rightUser = right.ResponsibleName
		}
		if leftUser != rightUser {
			return leftUser < rightUser
		}
		if left.ModelName != right.ModelName {
			return left.ModelName < right.ModelName
		}
		if left.TokenName != right.TokenName {
			return left.TokenName < right.TokenName
		}
		if left.TokenId != right.TokenId {
			return left.TokenId < right.TokenId
		}
		leftRank, rightRank := usageExportTypeRank(left.Type), usageExportTypeRank(right.Type)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		return left.Type < right.Type
	})
}

func buildUsageExportItems(
	rows []usageRow,
	granularity string,
	variant usageExportVariant,
	groups map[usageRowKey]*usageExportTokenGroup,
) []dto.SelfUsageExportItem {
	items := make([]dto.SelfUsageExportItem, 0, len(rows))
	for _, row := range rows {
		group := groups[usageExportRowKey(row)]
		requestBilled := row.Async || (group != nil && group.ModelPriceBilled)
		if requestBilled {
			item := baseUsageExportItem(row, granularity, variant)
			item.Type = usageItemRequest
			item.Quantity = float64(row.SuccessCount)
			item.RequestCount = row.RequestCount
			item.SuccessCount = row.SuccessCount
			item.FailureCount = row.FailureCount
			item.OriginalQuota = row.OriginalQuota
			item.Quota = float64(row.Quota)
			items = append(items, item)
			continue
		}
		items = append(items, buildTokenItemsForRow(row, granularity, variant, group)...)
	}
	sortUsageExportItems(items)
	return items
}
