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
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func silenceUsageFailureTestLogs(t *testing.T) {
	t.Helper()
	previousWriter, previousErrorWriter := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = io.Discard, io.Discard
	t.Cleanup(func() {
		gin.DefaultWriter, gin.DefaultErrorWriter = previousWriter, previousErrorWriter
	})
}

func TestRecordUsageFailureLogWritesInternalAccountingRow(t *testing.T) {
	setupModelTestDB(t)
	silenceUsageFailureTestLogs(t)

	previousLogConsume := common.LogConsumeEnabled
	previousErrorLog := constant.ErrorLogEnabled
	previousDataExport := common.DataExportEnabled
	common.LogConsumeEnabled = true
	// Failure accounting rows follow the consume-log switch, not the error-log switch.
	constant.ErrorLogEnabled = false
	common.DataExportEnabled = true
	CacheQuotaDataLock.Lock()
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()
	t.Cleanup(func() {
		common.LogConsumeEnabled = previousLogConsume
		constant.ErrorLogEnabled = previousErrorLog
		common.DataExportEnabled = previousDataExport
		CacheQuotaDataLock.Lock()
		CacheQuotaData = make(map[string]*QuotaData)
		CacheQuotaDataLock.Unlock()
	})

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("username", "frank")
	c.Set(common.RequestIdKey, "req-usage-failure-1")
	c.Set(common.UpstreamRequestIdKey, "up-req-usage-failure-1")

	RecordUsageFailureLog(c, 42, RecordConsumeLogParams{
		ChannelId:        30,
		PromptTokens:     111,
		CompletionTokens: 222,
		CacheTokens:      333,
		Quota:            444,
		ModelName:        "gpt-6.1-terra-b",
		TokenName:        "POC",
		TokenId:          442,
		UseTimeSeconds:   7,
		IsStream:         true,
		Group:            "default",
		Content:          "upstream request failed: 502",
		Other:            map[string]interface{}{"error_code": "do_request_failed"},
		UsageSource:      LogUsageSourceTest,
		Outcome:          UsageOutcomeSuccess,
		DiscountRatio:    0.8575,

		ScopeType:                     AccountContextTypeOrganization,
		ScopeId:                       2,
		BillingAccountType:            AccountContextTypeOrganization,
		BillingAccountId:              2,
		OrganizationId:                2,
		OrganizationName:              "Acme",
		ActorUserId:                   42,
		CreatorUserId:                 10199,
		CreatorName:                   "Owner",
		ResponsibleUserId:             10199,
		ResponsibleName:               "Owner",
		OrganizationBillingSessionId:  77,
		OrganizationBillingSessionKey: "billing-session-key",
	})

	var got Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 42).First(&got).Error)
	assert.Equal(t, LogTypeUsageFailure, got.Type)
	assert.Equal(t, LogUsageSourceText, got.UsageSource)
	assert.Equal(t, UsageOutcomeFailed, got.Outcome)
	assert.Zero(t, got.Quota)
	assert.Zero(t, got.PromptTokens)
	assert.Zero(t, got.CompletionTokens)
	assert.Zero(t, got.CacheTokens)
	assert.Equal(t, 0.8575, got.DiscountRatio)
	assert.Equal(t, "frank", got.Username)
	assert.Equal(t, "req-usage-failure-1", got.RequestId)
	assert.Equal(t, "up-req-usage-failure-1", got.UpstreamRequestId)
	assert.Equal(t, 30, got.ChannelId)
	assert.Equal(t, 442, got.TokenId)
	assert.Equal(t, "POC", got.TokenName)
	assert.Equal(t, "gpt-6.1-terra-b", got.ModelName)
	assert.Equal(t, "default", got.Group)
	assert.Equal(t, 7, got.UseTime)
	assert.True(t, got.IsStream)
	assert.Equal(t, "upstream request failed: 502", got.Content)

	other, err := common.StrToMap(got.Other)
	require.NoError(t, err)
	assert.Equal(t, "do_request_failed", other["error_code"])

	assert.Equal(t, AccountContextTypeOrganization, got.ScopeType)
	assert.Equal(t, 2, got.ScopeId)
	assert.Equal(t, AccountContextTypeOrganization, got.BillingAccountType)
	assert.Equal(t, 2, got.BillingAccountId)
	assert.Equal(t, 2, got.OrganizationId)
	assert.Equal(t, "Acme", got.OrganizationName)
	assert.Equal(t, 42, got.ActorUserId)
	assert.Equal(t, 10199, got.CreatorUserId)
	assert.Equal(t, "Owner", got.CreatorName)
	assert.Equal(t, 10199, got.ResponsibleUserId)
	assert.Equal(t, "Owner", got.ResponsibleName)
	assert.Equal(t, 77, got.OrganizationBillingSessionId)
	assert.Equal(t, "billing-session-key", got.OrganizationBillingSessionKey)

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	assert.Empty(t, CacheQuotaData, "usage failure rows must not feed data export")
}

