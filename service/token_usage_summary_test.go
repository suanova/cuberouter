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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestGetSelfTokenUsageSummaryMergesAllSources(t *testing.T) {
	db := newSelfUsageTestDB(t)
	now := common.GetTimestamp()
	todayStart := model.LocalDayStartSeconds(now)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000, AffCode: "u7"}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 11, UserId: 7, Key: "k11", Name: "k11", ScopeType: model.TokenScopePersonal}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{TokenId: 11, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 11, ActorUserId: 7, Type: model.LogTypeRefund, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 20},
		{TokenId: 11, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: todayStart - 10*86400, ModelName: "gpt-4o", Quota: 200},
	}).Error)
	require.NoError(t, db.Create(&model.Task{
		TaskID: "t1", TokenId: 11, UserId: 7, ActorUserId: 7, Status: model.TaskStatusSuccess,
		SubmitTime: now, Quota: 40,
	}).Error)
	require.NoError(t, db.Create(&model.Midjourney{
		TokenId: 11, UserId: 7, ActorUserId: 7, Status: "SUCCESS",
		SubmitTime: now * 1000, Quota: 30,
	}).Error)

	items, err := GetSelfTokenUsageSummary(7, []int{11})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, 11, items[0].TokenID)
	require.Equal(t, 150, items[0].TodayQuota)
	require.Equal(t, 350, items[0].Last30dQuota)
}

func TestGetSelfTokenUsageSummaryDropsInvisibleTokensAndZeroFillsVisible(t *testing.T) {
	db := newSelfUsageTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000, AffCode: "u7"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 8, Username: "u8", Quota: 1000, AffCode: "u8"}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 11, UserId: 7, Key: "k11", Name: "k11", ScopeType: model.TokenScopePersonal}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 22, UserId: 8, Key: "k22", Name: "k22", ScopeType: model.TokenScopePersonal}).Error)

	items, err := GetSelfTokenUsageSummary(7, []int{11, 22})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, 11, items[0].TokenID)
	require.Zero(t, items[0].TodayQuota)
	require.Zero(t, items[0].Last30dQuota)
}

func TestGetSelfTokenUsageSummaryScopesOrganizationKeyToPlainMember(t *testing.T) {
	db := newSelfUsageTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000, AffCode: "u7"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 8, Username: "u8", Quota: 1000, AffCode: "u8"}).Error)
	require.NoError(t, db.Create(&model.Organization{Id: 9, Name: "Acme", Slug: "acme", OwnerUserId: 99, Status: model.OrganizationStatusActive}).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{OrganizationId: 9, UserId: 7, Role: model.OrganizationRoleMember, Status: model.OrganizationMemberStatusActive}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 33, UserId: 99, Key: "k33", Name: "org-key", ScopeType: model.TokenScopeOrganization, OrganizationId: 9, Visibility: model.TokenVisibilityPublic, ResponsibleUserId: 99, CreatorUserId: 99}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{TokenId: 33, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 33, ActorUserId: 8, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
	}).Error)
	require.NoError(t, db.Create(&[]model.Task{
		{TaskID: "t7", TokenId: 33, UserId: 7, ActorUserId: 7, Status: model.TaskStatusSuccess, SubmitTime: now, Quota: 20},
		{TaskID: "t8", TokenId: 33, UserId: 8, ActorUserId: 8, Status: model.TaskStatusSuccess, SubmitTime: now, Quota: 100},
	}).Error)
	require.NoError(t, db.Create(&[]model.Midjourney{
		{TokenId: 33, UserId: 7, ActorUserId: 7, Status: "SUCCESS", SubmitTime: now * 1000, Quota: 10},
		{TokenId: 33, UserId: 8, ActorUserId: 8, Status: "SUCCESS", SubmitTime: now * 1000, Quota: 50},
	}).Error)

	items, err := GetSelfTokenUsageSummary(7, []int{33})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, 130, items[0].TodayQuota)
	require.Equal(t, 130, items[0].Last30dQuota)
}

func TestGetSelfTokenUsageSummaryShowsWholeKeyToWideViewer(t *testing.T) {
	db := newSelfUsageTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000, AffCode: "u7"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 8, Username: "u8", Quota: 1000, AffCode: "u8"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 99, Username: "owner", Quota: 1000, AffCode: "owner"}).Error)
	require.NoError(t, db.Create(&model.Organization{Id: 9, Name: "Acme", Slug: "acme", OwnerUserId: 99, Status: model.OrganizationStatusActive}).Error)
	require.NoError(t, db.Create(&model.OrganizationMember{OrganizationId: 9, UserId: 99, Role: model.OrganizationRoleOwner, Status: model.OrganizationMemberStatusActive}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 33, UserId: 99, Key: "k33", Name: "org-key", ScopeType: model.TokenScopeOrganization, OrganizationId: 9, Visibility: model.TokenVisibilityPublic, ResponsibleUserId: 99, CreatorUserId: 99}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{TokenId: 33, ActorUserId: 7, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 100},
		{TokenId: 33, ActorUserId: 8, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 500},
	}).Error)

	items, err := GetSelfTokenUsageSummary(99, []int{33})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, 600, items[0].TodayQuota)
	require.Equal(t, 600, items[0].Last30dQuota)
}

func TestGetAdminTokenUsageSummaryUsesAdminVisibility(t *testing.T) {
	db := newSelfUsageTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "root", Quota: 1000, Role: common.RoleRootUser, AffCode: "root"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "user", Quota: 1000, Role: common.RoleCommonUser, AffCode: "user"}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 44, UserId: 2, Key: "k44", Name: "user-key", ScopeType: model.TokenScopePersonal}).Error)
	require.NoError(t, db.Create(&model.Log{
		TokenId: 44, ActorUserId: 2, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: now, ModelName: "gpt-4o", Quota: 70,
	}).Error)

	rootItems, err := GetAdminTokenUsageSummary(AdminTokenOperator{UserId: 1, Role: common.RoleRootUser}, []int{44})
	require.NoError(t, err)
	require.Len(t, rootItems, 1)
	require.Equal(t, 70, rootItems[0].TodayQuota)

	_, err = GetAdminTokenUsageSummary(AdminTokenOperator{UserId: 1, Role: common.RoleCommonUser}, []int{44})
	require.ErrorIs(t, err, ErrAdminTokenForbidden)
}

func TestTokenUsageSummaryReturnsEmptyWhenNothingVisible(t *testing.T) {
	db := newSelfUsageTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "u7", Quota: 1000, AffCode: "u7"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 8, Username: "u8", Quota: 1000, AffCode: "u8"}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 22, UserId: 8, Key: "k22", Name: "k22", ScopeType: model.TokenScopePersonal}).Error)
	require.NoError(t, db.Create(&model.Log{
		TokenId: 22, ActorUserId: 8, Type: model.LogTypeConsume, UsageSource: model.LogUsageSourceText,
		CreatedAt: now, ModelName: "gpt-4o", Quota: 70,
	}).Error)

	items, err := GetSelfTokenUsageSummary(7, []int{22})
	require.NoError(t, err)
	require.Equal(t, []dto.TokenUsageSummaryItem{}, items)
}
