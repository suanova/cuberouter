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
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/pricesheet"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

func newPriceSheetControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	originalDB, originalLogDB := model.DB, model.LOG_DB
	originalOptions := common.OptionMap
	originalRedis := common.RedisEnabled
	originalMemoryCache := common.MemoryCacheEnabled
	originalMainType, originalLogType := common.MainDatabaseType(), common.LogDatabaseType()

	model.DB, model.LOG_DB = db, db
	common.OptionMap = map[string]string{}
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(
		&model.PriceSheetSnapshot{},
		&model.PriceSheetDiscount{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
		&model.Option{},
		&model.Channel{},
	))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = originalDB, originalLogDB
		common.OptionMap = originalOptions
		common.RedisEnabled = originalRedis
		common.MemoryCacheEnabled = originalMemoryCache
		common.SetDatabaseTypes(originalMainType, originalLogType)
	})
	return db
}

func callPriceSheetHandler(t *testing.T, handler gin.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	handler(context)
	return recorder
}

func createEnabledAstraflowChannel(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&model.Channel{
		Type:   constant.ChannelTypeAstraFlow,
		Status: common.ChannelStatusEnabled,
		Key:    "sk-astraflow-channel-key",
		Name:   "astraflow-price-source",
	}).Error)
}

func multipartRequestBody(t *testing.T, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return body, writer.FormDataContentType()
}

func priceSheetDiscountWorkbook(t *testing.T) []byte {
	t.Helper()
	file := excelize.NewFile()
	defer file.Close()
	sheet := file.GetSheetName(0)
	require.NoError(t, file.SetCellValue(sheet, "A1", "id"))
	require.NoError(t, file.SetCellValue(sheet, "B1", "折扣"))
	require.NoError(t, file.SetCellValue(sheet, "A2", "qwen3-coder"))
	require.NoError(t, file.SetCellValue(sheet, "B2", 0.9))
	buffer, err := file.WriteToBuffer()
	require.NoError(t, err)
	return buffer.Bytes()
}

func TestUploadDiscountsRejectsMalformedFileWithoutWriting(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	gin.SetMode(gin.TestMode)

	body, contentType := multipartRequestBody(t, "bad.xlsx", []byte("not an xlsx"))
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/discounts", body)
	context.Request.Header.Set("Content-Type", contentType)
	context.Set("id", 1)

	UploadPriceSheetDiscounts(context)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)

	var count int64
	require.NoError(t, db.Model(&model.PriceSheetDiscount{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestUploadDiscountsStoresAndPreviews(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	createEnabledAstraflowChannel(t, db)
	gin.SetMode(gin.TestMode)

	today := pricesheet.BusinessDate(time.Now())
	require.NoError(t, model.ReplacePriceSheetSnapshots(today, map[string]map[string]string{
		pricesheet.LocalSourceKey: {
			"qwen3-coder": `{"model_name":"qwen3-coder","input":1,"output":2}`,
		},
		"astraflow": {
			"qwen3-coder": `{"model_name":"qwen3-coder","tiers":[{"condition":"base","rates":[{"charge_item":"input","price":1,"unit":"token"}]}]}`,
		},
	}))

	body, contentType := multipartRequestBody(t, "UC0714.xlsx", priceSheetDiscountWorkbook(t))
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/discounts", body)
	context.Request.Header.Set("Content-Type", contentType)
	context.Set("id", 7)

	UploadPriceSheetDiscounts(context)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Source      string   `json:"source"`
			SourceLabel string   `json:"source_label"`
			DateCol     string   `json:"date_col"`
			ModelCount  int      `json:"model_count"`
			Matched     int      `json:"matched"`
			Unmatched   []string `json:"unmatched"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success, recorder.Body.String())
	assert.Equal(t, "astraflow", payload.Data.Source)
	assert.Equal(t, "星图", payload.Data.SourceLabel)
	assert.Equal(t, "0714", payload.Data.DateCol)
	assert.Equal(t, 1, payload.Data.ModelCount)
	assert.Equal(t, 1, payload.Data.Matched)
	assert.Empty(t, payload.Data.Unmatched)

	discounts, err := model.PriceSheetDiscounts("astraflow", "0714")
	require.NoError(t, err)
	require.Contains(t, discounts, "qwen3-coder")
	assert.InDelta(t, 0.9, discounts["qwen3-coder"], 1e-9)

	var stored model.PriceSheetDiscount
	require.NoError(t, db.Where("source = ? AND date_col = ? AND model_name = ?", "astraflow", "0714", "qwen3-coder").First(&stored).Error)
	assert.Equal(t, 7, stored.UploadedBy)
}

func TestExportQuoteReturnsXLSX(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	gin.SetMode(gin.TestMode)

	require.NoError(t, model.ReplacePriceSheetSnapshots("2026-06-30", map[string]map[string]string{
		pricesheet.LocalSourceKey: {
			"m": `{"model_name":"m","input":1,"output":2}`,
		},
	}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/export",
		strings.NewReader(`{"date":"2026-12-01"}`))
	context.Request.Header.Set("Content-Type", "application/json")

	ExportPriceSheetQuote(context)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		recorder.Header().Get("Content-Type"))
	assert.Contains(t, recorder.Header().Get("Content-Disposition"), "price-sheet-2026-12-01.xlsx")

	file, err := excelize.OpenReader(bytes.NewReader(recorder.Body.Bytes()))
	require.NoError(t, err)
	defer file.Close()
	assert.Equal(t, "报价单", file.GetSheetName(0))
}

func TestQuoteRejectsMalformedDate(t *testing.T) {
	newPriceSheetControllerTestDB(t)

	recorder := callPriceSheetHandler(t, GeneratePriceSheetQuote, http.MethodPost,
		"/api/price_sheet/quote", `{"date":"abc"}`)

	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.NotEmpty(t, payload.Message)
}

func TestUploadDiscountsRejectsHeaderOnlySheetWithoutWiping(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	createEnabledAstraflowChannel(t, db)
	require.NoError(t, model.ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"kept": 0.9}, 1))

	file := excelize.NewFile()
	defer file.Close()
	sheet := file.GetSheetName(0)
	require.NoError(t, file.SetCellValue(sheet, "A1", "id"))
	require.NoError(t, file.SetCellValue(sheet, "B1", "折扣"))
	buffer, err := file.WriteToBuffer()
	require.NoError(t, err)

	body, contentType := multipartRequestBody(t, "UC0714.xlsx", buffer.Bytes())
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/discounts", body)
	context.Request.Header.Set("Content-Type", contentType)
	context.Set("id", 1)

	UploadPriceSheetDiscounts(context)

	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)

	discounts, err := model.PriceSheetDiscounts("astraflow", "0714")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"kept": 0.9}, discounts)
}

func TestExportQuoteRejectsInvalidDiscounts(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	require.NoError(t, model.ReplacePriceSheetSnapshots("2026-06-30", map[string]map[string]string{
		pricesheet.LocalSourceKey: {
			"m": `{"model_name":"m","input":1,"output":2}`,
		},
	}))

	for _, body := range []string{
		`{"date":"2026-12-01","discounts":{"m":-0.5}}`,
		`{"date":"2026-12-01","discounts":{"m":1.5}}`,
	} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/export", strings.NewReader(body))
		context.Request.Header.Set("Content-Type", "application/json")

		ExportPriceSheetQuote(context)

		var payload struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload), body)
		assert.False(t, payload.Success, body)
	}
}

func TestUploadDiscountsReplacesOnlyTheFileNameDate(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	createEnabledAstraflowChannel(t, db)
	require.NoError(t, model.ReplacePriceSheetDiscounts("astraflow", "0714", map[string]float64{"old": 0.5}, 1))
	require.NoError(t, model.ReplacePriceSheetDiscounts("astraflow", "0715", map[string]float64{"kept": 0.8}, 1))

	body, contentType := multipartRequestBody(t, "UC0714.xlsx", priceSheetDiscountWorkbook(t))
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/discounts", body)
	context.Request.Header.Set("Content-Type", contentType)
	context.Set("id", 2)

	UploadPriceSheetDiscounts(context)

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			DateCol string `json:"date_col"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success, recorder.Body.String())
	assert.Equal(t, "0714", payload.Data.DateCol)

	stored, err := model.PriceSheetDiscounts("astraflow", "0714")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"qwen3-coder": 0.9}, stored)

	kept, err := model.PriceSheetDiscounts("astraflow", "0715")
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"kept": 0.8}, kept)
}

