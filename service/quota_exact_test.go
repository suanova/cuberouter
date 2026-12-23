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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCalculateAudioQuotaReturnsExact(t *testing.T) {
	quota, exact, floorApplied, clamp := calculateAudioQuota(QuotaInfo{UsePrice: true, ModelPrice: 0.00035, GroupRatio: 1})
	require.Nil(t, clamp)
	require.Equal(t, 175, quota)
	require.True(t, exact.Equal(decimal.RequireFromString("175")))
	require.False(t, floorApplied)
}

func TestCalculateAudioQuotaRatioReturnsExact(t *testing.T) {
	quota, exact, floorApplied, clamp := calculateAudioQuota(QuotaInfo{
		ModelName:    "audio-exact-ratio-model",
		InputDetails: TokenDetails{TextTokens: 1001},
		ModelRatio:   0.3,
		GroupRatio:   1,
	})
	require.Nil(t, clamp)
	require.Equal(t, 300, quota)
	require.Equal(t, "300.3", exact.String())
	require.False(t, floorApplied)
}

func TestCalculateAudioQuotaZeroFloorPreservesPreFloorExact(t *testing.T) {
	quota, exact, floorApplied, clamp := calculateAudioQuota(QuotaInfo{
		ModelName:  "audio-zero-floor-model",
		ModelRatio: 1,
		GroupRatio: 1,
	})
	require.Nil(t, clamp)
	require.Equal(t, 1, quota)
	require.Equal(t, "0", exact.String())
	require.True(t, floorApplied)
}

func TestCalculateAudioQuotaSaturationClamp(t *testing.T) {
	quota, exact, floorApplied, clamp := calculateAudioQuota(QuotaInfo{UsePrice: true, ModelPrice: 10000, GroupRatio: 1})
	require.NotNil(t, clamp)
	require.Equal(t, common.QuotaClampOverflow, clamp.Kind)
	require.Equal(t, common.MaxQuota, quota)
	require.Equal(t, "5000000000", exact.String())
	require.False(t, floorApplied)
}

func TestAudioConsumeLogExactQuota(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_exact_log", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-exact-log-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     0.3,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.FinalPreConsumedQuota = 300

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens:        1001,
		TotalTokens:         1001,
		PromptTokensDetails: dto.InputTokenDetails{TextTokens: 1001},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 300, entry.Quota)
	require.Equal(t, "300.3", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
}

// UsePrice 音频/WSS 在 A+B 之前就没有把 PriceData.ModelPrice 传进
// calculateAudioQuota；本分支不修正该既有行为，日志按 0 扣费并记录 exact 0。
func TestAudioAndWssUsePriceConsumeLogKeepsUnwiredModelPrice(t *testing.T) {
	cases := []struct {
		name string
		post func(ctx *gin.Context, info *relaycommon.RelayInfo)
	}{
		{
			name: "audio",
			post: func(ctx *gin.Context, info *relaycommon.RelayInfo) {
				PostAudioConsumeQuota(ctx, info, &dto.Usage{
					PromptTokens:     10,
					CompletionTokens: 5,
					TotalTokens:      15,
				}, "")
			},
		},
		{
			name: "wss",
			post: func(ctx *gin.Context, info *relaycommon.RelayInfo) {
				PostWssConsumeQuota(ctx, info, "wss-use-price-unwired", &dto.RealtimeUsage{
					TotalTokens:  15,
					InputTokens:  10,
					OutputTokens: 5,
				}, "")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupServiceTestDB(t)
			gin.SetMode(gin.TestMode)

			user := createServiceTestUser(t, "audio_use_price_unwired_"+tc.name, common.RoleCommonUser)
			ctx, info := newSettleLogTestContext(t, user)
			info.OriginModelName = "use-price-unwired-model"
			info.PriceData = hosttypes.PriceData{
				UsePrice:       true,
				ModelPrice:     0.000351,
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
			}

			tc.post(ctx, info)

			entry, other := loadLatestConsumeLogOther(t)
			require.Equal(t, 0, entry.Quota)
			assert.Equal(t, "0", other[common.BillingExactQuotaKey])
			assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
			assert.Equal(t, 0.000351, other["model_price"])
		})
	}
}

func TestAudioConsumeLogExactQuotaTiered(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_exact_tiered", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-exact-tiered-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:      1,
		CompletionRatio: 1,
		GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	expr := `tier("base", p * 0.2)`
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode:  "tiered_expr",
		ExprString:   expr,
		ExprHash:     billingexpr.ExprHashString(expr),
		GroupRatio:   1,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.FinalPreConsumedQuota = 100

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens:        1000,
		PromptTokensDetails: dto.InputTokenDetails{TextTokens: 1000},
		TotalTokens:         1000,
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 100, entry.Quota)
	require.Equal(t, "100", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	require.Equal(t, "tiered_expr", other["billing_mode"])
}

