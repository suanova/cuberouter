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
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

// ModelPricing contains only this model's entries. Its version must not change
// when another operator prices a different model in the same option maps.
type ModelPricing struct {
	Name                     string                     `json:"name"`
	BillingKey               string                     `json:"billingKey"`
	Version                  string                     `json:"version"`
	Values                   map[string]json.RawMessage `json:"values"`
	LockedCompletionRatio    *float64                   `json:"lockedCompletionRatio,omitempty"`
	EffectiveCompletionRatio *float64                   `json:"effectiveCompletionRatio,omitempty"`
}

var ErrPricingConflict = errors.New("model pricing changed")
var pricingWriteMu sync.Mutex

const explicitRatioModeJSON = `"` + billing_setting.BillingModeRatio + `"`

var pricingKeys = []string{
	"ModelPrice", "ModelRatio", "CompletionRatio", "CacheRatio", "CreateCacheRatio",
	"ImageRatio", "AudioRatio", "AudioCompletionRatio", "VideoPrice", "ImagePrice",
	"billing_setting.billing_expr", "billing_setting.billing_mode",
}

// The relay normalizes only these option keys. In particular, cache prices,
// image ratios, expressions and resolution tables use the original name.
func (p ModelPricing) entryName(key string) string {
	switch key {
	case "ModelPrice", "ModelRatio", "CompletionRatio", "AudioRatio", "AudioCompletionRatio":
		return p.BillingKey
	}
	return p.Name
}

// GetCompletionRatio gives explicit namespaced entries precedence, even
// when the same name currently falls back to a hardcoded completion ratio.
func LockedCompletionRatio(name string) *float64 {
	if strings.Contains(name, "/") {
		return nil
	}
	info := ratio_setting.GetCompletionRatioInfo(name)
	if !info.Locked {
		return nil
	}
	return &info.Ratio
}

type pricingMaps map[string]map[string]json.RawMessage

func loadPricingMaps(db *gorm.DB) (pricingMaps, error) {
	var rows []Option
	if err := db.Where(map[string]any{"key": pricingKeys}).Order(commonKeyCol).Find(&rows).Error; err != nil {
		return nil, err
	}
	// Options without a persisted row start with the server's built-in
	// tables. Starting from an empty map would erase the default models.
	raw := make(map[string]string, len(pricingKeys))
	common.OptionMapRWMutex.RLock()
	for _, key := range pricingKeys {
		raw[key] = common.OptionMap[key]
	}
	common.OptionMapRWMutex.RUnlock()
	for _, row := range rows {
		raw[row.Key] = row.Value
	}
	tables := make(pricingMaps, len(pricingKeys))
	for key, value := range raw {
		var entries map[string]json.RawMessage
		if value != "" {
			if err := common.UnmarshalJsonStr(value, &entries); err != nil {
				return nil, fmt.Errorf("invalid pricing map: %s", key)
			}
		}
		// Legacy options may store an empty table as JSON null.
		if entries == nil {
			entries = make(map[string]json.RawMessage)
		}
		tables[key] = entries
	}
	return tables, nil
}

func (tables pricingMaps) snapshot(name string) (ModelPricing, error) {
	p := ModelPricing{
		Name:                  name,
		BillingKey:            ratio_setting.FormatMatchingModelName(name),
		LockedCompletionRatio: LockedCompletionRatio(name),
		Values:                make(map[string]json.RawMessage),
	}
	for key, entries := range tables {
		if value, ok := entries[p.entryName(key)]; ok {
			p.Values[key] = value
		}
	}
	data, err := common.Marshal(p)
	if err != nil {
		return ModelPricing{}, err
	}
	p.Version = fmt.Sprintf("%x", sha256.Sum256(data))

	// Derive this read-only field after hashing so existing versions stay valid.
	// A PUT snapshot can be newer than the published relay settings.
	if p.LockedCompletionRatio != nil {
		p.EffectiveCompletionRatio = p.LockedCompletionRatio
	} else if raw, ok := p.Values["CompletionRatio"]; ok {
		var configured *float64
		if common.Unmarshal(raw, &configured) == nil && configured != nil && *configured >= 0 {
			p.EffectiveCompletionRatio = configured
		}
	} else {
		ratio := ratio_setting.GetFallbackCompletionRatio(name)
		p.EffectiveCompletionRatio = &ratio
	}

	// Explicit ordinary pricing affects alias inheritance and therefore the
	// version. Keep the API payload resubmittable without a second mode field.
	if string(p.Values["billing_setting.billing_mode"]) == explicitRatioModeJSON {
		delete(p.Values, "billing_setting.billing_mode")
	}
	return p, nil
}

