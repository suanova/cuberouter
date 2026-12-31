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
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The pricing snapshot and the editor must choose the same inherited record.
// The caller orders equal-priority rules by ascending ID.
func matchModelRule(name string, rules []Model) (Model, bool) {
	for _, rule := range rules {
		if rule.NameRule == NameRulePrefix && strings.HasPrefix(name, rule.ModelName) {
			return rule, true
		}
	}
	for _, rule := range rules {
		if rule.NameRule == NameRuleSuffix && strings.HasSuffix(name, rule.ModelName) {
			return rule, true
		}
	}
	for _, rule := range rules {
		if rule.NameRule == NameRuleContains && strings.Contains(name, rule.ModelName) {
			return rule, true
		}
	}
	return Model{}, false
}

// Model is the raw record, without endpoints inferred from other channels.
// A zero ID denotes defaults for a model that has no stored metadata yet.
type ResolvedModelMeta struct {
	Model          Model  `json:"model"`
	InferredVendor string `json:"inferred_vendor,omitempty"`
	SharedCount    int64  `json:"shared_count"`
	NameInUse      bool   `json:"name_in_use,omitempty"`
	Version        string `json:"version"`
}

var ErrDuplicateModelMeta = errors.New("Multiple exact metadata entries use this name. Resolve duplicates in Models before editing.")
var ErrModelMetaConflict = errors.New("Model metadata changed. Reload before saving.")

func ResolveModelMeta(name string, channelID int) (*ResolvedModelMeta, error) {
	return resolveModelMeta(DB, name, channelID)
}

func resolveModelMeta(db *gorm.DB, name string, channelID int) (*ResolvedModelMeta, error) {
	var result ResolvedModelMeta
	// Include disabled channels: re-enabling them also uses this global record.
	err := db.Model(&Ability{}).Where("model = ? AND channel_id <> ?", name, channelID).
		Distinct("channel_id").Count(&result.SharedCount).Error
	if err != nil {
		return nil, err
	}

	var sameName []Model
	if err := db.Where("model_name = ?", name).Order("id ASC").Find(&sameName).Error; err != nil {
		return nil, err
	}
	for _, row := range sameName {
		if row.ModelName == name && row.NameRule == NameRuleExact {
			if result.Model.Id != 0 {
				return nil, ErrDuplicateModelMeta
			}
			result.Model = row
		}
	}
	if result.Model.Id == 0 {
		// A rule can occupy the same literal name, or a case-insensitive
		// collation may return a differently spelled name. Never rename it.
		result.NameInUse = len(sameName) > 0
		var rules []Model
		if err := db.Where("name_rule <> ?", NameRuleExact).Order("id ASC").Find(&rules).Error; err != nil {
			return nil, err
		}
		result.Model, _ = matchModelRule(name, rules)
	}
	// Hash the persisted source rather than a second-precision timestamp.
	// Creating this channel can change counts or auto-create a default
	// vendor before the operator's metadata draft is submitted.
	result.Version, err = ModelMetaVersion(name, result.Model)
	if err != nil {
		return nil, err
	}
	if result.Model.Id == 0 {
		result.Model = Model{ModelName: name, Status: 1, SyncOfficial: 1}
		result.InferredVendor = defaultVendorNameForModel(name)
		if result.InferredVendor != "" {
			var vendor Vendor
			if err := db.Select("id").Where("name = ?", result.InferredVendor).Limit(1).Find(&vendor).Error; err != nil {
				return nil, err
			}
			result.Model.VendorID = vendor.Id
		}
	}

	return &result, nil
}

// ModelMetaVersion identifies the persisted snapshot before enrichment. Public
// names distinguish overrides that inherit the same matching rule.
func ModelMetaVersion(name string, record Model) (string, error) {
	snapshot, err := common.Marshal(struct {
		Name   string
		Record Model
	}{name, record})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(common.Sha256Raw(snapshot)), nil
}

// Only fields explicitly changed by the operator are copied onto the record.
// Identity, matching rules, timestamps and derived fields are never writable.
type ModelMetaChanges struct {
	Description  *string `json:"description"`
	Icon         *string `json:"icon" binding:"omitempty,max=128"`
	Tags         *string `json:"tags" binding:"omitempty,max=255"`
	VendorID     *int    `json:"vendor_id" binding:"omitempty,min=0"`
	Endpoints    *string `json:"endpoints"`
	Status       *int    `json:"status" binding:"omitempty,oneof=0 1"`
	SyncOfficial *int    `json:"sync_official" binding:"omitempty,oneof=0 1"`
}

func SaveResolvedModelMeta(name string, channelID int, version string, changes ModelMetaChanges) (*ResolvedModelMeta, error) {
	var saved *ResolvedModelMeta
	err := DB.Transaction(func(tx *gorm.DB) error {
		current, err := resolveModelMeta(tx, name, channelID)
		if err != nil {
			return err
		}
		if current.NameInUse || current.Version != version {
			return ErrModelMetaConflict
		}

		record := current.Model
		if record.NameRule != NameRuleExact {
			// An override copies inherited values, never the rule's identity.
			record.Id, record.ModelName, record.NameRule = 0, name, NameRuleExact
		}
		if changes.Description != nil {
			record.Description = *changes.Description
		}
		if changes.Icon != nil {
			record.Icon = *changes.Icon
		}
		if changes.Tags != nil {
			record.Tags = *changes.Tags
		}
		if changes.VendorID != nil {
			if *changes.VendorID != 0 {
				var vendor Vendor
				if err := tx.Select("id").First(&vendor, *changes.VendorID).Error; err != nil {
					return err
				}
			}
			record.VendorID = *changes.VendorID
		}
		if changes.Endpoints != nil {
			record.Endpoints = *changes.Endpoints
		}
		if changes.Status != nil {
			record.Status = *changes.Status
		}
		if changes.SyncOfficial != nil {
			record.SyncOfficial = *changes.SyncOfficial
		}

		if record.Id == 0 {
			err = record.insert(tx)
		} else {
			err = record.update(tx)
		}
		if err != nil {
			return err
		}
		saved, err = resolveModelMeta(tx, name, channelID)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	return saved, err
}