func TestRecordUsageFailureLogNormalizesDiscountRatio(t *testing.T) {
	silenceUsageFailureTestLogs(t)
	tests := []struct {
		name  string
		input float64
		want  float64
	}{
		{name: "discount preserved", input: 0.8575, want: 0.8575},
		{name: "unset becomes one", input: 0, want: 1},
		{name: "negative becomes one", input: -0.1, want: 1},
		{name: "out of range becomes one", input: 1.2, want: 1},
		{name: "positive infinity becomes one", input: math.Inf(1), want: 1},
		{name: "negative infinity becomes one", input: math.Inf(-1), want: 1},
		{name: "NaN becomes one", input: math.NaN(), want: 1},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newBillingTestDB(t)
			originalLogDB := LOG_DB
			LOG_DB = db
			previousLogConsume := common.LogConsumeEnabled
			common.LogConsumeEnabled = true
			t.Cleanup(func() {
				LOG_DB = originalLogDB
				common.LogConsumeEnabled = previousLogConsume
			})

			modelName := fmt.Sprintf("discount-%d", i)
			RecordUsageFailureLog(&gin.Context{}, 7, RecordConsumeLogParams{
				ModelName:     modelName,
				DiscountRatio: tc.input,
			})

			var got Log
			require.NoError(t, db.Where("model_name = ?", modelName).First(&got).Error)
			assert.Equal(t, tc.want, got.DiscountRatio)
		})
	}
}

func TestRecordUsageFailureLogGatedByConsumeLogsNotErrorLogs(t *testing.T) {
	silenceUsageFailureTestLogs(t)
	tests := []struct {
		name        string
		consumeLogs bool
		errorLogs   bool
		want        int64
	}{
		{name: "consume logs disabled blocks even when error logs enabled", consumeLogs: false, errorLogs: true, want: 0},
		{name: "error logs disabled does not block when consume logs enabled", consumeLogs: true, errorLogs: false, want: 1},
		{name: "both disabled blocks", consumeLogs: false, errorLogs: false, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newBillingTestDB(t)
			originalLogDB := LOG_DB
			LOG_DB = db
			previousLogConsume := common.LogConsumeEnabled
			previousErrorLog := constant.ErrorLogEnabled
			common.LogConsumeEnabled = tc.consumeLogs
			constant.ErrorLogEnabled = tc.errorLogs
			t.Cleanup(func() {
				LOG_DB = originalLogDB
				common.LogConsumeEnabled = previousLogConsume
				constant.ErrorLogEnabled = previousErrorLog
			})

			RecordUsageFailureLog(&gin.Context{}, 9, RecordConsumeLogParams{ModelName: "m"})

			var count int64
			require.NoError(t, db.Model(&Log{}).Count(&count).Error)
			assert.Equal(t, tc.want, count)
		})
	}
}

