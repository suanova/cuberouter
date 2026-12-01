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
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// SyncDeps injects the purchase sources and the local price loader so the
// scheduled job and tests share one orchestration path.
type SyncDeps struct {
	Sources   []PurchaseSource
	LoadLocal func() ([]LocalModel, error)
}

// SyncResult summarizes one snapshot run.
type SyncResult struct {
	Date         string         `json:"date"`
	SourceCounts map[string]int `json:"source_counts"`
}

// LoadLocalModels builds the site's CNY price snapshot from the pricing
// cache, vendor metadata and the configured USD→CNY rate.
func LoadLocalModels() ([]LocalModel, error) {
	vendorNames := make(map[int]string)
	for _, vendor := range model.GetVendors() {
		vendorNames[vendor.ID] = vendor.Name
	}
	return BuildLocalModels(model.GetPricing(), vendorNames, operation_setting.USDExchangeRate), nil
}

// RunSync fetches every enabled purchase source, builds the local snapshot and
// replaces all (today, source) rows in one transaction. A failing source aborts
// the run before anything is written, so a day never keeps half a snapshot.
func RunSync(ctx context.Context, deps SyncDeps) (SyncResult, error) {
	if len(deps.Sources) == 0 {
		// A sync without a purchase source produces half a snapshot; fail
		// loudly so the task panel shows it instead of a local-only success.
		return SyncResult{}, fmt.Errorf("price sheet: no purchase source is enabled on this node")
	}

	date := BusinessDate(time.Now())
	payloads := make(map[string]map[string]string, len(deps.Sources)+1)
	counts := make(map[string]int, len(deps.Sources)+1)

	for _, source := range deps.Sources {
		models, err := source.Fetch(ctx)
		if err != nil {
			return SyncResult{}, fmt.Errorf("price sheet: fetch %s: %w", source.Label(), err)
		}
		sourcePayloads := make(map[string]string, len(models))
		for _, sourceModel := range models {
			payload, err := common.Marshal(sourceModel)
			if err != nil {
				return SyncResult{}, fmt.Errorf("price sheet: encode %s model %s: %w",
					source.Label(), sourceModel.ModelName, err)
			}
			sourcePayloads[sourceModel.ModelName] = string(payload)
		}
		payloads[source.Key()] = sourcePayloads
		counts[source.Key()] = len(models)
	}

	if deps.LoadLocal == nil {
		return SyncResult{}, fmt.Errorf("price sheet: local price loader is not configured")
	}
	localModels, err := deps.LoadLocal()
	if err != nil {
		return SyncResult{}, fmt.Errorf("price sheet: load local prices: %w", err)
	}
	localPayloads := make(map[string]string, len(localModels))
	for _, localModel := range localModels {
		payload, err := common.Marshal(localModel)
		if err != nil {
			return SyncResult{}, fmt.Errorf("price sheet: encode local model %s: %w", localModel.ModelName, err)
		}
		localPayloads[localModel.ModelName] = string(payload)
	}
	payloads[LocalSourceKey] = localPayloads
	counts[LocalSourceKey] = len(localModels)

	if err := model.ReplacePriceSheetSnapshots(date, payloads); err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Date: date, SourceCounts: counts}, nil
}
