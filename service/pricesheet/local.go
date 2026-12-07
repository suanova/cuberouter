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
	"math"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const (
	// localSampleTokens is the token count sampled per token-expression lane.
	localSampleTokens = 1000.0
)

var businessZone = time.FixedZone("CST", 8*3600)

// BusinessDate formats now as the quote business date (UTC+8, YYYY-MM-DD),
// independent of the host timezone.
func BusinessDate(now time.Time) string {
	return now.In(businessZone).Format("2006-01-02")
}

// usageSchemaField is the internal task-usage fact schema used for price
// extraction; it flattens plugin and Go-adaptor schemas into one shape.
type usageSchemaField struct {
	Type  string
	Unit  string
	Enum  []string
	Label string
}

// BuildLocalModels converts the site's pricing entries into CNY price
// snapshots. Models without any configured price are skipped.
func BuildLocalModels(pricing []model.Pricing, vendorNames map[int]string, usdToCny float64) []LocalModel {
	models := make([]LocalModel, 0, len(pricing))
	for _, entry := range pricing {
		if local, ok := buildLocalModel(entry, vendorNames, usdToCny); ok {
			models = append(models, local)
		}
	}
	return models
}

func buildLocalModel(pricing model.Pricing, vendorNames map[int]string, usdToCny float64) (LocalModel, bool) {
	local := LocalModel{
		ModelName: pricing.ModelName,
		Provider:  vendorNames[pricing.VendorID],
	}

	expr := strings.TrimSpace(pricing.BillingExpr)
	switch {
	case expr != "":
		if len(billingexpr.UsedUsageKeys(expr)) > 0 {
			items, ok := taskUnitPrices(expr, taskSchema(pricing), usdToCny)
			if !ok {
				local.UnresolvedExpr = true
				logger.LogWarn(context.Background(), fmt.Sprintf(
					"price sheet: model %s task expression could not be evaluated", pricing.ModelName))
				return local, true
			}
			local.UnitPrices = items
			return local, true
		}
		if !fillTokenExprPrices(&local, expr, usdToCny) {
			logger.LogWarn(context.Background(), fmt.Sprintf(
				"price sheet: model %s billing expression could not be evaluated", pricing.ModelName))
		}
		return local, true
	case pricing.ImagePrices != nil && len(pricing.ImagePrices.Rows) > 0:
		for _, row := range pricing.ImagePrices.Rows {
			label := row.Tier
			if label == "" {
				label = row.Resolution
			}
			local.UnitPrices = append(local.UnitPrices, UnitPriceItem{
				Label: "图片 - " + label,
				Price: row.Price * usdToCny,
				Unit:  "张",
			})
		}
		return local, true
	case pricing.VideoPrices != nil && len(pricing.VideoPrices.Rows) > 0:
		for _, row := range pricing.VideoPrices.Rows {
			normal := row.NormalPrice * usdToCny
			local.VideoPrices = append(local.VideoPrices, VideoPriceRow{
				Resolution: row.Resolution,
				Normal:     normal,
				OffPeak:    row.OffPeakPrice * usdToCny,
			})
			local.UnitPrices = append(local.UnitPrices, UnitPriceItem{
				Label: "视频生成 - " + row.Resolution,
				Price: normal,
				Unit:  "秒",
			})
		}
		return local, true
	case pricing.QuotaType == 1:
		// QuotaType 1 means a configured per-request price; 0 is a free model.
		local.UnitPrices = []UnitPriceItem{{
			Label: "按次",
			Price: pricing.ModelPrice * usdToCny,
			Unit:  "次",
		}}
		return local, true
	case ratio_setting.IsRegisteredModel(pricing.ModelName):
		fillRatioPrices(&local, pricing, usdToCny)
		return local, true
	default:
		return LocalModel{}, false
	}
}

