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
import { beforeEach, describe, expect, test } from 'vitest'

import {
  evaluateTaskVisualConfig,
  tryParseTaskMatrixConfig,
  tryParseTaskVisualConfig,
} from '@/features/pricing/lib/task-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import {
  buildSimpleVideoUsageExpression,
  createDefaultSimpleVideoUsagePricing,
  parseSimpleVideoUsagePricing,
} from '../model-pricing-simple'
import { getPriceSummary } from '../model-pricing-snapshots'

function setDisplay(type: CurrencyDisplayType, rate: number): void {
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

const klingSchema: BillingUsageSchema = {
  seconds: { type: 'number', unit: 'second' },
  mode: { enum: ['std', 'pro'] },
  sound: { enum: ['on', 'off'] },
}

describe('simple video usage pricing', () => {
  test.each(['u("seconds")', 'u( "seconds" )'])(
    'summarizes %s as usage pricing',
    (unit) => {
      const row = {
        name: 'video',
        hasConflict: false,
        billingMode: 'tiered_expr' as const,
        billingExpr: `tier("price", ${unit} * 0.5)`,
      }
      expect(getPriceSummary(row, (key) => key, true)).toBe(
        'Usage-based pricing'
      )
      expect(
        parseSimpleVideoUsagePricing(row, { seconds: klingSchema.seconds })
      ).not.toBeNull()
    }
  )
  test('preserves nested fallbacks when an exact combination is repeatedly edited', () => {
    setDisplay('CNY', 7.3)
    const parsed = parseSimpleVideoUsagePricing(
      {
        name: 'kling-test',
        billingMode: 'tiered_expr',
        billingExpr:
          'u("mode") == "pro" ? (u("sound") == "on" ? tier("pro_on", u("seconds") * 0.2) : tier("pro_off", u("seconds") * 0.1)) : tier("std", u("seconds") * 0.05)',
      },
      klingSchema
    )

    expect(parsed?.enumFields).toEqual(['mode', 'sound'])
    expect(parsed?.usageFields).toEqual(['seconds'])
    expect(parsed?.tiers).toEqual([
      {
        id: 'std·on',
        conditions: { mode: 'std', sound: 'on' },
        prices: { seconds: '0.365' },
      },
      {
        id: 'std·off',
        conditions: { mode: 'std', sound: 'off' },
        prices: { seconds: '0.365' },
      },
      {
        id: 'pro·on',
        conditions: { mode: 'pro', sound: 'on' },
        prices: { seconds: '1.46' },
      },
      {
        id: 'pro·off',
        conditions: { mode: 'pro', sound: 'off' },
        prices: { seconds: '0.73' },
      },
    ])

    if (!parsed) throw new Error('expected parsed pricing')
    const original = buildSimpleVideoUsageExpression(parsed, klingSchema)
    expect(original).toBe(
      'u("mode") == "pro" ? (u("sound") == "on" ? tier("pro_on", u("seconds") * 0.2) : tier("pro_off", u("seconds") * 0.1)) : tier("std", u("seconds") * 0.05)'
    )
    let current = parsed
    for (const display of ['2.19', '2.92']) {
      const row = current.tiers.find((tier) => tier.id === 'pro·off')
      if (!row) throw new Error('missing combination')
      row.prices.seconds = display
      const expr = buildSimpleVideoUsageExpression(current, klingSchema)
      const config = tryParseTaskVisualConfig(expr, klingSchema)
      if (!config) throw new Error('expected readable usage tiers')
      expect(config.tiers).toHaveLength(4)
      const total = (facts: Record<string, string>) =>
        evaluateTaskVisualConfig(config, { seconds: 1, ...facts })?.total
      expect(total({ mode: 'pro', sound: 'off' })).toBeCloseTo(
        Number(display) / 7.3
      )
      expect(total({ mode: 'pro', sound: 'on' })).toBe(0.2)
      expect(total({ mode: 'pro' })).toBe(0.1)
      expect(total({ sound: 'off' })).toBe(0.05)
      expect(total({})).toBe(0.05)
      const reread = parseSimpleVideoUsagePricing(
        { name: 'kling', billingMode: 'tiered_expr', billingExpr: expr },
        klingSchema
      )
      if (!reread) throw new Error('expected readable pricing')
      expect(buildSimpleVideoUsageExpression(reread, klingSchema)).toBe(expr)
      current = reread
    }
  })

  test('an explicit zero remains present while an omitted usage field stays absent', () => {
    const schema = {
      mode: { enum: ['std', 'pro'] },
      seconds: { type: 'number', unit: 'second' },
      input_images: { type: 'number', unit: 'count' },
    } satisfies BillingUsageSchema
    const billingExpr =
      'u("mode") == "pro" ? tier("pro", u("seconds") * 0 + u("input_images") * 0.03) : tier("std", u("seconds") * 0)'
    const pricing = parseSimpleVideoUsagePricing(
      { name: 'video', billingMode: 'tiered_expr', billingExpr },
      schema
    )
    if (!pricing) throw new Error('expected video pricing')
    expect(pricing.tiers.map((tier) => tier.prices)).toEqual([
      { seconds: '0', input_images: '' },
      { seconds: '0', input_images: '0.03' },
    ])
    pricing.tiers[1].prices.input_images = '0.04'
    expect(buildSimpleVideoUsageExpression(pricing, schema)).toBe(
      billingExpr.replace('0.03', '0.04')
    )
    pricing.tiers[1].prices.input_images = '-1'
    expect(buildSimpleVideoUsageExpression(pricing, schema)).toBe('')
    pricing.tiers[1].prices.input_images = '.'
    expect(buildSimpleVideoUsageExpression(pricing, schema)).toBe('')
  })

  test('round-trips a flat resolution task expression with seconds and image count prices', () => {
    const schema: BillingUsageSchema = {
      resolution: { enum: ['768P', '2K'] },
      seconds: { type: 'number', unit: 'second' },
      input_images: { type: 'number', unit: 'count' },
    }
    const parsed = parseSimpleVideoUsagePricing(
      {
        name: 'MiniMax-H3',
        billingMode: 'tiered_expr',
        billingExpr:
          'u("resolution") == "2K" ? tier("2K", u("seconds") * 0.11 + u("input_images") * 0.03) : tier("768P", u("seconds") * 0.07 + u("input_images") * 0.03)',
      },
      schema
    )

    expect(parsed?.enumFields).toEqual(['resolution'])
    expect(parsed?.usageFields).toEqual(['seconds', 'input_images'])
    expect(parsed?.tiers.map((tier) => tier.conditions.resolution)).toEqual([
      '768P',
      '2K',
    ])
    expect(parsed?.tiers[0].prices).toEqual({
      seconds: '0.07',
      input_images: '0.03',
    })
    expect(parsed?.tiers[1].prices).toEqual({
      seconds: '0.11',
      input_images: '0.03',
    })

    if (!parsed) throw new Error('expected parsed pricing')
    const expression = buildSimpleVideoUsageExpression(parsed, schema)
    expect(expression).toContain(
      'u("seconds") * 0.07 + u("input_images") * 0.03'
    )
    expect(expression).toContain(
      'u("seconds") * 0.11 + u("input_images") * 0.03'
    )
    const config = tryParseTaskVisualConfig(expression, schema)
    if (!config) throw new Error('expected resolution pricing')
    expect(
      evaluateTaskVisualConfig(config, { seconds: 1, input_images: 0 })?.total
    ).toBe(0.07)
    parsed.tiers[1].prices.seconds = '0.12'
    const edited = tryParseTaskVisualConfig(
      buildSimpleVideoUsageExpression(parsed, schema),
      schema
    )
    if (!edited) throw new Error('expected edited resolution pricing')
    expect(
      evaluateTaskVisualConfig(edited, { seconds: 1, input_images: 0 })?.total
    ).toBe(0.07)
    expect(
      evaluateTaskVisualConfig(edited, {
        resolution: '2K',
        seconds: 1,
        input_images: 0,
      })?.total
    ).toBe(0.12)
    expect(
      tryParseTaskMatrixConfig(expression, schema)?.rows.map(
        (row) => row.unitPrices
      )
    ).toEqual([
      { input_images: 0.03, seconds: 0.07 },
      { input_images: 0.03, seconds: 0.11 },
    ])
  })

  test('a new usage table requires a price in every row and keeps explicitly free rows', () => {
    const schema: BillingUsageSchema = {
      seconds: { type: 'number', unit: 'second' },
      mode: { enum: ['std', 'pro'] },
    }
    const input = createDefaultSimpleVideoUsagePricing(schema)
    if (!input) throw new Error('expected usage pricing')
    input.tiers[0].prices.seconds = '0'
    expect(buildSimpleVideoUsageExpression(input, schema)).toBe('')
    input.tiers[1].prices.seconds = '0.02'
    const billingExpr = buildSimpleVideoUsageExpression(input, schema)
    const saved = parseSimpleVideoUsagePricing(
      { name: 'new-video', billingMode: 'tiered_expr', billingExpr },
      schema
    )
    expect(saved?.tiers).toEqual(input.tiers)
  })

  test('default happywan form prefers input/output seconds and omits total seconds', () => {
    const schema: BillingUsageSchema = {
      resolution: { enum: ['480p', '720p', '1080p'] },
      seconds: { type: 'number', unit: 'second' },
      input_seconds: { type: 'number', unit: 'second' },
      output_seconds: { type: 'number', unit: 'second' },
    }

    const value = createDefaultSimpleVideoUsagePricing(schema)
    expect(value?.enumFields).toEqual(['resolution'])
    expect(value?.usageFields).toEqual(['input_seconds', 'output_seconds'])
    expect(value?.tiers.map((tier) => tier.conditions.resolution)).toEqual([
      '480p',
      '720p',
      '1080p',
    ])
    expect(value?.tiers[0].prices).toEqual({
      input_seconds: '',
      output_seconds: '',
    })
  })

  test('flattens the real cn kling-v3 nested expression into 18 priceable combinations', () => {
    const schema: BillingUsageSchema = {
      seconds: { type: 'number', unit: 'second' },
      mode: { enum: ['std', 'pro', '4k'] },
      sound: { enum: ['on', 'off'] },
      variant: { enum: ['t2v', 'i2v', 'motion_control'] },
    }
    const parsed = parseSimpleVideoUsagePricing(
      {
        name: 'kling-v3',
        billingMode: 'tiered_expr',
        billingExpr:
          'u("variant") == "motion_control" ? (u("mode") == "4k" ? tier("mc_4k", u("seconds") * 0.410958904109589) : u("mode") == "pro" ? tier("mc_pro", u("seconds") * 0.1643835616438356) : tier("mc_std", u("seconds") * 0.1232876712328767)) : (u("mode") == "4k" ? tier("4k", u("seconds") * 0.410958904109589) : u("mode") == "pro" ? (u("sound") == "on" ? tier("pro_sound", u("seconds") * 0.1643835616438356) : tier("pro", u("seconds") * 0.1095890410958904)) : (u("sound") == "on" ? tier("std_sound", u("seconds") * 0.1232876712328767) : tier("std", u("seconds") * 0.0821917808219178)))',
      },
      schema
    )

    expect(parsed).not.toBeNull()
    expect(parsed?.enumFields).toEqual(['mode', 'sound', 'variant'])
    expect(parsed?.usageFields).toEqual(['seconds'])
    expect(parsed?.tiers).toHaveLength(18)

    const findPrice = (conditions: Record<string, string>) => {
      const tier = parsed?.tiers.find((item) =>
        Object.entries(conditions).every(
          ([field, value]) => item.conditions[field] === value
        )
      )
      return Number(tier?.prices.seconds)
    }
    expect(
      findPrice({ mode: 'pro', sound: 'off', variant: 'motion_control' })
    ).toBeCloseTo(0.1643835616438356)
    expect(findPrice({ mode: 'pro', sound: 'on', variant: 't2v' })).toBeCloseTo(
      0.1643835616438356
    )
    expect(
      findPrice({ mode: 'pro', sound: 'off', variant: 't2v' })
    ).toBeCloseTo(0.1095890410958904)
    expect(
      findPrice({ mode: 'std', sound: 'off', variant: 't2v' })
    ).toBeCloseTo(0.0821917808219178)

    if (!parsed) throw new Error('expected parsed pricing')
    const expression = buildSimpleVideoUsageExpression(parsed, schema)
    expect(expression).toContain(
      'tier("mc_std", u("seconds") * 0.1232876712328767)'
    )
    const reopened = parseSimpleVideoUsagePricing(
      { name: 'kling-v3', billingMode: 'tiered_expr', billingExpr: expression },
      schema
    )
    expect(reopened?.tiers).toEqual(parsed.tiers)
  })

  test('rejects task token expressions that the simple video form cannot represent', () => {
    const schema: BillingUsageSchema = {
      tokens: { type: 'number', unit: 'token' },
      seconds: { type: 'number', unit: 'second' },
    }

    const parsed = parseSimpleVideoUsagePricing(
      {
        name: 'seedance-token',
        billingMode: 'tiered_expr',
        billingExpr: 'tier("base", u("tokens") * 9.8 / 1000000)',
      },
      schema
    )
    expect(parsed).toBeNull()
  })
})
