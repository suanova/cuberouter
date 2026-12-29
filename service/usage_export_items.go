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

package service

import (
	"encoding/base64"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
)

const (
	usageItemRequest         = "request"
	usageItemInputToken      = "input_token"
	usageItemOutputToken     = "output_token"
	usageItemCacheRead       = "input_token_cache_read"
	usageItemCacheCreation5m = "input_token_cache_creation_5m"
	usageItemCacheCreation1h = "input_token_cache_creation_1h"
	usageItemCacheCreation   = "input_token_cache_creation"
	usageItemImageInput      = "image_input_token"
	usageItemImageOutput     = "image_output_token"
	usageItemAudioInput      = "audio_input_token"
	usageItemAudioOutput     = "audio_output_token"
	usageItemFee             = "fee"
	usageItemOther           = "other"
)

type usageExportLine struct {
	Type     string
	Quantity float64
	Weight   float64
}

type usageExportLineAmount struct {
	Type          string
	Quantity      float64
	OriginalQuota decimal.Decimal
	Quota         decimal.Decimal
}

func isSettleFailedLog(other string) bool {
	if other == "" {
		return false
	}
	return gjson.Get(other, "settle_failed").Bool()
}

func isModelPriceLog(other string) bool {
	if other == "" {
		return false
	}
	return otherFloat(gjson.Parse(other), "model_price", 0) > 0
}

func otherFloat(other gjson.Result, key string, fallback float64) float64 {
	value := other.Get(key)
	if !value.Exists() {
		return fallback
	}
	return value.Float()
}

func decodeExportExpr(other gjson.Result) string {
	encoded := other.Get("expr_b64").String()
	if encoded == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	return string(decoded)
}

func legacyExportLines(promptTokens, completionTokens int) []usageExportLine {
	lines := make([]usageExportLine, 0, 2)
	if promptTokens > 0 {
		lines = append(lines, usageExportLine{Type: usageItemInputToken, Quantity: float64(promptTokens), Weight: float64(promptTokens)})
	}
	if completionTokens > 0 {
		lines = append(lines, usageExportLine{Type: usageItemOutputToken, Quantity: float64(completionTokens), Weight: float64(completionTokens)})
	}
	return lines
}

func normalizeExportWeights(lines []usageExportLine) []usageExportLine {
	total := 0.0
	for i := range lines {
		w := lines[i].Weight
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			lines[i].Weight = 0
			continue
		}
		total += w
	}
	if total <= 0 {
		for i := range lines {
			lines[i].Weight = lines[i].Quantity
		}
	}
	return lines
}

func appendExportLine(lines *[]usageExportLine, itemType string, quantity, weight float64) {
	if quantity <= 0 {
		return
	}
	*lines = append(*lines, usageExportLine{Type: itemType, Quantity: quantity, Weight: weight})
}

// cacheCreationParts splits a cache-creation total into the stable export item
// types. Claude prices its 5m/1h buckets separately through cc/cc1h; other
// providers have a single generic bucket unless the split fields are present.
func cacheCreationParts(total, split5m, split1h float64, claude bool) []usageExportLine {
	if claude {
		parts := make([]usageExportLine, 0, 3)
		represented := 0.0
		if split5m > 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation5m, Quantity: split5m})
			represented += split5m
		} else if total > 0 && split1h == 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation5m, Quantity: total})
			represented += total
		}
		if split1h > 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation1h, Quantity: split1h})
			represented += split1h
		}
		if remaining := total - represented; remaining > 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation, Quantity: remaining})
		}
		return parts
	}
	parts := make([]usageExportLine, 0, 3)
	remaining := total
	if split5m > 0 {
		qty := math.Min(split5m, remaining)
		if qty > 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation5m, Quantity: qty})
			remaining -= qty
		}
	}
	if split1h > 0 {
		qty := math.Min(split1h, remaining)
		if qty > 0 {
			parts = append(parts, usageExportLine{Type: usageItemCacheCreation1h, Quantity: qty})
			remaining -= qty
		}
	}
	if remaining > 0 {
		parts = append(parts, usageExportLine{Type: usageItemCacheCreation, Quantity: remaining})
	}
	return parts
}

