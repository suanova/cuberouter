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
package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGetErrorMetricsReturnsSeriesAndBreakdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ErrorMetric{}, &model.ErrorMetricAttempts{}))

	previousDB := model.DB
	previousNode := common.NodeName
	model.DB = db
	node := fmt.Sprintf("controller-error-metrics-node-%d", time.Now().UnixNano())
	common.NodeName = node
	t.Cleanup(func() {
		model.DB = previousDB
		common.NodeName = previousNode
	})

	attr := &errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"}
	perfmetrics.RecordRelayOutcome(perfmetrics.ErrorOutcome{ModelName: "m1", ChannelId: 7, Attribution: attr})
	perfmetrics.RecordRelayOutcome(perfmetrics.ErrorOutcome{ModelName: "m1", ChannelId: 7})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/error-metrics?hours=1&node="+node, nil)
	GetErrorMetrics(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Hours       int   `json:"hours"`
			StepSeconds int64 `json:"step_seconds"`
			Series      []struct {
				Ts       int64 `json:"ts"`
				Gateway  int64 `json:"gateway"`
				Attempts int64 `json:"attempts"`
			} `json:"series"`
			Breakdown struct {
				ByCategory []struct {
					Source   string `json:"source"`
					Category string `json:"category"`
					Code     string `json:"code"`
					Count    int64  `json:"count"`
				} `json:"by_category"`
			} `json:"breakdown"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.Equal(t, 1, payload.Data.Hours)
	assert.Equal(t, int64(60), payload.Data.StepSeconds)
	require.Len(t, payload.Data.Series, 1)
	assert.Equal(t, int64(1), payload.Data.Series[0].Gateway)
	assert.Equal(t, int64(2), payload.Data.Series[0].Attempts)
	require.Len(t, payload.Data.Breakdown.ByCategory, 1)
	assert.Equal(t, "gateway", payload.Data.Breakdown.ByCategory[0].Source)
	assert.Equal(t, "transport", payload.Data.Breakdown.ByCategory[0].Category)
	assert.Equal(t, "dns", payload.Data.Breakdown.ByCategory[0].Code)
	assert.Equal(t, int64(1), payload.Data.Breakdown.ByCategory[0].Count)
}
