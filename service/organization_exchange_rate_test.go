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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func pinOrganizationExchangeRateClock(t *testing.T, now *int64) {
	t.Helper()
	original := organizationExchangeRateNow
	organizationExchangeRateNow = func() int64 { return *now }
	t.Cleanup(func() { organizationExchangeRateNow = original })
}

// createExchangeRateTestOrg 建一个 owner（组织创建者）+ 普通成员的组织，并额外建一个平台管理员。
// owner 的 owner 角色由 organization.owner_user_id 决定，不靠成员行里的 role 值。
func createExchangeRateTestOrg(t *testing.T) (owner, member, platformAdmin model.User, organization *model.Organization) {
	t.Helper()
	setupServiceTestDB(t)
	owner = createServiceTestUser(t, "exchange-rate-owner", common.RoleCommonUser)
	organization, err := CreateOrganization(owner.Id, CreateOrganizationRequest{Name: "Exchange Rate Org"})
	require.NoError(t, err)
	member = createServiceTestUser(t, "exchange-rate-member", common.RoleCommonUser)
	require.NoError(t, model.DB.Create(&model.OrganizationMember{OrganizationId: organization.Id, UserId: member.Id, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)
	platformAdmin = createServiceTestUser(t, "exchange-rate-platform-admin", common.RoleAdminUser)
	return owner, member, platformAdmin, organization
}

func exchangeRatePtr(rate float64) *float64 {
	return &rate
}

// TestUpdateOrganizationExchangeRateFollowsSiteWithNull 覆盖 rate 为 NULL 的语义：
// 该行从生效时刻起跟随站点汇率（阻断继承更早的自定义汇率），且同一
// (organization_id, effective_at) 的重复提交按 upsert 收敛成一行。
func TestUpdateOrganizationExchangeRateFollowsSiteWithNull(t *testing.T) {
	owner, _, _, organization := createExchangeRateTestOrg(t)
	now := common.GetTimestamp()
	firstEffectiveAt := now + 3600
	secondEffectiveAt := now + 7200

	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &firstEffectiveAt}))

	row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, firstEffectiveAt)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.NotNil(t, row.Rate)
	require.Equal(t, 8.0, *row.Rate)
	require.Equal(t, owner.Id, row.CreatedBy, "写入人必须落库")

	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{EffectiveAt: &secondEffectiveAt}))

	resolved, err := ResolveOrganizationExchangeRateAt(organization.Id, secondEffectiveAt)
	require.NoError(t, err)
	require.Nil(t, resolved, "rate 为 NULL 的行表示从该时刻起跟随站点汇率")

	resolved, err = ResolveOrganizationExchangeRateAt(organization.Id, firstEffectiveAt)
	require.NoError(t, err)
	require.NotNil(t, resolved)
	require.Equal(t, 8.0, *resolved)

	// 同一生效时间的重复提交不能新增行，只把该行改写为新汇率。
	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.5), EffectiveAt: &firstEffectiveAt}))
	var rows int64
	require.NoError(t, model.DB.Model(&model.OrganizationExchangeRate{}).Where("organization_id = ?", organization.Id).Count(&rows).Error)
	require.EqualValues(t, 2, rows)
	row, err = model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, firstEffectiveAt)
	require.NoError(t, err)
	require.Equal(t, 8.5, *row.Rate)

	// 覆盖写要留下旧值快照：审计 before/after 各带一份 {effective_at, rate}。
	var audit model.OrganizationAuditLog
	require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionExchangeRateUpdate).Order("id desc").First(&audit).Error)
	var beforeData, afterData map[string]any
	require.NoError(t, common.UnmarshalJsonStr(audit.BeforeData, &beforeData))
	require.NoError(t, common.UnmarshalJsonStr(audit.AfterData, &afterData))
	require.EqualValues(t, firstEffectiveAt, beforeData["effective_at"])
	require.Equal(t, 8.0, beforeData["rate"])
	require.EqualValues(t, firstEffectiveAt, afterData["effective_at"])
	require.Equal(t, 8.5, afterData["rate"])
}

