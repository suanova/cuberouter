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
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TestPricingExposesVendorPriceAnchor 锁定供应商定价锚定币种经价目表下发的契约：
// 模型按 vendor_id 继承锚定；无供应商的模型回落到 CNY（站点汇率），
// GetModelPriceAnchor 对未知模型同样返回 CNY，绝不返回空串。
func TestPricingExposesVendorPriceAnchor(t *testing.T) {
	resetPricingEndpointTestTables(t)

	require.NoError(t, DB.Create(&Vendor{
		Id: 1, Name: "usd-vendor", PriceAnchor: VendorPriceAnchorUSD, Status: 1,
	}).Error)
	require.NoError(t, DB.Create(&Vendor{
		Id: 2, Name: "cny-vendor", PriceAnchor: VendorPriceAnchorCNY, Status: 1,
	}).Error)
	insertPricingEndpointChannel(t, 801, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	for _, modelName := range []string{"usd-model", "cny-model", "no-vendor-model"} {
		insertPricingEndpointAbility(t, 801, modelName)
	}
	for _, meta := range []Model{
		{ModelName: "usd-model", VendorID: 1, Status: 1, NameRule: NameRuleExact},
		{ModelName: "cny-model", VendorID: 2, Status: 1, NameRule: NameRuleExact},
	} {
		require.NoError(t, DB.Create(&meta).Error)
	}

	InvalidatePricingCache()
	pricing := pricingByModel(GetPricing())
	require.Contains(t, pricing, "usd-model")
	require.Contains(t, pricing, "cny-model")
	require.Contains(t, pricing, "no-vendor-model")

	require.Equal(t, "USD", pricing["usd-model"].PriceAnchor)
	require.Equal(t, "CNY", pricing["cny-model"].PriceAnchor)
	require.Equal(t, "CNY", pricing["no-vendor-model"].PriceAnchor)

	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
	require.Equal(t, "CNY", GetModelPriceAnchor("unknown-model"))

	vendorAnchors := make(map[string]string)
	for _, vendor := range GetVendors() {
		vendorAnchors[vendor.Name] = vendor.PriceAnchor
	}
	require.Equal(t, "USD", vendorAnchors["usd-vendor"])
	require.Equal(t, "CNY", vendorAnchors["cny-vendor"])
}

func seedPricingAnchorFixture(t *testing.T) {
	t.Helper()
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.Create(&Vendor{
		Id: 1, Name: "usd-vendor", PriceAnchor: VendorPriceAnchorUSD, Status: 1,
	}).Error)
	insertPricingEndpointChannel(t, 802, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 802, "usd-model")
	require.NoError(t, DB.Create(&Model{
		ModelName: "usd-model", VendorID: 1, Status: 1, NameRule: NameRuleExact,
	}).Error)
}

// TestGetModelPriceAnchorObservesPricingTTL 锁定锚定查询同样遵守 1 分钟定价缓存 TTL：
// 命中旧映射不能绕过刷新，否则供应商切换锚定后结算会一直按旧锚定快照。
func TestGetModelPriceAnchorObservesPricingTTL(t *testing.T) {
	seedPricingAnchorFixture(t)
	InvalidatePricingCache()
	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))

	require.NoError(t, DB.Model(&Vendor{}).Where("id = ?", 1).Update("price_anchor", VendorPriceAnchorCNY).Error)
	// TTL 内保留缓存
	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))

	lastGetPricingTime = time.Now().Add(-2 * time.Minute)
	require.Equal(t, "CNY", GetModelPriceAnchor("usd-model"))
}