// runUsageOutcomeColumnsMigration verifies the schema contract shared by all
// three dialects: a fresh database and a repeated startup both create the
// outcome/discount/refund-marker columns, a representative previous-release
// table gains them without touching legacy rows, and the columns default to
// the "unset" sentinels (empty / 0 / false) so readers can distinguish old rows
// from normalized writes.
func runUsageOutcomeColumnsMigration(t *testing.T, db *gorm.DB) {
	t.Helper()

	t.Run("fresh schema and repeated migration", func(t *testing.T) {
		require.NoError(t, db.Migrator().DropTable(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))

		require.True(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.True(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "RefundPending"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "SettlementPending"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "SettlementClaimedAt"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "RefundPending"))

		require.NoError(t, db.Exec("INSERT INTO logs (user_id, type, quota) VALUES (?, ?, ?)", 7, LogTypeConsume, 100).Error)
		var storedLog Log
		require.NoError(t, db.Where("user_id = ?", 7).First(&storedLog).Error)
		assert.Empty(t, storedLog.Outcome, "outcome default must be empty")
		assert.Zero(t, storedLog.DiscountRatio, "discount ratio default must be 0, not 1")

		writtenLog := &Log{UserId: 8, Type: LogTypeConsume, Outcome: UsageOutcomeSuccess, DiscountRatio: 0.8575}
		require.NoError(t, db.Create(writtenLog).Error)
		var reloadedLog Log
		require.NoError(t, db.First(&reloadedLog, writtenLog.Id).Error)
		assert.Equal(t, UsageOutcomeSuccess, reloadedLog.Outcome)
		assert.Equal(t, 0.8575, reloadedLog.DiscountRatio)

		legacyTask := &Task{UserId: 8, Quota: 100}
		require.NoError(t, db.Omit("DiscountRatio", "RefundPending", "SettlementPending", "SettlementClaimedAt").Create(legacyTask).Error)
		var storedTask Task
		require.NoError(t, db.First(&storedTask, legacyTask.ID).Error)
		assert.Zero(t, storedTask.DiscountRatio)
		assert.False(t, storedTask.RefundPending)
		assert.False(t, storedTask.SettlementPending)
		assert.Zero(t, storedTask.SettlementClaimedAt)
		assert.Zero(t, storedTask.SettlementClaimedAt)

		legacyMJ := &Midjourney{UserId: 8, Quota: 100}
		require.NoError(t, db.Omit("DiscountRatio", "RefundPending").Create(legacyMJ).Error)
		var storedMJ Midjourney
		require.NoError(t, db.First(&storedMJ, legacyMJ.Id).Error)
		assert.Zero(t, storedMJ.DiscountRatio)
		assert.False(t, storedMJ.RefundPending)
	})

	t.Run("upgrade from previous release keeps legacy rows unset", func(t *testing.T) {
		require.NoError(t, db.Migrator().DropTable(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		// Remove the columns introduced by this change so the tables represent
		// the latest released schema before the upgrade.
		require.NoError(t, db.Migrator().DropColumn(&Log{}, "Outcome"))
		require.NoError(t, db.Migrator().DropColumn(&Log{}, "DiscountRatio"))
		require.NoError(t, db.Migrator().DropColumn(&Task{}, "DiscountRatio"))
		require.NoError(t, db.Migrator().DropColumn(&Task{}, "RefundPending"))
		require.NoError(t, db.Migrator().DropColumn(&Task{}, "SettlementPending"))
		require.NoError(t, db.Migrator().DropColumn(&Task{}, "SettlementClaimedAt"))
		require.NoError(t, db.Migrator().DropColumn(&Midjourney{}, "DiscountRatio"))
		require.NoError(t, db.Migrator().DropColumn(&Midjourney{}, "RefundPending"))
		require.False(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.False(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Task{}, "RefundPending"))
		require.False(t, db.Migrator().HasColumn(&Task{}, "SettlementPending"))
		require.False(t, db.Migrator().HasColumn(&Task{}, "SettlementClaimedAt"))
		require.False(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))
		require.False(t, db.Migrator().HasColumn(&Midjourney{}, "RefundPending"))

		legacyLog := &Log{UserId: 21, Type: LogTypeConsume, RequestId: "legacy-log", Quota: 123}
		require.NoError(t, db.Omit("Outcome", "DiscountRatio").Create(legacyLog).Error)
		legacyTask := &Task{UserId: 21, RequestId: "legacy-task", Quota: 456}
		require.NoError(t, db.Omit("DiscountRatio", "RefundPending", "SettlementPending", "SettlementClaimedAt").Create(legacyTask).Error)
		legacyMJ := &Midjourney{UserId: 21, RequestId: "legacy-mj", Quota: 789}
		require.NoError(t, db.Omit("DiscountRatio", "RefundPending").Create(legacyMJ).Error)

		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))
		require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &Midjourney{}))

		require.True(t, db.Migrator().HasColumn(&Log{}, "Outcome"))
		require.True(t, db.Migrator().HasColumn(&Log{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "RefundPending"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "SettlementPending"))
		require.True(t, db.Migrator().HasColumn(&Task{}, "SettlementClaimedAt"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "DiscountRatio"))
		require.True(t, db.Migrator().HasColumn(&Midjourney{}, "RefundPending"))
		assert.True(t, db.Migrator().HasIndex(&Log{}, "idx_logs_request_id"))
		assert.True(t, db.Migrator().HasIndex(&Task{}, "idx_tasks_request_id"))
		assert.True(t, db.Migrator().HasIndex(&Midjourney{}, "idx_midjourneys_request_id"))

		var storedLog Log
		require.NoError(t, db.Where("request_id = ?", legacyLog.RequestId).First(&storedLog).Error)
		assert.Equal(t, 123, storedLog.Quota)
		assert.Empty(t, storedLog.Outcome)
		assert.Zero(t, storedLog.DiscountRatio)

		var storedTask Task
		require.NoError(t, db.Where("request_id = ?", legacyTask.RequestId).First(&storedTask).Error)
		assert.Equal(t, 456, storedTask.Quota)
		assert.Zero(t, storedTask.DiscountRatio)
		assert.False(t, storedTask.RefundPending)
		assert.False(t, storedTask.SettlementPending)
		assert.Zero(t, storedTask.SettlementClaimedAt)

		var storedMJ Midjourney
		require.NoError(t, db.Where("request_id = ?", legacyMJ.RequestId).First(&storedMJ).Error)
		assert.Equal(t, 789, storedMJ.Quota)
		assert.Zero(t, storedMJ.DiscountRatio)
		assert.False(t, storedMJ.RefundPending)
	})
}

