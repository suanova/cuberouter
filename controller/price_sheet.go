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
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/pricesheet"
	"github.com/QuantumNous/new-api/setting/price_sheet_setting"

	"github.com/gin-gonic/gin"
)

// maxDiscountSheetBytes caps the uploaded discount workbook size.
const maxDiscountSheetBytes = 5 << 20

type priceSheetSourceMeta struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

type priceSheetLastSync struct {
	TaskID    string                 `json:"task_id"`
	Status    model.SystemTaskStatus `json:"status"`
	UpdatedAt int64                  `json:"updated_at"`
	Error     string                 `json:"error,omitempty"`
}

// GetPriceSheetMeta reports what the generate page needs: today, available
// snapshot dates per source, discount date columns, active sources and the
// latest sync task state.
func GetPriceSheetMeta(c *gin.Context) {
	sources := pricesheet.EnabledSources()
	snapshotDates := make(map[string][]string, len(sources)+1)
	sourceMeta := make([]priceSheetSourceMeta, 0, len(sources))
	for _, source := range sources {
		dates, err := model.PriceSheetSnapshotDates(source.Key())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if dates == nil {
			dates = []string{}
		}
		snapshotDates[source.Key()] = dates
		sourceMeta = append(sourceMeta, priceSheetSourceMeta{
			Key:     source.Key(),
			Label:   source.Label(),
			Enabled: true,
		})
	}

	localDates, err := model.PriceSheetSnapshotDates(pricesheet.LocalSourceKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if localDates == nil {
		localDates = []string{}
	}
	snapshotDates[pricesheet.LocalSourceKey] = localDates

	discountColumns, err := model.PriceSheetDiscountDateCols()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	sort.Strings(discountColumns)

	var lastSync *priceSheetLastSync
	latestTasks, err := model.GetLatestSystemTasks([]string{model.SystemTaskTypePriceSheetSync})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if task, ok := latestTasks[model.SystemTaskTypePriceSheetSync]; ok && task != nil {
		lastSync = &priceSheetLastSync{
			TaskID:    task.TaskID,
			Status:    task.Status,
			UpdatedAt: task.UpdatedAt,
			Error:     task.Error,
		}
	}

	common.ApiSuccess(c, gin.H{
		"today":            pricesheet.BusinessDate(time.Now()),
		"snapshot_dates":   snapshotDates,
		"discount_columns": discountColumns,
		"sources":          sourceMeta,
		"configured":       len(sources) > 0,
		"last_sync":        lastSync,
	})
}

// GeneratePriceSheetQuote builds the quote for a date from the latest
// snapshots on or before it.
func GeneratePriceSheetQuote(c *gin.Context) {
	var req struct {
		Date string `json:"date"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Date == "" {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDateRequired)
		return
	}

	result, err := pricesheet.GenerateQuote(c.Request.Context(), req.Date, pricesheet.EnabledSources())
	if err != nil {
		respondPriceSheetQuoteError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

// ExportPriceSheetQuote rebuilds the quote, keeps the requested rows (all rows
// when models is empty), applies page-edited discounts and streams the xlsx.
func ExportPriceSheetQuote(c *gin.Context) {
	var req struct {
		Date      string              `json:"date"`
		Models    []string            `json:"models"`
		Discounts map[string]*float64 `json:"discounts"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Date == "" {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDateRequired)
		return
	}
	for modelName, discount := range req.Discounts {
		if discount == nil {
			continue
		}
		if math.IsNaN(*discount) || math.IsInf(*discount, 0) || *discount < 0 || *discount > 1 {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetInvalidDiscount, map[string]any{"Model": modelName})
			return
		}
	}

	result, err := pricesheet.GenerateQuote(c.Request.Context(), req.Date, pricesheet.EnabledSources())
	if err != nil {
		respondPriceSheetQuoteError(c, err)
		return
	}

	rows := result.Rows
	if len(req.Models) > 0 {
		byName := make(map[string]pricesheet.Row, len(rows))
		for _, row := range rows {
			if _, exists := byName[row.ModelName]; !exists {
				byName[row.ModelName] = row
			}
		}
		filtered := make([]pricesheet.Row, 0, len(req.Models))
		for _, name := range req.Models {
			if row, ok := byName[name]; ok {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	for i := range rows {
		if discount, ok := req.Discounts[rows[i].ModelName]; ok {
			// nil clears the stored discount for this export only.
			rows[i].ApplyDiscount(discount)
		}
	}

	data, err := pricesheet.ExportQuoteXLSX(rows)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=price-sheet-%s.xlsx", req.Date))
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data)
}

// UploadPriceSheetDiscounts parses a discount workbook, replaces the stored
// values of every MMDD column it carries, and returns a match preview.
func UploadPriceSheetDiscounts(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDiscountSheetBytes)

	file, err := c.FormFile("file")
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetFileTooLarge)
			return
		}
		common.ApiErrorI18n(c, i18n.MsgPriceSheetFileReadFailed)
		return
	}
	if file.Size > maxDiscountSheetBytes {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetFileTooLarge)
		return
	}
	opened, err := file.Open()
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetFileReadFailed)
		return
	}
	defer opened.Close()
	data, err := io.ReadAll(opened)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetFileReadFailed)
		return
	}

	sheet, err := pricesheet.ParseDiscountSheet(data)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDiscountParseFailed, map[string]any{"Error": err.Error()})
		return
	}

	uploadedBy := c.GetInt("id")
	columns := make(map[string]map[string]float64, len(sheet.DateColumns))
	stored := make([]string, 0, len(sheet.DateColumns))
	for _, mmdd := range sheet.DateColumns {
		values := sheet.Discounts[mmdd]
		if len(values) == 0 {
			// A partially filled workbook must not wipe a column it does not carry.
			continue
		}
		columns[mmdd] = values
		stored = append(stored, mmdd)
	}
	if err := model.ReplacePriceSheetDiscountColumns(columns, uploadedBy); err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDiscountSaveFailed, map[string]any{"Error": err.Error()})
		return
	}

	matched, unmatched, err := pricesheet.PreviewDiscount(c.Request.Context(), sheet, pricesheet.EnabledSources())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"date_columns": sheet.DateColumns,
		"stored":       stored,
		"model_count":  sheet.ModelCount,
		"matched":      matched,
		"unmatched":    unmatched,
	})
}