// TestGetModelPriceAnchorForSnapshotFailsWhenRefreshFails 锁定账本快照用的严格查询：
// 元数据查询失败时必须返回错误，不能沿用上一代缓存锚定（vendor 可能已改锚定）
// 或回落到 CNY；只有查询成功且模型未知时才回落 CNY。
func TestGetModelPriceAnchorForSnapshotFailsWhenRefreshFails(t *testing.T) {
	seedPricingAnchorFixture(t)
	InvalidatePricingCache()
	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"), "预热展示缓存")
	anchor, err := GetModelPriceAnchorForSnapshot("usd-model")
	require.NoError(t, err)
	require.Equal(t, "USD", anchor)

	require.NoError(t, DB.Model(&Vendor{}).Where("id = ?", 1).Update("price_anchor", VendorPriceAnchorCNY).Error)
	InvalidatePricingCache()
	failPreload := true
	callbackName := "test:fail_snapshot_anchor_refresh"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failPreload || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		_ = tx.AddError(errors.New("transient pricing preload failure"))
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

	_, err = GetModelPriceAnchorForSnapshot("usd-model")
	require.Error(t, err, "元数据查询失败不能把上一代 USD 缓存当作当前锚定")
	require.Equal(t, "USD", GetModelPriceAnchor("usd-model"), "展示查询仍沿用上一代缓存")

	failPreload = false
	anchor, err = GetModelPriceAnchorForSnapshot("usd-model")
	require.NoError(t, err)
	require.Equal(t, "CNY", anchor)

	anchor, err = GetModelPriceAnchorForSnapshot("unknown-model")
	require.NoError(t, err)
	require.Equal(t, "CNY", anchor, "刷新成功的未知模型回落 CNY")
}

