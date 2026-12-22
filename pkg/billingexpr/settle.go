package billingexpr

import (
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

// quotaConversion converts raw expression output to quota based on the
// expression version. This is the central dispatch point for future versions
// that may use a different conversion formula.
func quotaConversion(exprOutput float64, snap *BillingSnapshot) float64 {
	if snap.TaskUsageBilling {
		return exprOutput * snap.QuotaPerUnit
	}
	switch snap.ExprVersion {
	default: // v1: coefficients are $/1M tokens prices
		return exprOutput / 1_000_000 * snap.QuotaPerUnit
	}
}

// quotaConversionDecimal converts finite expression output to quota without
// introducing float rounding before the group ratio is applied. Dividing by
// 1e6 is an exact base-10 exponent shift.
func quotaConversionDecimal(exprOutput float64, snap *BillingSnapshot) decimal.Decimal {
	cost := decimal.NewFromFloat(exprOutput)
	if snap.TaskUsageBilling {
		return cost.Mul(decimal.NewFromFloat(snap.QuotaPerUnit))
	}
	return cost.Shift(-6).Mul(decimal.NewFromFloat(snap.QuotaPerUnit))
}

// ComputeTieredQuota runs the Expr from a frozen BillingSnapshot against
// actual token counts and returns the settlement result.
func ComputeTieredQuota(snap *BillingSnapshot, params TokenParams) (TieredResult, error) {
	return ComputeTieredQuotaWithRequest(snap, params, RequestInput{})
}

func ComputeTieredQuotaWithRequest(snap *BillingSnapshot, params TokenParams, request RequestInput) (TieredResult, error) {
	cost, trace, err := RunExprByHashWithRequest(snap.ExprString, snap.ExprHash, params, request)
	if err != nil {
		return TieredResult{}, err
	}

	var quotaBeforeGroup float64
	var exactAfterGroup decimal.Decimal
	var afterGroup int
	var clamp *common.QuotaClamp
	if math.IsNaN(cost) || math.IsInf(cost, 0) ||
		math.IsNaN(snap.QuotaPerUnit) || math.IsInf(snap.QuotaPerUnit, 0) {
		// Decimal cannot represent NaN/Inf; keep the existing clamp semantics.
		quotaBeforeGroup = quotaConversion(cost, snap)
		afterGroup, clamp = common.QuotaRoundChecked(quotaBeforeGroup * snap.GroupRatio)
	} else {
		exactBeforeGroup := quotaConversionDecimal(cost, snap)
		quotaBeforeGroup = exactBeforeGroup.InexactFloat64()
		if math.IsNaN(snap.GroupRatio) || math.IsInf(snap.GroupRatio, 0) {
			afterGroup, clamp = common.QuotaRoundChecked(quotaBeforeGroup * snap.GroupRatio)
		} else {
			exactAfterGroup = exactBeforeGroup.Mul(decimal.NewFromFloat(snap.GroupRatio))
			afterGroup, clamp = common.QuotaFromDecimalChecked(exactAfterGroup)
		}
	}
	crossed := trace.MatchedTier != snap.EstimatedTier

	return TieredResult{
		ActualQuotaBeforeGroup:     quotaBeforeGroup,
		ActualQuotaAfterGroup:      afterGroup,
		ActualQuotaAfterGroupExact: exactAfterGroup,
		MatchedTier:                trace.MatchedTier,
		RequestRules:               trace.RequestRules,
		CrossedTier:                crossed,
		Clamp:                      clamp,
	}, nil
}