func TestAudioConsumeLogExactQuotaTieredFallbackOmitted(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_exact_tiered_fallback", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	expr := `invalid +-+ expr`
	info.OriginModelName = "audio-exact-tiered-fallback-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:      1,
		CompletionRatio: 1,
		GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode:  "tiered_expr",
		ExprString:   expr,
		ExprHash:     billingexpr.ExprHashString(expr),
		GroupRatio:   1,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.FinalPreConsumedQuota = 123

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens:        1000,
		PromptTokensDetails: dto.InputTokenDetails{TextTokens: 1000},
		TotalTokens:         1000,
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 123, entry.Quota)
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
}

func TestAudioConsumeLogExactQuotaZeroFloor(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_exact_zero_floor", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-exact-zero-floor-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.FinalPreConsumedQuota = 1

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens: 1000,
		TotalTokens:  1000,
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 1, entry.Quota)
	require.Equal(t, "0", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	require.Equal(t, true, other[common.BillingQuotaFloorAppliedKey])
}

func TestAudioConsumeLogExactQuotaOmittedOnSaturation(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "audio_exact_saturate", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "audio-exact-saturate-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     10000000000,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.FinalPreConsumedQuota = common.MaxQuota

	PostAudioConsumeQuota(ctx, info, &dto.Usage{
		PromptTokens:        1001,
		TotalTokens:         1001,
		PromptTokensDetails: dto.InputTokenDetails{TextTokens: 1001},
	}, "")

	require.NotNil(t, info.QuotaClamp)
	assert.Equal(t, common.QuotaClampOverflow, info.QuotaClamp.Kind)

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, common.MaxQuota, entry.Quota)
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Contains(t, adminInfo, "quota_saturation")
}

func TestWssConsumeLogExactQuota(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_exact_log", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "wss-exact-log-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     0.3,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.FinalPreConsumedQuota = 300

	PostWssConsumeQuota(ctx, info, "wss-exact-log-model", &dto.RealtimeUsage{
		TotalTokens:  1001,
		InputTokens:  1000,
		OutputTokens: 1,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens: 1000,
		},
		OutputTokenDetails: dto.OutputTokenDetails{
			TextTokens: 1,
		},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 300, entry.Quota)
	require.Equal(t, "300.3", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
}

func TestWssConsumeLogExactQuotaTiered(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_exact_tiered", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "wss-exact-tiered-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	expr := `tier("base", p * 0.2)`
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode:  "tiered_expr",
		ExprString:   expr,
		ExprHash:     billingexpr.ExprHashString(expr),
		GroupRatio:   1,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.FinalPreConsumedQuota = 100

	PostWssConsumeQuota(ctx, info, "wss-exact-tiered-model", &dto.RealtimeUsage{
		TotalTokens:  1000,
		InputTokens:  1000,
		OutputTokens: 0,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens: 1000,
		},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 100, entry.Quota)
	require.Equal(t, "100", other[common.BillingExactQuotaKey])
	require.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	require.Equal(t, "tiered_expr", other["billing_mode"])
}

func TestWssConsumeLogExactQuotaTieredFallbackOmitted(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_exact_tiered_fallback", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	expr := `invalid +-+ expr`
	info.OriginModelName = "wss-exact-tiered-fallback-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode:  "tiered_expr",
		ExprString:   expr,
		ExprHash:     billingexpr.ExprHashString(expr),
		GroupRatio:   1,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.FinalPreConsumedQuota = 123

	PostWssConsumeQuota(ctx, info, "wss-exact-tiered-fallback-model", &dto.RealtimeUsage{
		TotalTokens:  1000,
		InputTokens:  1000,
		OutputTokens: 0,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens: 1000,
		},
	}, "")

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, 123, entry.Quota)
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
}

func TestWssConsumeLogExactQuotaOmittedOnTieredSaturation(t *testing.T) {
	setupServiceTestDB(t)
	gin.SetMode(gin.TestMode)

	user := createServiceTestUser(t, "wss_exact_tiered_saturate", common.RoleCommonUser)
	ctx, info := newSettleLogTestContext(t, user)
	info.OriginModelName = "wss-exact-tiered-saturate-model"
	info.PriceData = hosttypes.PriceData{
		ModelRatio:     1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	expr := `tier("base", p * 1000000000000)`
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode:  "tiered_expr",
		ExprString:   expr,
		ExprHash:     billingexpr.ExprHashString(expr),
		GroupRatio:   1,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.FinalPreConsumedQuota = common.MaxQuota

	PostWssConsumeQuota(ctx, info, "wss-exact-tiered-saturate-model", &dto.RealtimeUsage{
		TotalTokens:  1000,
		InputTokens:  1000,
		OutputTokens: 0,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens: 1000,
		},
	}, "")

	require.NotNil(t, info.QuotaClamp)
	assert.Equal(t, common.QuotaClampOverflow, info.QuotaClamp.Kind)

	entry, other := loadLatestConsumeLogOther(t)
	require.Equal(t, common.MaxQuota, entry.Quota)
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Contains(t, adminInfo, "quota_saturation")
}