func TestTriggerSyncRequiresAstraflowChannel(t *testing.T) {
	newPriceSheetControllerTestDB(t)

	recorder := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")

	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.NotEmpty(t, payload.Message)
}

func TestTriggerSyncEnqueuesAndDedupsWithAstraflowChannel(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	createEnabledAstraflowChannel(t, db)

	type triggerPayload struct {
		Success bool `json:"success"`
		Data    struct {
			TaskID  string `json:"task_id"`
			Created bool   `json:"created"`
		} `json:"data"`
	}

	first := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")
	var firstPayload triggerPayload
	require.NoError(t, common.Unmarshal(first.Body.Bytes(), &firstPayload))
	require.True(t, firstPayload.Success, first.Body.String())
	assert.NotEmpty(t, firstPayload.Data.TaskID)
	assert.True(t, firstPayload.Data.Created)

	second := callPriceSheetHandler(t, TriggerPriceSheetSync, http.MethodPost, "/api/price_sheet/sync", "")
	var secondPayload triggerPayload
	require.NoError(t, common.Unmarshal(second.Body.Bytes(), &secondPayload))
	require.True(t, secondPayload.Success, second.Body.String())
	assert.Equal(t, firstPayload.Data.TaskID, secondPayload.Data.TaskID)
	assert.False(t, secondPayload.Data.Created)
}

func TestPriceSheetSyncHandlerIsManualOnly(t *testing.T) {
	db := newPriceSheetControllerTestDB(t)
	handler := priceSheetSyncHandler{}

	assert.Equal(t, model.SystemTaskTypePriceSheetSync, handler.Type())
	assert.False(t, handler.Enabled())
	assert.Equal(t, 14*24*time.Hour, handler.Interval())
	assert.Nil(t, handler.NewPayload())

	createEnabledAstraflowChannel(t, db)
	assert.False(t, handler.Enabled(), "auto sync must stay off; admins trigger it manually")
}

func TestQuoteRejectsOversizedTrailingBody(t *testing.T) {
	newPriceSheetControllerTestDB(t)
	gin.SetMode(gin.TestMode)

	// A tiny valid object followed by more than the body limit in whitespace:
	// the whole body must be read through the limiter, not just the first JSON
	// value. ContentLength -1 makes the request chunked.
	payload := `{"date":"2026-12-01"}` + strings.Repeat(" ", maxPriceSheetJSONBytes+1)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/price_sheet/quote", strings.NewReader(payload))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Request.ContentLength = -1

	translatedKey := ""
	originalTranslate := common.TranslateMessage
	common.TranslateMessage = func(_ *gin.Context, key string, _ ...map[string]any) string {
		translatedKey = key
		return key
	}
	t.Cleanup(func() { common.TranslateMessage = originalTranslate })

	GeneratePriceSheetQuote(context)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, i18n.MsgPriceSheetRequestTooLarge, translatedKey)
}
