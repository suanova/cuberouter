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

	"github.com/gin-gonic/gin"
)

// maxDiscountSheetBytes caps the uploaded discount workbook size.
const maxDiscountSheetBytes = 5 << 20

// maxPriceSheetJSONBytes caps the JSON bodies of the quote and export
// handlers; the payloads are tiny (a date, row keys, discounts), so this only
// bounds abuse.
const maxPriceSheetJSONBytes = 1 << 20

// bindPriceSheetJSON reads the complete body through a byte limiter and then
// decodes it. Reading to EOF (instead of letting the JSON decoder stop after
// the first value) makes the limit cover trailing bytes too, including
// chunked requests padded with whitespace. It returns false after writing the
// appropriate error response.
func bindPriceSheetJSON(c *gin.Context, payload any) bool {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxPriceSheetJSONBytes)
	data, err := io.ReadAll(body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetRequestTooLarge)
			return false
		}
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDateRequired)
		return false
	}
	if err := common.Unmarshal(data, payload); err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDateRequired)
		return false
	}
	return true
}

type priceSheetSourceMeta struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

type priceSheetLastSync struct {
	// ID is the auto-increment row id; it orders tasks strictly even when two
	// of them share the same second-level updated_at.
	ID        int64                  `json:"id"`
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

	columnSet := make(map[string]struct{})
	for _, source := range sources {
		columns, err := model.PriceSheetDiscountDateCols(source.Key())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for _, column := range columns {
			columnSet[column] = struct{}{}
		}
	}
	discountColumns := make([]string, 0, len(columnSet))
	for column := range columnSet {
		discountColumns = append(discountColumns, column)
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
			ID:        task.ID,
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
	if !bindPriceSheetJSON(c, &req) {
		return
	}
	if req.Date == "" {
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
		RowKeys   []string            `json:"row_keys"`
		Discounts map[string]*float64 `json:"discounts"`
	}
	if !bindPriceSheetJSON(c, &req) {
		return
	}
	if req.Date == "" {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDateRequired)
		return
	}
	for rowKey, discount := range req.Discounts {
		if discount == nil {
			continue
		}
		if math.IsNaN(*discount) || math.IsInf(*discount, 0) || *discount < 0 || *discount > 1 {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetInvalidDiscount, map[string]any{"Model": rowKey})
			return
		}
	}

	result, err := pricesheet.GenerateQuote(c.Request.Context(), req.Date, pricesheet.EnabledSources())
	if err != nil {
		respondPriceSheetQuoteError(c, err)
		return
	}

	rows := result.Rows
	if len(req.RowKeys) > 0 {
		byKey := make(map[string]pricesheet.Row, len(rows))
		for _, row := range rows {
			if _, exists := byKey[row.Key]; !exists {
				byKey[row.Key] = row
			}
		}
		filtered := make([]pricesheet.Row, 0, len(req.RowKeys))
		for _, key := range req.RowKeys {
			if row, ok := byKey[key]; ok {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	for i := range rows {
		if discount, ok := req.Discounts[rows[i].Key]; ok {
			// nil clears the stored discount for this export only; rows
			// without a source list price ignore the override.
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

	sheet, err := pricesheet.ParseDiscountSheet(file.Filename, data)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDiscountParseFailed, map[string]any{"Error": err.Error()})
		return
	}

	source, ok := priceSheetUploadSource(c)
	if !ok {
		return
	}

	uploadedBy := c.GetInt("id")
	// Preview before persisting: a preview failure must not leave uploaded
	// discounts behind while the client sees an error.
	matched, unmatched, err := pricesheet.PreviewDiscount(c.Request.Context(), sheet, source)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	columns := map[string]map[string]float64{sheet.DateCol: sheet.Discounts}
	if err := model.ReplacePriceSheetDiscountColumns(source.Key(), columns, uploadedBy); err != nil {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetDiscountSaveFailed, map[string]any{"Error": err.Error()})
		return
	}

	common.ApiSuccess(c, gin.H{
		"source":       source.Key(),
		"source_label": source.Label(),
		"date_col":     sheet.DateCol,
		"model_count":  sheet.ModelCount,
		"matched":      matched,
		"unmatched":    unmatched,
	})
}

// priceSheetUploadSource resolves the discount sheet's purchase source: an
// explicit "source" form field when present, otherwise the first enabled
// source. Only registered sources are accepted.
func priceSheetUploadSource(c *gin.Context) (pricesheet.PurchaseSource, bool) {
	sourceKey := c.PostForm("source")
	if sourceKey == "" {
		enabled := pricesheet.EnabledSources()
		if len(enabled) == 0 {
			common.ApiErrorI18n(c, i18n.MsgPriceSheetNotConfigured)
			return nil, false
		}
		return enabled[0], true
	}
	source, ok := pricesheet.SourceByKey(sourceKey)
	if !ok {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetInvalidSource)
		return nil, false
	}
	return source, true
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

// TriggerPriceSheetSync enqueues one price_sheet_sync system task. An active
// task of the same type is returned instead of creating a duplicate.
func TriggerPriceSheetSync(c *gin.Context) {
	if len(pricesheet.EnabledSources()) == 0 {
		common.ApiErrorI18n(c, i18n.MsgPriceSheetNotConfigured)
		return
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypePriceSheetSync, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"id":         task.ID,
		"task_id":    task.TaskID,
		"created":    created,
		"updated_at": task.UpdatedAt,
	})
}
