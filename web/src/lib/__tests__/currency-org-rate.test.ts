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
  formatBillingCurrencyFromUSD,
  formatCnyAmount,
  formatCurrencyFromUSD,
} from '@/lib/currency'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

// 与 pricing-currency.test.ts 同款注水：以 store 的真实 CurrencyConfig 类型为准。
function setDisplay(
  type: CurrencyDisplayType,
  rate: number,
  symbol = '¤'
): void {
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

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

describe('formatCurrencyFromUSD displayExchangeRate override', () => {
  it('converts at the override when the display currency is CNY', () => {
    setDisplay('CNY', 7.3)
    expect(formatCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe('¥16')
  })

  it('keeps the site rate when no override is given', () => {
    setDisplay('CNY', 7.3)
    expect(formatCurrencyFromUSD(2)).toBe('¥14.6')
  })

  it('ignores the override for the USD display type', () => {
    setDisplay('USD', 1)
    expect(formatCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe('$2')
  })

  it('ignores the override for the custom display type', () => {
    setDisplay('CUSTOM', 2.5, '₩')
    expect(formatCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe('₩ 5')
  })

  it('ignores the override for the token display type', () => {
    setDisplay('TOKENS', 7.3)
    expect(formatCurrencyFromUSD(1, { displayExchangeRate: 8 })).toBe('500k')
  })

  it('falls back to the site rate for zero or negative overrides', () => {
    setDisplay('CNY', 7.3)
    expect(formatCurrencyFromUSD(2, { displayExchangeRate: 0 })).toBe('¥14.6')
    expect(formatCurrencyFromUSD(2, { displayExchangeRate: -8 })).toBe('¥14.6')
  })
})

describe('formatBillingCurrencyFromUSD displayExchangeRate override', () => {
  it('converts at the override when the display currency is CNY', () => {
    setDisplay('CNY', 7.3)
    expect(formatBillingCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe(
      '¥16'
    )
  })

  it('keeps the site rate when no override is given', () => {
    setDisplay('CNY', 7.3)
    expect(formatBillingCurrencyFromUSD(2)).toBe('¥14.6')
  })

  it('ignores the override for the USD display type', () => {
    setDisplay('USD', 1)
    expect(formatBillingCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe(
      '$2'
    )
  })

  it('leaves the custom display type on its own rate', () => {
    setDisplay('CUSTOM', 2.5, '₩')
    expect(formatBillingCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe(
      '₩ 5'
    )
  })

  it('falls back to USD for the token display type and ignores the override', () => {
    setDisplay('TOKENS', 7.3)
    expect(formatBillingCurrencyFromUSD(2, { displayExchangeRate: 8 })).toBe(
      '$2'
    )
  })
})

describe('formatCnyAmount', () => {
  it('keeps CNY regardless of the display setting', () => {
    for (const [type, rate] of [
      ['USD', 1],
      ['CNY', 7.3],
      ['CUSTOM', 2.5],
      ['TOKENS', 7.3],
    ] as const) {
      setDisplay(type, rate, '₩')
      expect(formatCnyAmount(14.6)).toBe('¥14.6')
      expect(formatCnyAmount(16)).toBe('¥16')
      expect(formatCnyAmount(null)).toBe('-')
    }
  })
})
