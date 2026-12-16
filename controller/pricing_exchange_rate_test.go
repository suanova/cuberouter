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
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	pricingRateUSDAnchorModel = "zz-pricing-rate-usd-model"
	pricingRateCNYAnchorModel = "zz-pricing-rate-cny-model"
)

// pricingExchangeRateResponse 断言汇率相关的顶层字段。指针字段刻意不加
// omitempty：字段缺失时反序列化为 nil，便于锁定「字段恒存在」这一契约。
type pricingExchangeRateResponse struct {
	Success                             bool     `json:"success"`
	SiteExchangeRate                    *float64 `json:"site_exchange_rate"`
	OrganizationExchangeRate            *float64 `json:"organization_exchange_rate"`
	OrganizationExchangeRateEffectiveAt *int64   `json:"organization_exchange_rate_effective_at"`
	Data                                struct {
		Pricings []model.Pricing `json:"pricings"`
	} `json:"data"`
}

// setupPricingExchangeRateTestDB 复用整条 GetPricing 链路的建表夹具（用户/组织/
// 上下文/渠道/模型/供应商），补上组织汇率表，并把站点汇率固定为 7.3，测试结束还原。
func setupPricingExchangeRateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupPricingModelDiscountTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.OrganizationExchangeRate{}))

	previousSiteRate := operation_setting.USDExchangeRate
	operation_setting.USDExchangeRate = 7.3
	t.Cleanup(func() {
		operation_setting.USDExchangeRate = previousSiteRate
	})
	return db
}

// seedPricingExchangeRateModels 让一个 USD 锚定和一个 CNY 锚定的模型出现在
// default 分组的价目表里，用于断言条目级 price_anchor 随响应下发。
func seedPricingExchangeRateModels(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&model.Vendor{
		Id: 1, Name: "zz-pricing-rate-usd-vendor", PriceAnchor: model.VendorPriceAnchorUSD, Status: 1,
	}).Error)
	require.NoError(t, db.Create(&model.Vendor{
		Id: 2, Name: "zz-pricing-rate-cny-vendor", PriceAnchor: model.VendorPriceAnchorCNY, Status: 1,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: pricingRateUSDAnchorModel, ChannelId: 1, Enabled: true},
		{Group: "default", Model: pricingRateCNYAnchorModel, ChannelId: 1, Enabled: true},
	}).Error)
	require.NoError(t, db.Create(&[]model.Model{
		{ModelName: pricingRateUSDAnchorModel, VendorID: 1, Status: 1, NameRule: model.NameRuleExact},
		{ModelName: pricingRateCNYAnchorModel, VendorID: 2, Status: 1, NameRule: model.NameRuleExact},
	}).Error)
}

// createPricingExchangeRateOrgUser 建一个处于组织上下文的普通用户。
func createPricingExchangeRateOrgUser(t *testing.T, db *gorm.DB, username string) (model.User, model.Organization) {
	t.Helper()
	user := createPricingTestUser(t, db, username, "personal-group")
	organization := createPricingTestOrganization(t, db, user.Id, username, "org-group")
	require.NoError(t, db.Create(&model.UserAccountContext{
		UserId: user.Id, ContextType: model.AccountContextTypeOrganization, ContextId: organization.Id,
	}).Error)
	return user, organization
}

func insertPricingExchangeRate(t *testing.T, db *gorm.DB, organizationId int, effectiveAt int64, rate *float64) {
	t.Helper()
	require.NoError(t, db.Create(&model.OrganizationExchangeRate{
		OrganizationId: organizationId,
		EffectiveAt:    effectiveAt,
		Rate:           rate,
	}).Error)
}

func decodePricingExchangeRateResponse(t *testing.T, recorder *httptest.ResponseRecorder) pricingExchangeRateResponse {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code)
	var payload pricingExchangeRateResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	return payload
}

// TestPricingExposesOrganizationExchangeRate 组织上下文下价目表要带上组织当前生效
// 的结算汇率和生效时间，站点汇率始终下发；条目级 price_anchor 也随之暴露。
func TestPricingExposesOrganizationExchangeRate(t *testing.T) {
	db := setupPricingExchangeRateTestDB(t)
	seedPricingExchangeRateModels(t, db)
	viewer, organization := createPricingExchangeRateOrgUser(t, db, "pricing-rate-active")

	effectiveAt := common.GetTimestamp() - 3600
	rate := 8.0
	insertPricingExchangeRate(t, db, organization.Id, effectiveAt, &rate)

	payload := decodePricingExchangeRateResponse(t, performGetPricingRequest(t, viewer.Id))

	require.NotNil(t, payload.SiteExchangeRate)
	require.Equal(t, 7.3, *payload.SiteExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRate)
	require.Equal(t, 8.0, *payload.OrganizationExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRateEffectiveAt)
	require.Equal(t, effectiveAt, *payload.OrganizationExchangeRateEffectiveAt)

	byName := pricingByModelName(payload.Data.Pricings)
	require.Contains(t, byName, pricingRateUSDAnchorModel)
	require.Contains(t, byName, pricingRateCNYAnchorModel)
	require.Equal(t, model.VendorPriceAnchorUSD, byName[pricingRateUSDAnchorModel].PriceAnchor)
	require.Equal(t, model.VendorPriceAnchorCNY, byName[pricingRateCNYAnchorModel].PriceAnchor)
}

