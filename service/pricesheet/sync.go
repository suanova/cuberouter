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
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// SyncDeps injects the purchase sources and the local price loader so the
// scheduled job and tests share one orchestration path.
type SyncDeps struct {
	Sources   []PurchaseSource
	LoadLocal func() ([]LocalModel, error)
	// TaskID and RunnerID fence the snapshot write against the caller's system
	// task lease. When set, the write transaction aborts if the lease was lost
	// (for example after a slow Fetch), so a stale worker cannot overwrite a
	// newer snapshot. Empty values disable the fence.
	TaskID   string
	RunnerID string
}

// SyncResult summarizes one snapshot run.
type SyncResult struct {
	Date         string         `json:"date"`
	SourceCounts map[string]int `json:"source_counts"`
}

// LoadLocalModels builds the site's CNY price snapshot from the pricing
// cache, vendor metadata, the configured USD→CNY rate, and the serving
// channels that decide each model's purchase source.
func LoadLocalModels() ([]LocalModel, error) {
	vendorNames := make(map[int]string)
	for _, vendor := range model.GetVendors() {
		vendorNames[vendor.ID] = vendor.Name
	}
	localModels := BuildLocalModels(model.GetPricing(), vendorNames, operation_setting.USDExchangeRate)
	channels, err := model.GetEnabledModelChannels()
	if err != nil {
		return nil, err
	}
	assignLocalSources(localModels, channels)
	return localModels, nil
}

// assignLocalSources labels each local model with the first registered
// purchase source that owns any of its enabled serving channels. Ownership is
// decided by the channel's effective base URL; registration order is the
// priority when several sources match.
func assignLocalSources(localModels []LocalModel, channels []model.EnabledModelChannel) {
	baseURLsByModel := make(map[string][]string, len(channels))
	for _, channel := range channels {
		baseURL := strings.TrimSpace(channel.ChannelBaseURL)
		if baseURL == "" {
			baseURL = constant.GetChannelBaseURL(channel.ChannelType)
		}
		baseURLsByModel[channel.Model] = append(baseURLsByModel[channel.Model], baseURL)
	}
	for i := range localModels {
		for _, source := range sourceRegistry {
			if sourceMatchesAnyBaseURL(source, baseURLsByModel[localModels[i].ModelName]) {
				localModels[i].SourceKey = source.Key()
				localModels[i].SourceLabel = source.Label()
				break
			}
		}
	}
}

func sourceMatchesAnyBaseURL(source PurchaseSource, baseURLs []string) bool {
	for _, baseURL := range baseURLs {
		if source.MatchesChannelBaseURL(baseURL) {
			return true
		}
	}
	return false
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
		if len(models) == 0 {
			// An empty catalog would delete today's purchase snapshot and
			// report success, leaving quotes on an older day (or failing when
			// none exists). Fail before writing anything.
			return SyncResult{}, fmt.Errorf("price sheet: source %s returned no models", source.Label())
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
	// The runner cancels ctx when the task lease is lost; stop before the
	// write instead of only fencing at the transaction.
	if err := ctx.Err(); err != nil {
		return SyncResult{}, fmt.Errorf("price sheet: sync canceled before local load: %w", err)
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

	if err := model.ReplacePriceSheetSnapshotsLeased(date, payloads, deps.TaskID, deps.RunnerID); err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Date: date, SourceCounts: counts}, nil
}
