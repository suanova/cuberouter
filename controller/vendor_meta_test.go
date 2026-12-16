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

package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newVendorControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	originalDB, originalLogDB := model.DB, model.LOG_DB
	originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Vendor{}, &model.Model{}, &model.Channel{}, &model.Ability{}, &model.Option{}))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = originalDB, originalLogDB
		common.SetDatabaseTypes(originalMainType, originalLogType)
	})
	return db
}

// TestUpdateVendorMetaKeepsUSDAnchorWhenLookupFails 锁定旧版客户端保存路径的错误处理：
// 查询既有供应商失败（非「记录不存在」）时必须中止，不能把空锚定落到默认 CNY，
// 否则一次瞬时 DB 故障就会把 USD 供应商静默降级，后续结算按错误汇率入账。
func TestUpdateVendorMetaKeepsUSDAnchorWhenLookupFails(t *testing.T) {
	db := newVendorControllerTestDB(t)
	vendor := model.Vendor{Name: "anchor-keep-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, db.Create(&vendor).Error)

	// 只让下一次 vendors 查询失败，模拟瞬时数据库错误；后续查询恢复正常。
	failNextVendorQuery := true
	const callbackName = "test:fail_next_vendor_query"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !failNextVendorQuery || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		failNextVendorQuery = false
		_ = tx.AddError(errors.New("transient vendor lookup failure"))
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/vendor", strings.NewReader(`{"id":`+strconv.Itoa(vendor.Id)+`,"name":"anchor-keep-vendor","status":1}`))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateVendorMeta(context)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), "transient vendor lookup failure")

	var stored model.Vendor
	require.NoError(t, db.First(&stored, vendor.Id).Error)
	assert.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)

	// 故障恢复后再次保存：缺省锚定仍继承既有 USD，而不是回落 CNY。
	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/vendor", strings.NewReader(`{"id":`+strconv.Itoa(vendor.Id)+`,"name":"anchor-keep-vendor","status":1}`))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateVendorMeta(context)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	require.NoError(t, db.First(&stored, vendor.Id).Error)
	assert.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)
}

// TestUpdateVendorMetaOmittedAnchorDoesNotOverwriteStoredAnchor 锁定旧版客户端省略
// price_anchor 时的并发语义：即便读取到了旧值，更新语句也不能把 price_anchor 写回，
// 否则会覆盖另一请求刚保存的新锚定。
func TestUpdateVendorMetaOmittedAnchorDoesNotOverwriteStoredAnchor(t *testing.T) {
	db := newVendorControllerTestDB(t)
	vendor := model.Vendor{Name: "anchor-omit-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, db.Create(&vendor).Error)

	// 模拟读到旧值：第一次查询返回的锚定是 CNY，但库里是另一请求刚写入的 USD。
	staleReadPending := true
	const callbackName = "test:stale_vendor_anchor_read"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if !staleReadPending || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		if loaded, ok := tx.Statement.Dest.(*model.Vendor); ok {
			staleReadPending = false
			loaded.PriceAnchor = model.VendorPriceAnchorCNY
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/vendor", strings.NewReader(`{"id":`+strconv.Itoa(vendor.Id)+`,"name":"anchor-omit-vendor","status":1}`))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateVendorMeta(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Contains(t, recorder.Body.String(), `"price_anchor":"USD"`, "response should return the persisted anchor, not the stale lookup")
	var stored model.Vendor
	require.NoError(t, db.First(&stored, vendor.Id).Error)
	assert.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)
}

// TestVendorMutationsInvalidatePricingCache 锁定供应商写路径会失效定价缓存：
// 创建/修改/删除后，无需等待 1 分钟 TTL，价目表/结算锚定与 vendor 列表立即反映新状态。
func TestVendorMutationsInvalidatePricingCache(t *testing.T) {
	db := newVendorControllerTestDB(t)
	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	model.InvalidatePricingCache()
	t.Cleanup(func() {
		model.InvalidatePricingCache()
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
	})

	vendorAnchor := func(name string) string {
		for _, item := range model.GetVendors() {
			if item.Name == name {
				return item.PriceAnchor
			}
		}
		return ""
	}

	vendor := model.Vendor{Name: "cache-vendor-one", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, db.Create(&vendor).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id: 950, Type: constant.ChannelTypeOpenAI, Key: "cache-channel-key",
		Status: common.ChannelStatusEnabled, Name: "cache-channel", Group: "default", Models: "seed-model",
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", Model: "seed-model", ChannelId: 950, Enabled: true,
	}).Error)
	require.Equal(t, model.VendorPriceAnchorUSD, vendorAnchor("cache-vendor-one"))

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/vendor", strings.NewReader(`{"id":`+strconv.Itoa(vendor.Id)+`,"name":"cache-vendor-one","status":1,"price_anchor":"CNY"}`))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateVendorMeta(context)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Equal(t, model.VendorPriceAnchorCNY, vendorAnchor("cache-vendor-one"))

	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/vendor", strings.NewReader(`{"name":"cache-vendor-two","status":1,"price_anchor":"USD"}`))
	context.Request.Header.Set("Content-Type", "application/json")
	CreateVendorMeta(context)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Equal(t, model.VendorPriceAnchorUSD, vendorAnchor("cache-vendor-two"))

	var created model.Vendor
	require.NoError(t, db.First(&created, "name = ?", "cache-vendor-two").Error)
	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/vendor/"+strconv.Itoa(created.Id), nil)
	context.Params = gin.Params{{Key: "id", Value: strconv.Itoa(created.Id)}}
	DeleteVendorMeta(context)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Empty(t, vendorAnchor("cache-vendor-two"))
}

// TestUpdateVendorMetaFailsResponseWhenReloadFails 锁定响应回读失败的语义：
// 更新已经落库并失效缓存，但回读失败时不能把旧查找值当成已保存锚定返回 success。
func TestUpdateVendorMetaFailsResponseWhenReloadFails(t *testing.T) {
	db := newVendorControllerTestDB(t)
	vendor := model.Vendor{Name: "anchor-reload-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1}
	require.NoError(t, db.Create(&vendor).Error)

	vendorQueries := 0
	const callbackName = "test:fail_vendor_reload"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Vendor" {
			return
		}
		if _, ok := tx.Statement.Dest.(*model.Vendor); !ok {
			return
		}
		vendorQueries++
		if vendorQueries == 2 {
			_ = tx.AddError(errors.New("vendor reload failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/vendor", strings.NewReader(`{"id":`+strconv.Itoa(vendor.Id)+`,"name":"anchor-reload-vendor-updated","status":1}`))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateVendorMeta(context)

	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), "vendor reload failure")

	var stored model.Vendor
	require.NoError(t, db.First(&stored, vendor.Id).Error)
	assert.Equal(t, "anchor-reload-vendor-updated", stored.Name)
	assert.Equal(t, model.VendorPriceAnchorUSD, stored.PriceAnchor)
}
