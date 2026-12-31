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
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolvedModelMetaAPI(t *testing.T) {
	oldMain, oldLog, oldRedis := common.MainDatabaseType(), common.LogDatabaseType(), common.RedisEnabled
	original, originalLog := model.DB, model.LOG_DB
	t.Cleanup(func() {
		model.DB, model.LOG_DB = original, originalLog
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled = oldRedis
		model.InvalidatePricingCache()
	})
	setupModelListControllerTestDB(t)
	router := gin.New()
	const path = "/api/models/resolve"
	router.GET(path, ResolveModelMeta)
	router.PUT(path, SaveResolvedModelMeta)
	var response struct {
		Success bool                    `json:"success"`
		Data    model.ResolvedModelMeta `json:"data"`
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path+"?model_name=vendor%2Fchat&channel_id=7", nil))
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, recorder.Body.String())
	require.Equal(t, "vendor/chat", response.Data.Model.ModelName)
	require.NotEmpty(t, response.Data.Version)
	for _, tc := range []struct {
		name    string
		changes gin.H
		success bool
		status  int
	}{
		{"reject array pretending to be configured endpoints", gin.H{"endpoints": `["openai"]`}, false, http.StatusOK},
		{"reject invalid visibility", gin.H{"status": 2}, false, http.StatusOK},
		{"persist explicit off flags and a user-defined endpoint", gin.H{"status": 0, "sync_official": 0, "endpoints": `{"openai":"/v1/chat/completions"}`}, true, http.StatusOK},
		{"reject an obsolete create draft", gin.H{"description": "stale"}, false, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := common.Marshal(gin.H{
				"model_name": "vendor/chat", "channel_id": 7, "version": response.Data.Version, "changes": tc.changes,
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			var result struct {
				Success bool                    `json:"success"`
				Data    model.ResolvedModelMeta `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, tc.success, result.Success, w.Body.String())
			if tc.success {
				assert.NotZero(t, result.Data.Model.Id)
				assert.Zero(t, result.Data.Model.Status)
				assert.Zero(t, result.Data.Model.SyncOfficial)
				assert.Equal(t, `{"openai":"/v1/chat/completions"}`, result.Data.Model.Endpoints)
			}
		})
	}
}

func TestModelMetadataRevisionAPI(t *testing.T) {
	oldMain, oldLog, oldRedis := common.MainDatabaseType(), common.LogDatabaseType(), common.RedisEnabled
	original, originalLog := model.DB, model.LOG_DB
	t.Cleanup(func() {
		model.DB, model.LOG_DB = original, originalLog
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled = oldRedis
		model.InvalidatePricingCache()
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	row := model.Model{ModelName: "metadata-race-377", Status: 1, SyncOfficial: 1}
	require.NoError(t, row.Insert())
	router := gin.New()
	const path = "/api/models/"
	router.GET(path+":id", GetModelMeta)
	router.PUT(path, UpdateModelMeta)
	detail := func() string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+strconv.Itoa(row.Id), nil))
		require.Equal(t, http.StatusOK, rec.Code)
		var response struct {
			Success bool `json:"success"`
			Data    struct {
				Version   string `json:"version"`
				Endpoints string `json:"endpoints"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		require.True(t, response.Success)
		require.NotEmpty(t, response.Data.Version)
		require.NotEmpty(t, response.Data.Endpoints, "The response adds inferred endpoint data to an empty stored field")
		return response.Data.Version
	}
	save := func(version, description string, code int) {
		payload := gin.H{"id": row.Id, "model_name": row.ModelName, "description": description, "status": 1, "sync_official": 1}
		if version != "" {
			payload["version"] = version
		}
		body, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, code, rec.Code, rec.Body.String())
		var response struct {
			Success bool   `json:"success"`
			Reason  string `json:"reason"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		assert.Equal(t, code == http.StatusOK, response.Success)
		if code == http.StatusConflict {
			assert.Equal(t, "model_metadata_conflict", response.Reason)
		}
	}
	initial := detail()
	save("", "missing", http.StatusConflict)
	save(initial, "changed", http.StatusOK)
	next := detail()
	require.NotEqual(t, initial, next)
	save(initial, "stale", http.StatusConflict)
	var saved model.Model
	require.NoError(t, db.First(&saved, row.Id).Error)
	assert.Equal(t, "changed", saved.Description)
	assert.Empty(t, saved.Endpoints)
	save(next, "retry", http.StatusOK)
}
