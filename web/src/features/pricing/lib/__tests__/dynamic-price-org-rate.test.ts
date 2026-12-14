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
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { PricingModel } from '../../types'
import { getDynamicPricingSummary } from '../dynamic-price'

function pricingModel(overrides: Partial<PricingModel>): PricingModel {
  return {
    id: 1,
    model_name: 'test-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['default'],
    billing_mode: 'tiered_expr',
    ...overrides,
  }
}

function formattedEntry(
  summary: ReturnType<typeof getDynamicPricingSummary>,
  field: string
): string | undefined {
  return summary?.entries.find((entry) => entry.field === field)?.formatted
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
      },
    },
  }))
})

const chatModel = pricingModel({
  billing_expr: 'tier("base", p * 2 + c * 4)',
})

describe('dynamic chat prices with an organization rate', () => {
  it('formats input and output at the organization rate', () => {
    const summary = getDynamicPricingSummary(chatModel, {
      tokenUnit: 'M',
      priceRate: 1,
      usdExchangeRate: 7.3,
      displayExchangeRate: 8,
    })

    expect(formattedEntry(summary, 'inputPrice')).toBe('¥16')
    expect(formattedEntry(summary, 'outputPrice')).toBe('¥32')
  })

  it('keeps the site rate without an override', () => {
    const summary = getDynamicPricingSummary(chatModel, {
      tokenUnit: 'M',
      priceRate: 1,
      usdExchangeRate: 7.3,
    })

    expect(formattedEntry(summary, 'inputPrice')).toBe('¥14.6')
    expect(formattedEntry(summary, 'outputPrice')).toBe('¥29.2')
  })

  it('ignores the override for the recharge price', () => {
    const summary = getDynamicPricingSummary(chatModel, {
      tokenUnit: 'M',
      priceRate: 4,
      usdExchangeRate: 7.3,
      showRechargePrice: true,
      displayExchangeRate: 8,
    })

    // $2 × 4 / 7.3 displayed at the site 7.3 → ¥8, not ¥8.7671
    expect(formattedEntry(summary, 'inputPrice')).toBe('¥8')
    expect(formattedEntry(summary, 'outputPrice')).toBe('¥16')
  })
})

describe('dynamic task usage prices with an organization rate', () => {
  const taskModel = pricingModel({
    billing_expr: 'tier("base", u("seconds") * 0.4)',
    billing_usage_schema: {
      seconds: { type: 'number', unit: 'second' },
    },
  })

  it('formats the per-second price at the organization rate', () => {
    const summary = getDynamicPricingSummary(taskModel, {
      tokenUnit: 'M',
      priceRate: 1,
      usdExchangeRate: 7.3,
      displayExchangeRate: 8,
    })

    // $0.4/s × 8.0 = ¥3.2 (site rate would read ¥2.92)
    expect(formattedEntry(summary, 'seconds')).toBe('¥3.2')
  })
})