func respondPriceSheetQuoteError(c *gin.Context, err error) {
	if errors.Is(err, pricesheet.ErrPriceSheetInvalidDate) {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetInvalidDate)
		return
	}
	if errors.Is(err, pricesheet.ErrPriceSheetSnapshotMissing) {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetSnapshotMissing)
		return
	}
	common.ApiError(c, err)
}

// validatePriceSheetKey is a seam so handler tests can avoid the upstream
// network; production uses the AstraFlow model-list validation.
var validatePriceSheetKey = pricesheet.ValidateAstraflowKey

// GetPriceSheetSettings reports whether the AstraFlow API key is configured.
// The key itself is never sent back.
func GetPriceSheetSettings(c *gin.Context) {
	common.ApiSuccess(c, gin.H{
		"astraflow_api_key_set": price_sheet_setting.Get().AstraflowApiKey != "",
	})
}

// UpdatePriceSheetSettings validates and stores the AstraFlow model API key.
// Absent or empty fields keep the current value (the UI leaves the key blank
// to mean "unchanged").
func UpdatePriceSheetSettings(c *gin.Context) {
	var req struct {
		AstraflowApiKey *string `json:"astraflow_api_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if req.AstraflowApiKey != nil && *req.AstraflowApiKey != "" {
		if err := validatePriceSheetKey(c.Request.Context(), *req.AstraflowApiKey); err != nil {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetInvalidKey, map[string]any{"Error": err.Error()})
			return
		}
		if err := model.UpdateOption("price_sheet_setting.astraflow_api_key", *req.AstraflowApiKey); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	GetPriceSheetSettings(c)
}

// TriggerPriceSheetSync enqueues one price_sheet_sync system task. An active
// task of the same type is returned instead of creating a duplicate.
func TriggerPriceSheetSync(c *gin.Context) {
	if !price_sheet_setting.Configured() {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetNotConfigured)
		return
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypePriceSheetSync, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"task_id": task.TaskID,
		"created": created,
	})
}