// buildTokenExportLines expands one consume log row into token usage lines.
// A per-call (model_price > 0) log returns requestBilled=true and nil lines.
func buildTokenExportLines(log model.UsageExportLogRow) (lines []usageExportLine, requestBilled bool) {
	other := gjson.Parse(log.Other)
	if otherFloat(other, "model_price", 0) > 0 {
		return nil, true
	}

	rawP := float64(log.PromptTokens)
	rawC := float64(log.CompletionTokens)
	cr := float64(log.CacheTokens)
	ccTotal := otherFloat(other, "cache_creation_tokens", 0)
	if ccTotal == 0 {
		ccTotal = otherFloat(other, "cache_write_tokens", 0)
	}
	cc5m := otherFloat(other, "cache_creation_tokens_5m", 0)
	cc1h := otherFloat(other, "cache_creation_tokens_1h", 0)
	if ccTotal == 0 && (cc5m > 0 || cc1h > 0) {
		ccTotal = cc5m + cc1h
	}
	img := otherFloat(other, "image_output", 0) // legacy field actually stores input image tokens
	ai := otherFloat(other, "audio_input_token_count", 0)
	if ai == 0 {
		ai = otherFloat(other, "audio_input", 0)
	}
	ao := otherFloat(other, "audio_output", 0)
	claude := other.Get("usage_semantic").String() == "anthropic" || other.Get("claude").Bool()

	expr := decodeExportExpr(other)
	tiered := other.Get("billing_mode").String() == "tiered_expr" && expr != ""
	modelRatio := otherFloat(other, "model_ratio", 0)
	if !tiered && modelRatio <= 0 {
		return legacyExportLines(log.PromptTokens, log.CompletionTokens), false
	}

	if tiered {
		return buildTieredTokenExportLines(log, other, expr, rawP, rawC, cr, ccTotal, cc5m, cc1h, img, ai, ao, claude)
	}
	return buildRatioTokenExportLines(log, other, rawP, rawC, cr, ccTotal, cc5m, cc1h, img, ai, ao, claude, modelRatio)
}

func buildRatioTokenExportLines(
	log model.UsageExportLogRow,
	other gjson.Result,
	rawP, rawC, cr, ccTotal, cc5m, cc1h, img, ai, ao float64,
	claude bool,
	modelRatio float64,
) ([]usageExportLine, bool) {
	p := rawP
	c := rawC
	// Historical OpenAI logs derived from Claude usage report prompt_tokens as
	// text-only even without the Claude markers; settlement skips subtracting
	// cache tokens for them, so export must preserve the same quantities.
	legacyClaudeDerived := other.Get("legacy_claude_derived").Bool() ||
		(!claude && other.Get("usage_semantic").String() == "" && (cc5m > 0 || cc1h > 0))
	claudePricing := claude || legacyClaudeDerived
	if !claudePricing {
		if cr > 0 {
			p -= cr
		}
		if ccTotal > 0 {
			p -= ccTotal
		}
	}
	if img > 0 {
		p -= img
	}
	audioInputPrice := otherFloat(other, "audio_input_price", 0)
	if ai > 0 {
		p -= ai
	}
	if ao > 0 {
		c -= ao
	}
	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	completionRatio := otherFloat(other, "completion_ratio", 1)
	cacheRatio := otherFloat(other, "cache_ratio", 1)
	imageRatio := otherFloat(other, "image_ratio", 1)
	audioCompletionRatio := otherFloat(other, "audio_completion_ratio", 1)
	audioRatioField := other.Get("audio_ratio")
	hasAudioRatio := audioRatioField.Exists()
	audioRatio := audioRatioField.Float()

	lines := make([]usageExportLine, 0, 8)
	appendExportLine(&lines, usageItemInputToken, p, p*modelRatio)
	appendExportLine(&lines, usageItemCacheRead, cr, cr*modelRatio*cacheRatio)
	if creationParts := cacheCreationParts(ccTotal, cc5m, cc1h, claudePricing); len(creationParts) > 0 {
		defaultCreationRatio := otherFloat(other, "cache_creation_ratio", 1)
		ratio5m := otherFloat(other, "cache_creation_ratio_5m", defaultCreationRatio)
		ratio1h := otherFloat(other, "cache_creation_ratio_1h", defaultCreationRatio)
		for _, part := range creationParts {
			ratio := defaultCreationRatio
			switch part.Type {
			case usageItemCacheCreation5m:
				ratio = ratio5m
			case usageItemCacheCreation1h:
				ratio = ratio1h
			}
			appendExportLine(&lines, part.Type, part.Quantity, part.Quantity*modelRatio*ratio)
		}
	}
	appendExportLine(&lines, usageItemOutputToken, c, c*modelRatio*completionRatio)
	appendExportLine(&lines, usageItemImageInput, img, img*modelRatio*imageRatio)
	if ai > 0 {
		audioInputWeight := modelRatio
		if audioInputPrice > 0 {
			audioInputWeight = audioInputPrice * common.QuotaPerUnit / 1_000_000
		} else if hasAudioRatio {
			audioInputWeight = modelRatio * audioRatio
		}
		appendExportLine(&lines, usageItemAudioInput, ai, ai*audioInputWeight)
	}
	if ao > 0 {
		audioOutputWeight := modelRatio * completionRatio * audioCompletionRatio
		if hasAudioRatio {
			audioOutputWeight = modelRatio * audioRatio * audioCompletionRatio
		}
		appendExportLine(&lines, usageItemAudioOutput, ao, ao*audioOutputWeight)
	}
	return normalizeExportWeights(lines), false
}

