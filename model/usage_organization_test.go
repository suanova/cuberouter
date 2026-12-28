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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newOrganizationUsageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newUsageAsyncTestDB(t)
	require.NoError(t, db.AutoMigrate(&Task{}, &Midjourney{}, &Token{}, &Organization{}, &User{}))
	return db
}

func TestGetOrganizationUsageLogRowsGroupsByResponsibleUser(t *testing.T) {
	db := newOrganizationUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice", Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "o1", PromptTokens: 100, CompletionTokens: 20, CacheTokens: 10, Quota: 100},
		{UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice", Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts + 30*60, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "o2", PromptTokens: 50, CompletionTokens: 10, Quota: 50},
		{UserId: 102, Username: "bob", ResponsibleUserId: 102, ResponsibleName: "Bob", Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "o3", PromptTokens: 70, CompletionTokens: 5, Quota: 70},
		{UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice", Type: LogTypeConsume, UsageSource: LogUsageSourceFee, CreatedAt: ts + 60*60, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "o4", Quota: 25},
		{UserId: 101, Username: "alice", ResponsibleUserId: 101, ResponsibleName: "Alice", Type: LogTypeRefund, UsageSource: LogUsageSourceText, CreatedAt: ts + 90*60, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "o5", Quota: 5},
		{UserId: 101, Username: "alice", ResponsibleUserId: 101, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, BillingAccountType: AccountContextTypePersonal, TokenId: 1, TokenName: "team-key", ModelName: "gpt-4o", RequestId: "p1", Quota: 999},
		{UserId: 103, Username: "carol", ResponsibleUserId: 103, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 10, OrganizationId: 10, OrganizationName: "Other", TokenId: 2, TokenName: "other-key", ModelName: "gpt-4o", RequestId: "o6", Quota: 999},
	}).Error)

	rows, err := GetOrganizationUsageLogRowsByBucket(9, ts-60, ts+3*60*60, SelfUsageDaySeconds, 0)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	byResponsible := map[int]SelfUsageLogRow{}
	for _, row := range rows {
		byResponsible[row.ResponsibleUserID] = row
	}
	alice := byResponsible[101]
	assert.Equal(t, 2, alice.SuccessCount)
	assert.Equal(t, 0, alice.FailureCount)
	assert.Equal(t, 2, alice.RequestCount)
	assert.Equal(t, 170, alice.Quota)
	assert.Equal(t, 150, alice.DiscountableQuota)
	assert.InDelta(t, 150.0, alice.OriginalQuota, 1e-9)
	assert.Equal(t, 150, alice.PromptTokens)
	assert.Equal(t, 30, alice.CompletionTokens)
	assert.Equal(t, 10, alice.CacheTokens)
	assert.Equal(t, "Alice", alice.ResponsibleName)
	assert.Equal(t, "team-key", alice.TokenName)

	bob := byResponsible[102]
	assert.Equal(t, 1, bob.SuccessCount)
	assert.Equal(t, 0, bob.FailureCount)
	assert.Equal(t, 1, bob.RequestCount)
	assert.Equal(t, 70, bob.Quota)
	assert.Equal(t, 70, bob.DiscountableQuota)
	assert.InDelta(t, 70.0, bob.OriginalQuota, 1e-9)
	assert.Equal(t, "Bob", bob.ResponsibleName)

	filtered, err := GetOrganizationUsageLogRowsByBucket(9, ts-60, ts+3*60*60, SelfUsageDaySeconds, 102)
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, 102, filtered[0].ResponsibleUserID)
}