// TestPricingOrganizationRateFollowsSiteWhenNull rate 为 NULL 的生效行表示组织
// 主动回到站点汇率：organization_exchange_rate 下发 0（无覆盖），生效时间也归零；
// 条目级 price_anchor 不受影响。
func TestPricingOrganizationRateFollowsSiteWhenNull(t *testing.T) {
	db := setupPricingExchangeRateTestDB(t)
	seedPricingExchangeRateModels(t, db)
	viewer, organization := createPricingExchangeRateOrgUser(t, db, "pricing-rate-null")

	insertPricingExchangeRate(t, db, organization.Id, common.GetTimestamp()-3600, nil)

	payload := decodePricingExchangeRateResponse(t, performGetPricingRequest(t, viewer.Id))

	require.NotNil(t, payload.OrganizationExchangeRate)
	require.Equal(t, 0.0, *payload.OrganizationExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRateEffectiveAt)
	require.Zero(t, *payload.OrganizationExchangeRateEffectiveAt)

	byName := pricingByModelName(payload.Data.Pricings)
	require.Contains(t, byName, pricingRateUSDAnchorModel)
	require.Equal(t, model.VendorPriceAnchorUSD, byName[pricingRateUSDAnchorModel].PriceAnchor)
}

// TestPricingWithoutOrganizationContextHasNoOverride 个人上下文没有组织汇率可言，
// 字段仍须以 0 出现（0 = 跟随站点汇率），站点汇率照常下发。
func TestPricingWithoutOrganizationContextHasNoOverride(t *testing.T) {
	db := setupPricingExchangeRateTestDB(t)
	seedPricingExchangeRateModels(t, db)
	viewer := createPricingTestUser(t, db, "pricing-rate-personal", "default")

	payload := decodePricingExchangeRateResponse(t, performGetPricingRequest(t, viewer.Id))

	require.NotNil(t, payload.SiteExchangeRate)
	require.Equal(t, 7.3, *payload.SiteExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRate)
	require.Equal(t, 0.0, *payload.OrganizationExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRateEffectiveAt)
	require.Zero(t, *payload.OrganizationExchangeRateEffectiveAt)
}

// TestPricingFallsBackToFiniteSiteRate 已存的站点汇率配置可能是 NaN/Inf，
// 价目表响应必须回落到有限默认值 7.3，不能因为 JSON 无法序列化非有限数而整体失败。
func TestPricingFallsBackToFiniteSiteRate(t *testing.T) {
	db := setupPricingExchangeRateTestDB(t)
	seedPricingExchangeRateModels(t, db)
	viewer := createPricingTestUser(t, db, "pricing-rate-invalid-site", "default")

	for _, invalidRate := range []float64{math.NaN(), math.Inf(1), -1} {
		operation_setting.USDExchangeRate = invalidRate
		payload := decodePricingExchangeRateResponse(t, performGetPricingRequest(t, viewer.Id))
		require.NotNil(t, payload.SiteExchangeRate)
		require.Equal(t, 7.3, *payload.SiteExchangeRate)
	}
}

// TestPricingIgnoresFutureOrganizationRate 预约生效的未来汇率不能提前成为当前汇率：
// 请求时刻没有已生效行，下发 0/0。
func TestPricingIgnoresFutureOrganizationRate(t *testing.T) {
	db := setupPricingExchangeRateTestDB(t)
	seedPricingExchangeRateModels(t, db)
	viewer, organization := createPricingExchangeRateOrgUser(t, db, "pricing-rate-future")

	futureRate := 9.9
	insertPricingExchangeRate(t, db, organization.Id, common.GetTimestamp()+3600, &futureRate)

	payload := decodePricingExchangeRateResponse(t, performGetPricingRequest(t, viewer.Id))

	require.NotNil(t, payload.OrganizationExchangeRate)
	require.Equal(t, 0.0, *payload.OrganizationExchangeRate)
	require.NotNil(t, payload.OrganizationExchangeRateEffectiveAt)
	require.Zero(t, *payload.OrganizationExchangeRateEffectiveAt)
}
