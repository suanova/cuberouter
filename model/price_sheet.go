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
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// PriceSheetSnapshot stores one model's normalized price payload for a
// (date, source) pair. Dates are YYYY-MM-DD keys in the business timezone
// (UTC+8); a refresh replaces every row of the same (date, source).
type PriceSheetSnapshot struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	Date      string    `json:"date" gorm:"size:10;uniqueIndex:idx_price_sheet_snapshot_date_source_model,priority:1"`
	Source    string    `json:"source" gorm:"size:32;uniqueIndex:idx_price_sheet_snapshot_date_source_model,priority:2"`
	ModelName string    `json:"model_name" gorm:"size:191;uniqueIndex:idx_price_sheet_snapshot_date_source_model,priority:3"`
	Payload   string    `json:"payload" gorm:"type:text"`
	CreatedAt time.Time `json:"created_at"`
}

// PriceSheetDiscount is one (source, discount date column, model) value from
// an uploaded discount sheet. DateCol is the MMDD part of a 最低折扣MMDD header;
// Source is the purchase-source key whose vendor granted the discount.
type PriceSheetDiscount struct {
	ID         uint    `json:"id" gorm:"primaryKey"`
	Source     string  `json:"source" gorm:"size:32;uniqueIndex:idx_price_sheet_discount_source_date_model,priority:1"`
	DateCol    string  `json:"date_col" gorm:"size:4;uniqueIndex:idx_price_sheet_discount_source_date_model,priority:2"`
	ModelName  string  `json:"model_name" gorm:"size:191;uniqueIndex:idx_price_sheet_discount_source_date_model,priority:3"`
	Value      float64 `json:"value"`
	UploadedAt int64   `json:"uploaded_at"`
	UploadedBy int     `json:"uploaded_by"`
}

// ReplacePriceSheetSnapshots replaces every snapshot row of each source on
// the given date in one transaction. An empty source payload deletes that
// source's rows for the date.
func ReplacePriceSheetSnapshots(date string, payloads map[string]map[string]string) error {
	return ReplacePriceSheetSnapshotsLeased(date, payloads, "", "")
}

// ReplacePriceSheetSnapshotsLeased is ReplacePriceSheetSnapshots with a
// system task lease fence: when taskID is set, the transaction first verifies
// the task still holds its lease (lockedBy, not expired). A worker that lost
// its lease — and may already have been replaced by a newer sync — cannot
// overwrite the snapshot.
func ReplacePriceSheetSnapshotsLeased(date string, payloads map[string]map[string]string, taskID, lockedBy string) error {
	sources := make([]string, 0, len(payloads))
	for source := range payloads {
		sources = append(sources, source)
	}
	sort.Strings(sources)

	return DB.Transaction(func(tx *gorm.DB) error {
		if taskID != "" {
			held, err := systemTaskLeaseHeld(tx, taskID, lockedBy)
			if err != nil {
				return fmt.Errorf("price sheet: check task lease: %w", err)
			}
			if !held {
				return ErrSystemTaskLockLost
			}
		}
		for _, source := range sources {
			if err := tx.Where("date = ? AND source = ?", date, source).Delete(&PriceSheetSnapshot{}).Error; err != nil {
				return fmt.Errorf("price sheet: clear snapshots %s/%s: %w", date, source, err)
			}
			models := payloads[source]
			if len(models) == 0 {
				continue
			}
			names := make([]string, 0, len(models))
			for name := range models {
				names = append(names, name)
			}
			sort.Strings(names)
			rows := make([]PriceSheetSnapshot, 0, len(names))
			for _, name := range names {
				rows = append(rows, PriceSheetSnapshot{
					Date:      date,
					Source:    source,
					ModelName: name,
					Payload:   models[name],
				})
			}
			if err := tx.CreateInBatches(rows, 200).Error; err != nil {
				return fmt.Errorf("price sheet: insert snapshots %s/%s: %w", date, source, err)
			}
		}
		return nil
	})
}

