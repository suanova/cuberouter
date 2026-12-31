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
import { assert, beforeEach, describe, expect, test } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  buildSimpleTokenExpression,
  parseSimpleTokenPricing,
} from '../model-pricing-simple'

function openFlatPricing(billingExpr: string) {
  return parseSimpleTokenPricing({
    name: 'flat',
    billingMode: 'tiered_expr',
    billingExpr,
  })
}

describe('flat token pricing', () => {
  beforeEach(() => {
    useSystemConfigStore.setState((state) => ({
      config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
    }))
  })

  test('disabling completion keeps it off after saving without losing the version or cache price', () => {
    const pricing = openFlatPricing(
      'v1:tier("custom", p * 2 + c * 5 + cr * 0.5)'
    )
    assert(pricing)
    pricing.laneEnabled.completion = false
    pricing.lanePrices.completion = ''

    const saved = buildSimpleTokenExpression(pricing)
    expect(saved).toBe('v1:tier("custom", p * 2 + cr * 0.5)')
    const reopened = openFlatPricing(saved)
    assert(reopened)
    expect(reopened.laneEnabled.completion).toBe(false)
    expect(reopened.lanePrices.completion).toBe('')
    expect(reopened.lanePrices.cache).toBe('0.5')
  })

  test.each(['0', '5'])(
    'enabling completion at %s keeps it on after saving an input-only tier',
    (price) => {
      const inputOnly = 'tier("base",p*2)'
      const pricing = openFlatPricing(inputOnly)
      assert(pricing)
      expect(pricing.laneEnabled.completion).toBe(false)
      expect(buildSimpleTokenExpression(pricing)).toBe(inputOnly)

      pricing.laneEnabled.completion = true
      pricing.lanePrices.completion = price
      const saved = buildSimpleTokenExpression(pricing)
      expect(saved).toBe(`tier("base", p * 2 + c * ${price})`)
      const reopened = openFlatPricing(saved)
      assert(reopened)
      expect(reopened.laneEnabled.completion).toBe(true)
      expect(reopened.lanePrices.completion).toBe(price)
    }
  )

  test('disabling an explicitly free completion removes the term even when the label mentions it', () => {
    const pricing = openFlatPricing('v1:tier("c * 0", p * 0 + c * 0)')
    assert(pricing)
    pricing.laneEnabled.completion = false
    const saved = buildSimpleTokenExpression(pricing)
    expect(saved).toBe('v1:tier("c * 0", p * 0)')
    expect(openFlatPricing(saved)?.laneEnabled.completion).toBe(false)
  })

  test.each([
    'tier("base", p * 2 + img_o * 0)',
    'tier("base", p * 2 + ao * 0)',
    'tier("base", p * 2+3)',
    'tier("base", p * 2) * 3',
    'len <= 100 ? tier("short", p * 1) : tier("long", p * 2)',
    'v2:tier("base", p * 2)',
  ])('leaves unsupported input-only expressions read-only: %s', (expr) => {
    expect(openFlatPricing(expr)).toBeNull()
  })
})