// TestGetModelPriceAnchorForSnapshotIgnoresStalePricingCache 锁定账本快照不依赖
// 进程内展示缓存：另一节点改了 vendor 锚定后，本进程即使还在 1 分钟 TTL 内也必须
// 按数据库元数据写入新锚定，不能把旧一代缓存冻结进账本。
func TestGetModelPriceAnchorForSnapshotIgnoresStalePricingCache(t *testing.T) {
	seedPricingAnchorFixture(t)
	InvalidatePricingCache()
	require.Equal(t, VendorPriceAnchorUSD, GetModelPriceAnchor("usd-model"), "预热本进程缓存为 USD")

	require.NoError(t, DB.Model(&Vendor{}).Where("id = ?", 1).Update("price_anchor", VendorPriceAnchorCNY).Error)
	require.Equal(t, VendorPriceAnchorUSD, GetModelPriceAnchor("usd-model"), "缓存 TTL 内展示查询保留旧值")

	anchor, err := GetModelPriceAnchorForSnapshot("usd-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorCNY, anchor, "账本快照必须读当前元数据，不能沿用旧缓存")
}

// TestGetModelPriceAnchorForSnapshotResolvesDefaultVendorMetadata 锁定没有 models
// 元数据、但命中默认供应商规则的模型仍能按当前 vendor 行解析锚定（与展示价目表
// 的默认供应商映射一致），不依赖旧缓存；能力停用后仍按已配置的 Ability 解析。
func TestGetModelPriceAnchorForSnapshotResolvesDefaultVendorMetadata(t *testing.T) {
	seedPricingAnchorFixture(t)
	require.NoError(t, DB.Create(&Vendor{
		Id: 3, Name: "OpenAI", PriceAnchor: VendorPriceAnchorUSD, Status: 1,
	}).Error)
	insertPricingEndpointAbility(t, 802, "gpt-unlisted-model")
	InvalidatePricingCache()

	anchor, err := GetModelPriceAnchorForSnapshot("gpt-unlisted-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorUSD, anchor)

	require.NoError(t, DB.Model(&Ability{}).Where("model = ?", "gpt-unlisted-model").Update("enabled", false).Error)
	InvalidatePricingCache()
	anchor, err = GetModelPriceAnchorForSnapshot("gpt-unlisted-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorUSD, anchor, "能力停用不改变已配置模型的 vendor 锚定")

	// 没有配置 Ability、也没有模型元数据的名字不走默认供应商映射，回落 CNY。
	anchor, err = GetModelPriceAnchorForSnapshot("gpt-disabled-unlisted-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorCNY, anchor)
}

// TestGetModelPriceAnchorForSnapshotResolvesDisabledModelMetadata 锁定快照锚定
// 独立于价目表展示可见性：模型被停用/隐藏或渠道能力禁用时仍按 vendor 元数据解析，
// 不能因为展示缓存跳过该模型就回落成 CNY。
func TestGetModelPriceAnchorForSnapshotResolvesDisabledModelMetadata(t *testing.T) {
	seedPricingAnchorFixture(t)

	// 停用模型元数据：价目表不再展示，但快照仍解析到 USD。
	require.NoError(t, DB.Create(&Model{
		ModelName: "disabled-usd-model", VendorID: 1, Status: 0, NameRule: NameRuleExact,
	}).Error)
	// 前缀规则元数据：即使没有启用中的能力，也按规则解析到供应商锚定。
	require.NoError(t, DB.Create(&Model{
		ModelName: "disabled-prefix-", VendorID: 1, Status: 0, NameRule: NameRulePrefix,
	}).Error)
	require.NoError(t, DB.Model(&Model{}).Where("model_name = ?", "usd-model").Update("status", 0).Error)
	InvalidatePricingCache()
	require.NotContains(t, pricingByModel(GetPricing()), "usd-model")

	for _, modelName := range []string{"usd-model", "disabled-usd-model", "disabled-prefix-model"} {
		anchor, err := GetModelPriceAnchorForSnapshot(modelName)
		require.NoError(t, err, modelName)
		require.Equal(t, VendorPriceAnchorUSD, anchor, modelName)
	}

	// 停用能力的可见模型同样不能丢失锚定。
	require.NoError(t, DB.Model(&Model{}).Where("model_name = ?", "usd-model").Update("status", 1).Error)
	require.NoError(t, DB.Model(&Ability{}).Where("model = ?", "usd-model").Update("enabled", false).Error)
	InvalidatePricingCache()
	anchor, err := GetModelPriceAnchorForSnapshot("usd-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorUSD, anchor)

	anchor, err = GetModelPriceAnchorForSnapshot("truly-unknown-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorCNY, anchor)
}

// TestGetModelPriceAnchorForSnapshotOrdersOverlappingRulesByID 锁定重叠匹配规则
// 在价目表缓存与元数据回查两条路径上选出同一锚定：都取 id 最小的规则。数据库
// 无序返回时，缓存预加载不能因为结果顺序不同而选中另一条规则。
func TestGetModelPriceAnchorForSnapshotOrdersOverlappingRulesByID(t *testing.T) {
	seedPricingAnchorFixture(t)
	require.NoError(t, DB.Create(&Vendor{
		Id: 2, Name: "cny-vendor", PriceAnchor: VendorPriceAnchorCNY, Status: 1,
	}).Error)
	insertPricingEndpointAbility(t, 802, "overlap-cache-model")
	require.NoError(t, DB.Create(&Model{
		ModelName: "overlap-", VendorID: 1, Status: 1, NameRule: NameRulePrefix,
	}).Error)
	require.NoError(t, DB.Create(&Model{
		ModelName: "overlap-cache-", VendorID: 2, Status: 1, NameRule: NameRulePrefix,
	}).Error)

	callbackName := "test:reverse_unordered_model_queries"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Model" {
			return
		}
		if _, hasOrder := tx.Statement.Clauses["ORDER BY"]; hasOrder {
			return
		}
		tx.Statement.AddClause(clause.OrderBy{Columns: []clause.OrderByColumn{{
			Column: clause.Column{Name: "id"},
			Desc:   true,
		}}})
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

	InvalidatePricingCache()
	pricing := pricingByModel(GetPricing())
	require.Equal(t, VendorPriceAnchorUSD, pricing["overlap-cache-model"].PriceAnchor, "缓存路径应选择 id 最小的匹配规则")
	require.Equal(t, VendorPriceAnchorUSD, GetModelPriceAnchor("overlap-cache-model"))

	fallbackAnchor, err := GetModelPriceAnchorForSnapshot("overlap-cache-fallback")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorUSD, fallbackAnchor, "元数据回查路径应选择 id 最小的匹配规则")
}

// TestGetModelPriceAnchorForSnapshotPropagatesMetadataLookupFailure 锁定快照查询在
// 展示缓存未命中、回落查元数据时把 DB 错误向上返回，而不是把失败当成未知模型写成 CNY。
func TestGetModelPriceAnchorForSnapshotPropagatesMetadataLookupFailure(t *testing.T) {
	seedPricingAnchorFixture(t)
	require.NoError(t, DB.Create(&Model{
		ModelName: "disabled-usd-model", VendorID: 1, Status: 0, NameRule: NameRuleExact,
	}).Error)
	InvalidatePricingCache()
	anchor, err := GetModelPriceAnchorForSnapshot("usd-model")
	require.NoError(t, err)
	require.Equal(t, VendorPriceAnchorUSD, anchor)

	failLookup := true
	callbackName := "test:fail_snapshot_metadata_lookup"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failLookup || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Model" {
			return
		}
		_ = tx.AddError(errors.New("transient metadata lookup failure"))
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

	_, err = GetModelPriceAnchorForSnapshot("disabled-usd-model")
	require.Error(t, err, "元数据查询失败不能回落成 CNY")
}

// TestGetPricingKeepsCachedAnchorsWhenPreloadFails 锁定价目表重建遇到预加载 DB 错误时
// 不替换已有缓存：否则一次瞬时故障会把所有 USD 锚定当成 CNY 发布并刷新 TTL。
func TestGetPricingKeepsCachedAnchorsWhenPreloadFails(t *testing.T) {
	for _, failingSchema := range []string{"Model", "Vendor"} {
		t.Run(failingSchema, func(t *testing.T) {
			seedPricingAnchorFixture(t)
			InvalidatePricingCache()
			require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))

			failNextQuery := true
			callbackName := "test:fail_preload_" + failingSchema
			require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
				if !failNextQuery || tx.Statement.Schema == nil || tx.Statement.Schema.Name != failingSchema {
					return
				}
				failNextQuery = false
				_ = tx.AddError(errors.New("transient pricing preload failure"))
			}))
			t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

			lastGetPricingTime = time.Now().Add(-2 * time.Minute)
			require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
			pricing := pricingByModel(GetPricing())
			require.Equal(t, "USD", pricing["usd-model"].PriceAnchor)
		})
	}
}

