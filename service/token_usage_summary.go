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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

// tokenUsageSummaryMaxIDs 与批量查询 Key 的上限保持一致，避免超长 IN 列表。
const tokenUsageSummaryMaxIDs = 100

// GetSelfTokenUsageSummary 返回调用者可见 Key 的今日与近 30 天花费。
// 不可见的 id 静默丢弃，可见但无用量的 id 以零值返回。
func GetSelfTokenUsageSummary(userId int, tokenIds []int) ([]dto.TokenUsageSummaryItem, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	visible, err := model.ListSelfVisibleTokenIDs(userId, normalizeTokenUsageIDs(tokenIds))
	if err != nil {
		return nil, err
	}
	scope, err := resolveSelfTokenUsageScope(userId, visible)
	if err != nil {
		return nil, err
	}
	return tokenUsageSummaryAt(scope, common.GetTimestamp())
}

// GetAdminTokenUsageSummary 返回管理端可见个人 Key 的今日与近 30 天花费。
// 管理端全用户视图只含个人 Key，均按整把 Key 统计。
func GetAdminTokenUsageSummary(op AdminTokenOperator, tokenIds []int) ([]dto.TokenUsageSummaryItem, error) {
	if op.UserId <= 0 {
		return nil, errors.New("invalid admin token operator")
	}
	if op.Role < common.RoleAdminUser {
		return nil, ErrAdminTokenForbidden
	}
	visible, err := model.ListAdminVisibleTokenIDs(op.UserId, op.Role, normalizeTokenUsageIDs(tokenIds))
	if err != nil {
		return nil, err
	}
	return tokenUsageSummaryAt(model.TokenUsageScope{AllTokenIDs: visible}, common.GetTimestamp())
}

// normalizeTokenUsageIDs 去重、丢弃非正数 id，并最多保留前 100 个。
func normalizeTokenUsageIDs(ids []int) []int {
	normalized := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
		if len(normalized) >= tokenUsageSummaryMaxIDs {
			break
		}
	}
	return normalized
}

// resolveSelfTokenUsageScope 把已授权的 token 分成两组：调用者可看整把 Key 的
// 进 AllTokenIDs（个人 Key、有宽数据能力的组织 Key），组织内普通成员的 Key
// 只统计 actor_user_id = 调用者的行，进 SelfTokenIDs。
func resolveSelfTokenUsageScope(userId int, visible []int) (model.TokenUsageScope, error) {
	scope := model.TokenUsageScope{ActorUserID: userId}
	if len(visible) == 0 {
		return scope, nil
	}
	var tokens []model.Token
	if err := model.DB.Select("id, scope_type, organization_id").Where("id IN ?", visible).Find(&tokens).Error; err != nil {
		return scope, err
	}
	organizations, err := ListUserOrganizations(userId, false)
	if err != nil {
		return scope, err
	}
	wide := make(map[int]bool, len(organizations))
	for _, organization := range organizations {
		wide[organization.Id] = organization.Capabilities.CanViewOrganizationWideData
	}
	for _, token := range tokens {
		if token.ScopeType == model.TokenScopeOrganization && !wide[token.OrganizationId] {
			scope.SelfTokenIDs = append(scope.SelfTokenIDs, token.Id)
			continue
		}
		scope.AllTokenIDs = append(scope.AllTokenIDs, token.Id)
	}
	return scope, nil
}

// tokenUsageSummaryAt 汇总三类来源在 [今天 00:00 - 29 天, now] 的花费，
// 按 token id 升序返回并对 scope 内没有用量的 Key 零填充。
func tokenUsageSummaryAt(scope model.TokenUsageScope, now int64) ([]dto.TokenUsageSummaryItem, error) {
	tokenIDs := scope.TokenIDs()
	if len(tokenIDs) == 0 {
		return []dto.TokenUsageSummaryItem{}, nil
	}
	todayStart := model.LocalDayStartSeconds(now)
	start := todayStart - 29*86400

	items := make(map[int]*dto.TokenUsageSummaryItem)
	merge := func(rows []model.TokenUsageQuotaSums) {
		for _, row := range rows {
			item, ok := items[row.TokenID]
			if !ok {
				item = &dto.TokenUsageSummaryItem{TokenID: row.TokenID}
				items[row.TokenID] = item
			}
			item.TodayQuota += row.TodayQuota
			item.Last30dQuota += row.Last30dQuota
		}
	}

	logRows, err := model.SumTokenLogUsageQuota(scope, start, now, todayStart)
	if err != nil {
		return nil, err
	}
	merge(logRows)
	taskRows, err := model.SumTokenTaskUsageQuota(scope, start, now, todayStart)
	if err != nil {
		return nil, err
	}
	merge(taskRows)
	midjourneyRows, err := model.SumTokenMidjourneyUsageQuota(scope, start, now, todayStart)
	if err != nil {
		return nil, err
	}
	merge(midjourneyRows)

	result := make([]dto.TokenUsageSummaryItem, 0, len(tokenIDs))
	for _, tokenID := range tokenIDs {
		if item, ok := items[tokenID]; ok {
			result = append(result, *item)
			continue
		}
		result = append(result, dto.TokenUsageSummaryItem{TokenID: tokenID})
	}
	return result, nil
}