// TestUpdateOrganizationExchangeRateRejectsZeroAndPast 覆盖写入校验：越界/非有限汇率、
// 非法生效时间、组织管理员回填过去时间都必须被拒绝且不落库、不写审计；
// 平台管理员回填历史是纠错路径，必须成功并留下审计。
func TestUpdateOrganizationExchangeRateRejectsZeroAndPast(t *testing.T) {
	owner, _, platformAdmin, organization := createExchangeRateTestOrg(t)
	now := common.GetTimestamp()
	future := now + 3600

	for _, rate := range []float64{0, -1.5, 1000.5, math.NaN(), math.Inf(1)} {
		err := UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(rate), EffectiveAt: &future})
		require.ErrorIs(t, err, ErrOrganizationExchangeRateRange, "rate %v 必须被拒绝", rate)
	}
	invalidTime := int64(0)
	require.ErrorIs(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &invalidTime}), ErrOrganizationExchangeRateTime)

	past := now - 60
	require.ErrorIs(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &past}), ErrOrganizationExchangeRatePast)
	var rows int64
	require.NoError(t, model.DB.Model(&model.OrganizationExchangeRate{}).Where("organization_id = ?", organization.Id).Count(&rows).Error)
	require.Zero(t, rows, "被拒绝的写入不落库")
	require.Zero(t, countOrganizationAuditRows(t, organization.Id, organizationAuditActionExchangeRateUpdate), "被拒绝的写入不写审计")

	require.NoError(t, UpdateOrganizationExchangeRate(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &past}))
	require.EqualValues(t, 1, countOrganizationAuditRows(t, organization.Id, organizationAuditActionExchangeRateUpdate))
	row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, past)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 8.0, *row.Rate)

	var audit model.OrganizationAuditLog
	require.NoError(t, model.DB.Where("organization_id = ? AND action_type = ?", organization.Id, organizationAuditActionExchangeRateUpdate).First(&audit).Error)
	require.Equal(t, organizationAuditOperatorRolePlatformAdmin, audit.OperatorRole)
	require.Empty(t, audit.BeforeData, "新增行的 before 为空快照")
	var afterData map[string]any
	require.NoError(t, common.UnmarshalJsonStr(audit.AfterData, &afterData))
	require.EqualValues(t, past, afterData["effective_at"])
	require.Equal(t, 8.0, afterData["rate"])
}

// TestUpdateOrganizationExchangeRateRejectsEditingEffectiveRow 覆盖已生效行的只读规则：
// 组织管理员不能覆盖已生效（effective_at <= now）的行（含同一秒内的重复提交），
// 平台管理员仍可覆盖历史行做纠错。
func TestUpdateOrganizationExchangeRateRejectsEditingEffectiveRow(t *testing.T) {
	owner, _, platformAdmin, organization := createExchangeRateTestOrg(t)
	clock := int64(1000)
	pinOrganizationExchangeRateClock(t, &clock)
	now := clock
	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &now}))

	err := UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.5), EffectiveAt: &now})
	require.ErrorIs(t, err, ErrOrganizationExchangeRateEffective)
	row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, now)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 8.0, *row.Rate, "被拒绝的覆盖不能改写已生效的汇率")

	// 平台管理员仍可覆盖历史行做纠错。
	require.NoError(t, UpdateOrganizationExchangeRate(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.5), EffectiveAt: &now}))
	row, err = model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, now)
	require.NoError(t, err)
	require.Equal(t, 8.5, *row.Rate)
}

// TestUpdateOrganizationExchangeRateRechecksClockAfterLockWait 锁定锁等待后的时间复核：
// 请求开始时 101 还是未来时间，但等锁期间时钟推进到 102 后，不能再把 101 的已生效行改掉。
func TestUpdateOrganizationExchangeRateRechecksClockAfterLockWait(t *testing.T) {
	owner, _, _, organization := createExchangeRateTestOrg(t)
	clock := int64(1000)
	pinOrganizationExchangeRateClock(t, &clock)
	future := int64(1001)
	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &future}))

	const callbackName = "test:advance_exchange_rate_clock_on_lock"
	advanced := false
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if advanced || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "OrganizationExchangeRate" {
			return
		}
		advanced = true
		clock = 1002
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })

	err := UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.5), EffectiveAt: &future})
	require.ErrorIs(t, err, ErrOrganizationExchangeRatePast)
	row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, future)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 8.0, *row.Rate, "等锁期间已生效的行不能再被修改")
}

// TestUpdateOrganizationExchangeRateRejectsDemotedPlatformAdmin 锁定平台管理员豁免
// 必须读取事务内的最新平台角色：事务开始前还是 admin、等待组织锁期间被降级为
// 普通用户且仍是组织 owner 的人，不能继续享受回填/覆盖历史行的豁免。
func TestUpdateOrganizationExchangeRateRejectsDemotedPlatformAdmin(t *testing.T) {
	demoteOnOrganizationLock := func(t *testing.T, ownerId int) {
		t.Helper()
		organizationQueries := 0
		const callbackName = "test:demote_platform_admin_on_org_lock"
		require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
			if tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Organization" {
				return
			}
			organizationQueries++
			if organizationQueries != 2 {
				return
			}
			if err := tx.Session(&gorm.Session{NewDB: true}).Model(&model.User{}).
				Where("id = ?", ownerId).Update("role", common.RoleCommonUser).Error; err != nil {
				_ = tx.AddError(err)
			}
		}))
		t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })
	}

	t.Run("past effective time", func(t *testing.T) {
		owner, _, _, organization := createExchangeRateTestOrg(t)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", owner.Id).Update("role", common.RoleAdminUser).Error)
		clock := int64(2000)
		pinOrganizationExchangeRateClock(t, &clock)
		past := int64(1900)
		demoteOnOrganizationLock(t, owner.Id)

		err := UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &past})
		require.ErrorIs(t, err, ErrOrganizationExchangeRatePast)
		var rows int64
		require.NoError(t, model.DB.Model(&model.OrganizationExchangeRate{}).Where("organization_id = ?", organization.Id).Count(&rows).Error)
		require.Zero(t, rows)
	})

	t.Run("overwrite effective row", func(t *testing.T) {
		owner, _, _, organization := createExchangeRateTestOrg(t)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", owner.Id).Update("role", common.RoleAdminUser).Error)
		clock := int64(2000)
		pinOrganizationExchangeRateClock(t, &clock)
		effectiveAt := int64(2000)
		require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &effectiveAt}))
		demoteOnOrganizationLock(t, owner.Id)

		err := UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.5), EffectiveAt: &effectiveAt})
		require.ErrorIs(t, err, ErrOrganizationExchangeRateEffective)
		row, err := model.FindOrganizationExchangeRateByEffectiveAt(organization.Id, effectiveAt)
		require.NoError(t, err)
		require.NotNil(t, row)
		require.Equal(t, 8.0, *row.Rate)
	})
}

