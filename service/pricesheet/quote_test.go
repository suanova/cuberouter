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
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustPayload(t *testing.T, value any) string {
	t.Helper()
	data, err := common.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

func seedSnapshot(t *testing.T, date, source string, payloads map[string]string) {
	t.Helper()
	require.NoError(t, model.ReplacePriceSheetSnapshots(date, map[string]map[string]string{source: payloads}))
}

func TestGenerateQuoteFallsBackToEarlierSnapshot(t *testing.T) {
	setupPriceSheetServiceDB(t)

	sourceModel := SourceModel{
		ModelName: "qwen3-coder",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 1, Unit: "token"},
				{ChargeItem: "output", Price: 2, Unit: "token"},
			},
		}},
	}
	seedSnapshot(t, "2026-11-30", "fake", map[string]string{
		"qwen3-coder": mustPayload(t, sourceModel),
	})
	seedSnapshot(t, "2026-11-30", LocalSourceKey, map[string]string{
		"qwen3-coder": mustPayload(t, LocalModel{
			ModelName:   "qwen3-coder",
			SourceKey:   "fake",
			SourceLabel: "Fake",
			Input:       1,
			Output:      2,
		}),
	})

	result, err := GenerateQuote(context.Background(), "2026-12-01", []PurchaseSource{
		fakeSource{key: "fake", label: "Fake"},
	})
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01", result.Date)
	assert.Equal(t, "2026-11-30", result.SnapshotDates["fake"])
	assert.Equal(t, "2026-11-30", result.SnapshotDates[LocalSourceKey])
	require.Len(t, result.Rows, 1)
	assert.Equal(t, StatusOK, result.Rows[0].Status)
}

func TestGenerateQuoteErrorsWhenSnapshotMissing(t *testing.T) {
	setupPriceSheetServiceDB(t)

	seedSnapshot(t, BusinessDate(time.Now()), LocalSourceKey, map[string]string{
		"m": mustPayload(t, LocalModel{ModelName: "m", Input: 1, Output: 2}),
	})

	_, err := GenerateQuote(context.Background(), BusinessDate(time.Now()), []PurchaseSource{
		fakeSource{key: "fake", label: "Fake"},
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrPriceSheetSnapshotMissing))
}

func TestGenerateQuoteSelectsNearestDiscountColumn(t *testing.T) {
	setupPriceSheetServiceDB(t)

	sourceModel := SourceModel{
		ModelName: "m",
		Tiers: []SourceTier{{
			Condition: "base",
			Rates: []SourceRate{
				{ChargeItem: "input", Price: 1, Unit: "token"},
				{ChargeItem: "output", Price: 2, Unit: "token"},
			},
		}},
	}
	seedSnapshot(t, "2026-06-30", "fake", map[string]string{
		"m": mustPayload(t, sourceModel),
	})
	seedSnapshot(t, "2026-06-30", LocalSourceKey, map[string]string{
		"m": mustPayload(t, LocalModel{
			ModelName:   "m",
			SourceKey:   "fake",
			SourceLabel: "Fake",
			Input:       1,
			Output:      2,
		}),
	})
	require.NoError(t, model.ReplacePriceSheetDiscounts("fake", "0714", map[string]float64{"m": 0.9}, 1))
	require.NoError(t, model.ReplacePriceSheetDiscounts("fake", "0814", map[string]float64{"m": 0.8}, 1))

	source := fakeSource{key: "fake", label: "Fake"}
	result, err := GenerateQuote(context.Background(), "2026-08-01", []PurchaseSource{source})
	require.NoError(t, err)
	assert.Equal(t, "0714", result.DiscountMMDD)
	assert.Empty(t, result.DiscountWarning)
	require.Len(t, result.Rows, 1)
	require.NotNil(t, result.Rows[0].Discount)
	assert.InDelta(t, 0.9, *result.Rows[0].Discount, 1e-9)

	early, err := GenerateQuote(context.Background(), "2026-07-01", []PurchaseSource{source})
	require.NoError(t, err)
	assert.Equal(t, "0714", early.DiscountMMDD)
	assert.NotEmpty(t, early.DiscountWarning)
}

func TestGenerateQuoteListsUnmatchedDiscounts(t *testing.T) {
	setupPriceSheetServiceDB(t)

	sourceModel := SourceModel{ModelName: "m", Tiers: []SourceTier{{
		Condition: "base",
		Rates: []SourceRate{
			{ChargeItem: "input", Price: 1, Unit: "token"},
			{ChargeItem: "output", Price: 2, Unit: "token"},
		},
	}}}
	seedSnapshot(t, "2026-06-30", "fake", map[string]string{
		"m": mustPayload(t, sourceModel),
	})
	seedSnapshot(t, "2026-06-30", LocalSourceKey, map[string]string{
		"m": mustPayload(t, LocalModel{
			ModelName: "m", SourceKey: "fake", SourceLabel: "Fake", Input: 1, Output: 2,
		}),
	})
	require.NoError(t, model.ReplacePriceSheetDiscounts("fake", "0714", map[string]float64{
		"m":     0.9,
		"ghost": 0.8,
	}, 1))

	result, err := GenerateQuote(context.Background(), "2026-08-01", []PurchaseSource{
		fakeSource{key: "fake", label: "Fake"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"ghost"}, result.UnmatchedDiscount)
}

func TestPreviewDiscountCountsMatches(t *testing.T) {
	setupPriceSheetServiceDB(t)

	today := BusinessDate(time.Now())
	seedSnapshot(t, today, "fake", map[string]string{
		"Qwen/Qwen3-Coder": mustPayload(t, SourceModel{ModelName: "Qwen/Qwen3-Coder"}),
	})

	sheet := &DiscountSheet{
		DateColumns: []string{"0714"},
		Discounts: map[string]map[string]float64{
			"0714": {"qwen3-coder": 0.9, "ghost": 0.8},
		},
	}
	matched, unmatched, err := PreviewDiscount(context.Background(), sheet, fakeSource{key: "fake", label: "Fake"})
	require.NoError(t, err)
	assert.Equal(t, 1, matched)
	assert.Equal(t, []string{"ghost"}, unmatched)
}

func TestGenerateQuoteRejectsMalformedDates(t *testing.T) {
	setupPriceSheetServiceDB(t)

	for _, date := range []string{"abc", "2026-1", "2026-13-40", "2026-1-02"} {
		_, err := GenerateQuote(context.Background(), date, nil)
		require.Error(t, err, date)
		assert.True(t, errors.Is(err, ErrPriceSheetInvalidDate), date)
	}
}
