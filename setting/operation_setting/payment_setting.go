package operation_setting

import (
	"math"

	"github.com/QuantumNous/new-api/setting/config"
)

const defaultUSDExchangeRate = 7.3

// GetUSDExchangeRate 返回展示/计费使用的 USD→CNY 汇率。
// 已存配置可能被写成 NaN/Inf 或非正数；这些非法值回落默认 7.3，
// 避免价目表 JSON 序列化失败或换算结果污染。
func GetUSDExchangeRate() float64 {
	if USDExchangeRate > 0 && !math.IsNaN(USDExchangeRate) && !math.IsInf(USDExchangeRate, 0) {
		return USDExchangeRate
	}
	return defaultUSDExchangeRate
}

type PaymentSetting struct {
	AmountOptions  []int           `json:"amount_options"`
	AmountDiscount map[int]float64 `json:"amount_discount"` // 充值金额对应的折扣，例如 100 元 0.9 表示 100 元充值享受 9 折优惠
}

// 默认配置
var paymentSetting = PaymentSetting{
	AmountOptions:  []int{10, 20, 50, 100, 200, 500},
	AmountDiscount: map[int]float64{},
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("payment_setting", &paymentSetting)
}

func GetPaymentSetting() *PaymentSetting {
	return &paymentSetting
}
