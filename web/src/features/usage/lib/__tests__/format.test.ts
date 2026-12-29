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

import { formatLogQuota } from '@/lib/format'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import { formatDiscountRate, formatUsageCost } from '../format'

function setDisplay(type: CurrencyDisplayType, rate = 1): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: rate,
        customCurrencyExchangeRate: rate,
      },
    },
  }))
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

describe('formatUsageCost', () => {
  it('formats CNY costs with exactly two fraction digits', () => {
    setDisplay('CNY', 7.3)

    expect(formatUsageCost(500000)).toBe('¥7.30')
    expect(formatUsageCost(500)).toBe('¥0.01')
    expect(formatUsageCost(0)).toBe('¥0.00')
  })

  it('renders less than half a cent as zero', () => {
    setDisplay('CNY', 7.3)

    expect(formatUsageCost(342)).toBe('¥0.00')
  })

  it('keeps exactly two fraction digits in USD mode', () => {
    setDisplay('USD')

    expect(formatUsageCost(500000)).toBe('$1.00')
    expect(formatUsageCost(505000)).toBe('$1.01')
  })

  it('uses the custom symbol with exactly two fraction digits', () => {
    setDisplay('CUSTOM', 2.5)

    expect(formatUsageCost(500000)).toBe('¤ 2.50')
  })

  it('falls back to the log quota format when displaying tokens', () => {
    setDisplay('TOKENS')

    expect(formatUsageCost(500000)).toBe(formatLogQuota(500000))
    expect(formatUsageCost(500000)).not.toBe('500k')
  })
})

describe('formatDiscountRate', () => {
  it('renders a rate as a percentage with up to two decimals and no trailing zeros', () => {
    expect(formatDiscountRate(0.8575)).toBe('85.75%')
    expect(formatDiscountRate(0.85)).toBe('85%')
    expect(formatDiscountRate(0.9)).toBe('90%')
  })

  it('renders a missing or full rate as a dash', () => {
    expect(formatDiscountRate(0)).toBe('—')
    expect(formatDiscountRate(1)).toBe('—')
  })

  it('renders out-of-range rates as a dash', () => {
    expect(formatDiscountRate(-0.1)).toBe('—')
    expect(formatDiscountRate(1.2)).toBe('—')
  })
})