func TestUsageOutcomeColumns(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			runUsageOutcomeColumnsMigration(t, openConfiguredBillingTestDB(t, dialect))
		})
	}
}

func TestTaskSettlementUpdateRejectsStaleClaimAfterRefundAuthorization(t *testing.T) {
	setupModelTestDB(t)
	task := &Task{
		UserId:              9,
		TaskID:              "stale-claim-fence",
		Status:              TaskStatusFailure,
		Quota:               4000,
		SettlementPending:   true,
		SettlementClaimedAt: 1234,
	}
	require.NoError(t, DB.Create(task).Error)

	authorized, err := task.AuthorizeRefundFromSettlement()
	require.NoError(t, err)
	require.True(t, authorized)

	// The settlement owner verified its lease before the refund authorization
	// and now tries to persist its stale result with the old claim snapshot.
	task.Quota = 3000
	task.RefundPending = false
	task.SettlementPending = false
	task.SettlementClaimedAt = 0
	err = task.UpdateQuotaAndPrivateDataWithClaimTx(DB, 4000, 1234)
	require.ErrorIs(t, err, ErrSettlementOwnershipLost)

	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	assert.Equal(t, 4000, stored.Quota)
	assert.True(t, stored.RefundPending)
	assert.False(t, stored.SettlementPending)
	assert.Zero(t, stored.SettlementClaimedAt)
}