type tieredVarItems struct {
	items  map[string][]usageExportLine // billing var -> split item quantities
	params billingexpr.TokenParams
}

func (v *tieredVarItems) add(varName, itemType string, quantity float64) {
	if quantity <= 0 {
		return
	}
	v.items[varName] = append(v.items[varName], usageExportLine{Type: itemType, Quantity: quantity})
}

func buildTieredTokenExportLines(
	log model.UsageExportLogRow,
	other gjson.Result,
	expr string,
	rawP, rawC, cr, ccTotal, cc5m, cc1h, img, ai, ao float64,
	claude bool,
) ([]usageExportLine, bool) {
	usedVars := billingexpr.UsedVars(expr)
	imgO := 0.0
	if field := other.Get("image_output_tokens"); field.Exists() {
		imgO = field.Float()
		if imgO < 0 {
			imgO = 0
		}
	} else if usedVars["img_o"] && rawC > 0 {
		if textOutField := other.Get("text_output"); textOutField.Exists() {
			imgO = rawC - textOutField.Float()
			if imgO < 0 {
				imgO = 0
			}
			if imgO > rawC {
				imgO = rawC
			}
		}
	}

	p := rawP
	c := rawC
	if !claude {
		if usedVars["cr"] {
			p -= cr
		}
		if usedVars["cc"] {
			p -= ccTotal
		}
		if usedVars["cc1h"] {
			p -= cc1h
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["ai"] {
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}
	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	inputLen := rawP
	ccParam := ccTotal
	cc1hParam := 0.0
	if claude {
		inputLen = rawP + cr + cc5m + cc1h
		ccParam = cc5m
		cc1hParam = cc1h
	}
	params := billingexpr.TokenParams{
		P: p, C: c, Len: inputLen, CR: cr, CC: ccParam, CC1h: cc1hParam,
		Img: img, ImgO: imgO, AI: ai, AO: ao,
	}

	varItems := &tieredVarItems{items: make(map[string][]usageExportLine), params: params}
	varItems.add("p", usageItemInputToken, p)
	varItems.add("c", usageItemOutputToken, c)
	if usedVars["cr"] {
		varItems.add("cr", usageItemCacheRead, cr)
	}
	if usedVars["cc"] {
		if claude {
			cc5mQty := cc5m
			if cc5mQty == 0 && cc1h == 0 && ccTotal > 0 {
				cc5mQty = ccTotal
			}
			varItems.add("cc", usageItemCacheCreation5m, cc5mQty)
		} else {
			for _, part := range cacheCreationParts(ccTotal, cc5m, cc1h, false) {
				varItems.add("cc", part.Type, part.Quantity)
			}
		}
	}
	if usedVars["cc1h"] {
		varItems.add("cc1h", usageItemCacheCreation1h, cc1h)
	}
	if claude && (usedVars["cc"] || usedVars["cc1h"]) {
		represented := cc1h
		cc5mQty := cc5m
		if cc5mQty == 0 && cc1h == 0 && ccTotal > 0 {
			cc5mQty = ccTotal
		}
		if usedVars["cc"] {
			represented += cc5mQty
		}
		if remaining := ccTotal - represented; remaining > 0 && (cc5m > 0 || cc1h > 0) {
			// Preserve the unclassified Claude cache-creation remainder without
			// inventing a price: the synthetic var is not referenced by the
			// expression, so its marginal weight stays zero.
			varItems.add("__cc_remainder", usageItemCacheCreation, remaining)
		}
	}
	if usedVars["img"] {
		varItems.add("img", usageItemImageInput, img)
	}
	if usedVars["img_o"] {
		varItems.add("img_o", usageItemImageOutput, imgO)
	}
	if usedVars["ai"] {
		varItems.add("ai", usageItemAudioInput, ai)
	}
	if usedVars["ao"] {
		varItems.add("ao", usageItemAudioOutput, ao)
	}

	now := time.Unix(log.CreatedAt, 0)
	request := billingexpr.RequestInput{Now: now}
	fullCost, _, err := billingexpr.RunExprWithRequest(expr, params, request)
	if err != nil {
		common.SysError("usage export: failed to evaluate billing expression: " + err.Error())
		return legacyExportLines(log.PromptTokens, log.CompletionTokens), false
	}

	lines := make([]usageExportLine, 0, 8)
	for varName, items := range varItems.items {
		probe := zeroTieredVar(params, varName)
		withoutCost, _, probeErr := billingexpr.RunExprWithRequest(expr, probe, request)
		varWeight := 0.0
		if probeErr == nil && !math.IsNaN(fullCost) && !math.IsNaN(withoutCost) {
			varWeight = fullCost - withoutCost
			if varWeight < 0 || math.IsInf(varWeight, 0) {
				varWeight = 0
			}
		}
		totalQty := 0.0
		for _, item := range items {
			totalQty += item.Quantity
		}
		if totalQty <= 0 {
			continue
		}
		for _, item := range items {
			appendExportLine(&lines, item.Type, item.Quantity, varWeight*item.Quantity/totalQty)
		}
	}
	return normalizeExportWeights(lines), false
}

func zeroTieredVar(params billingexpr.TokenParams, name string) billingexpr.TokenParams {
	switch name {
	case "p":
		params.P = 0
	case "c":
		params.C = 0
	case "cr":
		params.CR = 0
	case "cc":
		params.CC = 0
	case "cc1h":
		params.CC1h = 0
	case "img":
		params.Img = 0
	case "img_o":
		params.ImgO = 0
	case "ai":
		params.AI = 0
	case "ao":
		params.AO = 0
	}
	return params
}

func allocateUsageLineQuotas(originalQuota, quota decimal.Decimal, lines []usageExportLine) []usageExportLineAmount {
	if len(lines) == 0 {
		return nil
	}
	totalWeight := 0.0
	for _, line := range lines {
		w := line.Weight
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			w = 0
		}
		totalWeight += w
	}
	totalQuantity := 0.0
	if totalWeight <= 0 {
		for _, line := range lines {
			if line.Quantity > 0 {
				totalQuantity += line.Quantity
			}
		}
	}

	result := make([]usageExportLineAmount, len(lines))
	sumOriginal := decimal.Zero
	sumQuota := decimal.Zero
	lastPositive := 0
	for i, line := range lines {
		share := decimal.Zero
		if totalWeight > 0 {
			w := line.Weight
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
				w = 0
			}
			share = decimal.NewFromFloat(w).Div(decimal.NewFromFloat(totalWeight))
		} else if totalQuantity > 0 && line.Quantity > 0 {
			share = decimal.NewFromFloat(line.Quantity).Div(decimal.NewFromFloat(totalQuantity))
		}
		orig := originalQuota.Mul(share)
		actual := quota.Mul(share)
		result[i] = usageExportLineAmount{
			Type:          line.Type,
			Quantity:      line.Quantity,
			OriginalQuota: orig,
			Quota:         actual,
		}
		sumOriginal = sumOriginal.Add(orig)
		sumQuota = sumQuota.Add(actual)
		if line.Quantity > 0 || line.Weight > 0 {
			lastPositive = i
		}
	}
	result[lastPositive].OriginalQuota = result[lastPositive].OriginalQuota.Add(originalQuota.Sub(sumOriginal))
	result[lastPositive].Quota = result[lastPositive].Quota.Add(quota.Sub(sumQuota))
	return result
}
