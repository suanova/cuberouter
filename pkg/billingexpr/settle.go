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

	quotaBeforeGroup := quotaConversion(cost, snap)
	var exactAfterGroup decimal.Decimal
	var afterGroup int
	var clamp *common.QuotaClamp
	if math.IsNaN(quotaBeforeGroup) || math.IsInf(quotaBeforeGroup, 0) ||
		math.IsNaN(snap.GroupRatio) || math.IsInf(snap.GroupRatio, 0) {
		// Decimal cannot represent NaN/Inf; keep the existing clamp semantics.
		afterGroup, clamp = common.QuotaRoundChecked(quotaBeforeGroup * snap.GroupRatio)
	} else {
		exactAfterGroup = decimal.NewFromFloat(quotaBeforeGroup).Mul(decimal.NewFromFloat(snap.GroupRatio))
		afterGroup, clamp = common.QuotaFromDecimalChecked(exactAfterGroup)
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