// fillTokenExprPrices samples each token lane at 1000 tokens. The expression
// returns dollars × 1e6 (quota = raw / 1e6 × QuotaPerUnit), so the CNY price
// per 1M tokens is raw / sample × usdToCny.
func fillTokenExprPrices(local *LocalModel, expr string, usdToCny float64) bool {
	lanes := []struct {
		set    func(*LocalModel, float64)
		params billingexpr.TokenParams
	}{
		{func(l *LocalModel, v float64) { l.Input = v }, billingexpr.TokenParams{P: localSampleTokens, Len: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.Output = v }, billingexpr.TokenParams{C: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.CacheRead = v }, billingexpr.TokenParams{CR: localSampleTokens, Len: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.CacheWrite = v }, billingexpr.TokenParams{CC: localSampleTokens, Len: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.ImageInput = v }, billingexpr.TokenParams{Img: localSampleTokens, Len: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.AudioInput = v }, billingexpr.TokenParams{AI: localSampleTokens, Len: localSampleTokens}},
		{func(l *LocalModel, v float64) { l.AudioOutput = v }, billingexpr.TokenParams{AO: localSampleTokens}},
	}

	ok := true
	for _, lane := range lanes {
		raw, _, err := billingexpr.RunExprWithRequest(expr, lane.params, billingexpr.RequestInput{})
		if err != nil {
			ok = false
			continue
		}
		lane.set(local, raw/localSampleTokens*usdToCny)
	}
	if !ok {
		local.UnresolvedExpr = true
	}
	// Even a zero-valued token expression is token-priced; this lets the
	// quote compare free token prices instead of treating them as "no price".
	local.TokenPriced = ok
	return ok
}

func fillRatioPrices(local *LocalModel, pricing model.Pricing, usdToCny float64) {
	input, ok := ratioPrice(pricing.ModelRatio, 2*usdToCny)
	if !ok {
		return
	}
	local.TokenPriced = true
	local.Input = input
	if output, ok := ratioPrice(input, pricing.CompletionRatio); ok {
		local.Output = output
	}
	if pricing.CacheRatio != nil {
		if value, ok := ratioPrice(input, *pricing.CacheRatio); ok {
			local.CacheRead = value
		}
	}
	if pricing.CreateCacheRatio != nil {
		if value, ok := ratioPrice(input, *pricing.CreateCacheRatio); ok {
			local.CacheWrite = value
		}
	}
	if pricing.ImageRatio != nil {
		if value, ok := ratioPrice(input, *pricing.ImageRatio); ok {
			local.ImageInput = value
		}
	}
	if pricing.AudioRatio != nil {
		if value, ok := ratioPrice(input, *pricing.AudioRatio); ok {
			local.AudioInput = value
			if pricing.AudioCompletionRatio != nil {
				if output, ok := ratioPrice(value, *pricing.AudioCompletionRatio); ok {
					local.AudioOutput = output
				}
			}
		}
	}
}

// ratioPrice multiplies base by ratio and rejects non-finite or negative
// results so a bad admin price config cannot produce negative quote lines.
func ratioPrice(base, ratio float64) (float64, bool) {
	value := base * ratio
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	return value, true
}

// taskSchema resolves the usage fact schema of a task model: the pricing
// entry carries the plugin schema; Go task adaptors register theirs by model.
func taskSchema(pricing model.Pricing) map[string]usageSchemaField {
	schema := make(map[string]usageSchemaField, len(pricing.BillingUsageSchema))
	if len(pricing.BillingUsageSchema) > 0 {
		for key, field := range pricing.BillingUsageSchema {
			label := key
			if zh := field.Description["zh"]; zh != "" {
				label = zh
			} else if en := field.Description["en"]; en != "" {
				label = en
			}
			schema[key] = usageSchemaField{Type: field.Type, Unit: field.Unit, Enum: field.Enum, Label: label}
		}
		return schema
	}
	if adaptorSchema, ok := billingexpr.LookupTaskUsageSchema(pricing.ModelName); ok {
		for key, field := range adaptorSchema {
			schema[key] = usageSchemaField{Type: field.Type, Unit: field.Unit, Enum: field.Enum, Label: key}
		}
	}
	return schema
}

