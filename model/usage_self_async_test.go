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
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newUsageAsyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newBillingTestDB(t)
	origLog, origDB := LOG_DB, DB
	LOG_DB, DB = db, db
	require.NoError(t, db.AutoMigrate(&Task{}, &Midjourney{}, &Token{}, &Organization{}))
	t.Cleanup(func() { LOG_DB, DB = origLog, origDB })
	return db
}

func TestGetSelfUsageTaskRows(t *testing.T) {
	db := newUsageAsyncTestDB(t)
	ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&Token{Id: 5, Name: "video-key", Key: "k5", UserId: 7}).Error)
	require.NoError(t, db.Create(&Organization{Id: 9, Name: "Acme", Slug: "acme", OwnerUserId: 7}).Error)
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "t1", UserId: 7, ActorUserId: 7, TokenId: 5, BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 60, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "t2", UserId: 7, ActorUserId: 7, TokenId: 5, BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 80, DiscountRatio: 0, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "t3", UserId: 7, ActorUserId: 7, TokenId: 5, BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 70, DiscountRatio: 1, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		// A failed task may still retain its pre-consumed quota in the row; the
		// usage page must count the request but never the cost.
		{TaskID: "t4", UserId: 7, ActorUserId: 7, TokenId: 5, BillingAccountType: "personal", Status: TaskStatusFailure, Quota: 40, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		// Non-terminal tasks must not appear in any count or cost.
		{TaskID: "t5", UserId: 7, ActorUserId: 7, TokenId: 6, BillingAccountType: "personal", Status: TaskStatusInProgress, Quota: 50, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "other-video"}},
		{TaskID: "t6", UserId: 7, ActorUserId: 7, TokenId: 6, BillingAccountType: "personal", Status: TaskStatusNotStart, Quota: 30, DiscountRatio: 1, SubmitTime: ts, Properties: Properties{OriginModelName: "other-video"}},
		{TaskID: "t7", UserId: 7, ActorUserId: 7, TokenId: 5, BillingAccountType: "organization", OrganizationId: 9, Status: TaskStatusSuccess, Quota: 30, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
		{TaskID: "t8", UserId: 8, ActorUserId: 8, Status: TaskStatusSuccess, Quota: 999, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
	}).Error)

	rows, err := GetSelfUsageTaskRows(7, ts-60, ts+60)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	byAccount := map[string]SelfUsageAsyncRow{}
	for _, row := range rows {
		byAccount[row.BillingAccountType] = row
	}
	personal := byAccount["personal"]
	assert.Equal(t, 4, personal.RequestCount)
	assert.Equal(t, 3, personal.SuccessCount)
	assert.Equal(t, 1, personal.FailureCount)
	assert.Equal(t, personal.RequestCount, personal.SuccessCount+personal.FailureCount)
	assert.Equal(t, 210, personal.Quota)
	assert.InDelta(t, 60.0/0.6+80+70, personal.OriginalQuota, 1e-9)
	assert.Equal(t, "video-key", personal.TokenName)
	assert.NotEqual(t, "other-video", personal.ModelName)

	org := byAccount["organization"]
	assert.Equal(t, 1, org.RequestCount)
	assert.Equal(t, 1, org.SuccessCount)
	assert.Equal(t, 0, org.FailureCount)
	assert.Equal(t, org.RequestCount, org.SuccessCount+org.FailureCount)
	assert.Equal(t, 30, org.Quota)
	assert.InDelta(t, 50.0, org.OriginalQuota, 1e-9)
	assert.Equal(t, "Acme", org.OrganizationName)
}

