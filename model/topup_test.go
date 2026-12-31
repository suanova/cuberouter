package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertCreemTopUp(t *testing.T, userID int, tradeNo string, amount int64) {
	t.Helper()
	require.NoError(t, DB.Create(&TopUp{
		UserId:          userID,
		TradeNo:         tradeNo,
		Amount:          amount,
		Money:           10,
		PaymentMethod:   PaymentMethodCreem,
		PaymentProvider: PaymentProviderCreem,
		Status:          common.TopUpStatusPending,
	}).Error)
}

func TestCreemTopUpCreditsProductQuotaOnce(t *testing.T) {
	origType, origUnit := operation_setting.GetQuotaDisplayType(), common.QuotaPerUnit
	t.Cleanup(func() {
		operation_setting.SetQuotaDisplayTypeForTest(origType)
		common.QuotaPerUnit = origUnit
	})
	common.QuotaPerUnit = 500_000

	for _, tc := range []struct {
		display string
		quota   int
	}{
		{operation_setting.QuotaDisplayTypeUSD, 1_000},
		{operation_setting.QuotaDisplayTypeCNY, 1_000},
		{operation_setting.QuotaDisplayTypeCustom, 1_000},
		{operation_setting.QuotaDisplayTypeTokens, 3_000_000_000},
	} {
		t.Run(tc.display, func(t *testing.T) {
			truncateTables(t)
			operation_setting.SetQuotaDisplayTypeForTest(operation_setting.QuotaDisplayTypeUSD)
			user := insertUserForPaymentGuardTest(t, 71, 0)
			insertCreemTopUp(t, user.Id, "callback", int64(tc.quota))
			insertCreemTopUp(t, user.Id, "manual", int64(tc.quota))

			// 下单后切换展示单位，不能改变商品约定的到账额度。
			operation_setting.SetQuotaDisplayTypeForTest(tc.display)
			const ip = "127.0.0.1"
			require.NoError(t, RechargeCreem("callback", "", "", ip))
			assert.Equal(t, tc.quota, getUserQuotaForPaymentGuardTest(t, user.Id))
			require.NoError(t, ManualCompleteTopUp("manual", ip))
			assert.Equal(t, 2*tc.quota, getUserQuotaForPaymentGuardTest(t, user.Id))

			for _, tradeNo := range []string{"callback", "manual"} {
				assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, tradeNo))
				require.NoError(t, ManualCompleteTopUp(tradeNo, ip))
			}
			require.NoError(t, DB.First(user, user.Id).Error)
			assert.Equal(t, 2*tc.quota, user.Quota)
			var logs []Log
			require.NoError(t, LOG_DB.Where("type = ?", LogTypeTopup).Find(&logs).Error)
			require.Len(t, logs, 2)
			for _, log := range logs {
				assert.Equal(t, user.Id, log.UserId)
				assert.NotEmpty(t, log.Content)
			}

			FillUserTopUpBreakdown(user)
			require.NotNil(t, user.CashTopUpTotal)
			require.NotNil(t, user.GiftTopUpTotal)
			assert.Equal(t, 2*tc.quota, *user.CashTopUpTotal)
			assert.Zero(t, *user.GiftTopUpTotal)
		})
	}
}

func TestManualCompleteCreemTopUpWalletLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance int
		amount  int64
		wantErr error
	}{
		{"zero", 0, 0, ErrInvalidTopUpQuota},
		{"negative", 0, -1, ErrInvalidTopUpQuota},
		{"oversized", 0, common.MaxWalletQuota + 1, ErrInvalidTopUpQuota},
		{"over limit", common.MaxWalletQuota - 999, 1_000, ErrTopUpQuotaLimitExceeded},
		{"exact limit", common.MaxWalletQuota - 1_000, 1_000, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForPaymentGuardTest(t, 71, tc.balance)
			insertCreemTopUp(t, user.Id, "manual-limit", tc.amount)
			err := ManualCompleteTopUp("manual-limit", "127.0.0.1")
			order := GetTopUpByTradeNo("manual-limit")
			require.NotNil(t, order)
			if tc.wantErr == nil {
				require.NoError(t, err)
				assert.Equal(t, common.MaxWalletQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
				assert.Equal(t, common.TopUpStatusSuccess, order.Status)
				return
			}
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.balance, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.Equal(t, common.TopUpStatusPending, order.Status)
			assert.Zero(t, order.CompleteTime)
			var count int64
			require.NoError(t, LOG_DB.Model(&Log{}).Where("type = ?", LogTypeTopup).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestTopupAmountToQuotaDecimalByDisplayType(t *testing.T) {
	origType := operation_setting.GetQuotaDisplayType()
	origPrice := operation_setting.Price
	origQuotaPerUnit := common.QuotaPerUnit
	origCustomRate := operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate
	t.Cleanup(func() {
		operation_setting.SetQuotaDisplayTypeForTest(origType)
		operation_setting.Price = origPrice
		common.QuotaPerUnit = origQuotaPerUnit
		operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = origCustomRate
	})
	operation_setting.Price = 7.3
	common.QuotaPerUnit = 500000

	// USD 模式:金额单位是美元 → 2 × 500,000(汇率参数不影响)
	operation_setting.SetQuotaDisplayTypeForTest(operation_setting.QuotaDisplayTypeUSD)
	require.Equal(t, int64(1000000), topupAmountToQuotaDecimal(2, 7.3).IntPart())

	// CNY 模式:金额单位是元 → 2 ÷ 7.3 × 500,000 ≈ 136,986
	operation_setting.SetQuotaDisplayTypeForTest(operation_setting.QuotaDisplayTypeCNY)
	require.Equal(t, int64(136986), topupAmountToQuotaDecimal(2, 7.3).IntPart())

	// CNY 模式汇率快照优先于全局 Price:订单快照 7.5 → 2 ÷ 7.5 × 500,000 ≈ 133,333
	operation_setting.Price = 7.3
	require.Equal(t, int64(133333), topupAmountToQuotaDecimal(2, 7.5).IntPart())

	// CNY 模式汇率非法(0/NaN)时回退 1,保持旧行为
	operation_setting.Price = 0
	require.Equal(t, int64(1000000), topupAmountToQuotaDecimal(2, 0).IntPart())

	// CUSTOM 模式:金额单位是自定义货币 → 2 ÷ 7.3 × 500,000 ≈ 136,986
	operation_setting.SetQuotaDisplayTypeForTest(operation_setting.QuotaDisplayTypeCustom)
	operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = 7.3
	require.Equal(t, int64(136986), topupAmountToQuotaDecimal(2, 7.3).IntPart())

	// CUSTOM 模式订单快照优先于当前展示汇率 → 2 ÷ 7.8 × 500,000 ≈ 128,205
	require.Equal(t, int64(128205), topupAmountToQuotaDecimal(2, 7.8).IntPart())

	// CUSTOM 模式汇率非法时回退 1
	require.Equal(t, int64(1000000), topupAmountToQuotaDecimal(2, 0).IntPart())
}

func TestTopUpRateSnapshotFallback(t *testing.T) {
	origPrice := operation_setting.Price
	origType := operation_setting.GetQuotaDisplayType()
	origCustomRate := operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate
	t.Cleanup(func() {
		operation_setting.Price = origPrice
		operation_setting.SetQuotaDisplayTypeForTest(origType)
		operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = origCustomRate
	})
	operation_setting.Price = 7.3

	// 无快照(旧订单/USD 模式)→ 回退当前 Price
	require.Equal(t, 7.3, topUpRate(&TopUp{}))

	// 有快照 → 用快照
	require.Equal(t, 7.5, topUpRate(&TopUp{Rate: 7.5}))

	// CUSTOM 展示无快照 → 回退当前自定义货币汇率，而不是 Price
	operation_setting.SetQuotaDisplayTypeForTest(operation_setting.QuotaDisplayTypeCustom)
	operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = 7.8
	require.Equal(t, 7.8, topUpRate(&TopUp{}))
	require.Equal(t, 7.5, topUpRate(&TopUp{Rate: 7.5}))
}

func TestTopUpCreditedQuotaByProvider(t *testing.T) {
	origType := operation_setting.GetQuotaDisplayType()
	origPrice := operation_setting.Price
	origCustomRate := operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate
	origQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() {
		operation_setting.SetQuotaDisplayTypeForTest(origType)
		operation_setting.Price = origPrice
		operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = origCustomRate
		common.QuotaPerUnit = origQuotaPerUnit
	})
	operation_setting.Price = 7.3
	operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate = 7.3
	common.QuotaPerUnit = 500000

	cases := []struct {
		name        string
		displayType string
		topUp       TopUp
		want        int
	}{
		{"epay cny new order", operation_setting.QuotaDisplayTypeCNY, TopUp{PaymentProvider: PaymentProviderEpay, PaymentMethod: "payment", Amount: 10, Money: 10, Rate: 7.3}, 684932},
		{"epay cny migrated quota amount", operation_setting.QuotaDisplayTypeCNY, TopUp{PaymentProvider: PaymentProviderEpay, PaymentMethod: "payment", Amount: 684932, Money: 10}, 684932},
		{"epay migrated quota under usd display", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderEpay, PaymentMethod: "payment", Amount: 684932, Money: 10}, 684932},
		{"alipay cny", operation_setting.QuotaDisplayTypeCNY, TopUp{PaymentProvider: PaymentProviderAlipay, PaymentMethod: PaymentMethodAlipay, Amount: 1, Money: 1}, 68493},
		{"stripe uses money", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderStripe, Money: 2}, 1000000},
		{"creem amount is quota", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderCreem, Amount: 12345}, 12345},
		{"waffo amount is usd", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderWaffo, Amount: 2}, 1000000},
		{"waffo pancake amount is usd", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderWaffoPancake, Amount: 2}, 1000000},
		{"paymentasia cny", operation_setting.QuotaDisplayTypeCNY, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 10, Money: 10.8, Rate: 7.3}, 684932},
		{"paymentasia usd", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 2, Money: 15.6}, 1000000},
		{"epay custom new order", operation_setting.QuotaDisplayTypeCustom, TopUp{PaymentProvider: PaymentProviderEpay, PaymentMethod: "payment", Amount: 10, Money: 10, Rate: 7.3}, 684932},
		{"paymentasia custom legacy", operation_setting.QuotaDisplayTypeCustom, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 10, Money: 10.8, Rate: 7.3}, 684932},
		{"paymentasia custom fee-free", operation_setting.QuotaDisplayTypeCustom, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 100, Money: 100, Rate: 7.3}, 6849315},
		// 有手续费快照的订单按 NetQuota 报告实际到账额度。
		{"paymentasia net quota snapshot", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 100, Money: 100, Fee: 1.6, FeeRate: 0.016, NetAmount: 98.4, NetQuota: 49200000}, 49200000},
		// 大额 USD 订单会超过单请求 int32 饱和边界（2,147,483,647），但钱包容许到
		// MaxWalletQuota；报表口径必须返回完整额度而不是被截断的饱和值。
		{"paymentasia large usd", operation_setting.QuotaDisplayTypeUSD, TopUp{PaymentProvider: PaymentProviderPaymentAsia, PaymentMethod: "paymentasia_alipayhk", Amount: 100000, Money: 780000}, 50000000000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.SetQuotaDisplayTypeForTest(tc.displayType)
			require.Equal(t, tc.want, topUpCreditedQuota(&tc.topUp))
		})
	}
}
