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
package i18n

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOrganizationMessages verifies that every organization.* message renders
// with complete per-locale text through the same path the app uses
// (i18n.Translate, which backs common.ApiErrorI18n).
//
// The organization API deliberately returns machine-readable error_code values
// plus a stable English message for most failures — the frontend maps the code
// to its own copy. Localized strings are added here only where the backend
// itself has to phrase a message, so this table is small on purpose; a missing
// key would surface to the caller as the raw key name.
func TestOrganizationMessages(t *testing.T) {
	require.NoError(t, Init())

	cases := []struct {
		name string
		lang string
		key  string
		want string
	}{
		{name: "en quota data time span", lang: LangEn, key: MsgOrganizationQuotaDataTimeSpanTooLong, want: "Time span cannot exceed 1 month"},
		{name: "zh-CN quota data time span", lang: LangZhCN, key: MsgOrganizationQuotaDataTimeSpanTooLong, want: "时间跨度不能超过 1 个月"},
		{name: "zh-TW quota data time span", lang: LangZhTW, key: MsgOrganizationQuotaDataTimeSpanTooLong, want: "時間跨度不能超過 1 個月"},
		{name: "unknown locale falls back to en", lang: "fr", key: MsgOrganizationQuotaDataTimeSpanTooLong, want: "Time span cannot exceed 1 month"},
		{name: "en exchange rate required", lang: LangEn, key: MsgOrganizationExchangeRateRequired, want: "Exchange rate is required; send null to follow the site rate"},
		{name: "zh-CN exchange rate required", lang: LangZhCN, key: MsgOrganizationExchangeRateRequired, want: "必须填写结算汇率；跟随站点汇率请传 null"},
		{name: "zh-TW exchange rate required", lang: LangZhTW, key: MsgOrganizationExchangeRateRequired, want: "必須填寫結算匯率；跟隨站點匯率請傳 null"},
		{name: "en exchange rate range", lang: LangEn, key: MsgOrganizationExchangeRateRange, want: "Exchange rate must be greater than 0 and at most 1000"},
		{name: "zh-CN exchange rate range", lang: LangZhCN, key: MsgOrganizationExchangeRateRange, want: "结算汇率必须大于 0 且不超过 1000"},
		{name: "zh-TW exchange rate range", lang: LangZhTW, key: MsgOrganizationExchangeRateRange, want: "結算匯率必須大於 0 且不超過 1000"},
		{name: "en exchange rate past", lang: LangEn, key: MsgOrganizationExchangeRatePast, want: "Effective time cannot be in the past"},
		{name: "zh-CN exchange rate past", lang: LangZhCN, key: MsgOrganizationExchangeRatePast, want: "生效时间不能早于当前时间"},
		{name: "zh-TW exchange rate past", lang: LangZhTW, key: MsgOrganizationExchangeRatePast, want: "生效時間不能早於目前時間"},
		{name: "en exchange rate time invalid", lang: LangEn, key: MsgOrganizationExchangeRateTime, want: "Effective time is invalid"},
		{name: "zh-CN exchange rate time invalid", lang: LangZhCN, key: MsgOrganizationExchangeRateTime, want: "生效时间无效"},
		{name: "zh-TW exchange rate time invalid", lang: LangZhTW, key: MsgOrganizationExchangeRateTime, want: "生效時間無效"},
		{name: "en exchange rate already effective", lang: LangEn, key: MsgOrganizationExchangeRateEffective, want: "This effective time has already taken effect and cannot be changed"},
		{name: "zh-CN exchange rate already effective", lang: LangZhCN, key: MsgOrganizationExchangeRateEffective, want: "该生效时间已生效，不能修改；请设置新的生效时间"},
		{name: "zh-TW exchange rate already effective", lang: LangZhTW, key: MsgOrganizationExchangeRateEffective, want: "該生效時間已生效，不能修改；請設定新的生效時間"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Translate(tc.lang, tc.key))
		})
	}
}
