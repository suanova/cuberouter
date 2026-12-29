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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamUsageExportLogsMirrorsAggregateScope(t *testing.T) {
	db := newBillingTestDB(t)
	orig := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = orig })

	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	rows := []Log{
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", PromptTokens: 100, CompletionTokens: 10, CacheTokens: 5, Quota: 1000, DiscountRatio: 0.8, Other: `{"model_ratio":1}`},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Quota: 50},
		{UserId: 7, ActorUserId: 7, Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Quota: 200},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 2, TokenName: "k2", BillingAccountType: "organization", BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", ResponsibleUserId: 21, ResponsibleName: "Alice", Quota: 300},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceTask, CreatedAt: ts, ModelName: "wan3.0-video", BillingAccountType: "personal", Quota: 9999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceMJ, CreatedAt: ts, ModelName: "mj_imagine", BillingAccountType: "personal", Quota: 9999},
		{UserId: 7, ActorUserId: 7, Type: LogTypeError, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", BillingAccountType: "personal", Quota: 0},
		{UserId: 7, ActorUserId: 7, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 0, TokenName: "模型测试", Content: "模型测试", BillingAccountType: "personal", Quota: 50},
		{UserId: 8, ActorUserId: 8, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, ModelName: "gpt-4o", TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Quota: 8888},
	}
	require.NoError(t, db.Create(&rows).Error)

	var selfRows []UsageExportLogRow
	err := StreamSelfUsageExportLogs(7, ts-60, ts+60, func(row UsageExportLogRow) error {
		selfRows = append(selfRows, row)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, selfRows, 4)
	byQuota := map[int]UsageExportLogRow{}
	for _, row := range selfRows {
		byQuota[row.Quota] = row
	}
	assert.Equal(t, 100, byQuota[1000].PromptTokens)
	assert.Equal(t, 10, byQuota[1000].CompletionTokens)
	assert.Equal(t, 5, byQuota[1000].CacheTokens)
	assert.InDelta(t, 0.8, byQuota[1000].DiscountRatio, 1e-9)
	assert.Equal(t, `{"model_ratio":1}`, byQuota[1000].Other)
	assert.Equal(t, 0, byQuota[1000].ResponsibleUserID)
	assert.Equal(t, LogUsageSourceFee, byQuota[50].UsageSource)
	assert.Equal(t, LogTypeRefund, byQuota[200].Type)
	assert.Equal(t, "Acme", byQuota[300].OrganizationName)
	_, leaked := byQuota[9999]
	assert.False(t, leaked)

	var orgRows []UsageExportLogRow
	err = StreamOrganizationUsageExportLogs(9, 0, ts-60, ts+60, func(row UsageExportLogRow) error {
		orgRows = append(orgRows, row)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, orgRows, 1)
	assert.Equal(t, 21, orgRows[0].ResponsibleUserID)
	assert.Equal(t, "k2", orgRows[0].TokenName)

	var pinnedOrgRows []UsageExportLogRow
	err = StreamOrganizationUsageExportLogs(9, 22, ts-60, ts+60, func(row UsageExportLogRow) error {
		pinnedOrgRows = append(pinnedOrgRows, row)
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, pinnedOrgRows)

	var siteRows []UsageExportLogRow
	err = StreamSiteUsageExportLogs(SiteUsageFilter{ActorUserId: 8}, ts-60, ts+60, func(row UsageExportLogRow) error {
		siteRows = append(siteRows, row)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, siteRows, 1)
	assert.Equal(t, 8888, siteRows[0].Quota)
	assert.Equal(t, 8, siteRows[0].ResponsibleUserID)
}

func TestUsageBucketKeyMatchesAggregateFloor(t *testing.T) {
	ts := time.Date(2026, 11, 3, 10, 5, 0, 0, time.Local).Unix()
	got := UsageBucketKey(ts, SelfUsageDaySeconds)
	want := (ts + int64(localUTCOffsetSeconds())) / SelfUsageDaySeconds
	assert.Equal(t, want, got)
	assert.Equal(t, UsageBucketKey(ts, 0), UsageBucketKey(ts, SelfUsageDaySeconds))
}
