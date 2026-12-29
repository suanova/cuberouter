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
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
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
	Lines                map[string]*usageExportAccumulator
	ModelPriceBilled     bool
	RequestSuccessCount  int
	RequestFailureCount  int
	FailureOnlyCount     int
	RequestOriginalQuota decimal.Decimal
	RequestQuota         decimal.Decimal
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

func usageExportAllowedKeys(rows []usageRow) map[usageRowKey]struct{} {
	keys := make(map[usageRowKey]struct{}, len(rows))
	for _, row := range rows {
		keys[usageExportRowKey(row)] = struct{}{}
	}
	return keys
}

func collectUsageExportTokenGroups(
	stream func(func(model.UsageExportLogRow) error) error,
	resolver *ModelTypeResolver,
	bucketSeconds int64,
	allowedKeys map[usageRowKey]struct{},
) (map[usageRowKey]*usageExportTokenGroup, error) {
	groups := make(map[usageRowKey]*usageExportTokenGroup)
	ensureGroup := func(key usageRowKey) *usageExportTokenGroup {
		group := groups[key]
		if group == nil {
			group = newUsageExportTokenGroup()
			groups[key] = group
		}
		return group
	}
	err := stream(func(log model.UsageExportLogRow) error {
		if log.UsageSource != model.LogUsageSourceText {
			return nil
		}
		key := usageExportKeyForLog(log, resolver, bucketSeconds)
		if allowedKeys != nil {
			if _, ok := allowedKeys[key]; !ok {
				return nil
			}
		}
		if log.Type == model.LogTypeConsume {
			group := ensureGroup(key)
			settleFailed := isSettleFailedLog(log.Other)
			if isModelPriceLog(log.Other) {
				group.ModelPriceBilled = true
				if log.Outcome == model.UsageOutcomeFailed {
					group.RequestFailureCount++
				} else {
					group.RequestSuccessCount++
				}
				if !settleFailed {
					discount := model.NormalizeDiscountRatio(log.DiscountRatio)
					quota := decimal.NewFromInt(int64(log.Quota))
					group.RequestQuota = group.RequestQuota.Add(quota)
					group.RequestOriginalQuota = group.RequestOriginalQuota.Add(quota.Div(decimal.NewFromFloat(discount)))
				}
				return nil
			}
			if settleFailed {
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
		}
		if log.Outcome == model.UsageOutcomeFailed && (log.Type == model.LogTypeError || log.Type == model.LogTypeUsageFailure) {
			ensureGroup(key).FailureOnlyCount++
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
	targetOriginal decimal.Decimal,
	targetQuota decimal.Decimal,
	allowCostFallback bool,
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

	if !allowCostFallback || (targetOriginal.IsZero() && targetQuota.IsZero()) {
		return nil
	}
	item := baseUsageExportItem(row, granularity, variant)
	if row.RequestCount == 0 {
		item.Type = usageItemFee
	} else {
		item.Type = usageItemOther
	}
	item.Quantity = 1
	item.OriginalQuota = targetOriginal.InexactFloat64()
	item.Quota = targetQuota.InexactFloat64()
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

func usageModelIsRequestBilled(modelName string) bool {
	for _, pricing := range model.GetPricing() {
		if pricing.ModelName != modelName {
			continue
		}
		if len(pricing.BillingUsageSchema) > 0 {
			return true
		}
		if strings.TrimSpace(pricing.BillingExpr) != "" && len(billingexpr.UsedUsageKeys(pricing.BillingExpr)) > 0 {
			return true
		}
		if pricing.VideoPrices != nil || pricing.ImagePrices != nil {
			return true
		}
		return pricing.QuotaType == 1 && pricing.ModelPrice > 0
	}
	return false
}

func isRequestBilledFailureOnlyGroup(row usageRow) bool {
	if row.RequestCount <= 0 || row.SuccessCount > 0 || row.OriginalQuota != 0 ||
		row.Quota != 0 || row.PromptTokens+row.CompletionTokens > 0 {
		return false
	}
	if row.Type == ModelUsageTypeVideo {
		return true
	}
	if strings.HasPrefix(row.ModelName, "mj_") || row.ModelName == "swap_face" {
		return true
	}
	return usageModelIsRequestBilled(row.ModelName)
}

func buildMixedUsageExportItems(
	row usageRow,
	granularity string,
	variant usageExportVariant,
	group *usageExportTokenGroup,
) []dto.SelfUsageExportItem {
	requestSuccess := row.AsyncSuccessCount + group.RequestSuccessCount
	requestFailure := row.AsyncFailureCount + group.RequestFailureCount + group.FailureOnlyCount
	if requestSuccess > row.SuccessCount {
		requestSuccess = row.SuccessCount
	}
	if requestFailure > row.FailureCount {
		requestFailure = row.FailureCount
	}

	tokenOriginalSum := decimal.Zero
	tokenQuotaSum := decimal.Zero
	tokenQuantity := 0.0
	for _, acc := range group.Lines {
		if acc.Quantity <= 0 {
			continue
		}
		tokenOriginalSum = tokenOriginalSum.Add(acc.OriginalQuota)
		tokenQuotaSum = tokenQuotaSum.Add(acc.Quota)
		tokenQuantity += acc.Quantity
	}

	quantities := []float64{float64(requestSuccess), tokenQuantity}
	totalQuantity := float64(requestSuccess) + tokenQuantity
	targetOriginal := decimal.NewFromFloat(row.OriginalQuota)
	targetQuota := decimal.NewFromFloat(float64(row.Quota))
	requestOriginal := decimal.NewFromFloat(row.AsyncOriginalQuota).Add(group.RequestOriginalQuota)
	requestQuota := decimal.NewFromInt(int64(row.AsyncQuota)).Add(group.RequestQuota)
	originalParts := allocateReconciled(
		targetOriginal,
		[]decimal.Decimal{requestOriginal, tokenOriginalSum},
		quantities,
		totalQuantity,
	)
	quotaParts := allocateReconciled(
		targetQuota,
		[]decimal.Decimal{requestQuota, tokenQuotaSum},
		quantities,
		totalQuantity,
	)

	requestItem := baseUsageExportItem(row, granularity, variant)
	requestItem.Type = usageItemRequest
	requestItem.Quantity = float64(requestSuccess)
	requestItem.RequestCount = requestSuccess + requestFailure
	requestItem.SuccessCount = requestSuccess
	requestItem.FailureCount = requestFailure
	requestItem.OriginalQuota = originalParts[0].InexactFloat64()
	requestItem.Quota = quotaParts[0].InexactFloat64()

	items := []dto.SelfUsageExportItem{requestItem}
	items = append(items, buildTokenItemsForRow(
		row, granularity, variant, group, originalParts[1], quotaParts[1], false,
	)...)
	return items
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
		requestBilled := row.AsyncRequestCount > 0 || (group != nil && group.ModelPriceBilled) || isRequestBilledFailureOnlyGroup(row)
		if requestBilled {
			if group != nil && len(group.Lines) > 0 {
				items = append(items, buildMixedUsageExportItems(row, granularity, variant, group)...)
				continue
			}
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
		targetOriginal := decimal.NewFromFloat(row.OriginalQuota)
		targetQuota := decimal.NewFromFloat(float64(row.Quota))
		items = append(items, buildTokenItemsForRow(
			row, granularity, variant, group, targetOriginal, targetQuota, true,
		)...)
	}
	sortUsageExportItems(items)
	return items
}