// TestUpdateOrganizationExchangeRatePermission 覆盖能力矩阵：普通成员没有写能力；
// owner 走管理面、平台管理员走 admin 面都能写；能力位同时体现在 actor 上。
func TestUpdateOrganizationExchangeRatePermission(t *testing.T) {
	owner, member, platformAdmin, organization := createExchangeRateTestOrg(t)
	future := common.GetTimestamp() + 3600
	request := UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &future}

	require.ErrorContains(t, UpdateOrganizationExchangeRate(member.Id, organization.Id, OrganizationAccessModeWorkspace, request), "permission denied")
	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, request))
	require.NoError(t, UpdateOrganizationExchangeRate(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, request))

	memberActor, err := GetOrganizationActorContextForAccessMode(member.Id, organization.Id, OrganizationAccessModeWorkspace, true)
	require.NoError(t, err)
	require.False(t, memberActor.Capabilities.CanManageOrganizationExchangeRate)
	ownerActor, err := GetOrganizationActorContextForAccessMode(owner.Id, organization.Id, OrganizationAccessModeManagement, true)
	require.NoError(t, err)
	require.True(t, ownerActor.Capabilities.CanManageOrganizationExchangeRate)
	platformAdminActor, err := GetOrganizationActorContextForAccessMode(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, true)
	require.NoError(t, err)
	require.True(t, platformAdminActor.Capabilities.CanManageOrganizationExchangeRate)
}

// TestGetOrganizationExchangeRateHistory 覆盖读取：历史按生效时间升序、未来行标记
// Scheduled、当前生效汇率取 effective_at <= now 的最新一行；普通成员只读可用。
func TestGetOrganizationExchangeRateHistory(t *testing.T) {
	owner, member, platformAdmin, organization := createExchangeRateTestOrg(t)
	now := common.GetTimestamp()
	past := now - 3600
	future := now + 3600
	require.NoError(t, UpdateOrganizationExchangeRate(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.0), EffectiveAt: &past}))
	require.NoError(t, UpdateOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement, UpdateOrganizationExchangeRateRequest{Rate: exchangeRatePtr(8.2), EffectiveAt: &future}))

	view, err := GetOrganizationExchangeRate(owner.Id, organization.Id, OrganizationAccessModeManagement)

	require.NoError(t, err)
	require.Equal(t, operation_setting.USDExchangeRate, view.SiteExchangeRate)
	require.NotNil(t, view.ConfiguredRate)
	require.Equal(t, 8.0, *view.ConfiguredRate)
	require.Equal(t, 8.0, view.EffectiveRate, "未来生效的行在生效前不参与解析")
	require.Equal(t, past, view.EffectiveAt)
	require.Len(t, view.History, 2)
	require.Equal(t, past, view.History[0].EffectiveAt)
	require.False(t, view.History[0].Scheduled)
	require.Equal(t, future, view.History[1].EffectiveAt)
	require.True(t, view.History[1].Scheduled)

	// rate 为 NULL 的行成为当前生效行后：configured_rate 回到 nil，effective_rate 回到站点汇率。
	nullEffectiveAt := now - 1800
	require.NoError(t, UpdateOrganizationExchangeRate(platformAdmin.Id, organization.Id, OrganizationAccessModeAdmin, UpdateOrganizationExchangeRateRequest{EffectiveAt: &nullEffectiveAt}))

	view, err = GetOrganizationExchangeRate(member.Id, organization.Id, OrganizationAccessModeWorkspace)

	require.NoError(t, err, "普通成员沿用 view_organization 可读")
	require.Nil(t, view.ConfiguredRate)
	require.Equal(t, operation_setting.USDExchangeRate, view.EffectiveRate)
	require.Equal(t, nullEffectiveAt, view.EffectiveAt)
	require.Len(t, view.History, 3)
}