func TestSameStatusUpdatesDoNotRestoreCommittedBillingState(t *testing.T) {
	setupModelTestDB(t)

	task := &Task{
		UserId:            10,
		TaskID:            "same-status-task",
		Status:            TaskStatusFailure,
		Progress:          "50%",
		Quota:             4000,
		SettlementPending: true,
		DiscountRatio:     0.8575,
	}
	require.NoError(t, DB.Create(task).Error)
	staleTask := &Task{}
	require.NoError(t, DB.First(staleTask, task.ID).Error)
	require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).
		Updates(map[string]any{"quota": 3000, "settlement_pending": false}).Error)
	staleTask.Progress = "100%"
	won, err := staleTask.UpdateWithStatus(TaskStatusFailure)
	require.NoError(t, err)
	assert.False(t, won)
	var storedTask Task
	require.NoError(t, DB.First(&storedTask, task.ID).Error)
	assert.Equal(t, 3000, storedTask.Quota)
	assert.False(t, storedTask.SettlementPending)
	assert.Equal(t, "50%", storedTask.Progress)

	mj := &Midjourney{
		UserId:        11,
		MjId:          "same-status-mj",
		Action:        "IMAGINE",
		Status:        "FAILURE",
		Progress:      "50%",
		Quota:         100,
		RefundPending: true,
		DiscountRatio: 0.8575,
	}
	require.NoError(t, DB.Create(mj).Error)
	staleMJ := &Midjourney{}
	require.NoError(t, DB.First(staleMJ, mj.Id).Error)
	require.NoError(t, DB.Model(&Midjourney{}).Where("id = ?", mj.Id).
		Updates(map[string]any{"quota": 0, "refund_pending": false}).Error)
	staleMJ.Progress = "100%"
	won, err = staleMJ.UpdateWithStatus("FAILURE")
	require.NoError(t, err)
	assert.False(t, won)
	var storedMJ Midjourney
	require.NoError(t, DB.First(&storedMJ, mj.Id).Error)
	assert.Zero(t, storedMJ.Quota)
	assert.False(t, storedMJ.RefundPending)
	assert.Equal(t, "50%", storedMJ.Progress)

	staleStatusMJ := &Midjourney{
		UserId:        12,
		MjId:          "stale-status-mj",
		Action:        "IMAGINE",
		Status:        "FAILURE",
		Progress:      "50%",
		Quota:         100,
		RefundPending: true,
		DiscountRatio: 0.8575,
	}
	require.NoError(t, DB.Create(staleStatusMJ).Error)
	loadedStatusMJ := &Midjourney{}
	require.NoError(t, DB.First(loadedStatusMJ, staleStatusMJ.Id).Error)
	require.NoError(t, DB.Model(&Midjourney{}).Where("id = ?", staleStatusMJ.Id).
		Updates(map[string]any{"quota": 0, "refund_pending": false}).Error)
	loadedStatusMJ.Status = "FAILED"
	loadedStatusMJ.Progress = "100%"
	won, err = loadedStatusMJ.UpdateWithStatus("FAILURE")
	require.NoError(t, err)
	assert.False(t, won)
	var storedStatusMJ Midjourney
	require.NoError(t, DB.First(&storedStatusMJ, staleStatusMJ.Id).Error)
	assert.Equal(t, "FAILURE", storedStatusMJ.Status)
	assert.Zero(t, storedStatusMJ.Quota)
	assert.False(t, storedStatusMJ.RefundPending)
}

func TestUsageOutcomeColumnsInClickHouseLogDDL(t *testing.T) {
	// CREATE TABLE IF NOT EXISTS leaves deployed tables untouched, so the
	// startup ALTER path must also declare the usage outcome columns.
	ddl := make(map[string]string, len(clickHouseLogScopeColumns))
	for _, column := range clickHouseLogScopeColumns {
		ddl[column.name] = column.ddl
	}
	assert.Equal(t, "String DEFAULT ''", ddl["outcome"])
	assert.Equal(t, "Float64 DEFAULT 0", ddl["discount_ratio"])

	createSQL := clickHouseLogCreateTableSQL(0)
	assert.Contains(t, createSQL, "outcome String DEFAULT ''")
	assert.Contains(t, createSQL, "discount_ratio Float64 DEFAULT 0")
}

