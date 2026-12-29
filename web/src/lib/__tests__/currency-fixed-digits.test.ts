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
import { beforeEach, describe, expect, it } from 'vitest'

import {
  formatCnyAmount,
  formatCurrencyFromUSD,
  formatLocalCurrencyAmount,
} from '@/lib/currency'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

function setDisplay(type: CurrencyDisplayType, rate = 1, symbol = '¤'): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: rate,
        customCurrencyExchangeRate: rate,
        customCurrencySymbol: symbol,
      },
    },
  }))
}

const FIXED_TWO = {
  digitsLarge: 2,
  digitsSmall: 2,
  minimumFractionDigits: 2,
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

describe('currency formatters with minimumFractionDigits', () => {
  it('keeps trailing zeros and two decimals for USD amounts', () => {
    setDisplay('USD')

    expect(formatCurrencyFromUSD(1, FIXED_TWO)).toBe('$1.00')
    expect(formatCurrencyFromUSD(0, FIXED_TWO)).toBe('$0.00')
    expect(formatCurrencyFromUSD(1.5, FIXED_TWO)).toBe('$1.50')
  })

  it('applies the exchange rate and two decimals in CNY mode', () => {
    setDisplay('CNY', 7.3)

    expect(formatCurrencyFromUSD(1, FIXED_TWO)).toBe('¥7.30')
    expect(formatCurrencyFromUSD(2, FIXED_TWO)).toBe('¥14.60')
  })

  it('formats custom currencies with two decimals', () => {
    setDisplay('CUSTOM', 2.5, '₩')

    expect(formatCurrencyFromUSD(2, FIXED_TWO)).toBe('₩ 5.00')
  })

  it('ignores minimumFractionDigits for token displays', () => {
    setDisplay('TOKENS', 7.3)
    const base = { digitsLarge: 2, digitsSmall: 2, abbreviate: false }

    expect(
      formatCurrencyFromUSD(1, { ...base, minimumFractionDigits: 2 })
    ).toBe(formatCurrencyFromUSD(1, base))
  })

  it('clamps minimumFractionDigits to the maximum fraction digits', () => {
    setDisplay('USD')

    expect(
      formatCurrencyFromUSD(0.14, {
        digitsLarge: 2,
        digitsSmall: 1,
        minimumFractionDigits: 3,
      })
    ).toBe('$0.1')
  })

  it('formats CNY amounts with fixed two decimals regardless of display type', () => {
    setDisplay('USD')

    expect(formatCnyAmount(14.6, FIXED_TWO)).toBe('¥14.60')
    expect(formatCnyAmount(16, FIXED_TWO)).toBe('¥16.00')
    expect(formatCnyAmount(0.5, FIXED_TWO)).toBe('¥0.50')
  })

  it('formats local currency payment amounts with fixed two decimals', () => {
    setDisplay('CNY', 7.3)

    expect(formatLocalCurrencyAmount(1, FIXED_TWO)).toBe('¥1.00')
    expect(formatLocalCurrencyAmount(10.8, FIXED_TWO)).toBe('¥10.80')
  })
})