func TestGetSelfUsageMidjourneyRowsUsesMilliseconds(t *testing.T) {
	db := newUsageAsyncTestDB(t)
	tsSec := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	require.NoError(t, db.Create(&[]Midjourney{
		{UserId: 7, ActorUserId: 7, Action: "IMAGINE", Status: "SUCCESS", Quota: 80, DiscountRatio: 0.8, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "IMAGINE", Status: "SUCCESS", Quota: 60, DiscountRatio: 0, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "VIDEO", Status: "FAILURE", Quota: 45, DiscountRatio: 0.8, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "VIDEO", Status: "CANCELED", Quota: 25, DiscountRatio: 0.6, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "UPSCALE", Status: "IN_PROGRESS", Quota: 40, DiscountRatio: 0.6, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "UPSCALE", Status: "", Quota: 10, DiscountRatio: 1, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 7, ActorUserId: 7, Action: "DESCRIBE", Status: "SUCCESS", Quota: 30, DiscountRatio: 0.6, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
		{UserId: 8, ActorUserId: 8, Action: "IMAGINE", Status: "SUCCESS", Quota: 999, SubmitTime: tsSec * 1000, BillingAccountType: "personal"},
	}).Error)

	rows, err := GetSelfUsageMidjourneyRows(7, tsSec-60, tsSec+60)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	byModel := map[string]SelfUsageAsyncRow{}
	for _, row := range rows {
		byModel[row.ModelName] = row
	}
	imagine := byModel["mj_imagine"]
	assert.Equal(t, 2, imagine.RequestCount)
	assert.Equal(t, 2, imagine.SuccessCount)
	assert.Equal(t, 0, imagine.FailureCount)
	assert.Equal(t, imagine.RequestCount, imagine.SuccessCount+imagine.FailureCount)
	assert.Equal(t, 140, imagine.Quota)
	assert.InDelta(t, 80.0/0.8+60, imagine.OriginalQuota, 1e-9)

	video := byModel["mj_video"]
	assert.Equal(t, 2, video.RequestCount)
	assert.Equal(t, 0, video.SuccessCount)
	assert.Equal(t, 2, video.FailureCount)
	assert.Equal(t, video.RequestCount, video.SuccessCount+video.FailureCount)
	assert.Zero(t, video.Quota)
	assert.Zero(t, video.OriginalQuota)

	describe := byModel["mj_describe"]
	assert.Equal(t, 1, describe.RequestCount)
	assert.Equal(t, 1, describe.SuccessCount)
	assert.Equal(t, 30, describe.Quota)
	assert.InDelta(t, 50.0, describe.OriginalQuota, 1e-9)
	assert.NotContains(t, byModel, "mj_upscale")
}

func TestSelfUsageAsyncRowsConfiguredDatabases(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openConfiguredBillingTestDB(t, dialect)
			db.Logger = gormlogger.Default.LogMode(gormlogger.Silent)
			require.NoError(t, db.AutoMigrate(&Task{}, &Midjourney{}))

			origLog, origDB := LOG_DB, DB
			LOG_DB, DB = db, db
			t.Cleanup(func() { LOG_DB, DB = origLog, origDB })

			ts := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
			require.NoError(t, db.Create(&[]Task{
				{TaskID: "ok-discount", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 60, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
				{TaskID: "ok-legacy", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 80, DiscountRatio: 0, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
				{TaskID: "ok-full", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusSuccess, Quota: 70, DiscountRatio: 1, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
				{TaskID: "failed", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusFailure, Quota: 40, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
				{TaskID: "running", UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Status: TaskStatusInProgress, Quota: 50, DiscountRatio: 0.6, SubmitTime: ts, Properties: Properties{OriginModelName: "wan3.0-video"}},
			}).Error)
			require.NoError(t, db.Create(&[]Midjourney{
				{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "IMAGINE", Status: "SUCCESS", Quota: 60, DiscountRatio: 0.6, SubmitTime: ts * 1000},
				{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "IMAGINE", Status: "SUCCESS", Quota: 80, DiscountRatio: 0, SubmitTime: ts * 1000},
				{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "VIDEO", Status: "CANCELED", Quota: 25, SubmitTime: ts * 1000},
				{UserId: 7, ActorUserId: 7, TokenId: 1, TokenName: "k1", BillingAccountType: "personal", Action: "UPSCALE", Status: "IN_PROGRESS", Quota: 40, SubmitTime: ts * 1000},
			}).Error)

			tasks, err := GetSelfUsageTaskRows(7, ts-60, ts+60)
			require.NoError(t, err)
			require.Len(t, tasks, 1)
			assert.Equal(t, 4, tasks[0].RequestCount)
			assert.Equal(t, 3, tasks[0].SuccessCount)
			assert.Equal(t, 1, tasks[0].FailureCount)
			assert.Equal(t, 210, tasks[0].Quota)
			assert.InDelta(t, 60.0/0.6+80+70, tasks[0].OriginalQuota, 1e-6)

			journeys, err := GetSelfUsageMidjourneyRows(7, ts-60, ts+60)
			require.NoError(t, err)
			require.Len(t, journeys, 2)
			byModel := map[string]SelfUsageAsyncRow{}
			for _, row := range journeys {
				byModel[row.ModelName] = row
			}
			assert.Equal(t, 2, byModel["mj_imagine"].RequestCount)
			assert.Equal(t, 2, byModel["mj_imagine"].SuccessCount)
			assert.Equal(t, 140, byModel["mj_imagine"].Quota)
			assert.InDelta(t, 60.0/0.6+80, byModel["mj_imagine"].OriginalQuota, 1e-6)
			assert.Equal(t, 1, byModel["mj_video"].FailureCount)
			assert.Zero(t, byModel["mj_video"].Quota)
			assert.NotContains(t, byModel, "mj_upscale")
		})
	}
}

func TestGetSelfUsageMidjourneyRowsIncludesLastSecond(t *testing.T) {
	db := newUsageAsyncTestDB(t)
	endSec := time.Date(2026, 11, 3, 23, 59, 59, 0, time.Local).Unix()
	require.NoError(t, db.Create(&Midjourney{
		UserId: 7, ActorUserId: 7, Action: "IMAGINE", Status: "SUCCESS", Quota: 80,
		SubmitTime: endSec*1000 + 500, BillingAccountType: "personal",
	}).Error)

	rows, err := GetSelfUsageMidjourneyRows(7, endSec-3600, endSec)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 80, rows[0].Quota)
}

func TestLocalBucketKeySeparatesDayBoundary(t *testing.T) {
	late := time.Date(2026, 11, 2, 23, 59, 59, 0, time.Local).Unix()
	early := time.Date(2026, 11, 3, 0, 0, 0, 0, time.Local).Unix()
	assert.NotEqual(t, localBucketKey(late, SelfUsageDaySeconds), localBucketKey(early, SelfUsageDaySeconds))
}

func TestLocalBucketKeyGroupsOneHour(t *testing.T) {
	first := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).Unix()
	last := time.Date(2026, 11, 3, 10, 59, 59, 0, time.Local).Unix()
	next := time.Date(2026, 11, 3, 11, 0, 0, 0, time.Local).Unix()
	assert.Equal(t, localBucketKey(first, SelfUsageHourSeconds), localBucketKey(last, SelfUsageHourSeconds))
	assert.NotEqual(t, localBucketKey(last, SelfUsageHourSeconds), localBucketKey(next, SelfUsageHourSeconds))
}
