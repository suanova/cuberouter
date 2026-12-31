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
  buildSimpleImageTokenExpression,
  buildSimplePeakExpression,
  buildSimpleTieredExpression,
  buildSimpleTokenExpression,
  parseSimpleImageTokenPricing,
  parseSimplePeakPricing,
  parseSimpleTieredPricing,
  parseSimpleTokenPricing,
} from '../model-pricing-simple'

function openFlatPricing(billingExpr: string) {
  return parseSimpleTokenPricing({
    name: 'flat',
    billingMode: 'tiered_expr',
    billingExpr,
  })
}

describe('simple token pricing', () => {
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

  const model = (billingExpr: string) => ({
    name: 'example',
    billingMode: 'tiered_expr' as const,
    billingExpr,
  })

  test('tiered pricing retains explicit cache zeros without adding missing terms to other tiers', () => {
    const expr =
      'v1:len <= 100 ? tier("short", p * 1 + c * 3 + cr * 0 + cc * 0) : len <= 500 ? tier("mid:range", p * 2 + c * 5 + cc1h * 0) : tier("long", p * 4 + c * 9)'
    const draft = parseSimpleTieredPricing(model(expr))
    assert(draft)
    expect(
      draft.value.map((t) => [
        t.cacheReadPrice,
        t.cacheWritePrice,
        t.cacheWrite1hPrice,
      ])
    ).toEqual([
      ['0', '0', ''],
      ['', '', '0'],
      ['', '', ''],
    ])
    expect(buildSimpleTieredExpression(draft)).toBe(expr)
    draft.value[0].outputPrice = '6'
    draft.value[2].cacheReadPrice = '0'
    const saved = buildSimpleTieredExpression(draft)
    expect(saved).toBe(
      expr.replace('c * 3', 'c * 6').replace('c * 9', 'c * 9 + cr * 0')
    )
    expect(parseSimpleTieredPricing(model(saved))?.value).toEqual(draft.value)
  })

  test.each([
    'len <= 1 ? tier("a", p * 2 + c * 3 + img * 0) : tier("b", p * 3 + c * 5)',
    'len <= 1 ? tier("a", p * 2 + c * 3) : tier("b", p * 3 + c * 5) * 2',
    'len <= 1 ? tier("a", p * 2 + c * 3) : ',
    'len <= 1 ? tier("a", p * 2 + c * 3) : len <= 1 ? tier("b", p * 3 + c * 5) : tier("c", p * 3 + c * 7)',
    'len <= 1 ? tier("a", p * 2 + c * 3) : extra : tier("b", p * 3 + c * 5)',
    'len <= 1 ? tier("a", p * 2 + c * 3) : tier("b", p * 3)',
  ])('does not partially parse unsupported length tiers: %s', (expr) => {
    expect(parseSimpleTieredPricing(model(expr))).toBeNull()
  })

  const peak =
    'v1:(hour("UTC") >= 9 && hour("UTC") < 12) ? tier("peak", p * 3 + c * 5 + cr * 0) : tier("off", p * 1 + c * 2 + cc * 0 + cc1h * 0)'
  test('a peak input edit retains each window’s free cache terms', () => {
    const draft = parseSimplePeakPricing(model(peak))
    assert(draft)
    draft.value.peakPrices.inputPrice = '4'
    expect(buildSimplePeakExpression(draft)).toBe(
      peak.replace('p * 3', 'p * 4')
    )
  })

  test.each(['img', 'img_o', 'ai', 'ao'])(
    'leaves free %s terms read-only in the text-only peak editor',
    (term) => {
      const expr = peak.replace('cr * 0', `cr * 0 + ${term} * 0`)
      expect(parseSimplePeakPricing(model(expr))).toBeNull()
    }
  )

  test('image price edits preserve free inputs, cache and completion while absent lanes stay absent', () => {
    const expr =
      'v1:tier("photo", p * 0 + c * 0 + cr * 0 + cc1h * 0 + img * 0 + img_o * 3)'
    const draft = parseSimpleImageTokenPricing(model(expr))
    assert(draft)
    expect(draft.value).toMatchObject({
      inputPrice: '0',
      outputPrice: '0',
      cacheReadPrice: '0',
      cacheWritePrice: '',
      cacheWrite1hPrice: '0',
      imageInputPrice: '0',
    })
    draft.value.imageOutputPrice = '0'
    const saved = buildSimpleImageTokenExpression(draft)
    expect(saved).toBe(expr.replace('img_o * 3', 'img_o * 0'))
    expect(parseSimpleImageTokenPricing(model(saved))?.value).toEqual(
      draft.value
    )
  })

  test.each(['ai', 'ao'])(
    'never discards a free %s term via the image editor',
    (term) => {
      const expr = `tier("photo", p * 1 + c * 2 + img_o * 3 + ${term} * 0)`
      expect(parseSimpleImageTokenPricing(model(expr))).toBeNull()
    }
  )
})
