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
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

// TaskQuotaCharge is one task settlement outcome: the integer wallet quota and
// the pre-round exact amount it should be reconciled against. ExactUnavailable
// marks the case where the caller could not provide an exact amount (for
// example an unreconstructable legacy fallback), so exact fields are omitted
// instead of being fabricated—even when Quota is zero.
type TaskQuotaCharge struct {
	Quota            int
	Exact            decimal.Decimal
	ExactUnavailable bool
}

// taskBillingStoredExact returns the persisted authoritative exact quota, if
// any. It is the stored precharge/settlement exact value, never reconstructed.
func taskBillingStoredExact(task *model.Task) (decimal.Decimal, bool) {
	if task == nil || task.PrivateData.BillingContext == nil {
		return decimal.Zero, false
	}
	bc := task.PrivateData.BillingContext
	if bc.ExactQuotaUnavailable {
		return decimal.Zero, false
	}
	if stored := strings.TrimSpace(bc.ExactQuota); stored != "" {
		if exact, err := decimal.NewFromString(stored); err == nil && !exact.IsNegative() {
			return exact, true
		}
	}
	return decimal.Zero, false
}

// taskBillingPrechargeExact returns the task's exact precharge baseline.
// A stored BillingContext.ExactQuota is authoritative; legacy tasks rebuild
// the a1 precharge from the tiered before-group estimate or the per-call
// price/ratio snapshot. The rebuilt value is an a1-normalized baseline for
// reconciliation only (legacy logs carry quota_rule_version=legacy), not a
// recovery of the legacy pre-round amount. Returns false when no trustworthy
// baseline exists, including clamp-at-submit tasks marked ExactQuotaUnavailable
// (their snapshot must not be reconstructed into a bogus exact value).
func taskBillingPrechargeExact(task *model.Task) (decimal.Decimal, bool) {
	if task == nil || task.PrivateData.BillingContext == nil {
		return decimal.Zero, false
	}
	bc := task.PrivateData.BillingContext
	if bc.ExactQuotaUnavailable {
		return decimal.Zero, false
	}
	if exact, ok := taskBillingStoredExact(task); ok {
		return exact, true
	}
	if snap := bc.TieredSnapshot; snap != nil {
		if math.IsNaN(snap.EstimatedQuotaBeforeGroup) || math.IsInf(snap.EstimatedQuotaBeforeGroup, 0) ||
			math.IsNaN(snap.GroupRatio) || math.IsInf(snap.GroupRatio, 0) {
			return decimal.Zero, false
		}
		// GroupRatio is always frozen with the snapshot; zero is a valid
		// configured free-model ratio and must not fall back to another ratio.
		return decimal.NewFromFloat(snap.EstimatedQuotaBeforeGroup).
			Mul(decimal.NewFromFloat(snap.GroupRatio)), true
	}
	var unitPrice float64
	switch {
	case bc.ModelPrice > 0:
		unitPrice = bc.ModelPrice
	case bc.ModelRatio > 0:
		unitPrice = bc.ModelRatio / 2
	default:
		return decimal.Zero, false
	}
	if math.IsNaN(unitPrice) || math.IsInf(unitPrice, 0) ||
		math.IsNaN(bc.GroupRatio) || math.IsInf(bc.GroupRatio, 0) {
		return decimal.Zero, false
	}
	exact := decimal.NewFromFloat(unitPrice).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Mul(decimal.NewFromFloat(bc.GroupRatio))
	if priceData := taskBillingContextPriceData(bc); priceData != nil {
		exact = priceData.ApplyOtherRatiosToDecimal(exact)
	}
	return exact, true
}

// taskBillingRuleVersion reports "a1" only for tasks submitted after the
// exact-quota deployment; every other task (including nil contexts) is legacy.
func taskBillingRuleVersion(task *model.Task) string {
	if task != nil && task.PrivateData.BillingContext != nil &&
		task.PrivateData.BillingContext.BillingRuleVersion == common.BillingRuleVersionA1 {
		return common.BillingRuleVersionA1
	}
	return common.BillingRuleVersionLegacy
}

// taskQuotaChargeExactUsable reports whether a settlement's exact amount may
// be persisted and logged. Clamped conversions and missing/negative exact
// values must never reach exact_quota.
func taskQuotaChargeExactUsable(charge TaskQuotaCharge, clamps []*common.QuotaClamp) bool {
	if charge.ExactUnavailable || charge.Exact.IsNegative() {
		return false
	}
	if charge.Exact.IsZero() && charge.Quota > 0 {
		return false
	}
	for _, clamp := range clamps {
		if clamp != nil {
			return false
		}
	}
	return true
}