// taskUnitPrices extracts per-unit prices from a task-usage expression by
// sampling each numeric fact at 1 and reading the difference against an
// all-zero baseline. Task expressions return dollars directly (the engine
// does not divide by 1e6).
func taskUnitPrices(expr string, schema map[string]usageSchemaField, usdToCny float64) ([]UnitPriceItem, bool) {
	enumKeys := make([]string, 0, len(schema))
	numberKeys := make([]string, 0, len(schema))
	for key, field := range schema {
		if len(field.Enum) > 0 {
			enumKeys = append(enumKeys, key)
		}
		if field.Type == "number" && field.Unit != "" {
			numberKeys = append(numberKeys, key)
		}
	}
	if len(enumKeys) == 0 && len(numberKeys) == 0 {
		return nil, false
	}
	// Sampling only proves linearity at the sampled points; a piecewise rate
	// that changes beyond them would still slip through. Require the
	// expression to be structurally affine in the numeric facts first.
	if !isAffineTaskExpr(expr, schema) {
		return nil, false
	}
	sort.Strings(enumKeys)
	sort.Strings(numberKeys)

	var items []UnitPriceItem
	for _, combination := range enumCombinations(enumKeys, schema) {
		facts := make(map[string]any, len(enumKeys)+len(numberKeys))
		combinationValues := make([]string, 0, len(enumKeys))
		for i, key := range enumKeys {
			facts[key] = combination[i]
			combinationValues = append(combinationValues, combination[i])
		}
		for _, key := range numberKeys {
			facts[key] = 0.0
		}
		combinationLabel := strings.Join(combinationValues, "·")

		rawBaseline, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{},
			billingexpr.RequestInput{Usage: cloneUsageFacts(facts)})
		if err != nil {
			return nil, false
		}
		if rawBaseline > 0 {
			label := "固定费用"
			if combinationLabel != "" {
				label += " - " + combinationLabel
			}
			items = append(items, UnitPriceItem{Label: label, Price: rawBaseline * usdToCny, Unit: "次"})
		}

		unitSum := 0.0
		for _, key := range numberKeys {
			withOne := cloneUsageFacts(facts)
			withOne[key] = 1.0
			rawUnit, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{},
				billingexpr.RequestInput{Usage: withOne})
			if err != nil {
				return nil, false
			}
			unitUSD := rawUnit - rawBaseline
			// Numeric backstop behind isAffineTaskExpr: a second sample at 2
			// must cost exactly twice the first unit.
			withTwo := cloneUsageFacts(facts)
			withTwo[key] = 2.0
			rawTwo, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{},
				billingexpr.RequestInput{Usage: withTwo})
			if err != nil {
				return nil, false
			}
			twoTolerance := 1e-9 * math.Max(1, math.Abs(rawTwo))
			if math.Abs(rawTwo-(rawBaseline+2*unitUSD)) > twoTolerance {
				return nil, false
			}
			unitSum += unitUSD
			if unitUSD == 0 {
				continue
			}
			label := schema[key].Label
			if combinationLabel != "" {
				label += " - " + combinationLabel
			}
			items = append(items, UnitPriceItem{
				Label: label,
				Price: unitUSD * usdToCny,
				Unit:  taskUnitLabel(schema[key].Unit),
			})
		}

		if len(numberKeys) > 1 {
			// Terms that multiply two usage facts (u("seconds")*u("units"))
			// contribute to none of the single-fact probes; detect the
			// non-linearity and let the model fall back to "priced by
			// expression" instead of quoting a price that omits the term.
			withAll := cloneUsageFacts(facts)
			for _, key := range numberKeys {
				withAll[key] = 1.0
			}
			rawAll, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{},
				billingexpr.RequestInput{Usage: withAll})
			if err != nil {
				return nil, false
			}
			tolerance := 1e-9 * math.Max(1, math.Abs(rawAll))
			if math.Abs(rawAll-(rawBaseline+unitSum)) > tolerance {
				return nil, false
			}
		}
	}
	return items, true
}

func enumCombinations(enumKeys []string, schema map[string]usageSchemaField) [][]string {
	combinations := [][]string{{}}
	for _, key := range enumKeys {
		values := schema[key].Enum
		next := make([][]string, 0, len(combinations)*len(values))
		for _, combination := range combinations {
			for _, value := range values {
				merged := append(append([]string(nil), combination...), value)
				next = append(next, merged)
			}
		}
		combinations = next
	}
	return combinations
}

func cloneUsageFacts(facts map[string]any) map[string]any {
	out := make(map[string]any, len(facts))
	for key, value := range facts {
		out[key] = value
	}
	return out
}

func taskUnitLabel(unit string) string {
	switch unit {
	case "second":
		return "秒"
	case "count":
		return "次"
	case "token":
		return "token"
	case "credit":
		return "积分"
	default:
		return unit
	}
}