func GetModelPricing(name string) (ModelPricing, error) {
	tables, err := loadPricingMaps(DB)
	if err != nil {
		return ModelPricing{}, err
	}
	return tables.snapshot(name)
}

func UpdateModelPricing(change ModelPricing) (ModelPricing, error) {
	// Serialize publication in commit order on this process. DB locks protect
	// other replicas; serializable isolation covers missing rows on first use.
	pricingWriteMu.Lock()
	defer pricingWriteMu.Unlock()
	var result ModelPricing
	var publish, retire []Option
	err := DB.Transaction(func(tx *gorm.DB) error {
		tables, err := loadPricingMaps(lockForUpdate(tx))
		if err != nil {
			return err
		}
		current, err := tables.snapshot(change.Name)
		if err != nil {
			return err
		}
		if current.Version != change.Version {
			return ErrPricingConflict
		}

		media := change.Values["ImagePrice"] != nil || change.Values["VideoPrice"] != nil
		ordinary := media || change.Values["ModelPrice"] != nil || change.Values["ModelRatio"] != nil
		for _, key := range pricingKeys {
			// Exact media tables take precedence over a shared rate. Removing
			// the latter would also remove pricing for the sibling variants.
			if media && current.entryName(key) != current.Name {
				continue
			}
			if key == "CompletionRatio" && current.LockedCompletionRatio != nil && change.Values["ModelRatio"] != nil {
				continue
			}
			entries := tables[key]
			name := current.entryName(key)
			previous, exists := entries[name]
			value, set := change.Values[key]
			// An ordinary price (including zero) explicitly overrides a mapped
			// task's expression. Old aliases with no mode keep inheriting it.
			if key == "billing_setting.billing_mode" && !set && ordinary {
				value, set = json.RawMessage(explicitRatioModeJSON), true
			}
			if !set && !exists || set && exists && slices.Equal(value, previous) {
				continue
			}
			// Retain the existing fallback while a tiered expression propagates.
			if change.Values["billing_setting.billing_expr"] != nil && key != "VideoPrice" && key != "ImagePrice" && !set {
				continue
			}
			if set {
				entries[name] = value
			} else {
				delete(entries, name)
			}
			data, err := common.Marshal(entries)
			if err != nil {
				return err
			}
			// Reject malformed peer entries before any new table can be
			// committed and then fail to load in the live billing readers.
			switch key {
			case "VideoPrice":
				prices, err := ratio_setting.ParseVideoPriceMap(string(data))
				if err != nil {
					return err
				}
				if err := ratio_setting.ValidateVideoPriceMap(prices); err != nil {
					return err
				}
			case "ImagePrice":
				prices, err := ratio_setting.ParseImagePriceMap(string(data))
				if err != nil {
					return err
				}
				if err := ratio_setting.ValidateImagePriceMap(prices); err != nil {
					return err
				}
			case "billing_setting.billing_mode", "billing_setting.billing_expr":
				var values map[string]string
				if err := common.Unmarshal(data, &values); err != nil {
					return err
				}
			default:
				var values map[string]float64
				if err := common.Unmarshal(data, &values); err != nil {
					return err
				}
			}
			row := Option{Key: key, Value: string(data)}
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			if set {
				publish = append(publish, row)
			} else {
				retire = append(retire, row)
			}
		}
		result, err = tables.snapshot(change.Name)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return ModelPricing{}, err
	}

	// Install the new rates before retiring the previous mode. Expression
	// precedes mode on activation, and mode precedes expression on removal.
	slices.Reverse(retire)
	for _, row := range append(publish, retire...) {
		if err := updateOptionMap(row.Key, row.Value); err != nil {
			return ModelPricing{}, err
		}
	}
	InvalidatePricingCache()
	return result, nil
}