// TestInvalidatePricingCacheKeepsPreviousGeneration 锁定失效语义：InvalidatePricingCache
// 只标记过期，不立即清空已发布缓存；重建预加载失败时上一代价目表/vendor/锚定仍然可用，
// 避免瞬时 DB 故障期间价目表变空或把 USD 锚定回落成 CNY。
func TestInvalidatePricingCacheKeepsPreviousGeneration(t *testing.T) {
	for _, failingSchema := range []string{"Model", "Vendor"} {
		t.Run(failingSchema, func(t *testing.T) {
			seedPricingAnchorFixture(t)
			InvalidatePricingCache()
			require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
			require.Contains(t, pricingByModel(GetPricing()), "usd-model")

			// 模拟 vendor 写入后的失效，随后预加载持续失败：所有读取都必须落在旧一代缓存上。
			InvalidatePricingCache()
			failPreload := true
			callbackName := "test:fail_after_invalidate_" + failingSchema
			require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
				if !failPreload || tx.Statement.Schema == nil || tx.Statement.Schema.Name != failingSchema {
					return
				}
				_ = tx.AddError(errors.New("transient pricing preload failure"))
			}))
			t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

			pricing := pricingByModel(GetPricing())
			require.Equal(t, "USD", pricing["usd-model"].PriceAnchor)
			require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
			vendorAnchors := make(map[string]string)
			for _, vendor := range GetVendors() {
				vendorAnchors[vendor.Name] = vendor.PriceAnchor
			}
			require.Equal(t, "USD", vendorAnchors["usd-vendor"])

			// 故障恢复后下一次读取成功重建，仍然是同一锚定。
			failPreload = false
			require.Equal(t, "USD", GetModelPriceAnchor("usd-model"))
			require.Equal(t, "USD", pricingByModel(GetPricing())["usd-model"].PriceAnchor)
		})
	}
}
