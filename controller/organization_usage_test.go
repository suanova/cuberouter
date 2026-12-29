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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newOrganizationUsageControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	origDB, origLog := model.DB, model.LOG_DB
	origOptions := common.OptionMap
	origRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.OptionMap = map[string]string{model.LogUsageBackfillDoneOption: "true"}
	common.RedisEnabled = false
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Log{},
		&model.Task{},
		&model.Midjourney{},
		&model.Token{},
		&model.Ability{},
		&model.Organization{},
		&model.OrganizationMember{},
		&model.OrganizationDisableRecord{},
		&model.Model{},
	))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = origDB, origLog
		common.OptionMap = origOptions
		common.RedisEnabled = origRedis
	})
	return db
}

func seedOrganizationUsageController(t *testing.T) int64 {
	t.Helper()
	db := model.DB
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&model.User{
		Id: 101, Username: "alice", DisplayName: "Alice Chen", AffCode: "alice",
		Status: common.UserStatusEnabled, Role: common.RoleCommonUser,
	}).Error)
	require.NoError(t, db.Create(&model.Organization{
		Id: 9, Name: "Acme", Slug: "acme", Status: model.OrganizationStatusActive, OwnerUserId: 101,
	}).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{
		OrganizationId: 9, UserId: 101, Role: model.OrganizationRoleOwner, Status: model.OrganizationMemberStatusActive,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 1, UserId: 101, Name: "team-key", Key: "sk-team",
		ScopeType: model.TokenScopeOrganization, OrganizationId: 9,
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice Chen",
		Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: ts,
		BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9,
		OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o",
		RequestId: "usage-1", PromptTokens: 10, CompletionTokens: 5, Quota: 25,
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice Chen",
		Type: model.LogTypeUsageFailure, UsageSource: model.LogUsageSourceText, Outcome: model.UsageOutcomeFailed, CreatedAt: ts,
		BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9,
		OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o",
		RequestId: "usage-2",
	}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{TaskID: "task-ok", UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Status: model.TaskStatusSuccess, Quota: 40, DiscountRatio: 0.8, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "task-fail", UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Status: model.TaskStatusFailure, Quota: 30, DiscountRatio: 0.8, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "task-running", UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Status: model.TaskStatusInProgress, Quota: 99, DiscountRatio: 0.8, SubmitTime: ts, Properties: model.Properties{OriginModelName: "wan3.0-video"}},
	}).Error)
	require.NoError(t, db.Create(&[]model.Midjourney{
		{UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Action: "IMAGINE", Status: "SUCCESS", Quota: 50, DiscountRatio: 0.5, SubmitTime: ts * 1000},
		{UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Action: "IMAGINE", Status: "FAILURE", Quota: 30, DiscountRatio: 0.5, SubmitTime: ts * 1000},
		{UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice Chen", BillingAccountType: model.AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Action: "IMAGINE", Status: "IN_PROGRESS", Quota: 10, DiscountRatio: 0.5, SubmitTime: ts * 1000},
	}).Error)
	return ts
}

func organizationUsageRequest(t *testing.T, rawURL string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, rawURL, nil)
	c.Params = gin.Params{{Key: "id", Value: "9"}}
	c.Set("id", 101)
	common.SetContextKey(c, constant.ContextKeyOrganizationAccessMode, service.OrganizationAccessModeManagement)
	return c, rec
}

func TestGetOrganizationUsageControllerReturnsAggregatedRows(t *testing.T) {
	newOrganizationUsageControllerTestDB(t)
	seedOrganizationUsageController(t)

	c, rec := organizationUsageRequest(t, "/api/organizations/9/usage?start=2026-11-03&end=2026-11-03")
	GetOrganizationUsage(c)

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `"total":3`)
	assert.Contains(t, body, `"responsible_name":"Alice Chen"`)
	assert.Contains(t, body, `"models":["gpt-4o","mj_imagine","wan3.0-video"]`)
	assert.Contains(t, body, `"tokens":[`)
	assert.Contains(t, body, `"original_quota":50`)
	assert.Contains(t, body, `"discount_rate":0.8`)

	var envelope struct {
		Success bool                      `json:"success"`
		Data    dto.OrganizationUsageData `json:"data"`
	}
	require.NoError(t, common.Unmarshal([]byte(body), &envelope))
	require.True(t, envelope.Success)
	data := envelope.Data
	assert.Equal(t, 3, data.Rows.Total)
	assert.Equal(t, 6, data.Totals.RequestCount)
	assert.Equal(t, 3, data.Totals.SuccessCount)
	assert.Equal(t, 3, data.Totals.FailureCount)
	assert.Equal(t, data.Totals.RequestCount, data.Totals.SuccessCount+data.Totals.FailureCount)
	assert.Equal(t, 115, data.Totals.Quota)
	byModel := make(map[string]dto.SelfUsageRow, len(data.Rows.Items))
	for _, row := range data.Rows.Items {
		assert.Equal(t, row.RequestCount, row.SuccessCount+row.FailureCount, row.ModelName)
		byModel[row.ModelName] = row
	}
	text := byModel["gpt-4o"]
	assert.Equal(t, 2, text.RequestCount)
	assert.Equal(t, 1, text.SuccessCount)
	assert.Equal(t, 1, text.FailureCount)
	assert.Equal(t, 25, text.Quota)
	assert.InDelta(t, 25.0, text.OriginalQuota, 1e-9)
	assert.InDelta(t, 1.0, text.DiscountRate, 1e-9)
	video := byModel["wan3.0-video"]
	assert.Equal(t, 2, video.RequestCount)
	assert.Equal(t, 1, video.SuccessCount)
	assert.Equal(t, 1, video.FailureCount)
	assert.Equal(t, 40, video.Quota)
	assert.InDelta(t, 50.0, video.OriginalQuota, 1e-9)
	assert.InDelta(t, 0.8, video.DiscountRate, 1e-9)
	image := byModel["mj_imagine"]
	assert.Equal(t, 2, image.RequestCount)
	assert.Equal(t, 1, image.SuccessCount)
	assert.Equal(t, 1, image.FailureCount)
	assert.Equal(t, 50, image.Quota)
	assert.InDelta(t, 100.0, image.OriginalQuota, 1e-9)
	assert.InDelta(t, 0.5, image.DiscountRate, 1e-9)
}

func TestGetOrganizationUsageControllerRejectsMalformedFilters(t *testing.T) {
	newOrganizationUsageControllerTestDB(t)
	seedOrganizationUsageController(t)

	c, rec := organizationUsageRequest(t, "/api/organizations/9/usage?start=2026-11-03&end=2026-11-03&token_id=102oops")
	GetOrganizationUsage(c)

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `"success":false`)
	assert.Contains(t, body, "invalid token_id")
	assert.NotContains(t, body, `"rows"`)
}

func TestExportOrganizationUsageControllerGroupsByHour(t *testing.T) {
	newOrganizationUsageControllerTestDB(t)
	seedOrganizationUsageController(t)

	c, rec := organizationUsageRequest(t, "/api/organizations/9/usage/export?start=2026-11-03&end=2026-11-03&granularity=hour")
	ExportOrganizationUsage(c)

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `"granularity":"hour"`)
	assert.Contains(t, body, `"date":"2026-11-03 10:00"`)
	assert.Contains(t, body, `"responsible_name":"Alice Chen"`)
}