// LatestPriceSheetSnapshots returns the rows of the latest snapshot date that
// is not after the target date, plus that actual date ("" when none exists).
func LatestPriceSheetSnapshots(source, date string) (string, []PriceSheetSnapshot, error) {
	var actualDate string
	err := DB.Model(&PriceSheetSnapshot{}).
		Where("source = ? AND date <= ?", source, date).
		Order("date DESC").
		Limit(1).
		Pluck("date", &actualDate).Error
	if err != nil {
		return "", nil, fmt.Errorf("price sheet: find snapshot date %s: %w", source, err)
	}
	if actualDate == "" {
		return "", nil, nil
	}

	var rows []PriceSheetSnapshot
	if err := DB.Where("source = ? AND date = ?", source, actualDate).Find(&rows).Error; err != nil {
		return "", nil, fmt.Errorf("price sheet: read snapshots %s/%s: %w", source, actualDate, err)
	}
	return actualDate, rows, nil
}

// PriceSheetSnapshotDates lists the distinct snapshot dates of a source,
// newest first.
func PriceSheetSnapshotDates(source string) ([]string, error) {
	var dates []string
	err := DB.Model(&PriceSheetSnapshot{}).
		Where("source = ?", source).
		Distinct().
		Order("date DESC").
		Pluck("date", &dates).Error
	if err != nil {
		return nil, fmt.Errorf("price sheet: list snapshot dates %s: %w", source, err)
	}
	return dates, nil
}

// ReplacePriceSheetDiscountColumns replaces the given MMDD columns of one
// source in one transaction. Empty columns are skipped: a partially filled
// workbook must not wipe discounts it does not carry.
func ReplacePriceSheetDiscountColumns(source string, columns map[string]map[string]float64, uploadedBy int) error {
	dateCols := make([]string, 0, len(columns))
	for dateCol, values := range columns {
		if len(values) > 0 {
			dateCols = append(dateCols, dateCol)
		}
	}
	if len(dateCols) == 0 {
		return nil
	}
	sort.Strings(dateCols)

	return DB.Transaction(func(tx *gorm.DB) error {
		for _, dateCol := range dateCols {
			values := columns[dateCol]
			if err := tx.Where("source = ? AND date_col = ?", source, dateCol).Delete(&PriceSheetDiscount{}).Error; err != nil {
				return fmt.Errorf("price sheet: clear discounts %s/%s: %w", source, dateCol, err)
			}
			names := make([]string, 0, len(values))
			for name := range values {
				names = append(names, name)
			}
			sort.Strings(names)
			uploadedAt := common.GetTimestamp()
			rows := make([]PriceSheetDiscount, 0, len(names))
			for _, name := range names {
				rows = append(rows, PriceSheetDiscount{
					Source:     source,
					DateCol:    dateCol,
					ModelName:  name,
					Value:      values[name],
					UploadedAt: uploadedAt,
					UploadedBy: uploadedBy,
				})
			}
			if err := tx.CreateInBatches(rows, 200).Error; err != nil {
				return fmt.Errorf("price sheet: insert discounts %s/%s: %w", source, dateCol, err)
			}
		}
		return nil
	})
}

// ReplacePriceSheetDiscounts replaces one MMDD date column of a source (the
// most recent upload wins). An empty value map leaves the stored column
// untouched.
func ReplacePriceSheetDiscounts(source, dateCol string, values map[string]float64, uploadedBy int) error {
	return ReplacePriceSheetDiscountColumns(source, map[string]map[string]float64{dateCol: values}, uploadedBy)
}

// PriceSheetDiscounts returns the model → discount map of one source's MMDD
// column.
func PriceSheetDiscounts(source, dateCol string) (map[string]float64, error) {
	var rows []PriceSheetDiscount
	if err := DB.Where("source = ? AND date_col = ?", source, dateCol).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("price sheet: read discounts %s/%s: %w", source, dateCol, err)
	}
	out := make(map[string]float64, len(rows))
	for _, row := range rows {
		out[row.ModelName] = row.Value
	}
	return out, nil
}

// PriceSheetDiscountDateCols lists the MMDD date columns of one source.
func PriceSheetDiscountDateCols(source string) ([]string, error) {
	var cols []string
	if err := DB.Model(&PriceSheetDiscount{}).
		Where("source = ?", source).
		Distinct().
		Pluck("date_col", &cols).Error; err != nil {
		return nil, fmt.Errorf("price sheet: list discount dates %s: %w", source, err)
	}
	return cols, nil
}