// TestLogListQueriesExcludeUsageFailureRows locks the internal accounting row
// boundary: type=8 never shows up in any log list, even with an explicit type filter.
func TestLogListQueriesExcludeUsageFailureRows(t *testing.T) {
	setupModelTestDB(t)
	user := User{Username: "log-filter-user", Password: "password", AffCode: "log-filter-user"}
	require.NoError(t, DB.Create(&user).Error)
	now := time.Now().Unix()
	base := Log{
		UserId:             user.Id,
		Username:           user.Username,
		CreatedAt:          now,
		UsageSource:        LogUsageSourceText,
		ModelName:          "gpt-4o",
		TokenId:            5,
		TokenName:          "key",
		ScopeType:          AccountContextTypePersonal,
		ScopeId:            user.Id,
		BillingAccountType: AccountContextTypePersonal,
		BillingAccountId:   user.Id,
		ActorUserId:        user.Id,
		CreatorUserId:      user.Id,
		ResponsibleUserId:  user.Id,
	}
	consume := base
	consume.Type = LogTypeConsume
	consume.Content = "consume"
	consume.RequestId = "list-consume"
	errorLog := base
	errorLog.Type = LogTypeError
	errorLog.Content = "error"
	errorLog.RequestId = "list-error"
	usageFailure := base
	usageFailure.Type = LogTypeUsageFailure
	usageFailure.Outcome = UsageOutcomeFailed
	usageFailure.Content = "usage failure"
	usageFailure.RequestId = "list-usage-failure"
	require.NoError(t, LOG_DB.Create(&[]Log{consume, errorLog, usageFailure}).Error)

	allLogs, total, err := GetAllLogs(LogTypeUnknown, 0, 0, "", "", "", 0, 20, 0, "", "", "", "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, allLogs, 2)
	for _, log := range allLogs {
		assert.NotEqual(t, LogTypeUsageFailure, log.Type)
	}

	explicitAll, total, err := GetAllLogs(LogTypeUsageFailure, 0, 0, "", "", "", 0, 20, 0, "", "", "", "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)
	require.Empty(t, explicitAll)

	userLogs, total, err := GetUserLogs(user.Id, LogTypeUnknown, 0, 0, "", "", 0, 20, "", "", "", false, "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, userLogs, 2)
	for _, log := range userLogs {
		assert.NotEqual(t, LogTypeUsageFailure, log.Type)
	}

	explicitUserLogs, total, err := GetUserLogs(user.Id, LogTypeUsageFailure, 0, 0, "", "", 0, 20, "", "", "", false, "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)
	require.Empty(t, explicitUserLogs)

	errorLogs, total, err := GetUserLogs(user.Id, LogTypeError, 0, 0, "", "", 0, 20, "", "", "", false, "", 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, errorLogs, 1)
	assert.Equal(t, LogTypeError, errorLogs[0].Type)

	tokenLogs, err := GetLogByTokenId(5)
	require.NoError(t, err)
	require.Len(t, tokenLogs, 2)
	for _, log := range tokenLogs {
		assert.NotEqual(t, LogTypeUsageFailure, log.Type)
	}
}

func TestBackfillLogUsageFieldsPreservesExplicitTestSource(t *testing.T) {
	db := newBillingTestDB(t)
	origLog, origDB := LOG_DB, DB
	origOptions := common.OptionMap
	LOG_DB, DB = db, db
	common.OptionMap = map[string]string{}
	require.NoError(t, db.AutoMigrate(&Option{}))
	t.Cleanup(func() { LOG_DB, DB, common.OptionMap = origLog, origDB, origOptions })

	row := Log{UserId: 1, Type: LogTypeConsume, UsageSource: LogUsageSourceTest, ModelName: "gpt-4o", Other: `{"cache_tokens":15}`}
	require.NoError(t, db.Create(&row).Error)
	legacyChannelTest := Log{
		UserId:      1,
		Type:        LogTypeConsume,
		UsageSource: LogUsageSourceText,
		ModelName:   "gpt-4o",
		TokenId:     0,
		TokenName:   "模型测试",
		Content:     "模型测试",
		Other:       `{}`,
	}
	require.NoError(t, db.Create(&legacyChannelTest).Error)

	require.NoError(t, BackfillLogUsageFields())
	var got Log
	require.NoError(t, db.First(&got, row.Id).Error)
	assert.Equal(t, LogUsageSourceTest, got.UsageSource)
	assert.Equal(t, 15, got.CacheTokens)
	var gotLegacy Log
	require.NoError(t, db.First(&gotLegacy, legacyChannelTest.Id).Error)
	assert.Equal(t, LogUsageSourceTest, gotLegacy.UsageSource)
}

func TestTakeRefundBatchDeltasHonorsCanceledContextWhileFlushInFlight(t *testing.T) {
	batchUpdateMu.Lock()
	previousInflight := batchInflightUsers
	previousDone := batchFlushDone
	done := make(chan struct{})
	batchInflightUsers = map[int]struct{}{7: {}}
	batchFlushDone = done
	batchUpdateMu.Unlock()
	t.Cleanup(func() {
		batchUpdateMu.Lock()
		batchInflightUsers = previousInflight
		batchFlushDone = previousDone
		batchUpdateMu.Unlock()
		close(done)
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := TakeRefundBatchDeltas(ctx, 7, 0, 0)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestNormalizeRecordConsumeLogParamsClassifiesChannelTestUsageSource(t *testing.T) {
	channelTest := RecordConsumeLogParams{TokenName: "模型测试", Content: "模型测试"}
	NormalizeRecordConsumeLogParams(7, &channelTest)
	assert.Equal(t, LogUsageSourceTest, channelTest.UsageSource)

	regular := RecordConsumeLogParams{ModelName: "gpt-4o"}
	NormalizeRecordConsumeLogParams(7, &regular)
	assert.Equal(t, LogUsageSourceText, regular.UsageSource)

	explicit := RecordConsumeLogParams{UsageSource: LogUsageSourceFee}
	NormalizeRecordConsumeLogParams(7, &explicit)
	assert.Equal(t, LogUsageSourceFee, explicit.UsageSource)
}
