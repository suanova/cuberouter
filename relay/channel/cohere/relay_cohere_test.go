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
package cohere

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCohereRerankOrganizationUsage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLog := model.DB, model.LOG_DB
	mainKind, logKind := common.MainDatabaseType(), common.LogDatabaseType()
	redis, batch, logs := common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false
	t.Cleanup(func() {
		service.WaitForBackgroundWork()
		model.WaitForQuotaCacheWorkers()
		model.DB, model.LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(mainKind, logKind)
		common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = redis, batch, logs
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Organization{}, &model.OrganizationMember{}, &model.OrganizationBillingSession{},
		&model.OrganizationBillingRecord{}, &model.OrganizationExchangeRate{}, &model.Model{}, &model.Vendor{}, &model.Channel{}))
	for _, tc := range []struct {
		name, units string
		charge      *int
	}{
		{"missing", `{"search_units":1}`, nil},
		{"null", `{"input_tokens":null,"output_tokens":0}`, nil},
		{"output only", `{"output_tokens":3}`, nil},
		{"incomplete zero", `{"input_tokens":0}`, nil},
		{"explicit zero", `{"input_tokens":0,"output_tokens":0}`, common.GetPointer(0)},
		{"input only", `{"input_tokens":4}`, common.GetPointer(4)},
		{"reported", `{"input_tokens":4,"output_tokens":2}`, common.GetPointer(6)},
		{"invalid", `{"input_tokens":5,"output_tokens":-1}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			org := model.Organization{Name: tc.name, Slug: common.GetUUID(), Quota: 100}
			require.NoError(t, db.Create(&org).Error)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/rerank", nil)
			info := &relaycommon.RelayInfo{
				IsPlayground: true, BillingAccountType: model.AccountContextTypeOrganization,
				BillingAccountId: org.Id, OrganizationId: org.Id, RequestId: common.NewRequestId(),
				OriginModelName: "rerank", RelayMode: relayconstant.RelayModeRerank,
				ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1}, StartTime: time.Now(),
			}
			info.PriceData.ModelRatio, info.PriceData.CompletionRatio, info.PriceData.GroupRatioInfo.GroupRatio = 1, 1, 1
			info.SetEstimatePromptTokens(17)
			require.Nil(t, service.PreConsumeBilling(c, 8, info))
			require.Nil(t, service.BeginOrganizationRelay(info))
			body := `{"results":[],"meta":{"billed_units":` + tc.units + `}}`
			usage, apiErr := cohereRerankHandler(c, &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, info)
			require.Nil(t, apiErr)
			service.PostTextConsumeQuota(c, info, usage, nil)
			service.WaitForBackgroundWork()
			var session model.OrganizationBillingSession
			require.NoError(t, db.First(&session, info.OrganizationBillingSessionId).Error)
			require.NoError(t, db.First(&org, org.Id).Error)
			assert.Equal(t, tc.charge, session.SyncActualQuota)
			if tc.charge == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Equal(t, 8, org.UsedQuota)
				return
			}
			assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
			assert.Equal(t, *tc.charge, org.UsedQuota)
		})
	}
}

func TestCohereRerankPersonalEstimate(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{}
	info.SetEstimatePromptTokens(17)
	for _, body := range []string{`{"results":[]}`, `{"meta":{"billed_units":{"input_tokens":0,"output_tokens":0}}}`} {
		usage, apiErr := cohereRerankHandler(c, &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, info)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		assert.Equal(t, 17, usage.PromptTokens)
		assert.Equal(t, 17, usage.TotalTokens)
	}
}
