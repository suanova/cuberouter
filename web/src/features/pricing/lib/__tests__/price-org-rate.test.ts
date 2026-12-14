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
import {
  formatFixedPrice,
  formatGroupPrice,
  formatPrice,
  formatRequestPrice,
  getPricingDisplayRate,
} from '../price'

function pricingModel(overrides: Partial<PricingModel>): PricingModel {
  return {
    id: 1,
    model_name: 'test-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['default'],
    group_ratio: { default: 1 },
    ...overrides,
  }
}

const usdAnchorModel = pricingModel({ price_anchor: 'USD' })
const cnyAnchorModel = pricingModel({ price_anchor: 'CNY' })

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

describe('getPricingDisplayRate', () => {
  it('returns the organization rate for USD-anchored models', () => {
    expect(getPricingDisplayRate(usdAnchorModel, 8)).toBe(8)
  })

  it('returns undefined without a positive organization rate', () => {
    expect(getPricingDisplayRate(usdAnchorModel)).toBeUndefined()
    expect(getPricingDisplayRate(usdAnchorModel, 0)).toBeUndefined()
    expect(getPricingDisplayRate(usdAnchorModel, -8)).toBeUndefined()
  })

  it('returns undefined for non-finite organization rates', () => {
    expect(getPricingDisplayRate(usdAnchorModel, Number.NaN)).toBeUndefined()
    expect(
      getPricingDisplayRate(usdAnchorModel, Number.POSITIVE_INFINITY)
    ).toBeUndefined()
  })

  it('returns undefined for CNY-anchored or unanchored models', () => {
    expect(getPricingDisplayRate(cnyAnchorModel, 8)).toBeUndefined()
    expect(getPricingDisplayRate(pricingModel({}), 8)).toBeUndefined()
  })
})

describe('token prices with an organization rate override', () => {
  it('formats the USD-anchored price at the override rate', () => {
    expect(
      formatPrice(usdAnchorModel, 'input', 'M', false, 1, 7.3, undefined, 1, 8)
    ).toBe('¥16')
  })

  it('keeps the site rate without an override', () => {
    expect(formatPrice(usdAnchorModel, 'input', 'M', false, 1, 7.3)).toBe(
      '¥14.6'
    )
  })

  it('keeps the site rate for a CNY-anchored model', () => {
    const displayRate = getPricingDisplayRate(cnyAnchorModel, 8)
    expect(
      formatPrice(
        cnyAnchorModel,
        'input',
        'M',
        false,
        1,
        7.3,
        undefined,
        1,
        displayRate
      )
    ).toBe('¥14.6')
  })

  it('ignores the override for the recharge price', () => {
    expect(
      formatPrice(usdAnchorModel, 'input', 'M', true, 4, 7.3, undefined, 1, 8)
    ).toBe('¥8')
  })
})

describe('group token prices with an organization rate override', () => {
  const groupRatio = { default: 1, cheap: 0.5 }

  it('formats the group price at the override rate', () => {
    expect(
      formatGroupPrice(
        usdAnchorModel,
        'default',
        'input',
        'M',
        false,
        1,
        7.3,
        groupRatio,
        1,
        8
      )
    ).toBe('¥16')
  })

  it('keeps the site rate without an override', () => {
    expect(
      formatGroupPrice(
        usdAnchorModel,
        'default',
        'input',
        'M',
        false,
        1,
        7.3,
        groupRatio
      )
    ).toBe('¥14.6')
  })

  it('ignores the override for the recharge price', () => {
    expect(
      formatGroupPrice(
        usdAnchorModel,
        'default',
        'input',
        'M',
        true,
        4,
        7.3,
        groupRatio,
        1,
        8
      )
    ).toBe('¥8')
  })
})

describe('per-request prices with an organization rate override', () => {
  const requestModel = pricingModel({
    quota_type: 1,
    model_price: 4,
    price_anchor: 'USD',
  })

  it('formats fixed and request prices at the override rate', () => {
    expect(
      formatFixedPrice(
        requestModel,
        'default',
        false,
        1,
        7.3,
        { default: 1 },
        1,
        8
      )
    ).toBe('¥32')
    expect(
      formatRequestPrice(requestModel, false, 1, 7.3, undefined, 1, 8)
    ).toBe('¥32')
  })

  it('keeps the site rate without an override', () => {
    expect(
      formatFixedPrice(requestModel, 'default', false, 1, 7.3, { default: 1 })
    ).toBe('¥29.2')
    expect(formatRequestPrice(requestModel, false, 1, 7.3)).toBe('¥29.2')
  })

  it('ignores the override for the recharge price', () => {
    expect(
      formatFixedPrice(
        requestModel,
        'default',
        true,
        4,
        7.3,
        { default: 1 },
        1,
        8
      )
    ).toBe('¥16')
    expect(
      formatRequestPrice(requestModel, true, 4, 7.3, undefined, 1, 8)
    ).toBe('¥16')
  })
})
