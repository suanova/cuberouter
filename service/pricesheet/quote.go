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

package pricesheet

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// ErrPriceSheetSnapshotMissing marks a quote request whose date has no
// snapshot for a required source; controllers map it to an i18n message.
var ErrPriceSheetSnapshotMissing = errors.New("price sheet snapshot missing")

// ErrPriceSheetInvalidDate marks a quote date that is not a valid
// YYYY-MM-DD calendar date.
var ErrPriceSheetInvalidDate = errors.New("price sheet invalid date")

// QuoteResult is the full output of a quote request.
type QuoteResult struct {
	Date              string            `json:"date"`
	SnapshotDates     map[string]string `json:"snapshot_dates"` // actual snapshot date used, per source
	DiscountMMDD      string            `json:"discount_mmdd"`  // discount date column used ("" = none)
	DiscountWarning   string            `json:"discount_warning,omitempty"`
	Rows              []Row             `json:"rows"`
	UnmatchedDiscount []string          `json:"unmatched_discount,omitempty"`
}

// GenerateQuote builds the quote for a date: latest snapshots on or before the
// date, nearest discount column on or before it, then aggregation.
func GenerateQuote(ctx context.Context, date string, sources []PurchaseSource) (*QuoteResult, error) {
	// Quote dates are YYYY-MM-DD keys; validate before any slicing so a
	// malformed date can never panic or silently select another day.
	if len(date) != 10 {
		return nil, fmt.Errorf("%w: %q", ErrPriceSheetInvalidDate, date)
	}
	parsedDate, err := time.Parse("2006-01-02", date)
	if err != nil || parsedDate.Format("2006-01-02") != date {
		return nil, fmt.Errorf("%w: %q", ErrPriceSheetInvalidDate, date)
	}

	localDate, localRows, err := model.LatestPriceSheetSnapshots(LocalSourceKey, date)
	if err != nil {
		return nil, err
	}
	if len(localRows) == 0 {
		return nil, fmt.Errorf("%w: 本站", ErrPriceSheetSnapshotMissing)
	}
	localModels, err := decodeLocalModels(localRows)
	if err != nil {
		return nil, err
	}

	snapshots := make([]SourceSnapshot, 0, len(sources))
	snapshotDates := map[string]string{LocalSourceKey: localDate}
	discountsBySource := make(map[string]map[string]float64, len(sources))
	var primaryMMDD, primaryWarning string
	for i, source := range sources {
		actualDate, rows, err := model.LatestPriceSheetSnapshots(source.Key(), date)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrPriceSheetSnapshotMissing, source.Label())
		}
		models, err := decodeSourceModels(rows)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, SourceSnapshot{
			Key:    source.Key(),
			Label:  source.Label(),
			Models: models,
		})
		snapshotDates[source.Key()] = actualDate

		columns, err := model.PriceSheetDiscountDateCols(source.Key())
		if err != nil {
			return nil, err
		}
		discountMMDD, warning := PickDiscountColumn(columns, date)
		if i == 0 {
			primaryMMDD, primaryWarning = discountMMDD, warning
		}
		if discountMMDD == "" {
			continue
		}
		values, err := model.PriceSheetDiscounts(source.Key(), discountMMDD)
		if err != nil {
			return nil, err
		}
		discountsBySource[source.Key()] = values
	}

	result := &QuoteResult{
		Date:            date,
		SnapshotDates:   snapshotDates,
		DiscountMMDD:    primaryMMDD,
		DiscountWarning: primaryWarning,
		Rows:            BuildQuote(snapshots, localModels, discountsBySource),
	}
	var unmatched []string
	for _, snapshot := range snapshots {
		unmatched = append(unmatched, unmatchedDiscountModels(snapshot.Models, discountsBySource[snapshot.Key])...)
	}
	result.UnmatchedDiscount = dedupeSortedStrings(unmatched)
	return result, nil
}

// PickDiscountColumn selects the MMDD column not after the quote date's MMDD
// (nearest one); if all columns are later, the earliest is used with a warning.
func PickDiscountColumn(columns []string, date string) (string, string) {
	if len(columns) == 0 {
		return "", "所选日期无折扣数据，折扣/折后价将显示 -"
	}
	dateMMDD := date[5:7] + date[8:10]
	sorted := append([]string(nil), columns...)
	sort.Strings(sorted)
	for i := len(sorted) - 1; i >= 0; i-- {
		if sorted[i] <= dateMMDD {
			return sorted[i], ""
		}
	}
	return sorted[0], fmt.Sprintf("所选日期 %s 早于折扣单所有日期列，已使用最近的一列 %s", dateMMDD, sorted[0])
}

// PreviewDiscount counts the discount-sheet models that match the latest price
// list of the given source (normalized names) and lists the rest.
func PreviewDiscount(ctx context.Context, sheet *DiscountSheet, source PurchaseSource) (int, []string, error) {
	today := BusinessDate(time.Now())
	known := make(map[string]bool)

	_, rows, err := model.LatestPriceSheetSnapshots(source.Key(), today)
	if err != nil {
		return 0, nil, err
	}
	for _, row := range rows {
		known[NormalizeModelName(row.ModelName)] = true
	}

	seen := make(map[string]bool)
	matched := 0
	var unmatched []string
	for _, mmdd := range sheet.DateColumns {
		for name := range sheet.Discounts[mmdd] {
			if seen[name] {
				continue
			}
			seen[name] = true
			if known[NormalizeModelName(name)] {
				matched++
			} else {
				unmatched = append(unmatched, name)
			}
		}
	}
	sort.Strings(unmatched)
	if unmatched == nil {
		unmatched = []string{}
	}
	return matched, unmatched, nil
}

func unmatchedDiscountModels(models []SourceModel, discounts map[string]float64) []string {
	if len(discounts) == 0 {
		return nil
	}
	known := make(map[string]bool, len(models))
	for _, sourceModel := range models {
		known[NormalizeModelName(sourceModel.ModelName)] = true
	}
	var unmatched []string
	for name := range discounts {
		if !known[NormalizeModelName(name)] {
			unmatched = append(unmatched, name)
		}
	}
	return unmatched
}

func dedupeSortedStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	sort.Strings(values)
	out := values[:0]
	for _, value := range values {
		if len(out) == 0 || out[len(out)-1] != value {
			out = append(out, value)
		}
	}
	return out
}

func decodeSourceModels(rows []model.PriceSheetSnapshot) ([]SourceModel, error) {
	models := make([]SourceModel, 0, len(rows))
	for _, row := range rows {
		var decoded SourceModel
		if err := common.UnmarshalJsonStr(row.Payload, &decoded); err != nil {
			return nil, fmt.Errorf("price sheet: decode %s snapshot %s: %w", row.Source, row.ModelName, err)
		}
		models = append(models, decoded)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ModelName < models[j].ModelName })
	return models, nil
}

func decodeLocalModels(rows []model.PriceSheetSnapshot) ([]LocalModel, error) {
	models := make([]LocalModel, 0, len(rows))
	for _, row := range rows {
		var decoded LocalModel
		if err := common.UnmarshalJsonStr(row.Payload, &decoded); err != nil {
			return nil, fmt.Errorf("price sheet: decode %s snapshot %s: %w", row.Source, row.ModelName, err)
		}
		models = append(models, decoded)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ModelName < models[j].ModelName })
	return models, nil
}
