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
package middleware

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
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupErrorMetricsMiddlewareTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ErrorMetric{}, &model.ErrorMetricAttempts{}))
	previousDB := model.DB
	previousNode := common.NodeName
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		common.NodeName = previousNode
	})
}

func uniqueErrorMetricsNode(t *testing.T, prefix string) string {
	t.Helper()
	return fmt.Sprintf("%s-%s-%d", prefix, t.Name(), time.Now().UnixNano())
}

func queryNodeErrors(t *testing.T, node string) perfmetrics.ErrorQueryResult {
	t.Helper()
	result, err := perfmetrics.QueryErrors(perfmetrics.ErrorQueryParams{Hours: 1, Node: node})
	require.NoError(t, err)
	return result
}

func TestRelayCapacityRecordsExplicitAttributionAndAttempts(t *testing.T) {
	setupErrorMetricsMiddlewareTestDB(t)
	node := uniqueErrorMetricsNode(t, "mw-explicit")
	common.NodeName = node
	engine := gin.New()
	engine.Use(RelayCapacity())
	engine.GET("/fail", func(c *gin.Context) {
		SetRequestErrorAttribution(c, errattribution.Attribution{
			Source: errattribution.SourceUpstream, Category: "http", Code: "500",
		})
		c.Status(http.StatusInternalServerError)
	})
	engine.GET("/ok", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fail", nil))
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ok", nil))

	result := queryNodeErrors(t, node)
	require.Len(t, result.Series, 1)
	assert.Equal(t, int64(1), result.Series[0].Upstream)
	assert.Equal(t, int64(2), result.Series[0].Attempts)
	require.Len(t, result.Breakdown.ByNode, 1)
	assert.Equal(t, "upstream", result.Breakdown.ByNode[0].TopSource)
	assert.Equal(t, "http", result.Breakdown.ByNode[0].TopCategory)
	assert.Equal(t, "500", result.Breakdown.ByNode[0].TopCode)
}

func TestRelayCapacityFallbackContextCodeAndStatus(t *testing.T) {
	setupErrorMetricsMiddlewareTestDB(t)
	node := uniqueErrorMetricsNode(t, "mw-fallback")
	common.NodeName = node
	engine := gin.New()
	engine.Use(RelayCapacity())
	engine.GET("/bad-request", func(c *gin.Context) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "bad request", types.ErrorCodeInvalidRequest)
	})
	engine.GET("/overloaded", func(c *gin.Context) {
		SetRequestErrorCode(c, "system_overloaded")
		c.AbortWithStatus(http.StatusServiceUnavailable)
	})

	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/bad-request", nil))
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/overloaded", nil))

	result := queryNodeErrors(t, node)
	require.Len(t, result.Series, 1)
	assert.Equal(t, int64(1), result.Series[0].Client)
	assert.Equal(t, int64(1), result.Series[0].Gateway)
	assert.Equal(t, int64(2), result.Series[0].Attempts)
	require.Len(t, result.Breakdown.ByCategory, 2)
	var sawClientRequest, sawOverload bool
	for _, row := range result.Breakdown.ByCategory {
		if row.Source == "client" && row.Category == "request" && row.Code == "invalid_request" {
			sawClientRequest = true
		}
		if row.Source == "gateway" && row.Category == "overload" && row.Code == "503" {
			sawOverload = true
		}
	}
	assert.True(t, sawClientRequest)
	assert.True(t, sawOverload)
}

func TestRelayCapacityRecordsPanicAndRepanics(t *testing.T) {
	setupErrorMetricsMiddlewareTestDB(t)
	node := uniqueErrorMetricsNode(t, "mw-panic")
	common.NodeName = node
	engine := gin.New()
	engine.Use(gin.Recovery(), RelayCapacity())
	engine.GET("/panic", func(c *gin.Context) {
		panic("boom")
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	assert.Equal(t, http.StatusInternalServerError, recorder.Code)

	result := queryNodeErrors(t, node)
	require.Len(t, result.Series, 1)
	assert.Equal(t, int64(1), result.Series[0].Gateway)
	assert.Equal(t, int64(1), result.Series[0].Attempts)
	require.Len(t, result.Breakdown.ByCategory, 1)
	assert.Equal(t, "internal", result.Breakdown.ByCategory[0].Category)
	assert.Equal(t, "panic", result.Breakdown.ByCategory[0].Code)
}
