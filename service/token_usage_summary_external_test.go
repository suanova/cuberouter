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
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestTokenUsageSummaryQueriesOnExternalDatabase(t *testing.T) {
	db, _ := setupOrganizationExternalConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Task{}, &model.Midjourney{}))
	loc := time.Local
	todayStart := time.Date(2026, 12, 2, 0, 0, 0, 0, loc).Unix()
	now := todayStart + 3600
	require.NoError(t, db.Create(&model.Log{
		TokenId: 9001, ActorUserId: 7, Type: model.LogTypeConsume,
		UsageSource: model.LogUsageSourceText, CreatedAt: now, ModelName: "gpt-4o", Quota: 120,
	}).Error)
	require.NoError(t, db.Create(&model.Task{
		TaskID: "external-summary-9001", TokenId: 9001, Status: model.TaskStatusSuccess, SubmitTime: now, Quota: 30,
	}).Error)
	require.NoError(t, db.Create(&model.Midjourney{
		TokenId: 9001, Status: "SUCCESS", SubmitTime: now * 1000, Quota: 10,
	}).Error)
	t.Cleanup(func() {
		db.Where("token_id = ?", 9001).Delete(&model.Log{})
		db.Where("task_id = ?", "external-summary-9001").Delete(&model.Task{})
		db.Where("token_id = ?", 9001).Delete(&model.Midjourney{})
	})

	scope := model.TokenUsageScope{AllTokenIDs: []int{9001}}
	start, today := todayStart-29*86400, todayStart
	logRows, err := model.SumTokenLogUsageQuota(scope, start, now, today)
	require.NoError(t, err)
	require.Len(t, logRows, 1)
	require.Equal(t, 120, logRows[0].Last30dQuota)
	require.Equal(t, 120, logRows[0].TodayQuota)
	taskRows, err := model.SumTokenTaskUsageQuota(scope, start, now, today)
	require.NoError(t, err)
	require.Len(t, taskRows, 1)
	require.Equal(t, 30, taskRows[0].Last30dQuota)
	require.Equal(t, 30, taskRows[0].TodayQuota)
	mjRows, err := model.SumTokenMidjourneyUsageQuota(scope, start, now, today)
	require.NoError(t, err)
	require.Len(t, mjRows, 1)
	require.Equal(t, 10, mjRows[0].Last30dQuota)
	require.Equal(t, 10, mjRows[0].TodayQuota)
}