func TestGetOrganizationUsageLogRowsGroupsByHour(t *testing.T) {
	db := newOrganizationUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 5, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Log{
		{UserId: 101, ResponsibleUserId: 101, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, ModelName: "gpt-4o", RequestId: "h1", Quota: 10},
		{UserId: 101, ResponsibleUserId: 101, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts + 50*60, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, ModelName: "gpt-4o", RequestId: "h2", Quota: 20},
		{UserId: 101, ResponsibleUserId: 101, Type: LogTypeConsume, UsageSource: LogUsageSourceText, CreatedAt: ts + 60*60, BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, ModelName: "gpt-4o", RequestId: "h3", Quota: 30},
	}).Error)

	rows, err := GetOrganizationUsageLogRowsByBucket(9, ts-60, ts+2*60*60, SelfUsageHourSeconds, 0)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.NotEqual(t, rows[0].BucketKey, rows[1].BucketKey)
	assert.Equal(t, 60, rows[0].Quota+rows[1].Quota)
}

func TestGetOrganizationUsageLogRowsAggregatesOutcomeAndOriginalCost(t *testing.T) {
	db := newOrganizationUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	base := Log{
		UserId:             101,
		Username:           "alice",
		ResponsibleUserId:  101,
		ResponsibleName:    "Alice",
		UsageSource:        LogUsageSourceText,
		CreatedAt:          ts,
		BillingAccountType: AccountContextTypeOrganization,
		BillingAccountId:   9,
		OrganizationId:     9,
		OrganizationName:   "Acme",
		TokenId:            1,
		TokenName:          "team-key",
		ModelName:          "gpt-4o",
	}

	success1 := base
	success1.Type = LogTypeConsume
	success1.Outcome = UsageOutcomeSuccess
	success1.DiscountRatio = 1
	success1.RequestId = "o1"
	success1.PromptTokens = 100
	success1.CompletionTokens = 20
	success1.CacheTokens = 10
	success1.Quota = 1000

	success2 := base
	success2.Type = LogTypeConsume
	success2.Outcome = UsageOutcomeSuccess
	success2.DiscountRatio = 0.8
	success2.RequestId = "o2"
	success2.PromptTokens = 50
	success2.CompletionTokens = 10
	success2.CacheTokens = 5
	success2.Quota = 800

	partialSettled := base
	partialSettled.Type = LogTypeConsume
	partialSettled.Outcome = UsageOutcomeFailed
	partialSettled.DiscountRatio = 0.8
	partialSettled.RequestId = "o3"
	partialSettled.Other = `{"stream_status":{"partial_settled":true}}`
	partialSettled.PromptTokens = 10
	partialSettled.CompletionTokens = 5
	partialSettled.Quota = 200

	errorFailed := base
	errorFailed.Type = LogTypeError
	errorFailed.Outcome = UsageOutcomeFailed
	errorFailed.RequestId = "o4"
	errorFailed.PromptTokens = 999

	usageFailure := base
	usageFailure.Type = LogTypeUsageFailure
	usageFailure.Outcome = UsageOutcomeFailed
	usageFailure.RequestId = "o5"
	usageFailure.PromptTokens = 999

	fee := base
	fee.Type = LogTypeConsume
	fee.UsageSource = LogUsageSourceFee
	fee.RequestId = "o6"
	fee.Quota = 50

	refund := base
	refund.Type = LogTypeRefund
	refund.RequestId = "o7"
	refund.Quota = 200

	channelTest := base
	channelTest.Type = LogTypeConsume
	channelTest.Outcome = UsageOutcomeSuccess
	channelTest.DiscountRatio = 1
	channelTest.RequestId = "o8"
	channelTest.TokenId = 0
	channelTest.TokenName = "模型测试"
	channelTest.Content = "模型测试"
	channelTest.Quota = 9999

	require.NoError(t, db.Create(&[]Log{
		success1, success2, partialSettled, errorFailed, usageFailure, fee, refund, channelTest,
	}).Error)

	got, err := GetOrganizationUsageLogRowsByBucket(9, ts-60, ts+60, SelfUsageDaySeconds, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
	row := got[0]
	assert.Equal(t, 101, row.ResponsibleUserID)
	assert.Equal(t, "Alice", row.ResponsibleName)
	assert.Equal(t, 2, row.SuccessCount)
	assert.Equal(t, 3, row.FailureCount)
	assert.Equal(t, 5, row.RequestCount)
	assert.Equal(t, 160, row.PromptTokens)
	assert.Equal(t, 35, row.CompletionTokens)
	assert.Equal(t, 15, row.CacheTokens)
	assert.Equal(t, 1000+800+200+50-200, row.Quota)
	assert.Equal(t, 1000+800+200, row.DiscountableQuota)
	assert.InDelta(t, 1000.0+800/0.8+200/0.8, row.OriginalQuota, 1e-6)
}

func TestGetOrganizationUsageTaskAndMidjourneyRowsKeepResponsibleUser(t *testing.T) {
	db := newOrganizationUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "task-a", UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, ResponsibleName: "Alice", BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Status: TaskStatusSuccess, Quota: 40, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "task-b", UserId: 102, ActorUserId: 102, ResponsibleUserId: 102, ResponsibleName: "Bob", BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Status: TaskStatusFailure, Quota: 0, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "task-personal", UserId: 101, ActorUserId: 101, ResponsibleUserId: 101, BillingAccountType: AccountContextTypePersonal, Status: TaskStatusSuccess, Quota: 999, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
	}).Error)
	require.NoError(t, db.Create(&[]Midjourney{
		{UserId: 102, ActorUserId: 102, ResponsibleUserId: 102, ResponsibleName: "Bob", BillingAccountType: AccountContextTypeOrganization, BillingAccountId: 9, OrganizationId: 9, OrganizationName: "Acme", TokenId: 1, TokenName: "team-key", Action: "IMAGINE", Status: "SUCCESS", Quota: 80, SubmitTime: ts * 1000},
	}).Error)

	tasks, err := GetOrganizationUsageTaskRowsByBucket(9, ts-60, ts+60, SelfUsageDaySeconds, 0)
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	byResponsible := map[int]SelfUsageAsyncRow{}
	for _, row := range tasks {
		byResponsible[row.ResponsibleUserID] = row
	}
	assert.Equal(t, 1, byResponsible[101].SuccessCount)
	assert.Equal(t, 40, byResponsible[101].Quota)
	assert.Equal(t, "Alice", byResponsible[101].ResponsibleName)
	assert.Equal(t, 1, byResponsible[102].FailureCount)

	journeys, err := GetOrganizationUsageMidjourneyRowsByBucket(9, ts-60, ts+60, SelfUsageDaySeconds, 102)
	require.NoError(t, err)
	require.Len(t, journeys, 1)
	assert.Equal(t, "mj_imagine", journeys[0].ModelName)
	assert.Equal(t, 102, journeys[0].ResponsibleUserID)
	assert.Equal(t, 80, journeys[0].Quota)
}

func TestGetOrganizationUsageTaskRowsAggregatesAcrossBatches(t *testing.T) {
	db := newOrganizationUsageTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	tasks := make([]Task, usageAsyncBatchSize+1)
	for i := range tasks {
		tasks[i] = Task{
			TaskID:             fmt.Sprintf("batch-%d", i),
			UserId:             101,
			ActorUserId:        101,
			ResponsibleUserId:  101,
			ResponsibleName:    "Alice",
			BillingAccountType: AccountContextTypeOrganization,
			BillingAccountId:   9,
			OrganizationId:     9,
			OrganizationName:   "Acme",
			Status:             TaskStatusSuccess,
			Quota:              1,
			SubmitTime:         ts,
			Properties:         Properties{OriginModelName: "wan3.0-video"},
		}
	}
	require.NoError(t, db.CreateInBatches(tasks, 200).Error)

	rows, err := GetOrganizationUsageTaskRowsByBucket(9, ts-60, ts+60, SelfUsageDaySeconds, 0)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, usageAsyncBatchSize+1, rows[0].RequestCount)
	assert.Equal(t, usageAsyncBatchSize+1, rows[0].SuccessCount)
	assert.Equal(t, usageAsyncBatchSize+1, rows[0].Quota)
}
