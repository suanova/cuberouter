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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		{name: "out of range becomes one", input: 1.2, want: 1},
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
