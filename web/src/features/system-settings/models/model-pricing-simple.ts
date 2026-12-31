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
import {
  parseTaskTiersFromExpr,
  splitBillingExprAndRequestRules,
  type ParsedTaskTier,
} from '@/features/pricing/lib/billing-expr'
import {
  getTaskEnumCombinations,
  getTaskEnumFields,
  getTaskNumberFields,
  taskMatrixRowLabel,
} from '@/features/pricing/lib/task-expr'
import { tryParseVisualConfig } from '@/features/pricing/lib/tier-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'

import {
  EMPTY_LANE_ENABLED,
  EMPTY_LANE_PRICES,
  basePriceToRatio,
  displayPriceToUsd,
  toNumberOrNull,
  usdPriceToDisplay,
  type LaneKey,
  type ModelRatioData,
} from './model-pricing-core'
import { formatPricingNumber } from './pricing-format'

type SimpleExpression = { expression: string; body: string }
type SimplePricingDraft<T> = { value: T; original?: SimpleExpression }

// Only v1 and unversioned expressions have a grammar understood by this editor.
function simpleExpression(editData: ModelRatioData | null | undefined) {
  if (
    editData?.billingMode !== 'tiered_expr' ||
    editData.requestRuleExpr?.trim()
  ) {
    return null
  }
  const expression = editData.billingExpr ?? ''
  const body = expression.trim().replace(/^v1:/, '').trimStart()
  if (!body || /^v\d+:/.test(body)) return null
  return { expression, body }
}

function versionedExpression(body: string, original?: SimpleExpression) {
  // Compare canonical prices, not source text. Loading and undoing an edit must
  // preserve the exact expression, including custom labels and precision.
  if (original?.body === body) return original.expression
  return original?.expression.trimStart().startsWith('v1:')
    ? `v1:${body}`
    : body
}

export type SimpleTokenPricing = {
  original?: SimpleExpression & { label: string }
  promptPrice: string
  lanePrices: Record<LaneKey, string>
  laneEnabled: Record<LaneKey, boolean>
  createCache1hPrice: string
  createCache1hEnabled: boolean
}

const LANE_EXPR_VARS: Array<{
  lane: LaneKey
  exprVar: string
  tierField: string
}> = [
  { lane: 'completion', exprVar: 'c', tierField: 'output_unit_cost' },
  { lane: 'cache', exprVar: 'cr', tierField: 'cache_read_unit_cost' },
  {
    lane: 'createCache',
    exprVar: 'cc',
    tierField: 'cache_create_unit_cost',
  },
  { lane: 'image', exprVar: 'img', tierField: 'image_unit_cost' },
  { lane: 'audioInput', exprVar: 'ai', tierField: 'audio_input_unit_cost' },
  {
    lane: 'audioOutput',
    exprVar: 'ao',
    tierField: 'audio_output_unit_cost',
  },
]

function expressionUsesVar(expr: string, exprVar: string) {
  return new RegExp(`(?:^|[^A-Za-z0-9_])${exprVar}\\s*\\*`).test(expr)
}

function displayPriceToUsdString(value: string | undefined, enabled: boolean) {
  if (!enabled) return '0'
  const number = toNumberOrNull(value)
  if (number === null) return '0'
  return formatPricingNumber(displayPriceToUsd(number)) || '0'
}

function simpleTokenBody(input: SimpleTokenPricing): string {
  const parts = [
    `p * ${displayPriceToUsdString(input.promptPrice, true)}`,
    `c * ${displayPriceToUsdString(
      input.lanePrices.completion,
      input.laneEnabled.completion
    )}`,
  ]

  const pushLane = (lane: LaneKey, exprVar: string) => {
    if (!input.laneEnabled[lane]) return
    parts.push(
      `${exprVar} * ${displayPriceToUsdString(input.lanePrices[lane], true)}`
    )
  }

  pushLane('cache', 'cr')
  pushLane('createCache', 'cc')
  if (input.createCache1hEnabled) {
    parts.push(
      `cc1h * ${displayPriceToUsdString(input.createCache1hPrice, true)}`
    )
  }
  pushLane('image', 'img')
  pushLane('audioInput', 'ai')
  pushLane('audioOutput', 'ao')

  return parts.join(' + ')
}

export function buildSimpleTokenExpression(input: SimpleTokenPricing): string {
  const body = simpleTokenBody(input)
  if (input.original?.body === body) return input.original.expression
  const version = input.original?.expression.trim().match(/^v\d+:/)?.[0] ?? ''
  const label = input.original?.label ?? 'base'
  return `${version}tier(${JSON.stringify(label)}, ${body})`
}

export function parseSimpleTokenPricing(
  editData: ModelRatioData | null | undefined
): SimpleTokenPricing | null {
  const source = simpleExpression(editData)
  if (!source) return null

  const expr = source.body
  const config = tryParseVisualConfig(expr)
  if (!config || config.tiers.length !== 1) return null

  const tier = config.tiers[0]
  if ((tier.conditions?.length ?? 0) > 0) return null
  if (Number(tier.image_output_unit_cost) > 0) return null

  // Explicit zero audio input is editable; a missing audio input is not.
  if (
    Number(tier.audio_output_unit_cost) > 0 &&
    !expressionUsesVar(expr, 'ai')
  ) {
    return null
  }

  const lanePrices = { ...EMPTY_LANE_PRICES }
  const laneEnabled = { ...EMPTY_LANE_ENABLED }

  for (const { lane, exprVar, tierField } of LANE_EXPR_VARS) {
    if (!expressionUsesVar(expr, exprVar)) continue
    laneEnabled[lane] = true
    lanePrices[lane] = usdPriceToDisplay(Number(tier[tierField]) || 0)
  }

  const createCache1hEnabled = expressionUsesVar(expr, 'cc1h')

  const pricing = {
    promptPrice: usdPriceToDisplay(Number(tier.input_unit_cost) || 0),
    lanePrices,
    laneEnabled,
    createCache1hPrice: createCache1hEnabled
      ? usdPriceToDisplay(Number(tier.cache_create_1h_unit_cost) || 0)
      : '',
    createCache1hEnabled,
  }
  return {
    ...pricing,
    original: {
      expression: source.expression,
      body: simpleTokenBody(pricing),
      label: tier.label ?? 'base',
    },
  }
}

function deriveLaneRatio(value: string, base: string) {
  const price = toNumberOrNull(value)
  const basePrice = toNumberOrNull(base)
  if (price === null || basePrice === null || basePrice === 0) return ''
  return formatPricingNumber(price / basePrice)
}

export function buildSimpleTokenRatioFields(input: SimpleTokenPricing) {
  const prompt = input.promptPrice
  return {
    ratio: basePriceToRatio(prompt),
    completionRatio: input.laneEnabled.completion
      ? deriveLaneRatio(input.lanePrices.completion, prompt)
      : '',
    cacheRatio: input.laneEnabled.cache
      ? deriveLaneRatio(input.lanePrices.cache, prompt)
      : '',
    createCacheRatio: input.laneEnabled.createCache
      ? deriveLaneRatio(input.lanePrices.createCache, prompt)
      : '',
    imageRatio: input.laneEnabled.image
      ? deriveLaneRatio(input.lanePrices.image, prompt)
      : '',
    audioRatio: input.laneEnabled.audioInput
      ? deriveLaneRatio(input.lanePrices.audioInput, prompt)
      : '',
    audioCompletionRatio:
      input.laneEnabled.audioInput && input.laneEnabled.audioOutput
        ? deriveLaneRatio(
            input.lanePrices.audioOutput,
            input.lanePrices.audioInput
          )
        : '',
  }
}

export type SimpleTokenPrices = {
  inputPrice: string
  outputPrice: string
  cacheReadPrice: string
  cacheWritePrice: string
  cacheWrite1hPrice: string
}

export type SimpleTokenTier = SimpleTokenPrices & {
  id: string
  label: string
  maxLen: string
}

function tierPriceToUsdString(value: string | undefined) {
  const number = toNumberOrNull(value)
  if (number === null) return '0'
  return formatPricingNumber(displayPriceToUsd(number)) || '0'
}

function tokenPricesBodyExpr(prices: SimpleTokenPrices) {
  const parts = [
    `p * ${tierPriceToUsdString(prices.inputPrice)}`,
    `c * ${tierPriceToUsdString(prices.outputPrice)}`,
  ]
  if (prices.cacheReadPrice !== '') {
    parts.push(`cr * ${tierPriceToUsdString(prices.cacheReadPrice)}`)
  }
  if (prices.cacheWritePrice !== '') {
    parts.push(`cc * ${tierPriceToUsdString(prices.cacheWritePrice)}`)
  }
  if (prices.cacheWrite1hPrice !== '') {
    parts.push(`cc1h * ${tierPriceToUsdString(prices.cacheWrite1hPrice)}`)
  }
  return parts.join(' + ')
}

export function buildSimpleTieredExpression(
  draft: SimplePricingDraft<SimpleTokenTier[]>
) {
  const tiers = draft.value
  if (tiers.length < 2) return ''

  const expression = tiers
    .map((tier, index) => {
      const label = (tier.label || `tier_${index + 1}`).replaceAll('"', '')
      const body = `tier("${label}", ${tokenPricesBodyExpr(tier)})`
      return index < tiers.length - 1
        ? `len <= ${tier.maxLen.trim()} ? ${body}`
        : body
    })
    .join(' : ')
  return versionedExpression(expression, draft.original)
}

export function parseSimpleTieredPricing(
  editData: ModelRatioData | null | undefined
): SimplePricingDraft<SimpleTokenTier[]> | null {
  const source = simpleExpression(editData)
  if (!source) return null

  const config = tryParseVisualConfig(source.body)
  if (!config || config.tiers.length < 2) return null

  const tiers: SimpleTokenTier[] = []
  let previousLimit = 0

  for (let index = 0; index < config.tiers.length; index += 1) {
    const tier = config.tiers[index]
    if (
      Number(tier.image_unit_cost) > 0 ||
      Number(tier.image_output_unit_cost) > 0 ||
      Number(tier.audio_input_unit_cost) > 0 ||
      Number(tier.audio_output_unit_cost) > 0
    ) {
      return null
    }

    const isLast = index === config.tiers.length - 1
    let maxLen = ''
    if (isLast) {
      if (tier.conditions.length > 0) return null
    } else {
      if (tier.conditions.length !== 1) return null
      const condition = tier.conditions[0]
      if (condition.var !== 'len' || condition.op !== '<=') return null
      const limit = Number(condition.value)
      if (!Number.isFinite(limit) || limit <= previousLimit) return null
      previousLimit = limit
      maxLen = String(condition.value)
    }

    tiers.push({
      id: `tier-${index}`,
      label: tier.label || `tier_${index + 1}`,
      maxLen,
      inputPrice: usdPriceToDisplay(Number(tier.input_unit_cost) || 0),
      outputPrice: usdPriceToDisplay(Number(tier.output_unit_cost) || 0),
      cacheReadPrice: Number(tier.cache_read_unit_cost)
        ? usdPriceToDisplay(Number(tier.cache_read_unit_cost))
        : '',
      cacheWritePrice: Number(tier.cache_create_unit_cost)
        ? usdPriceToDisplay(Number(tier.cache_create_unit_cost))
        : '',
      cacheWrite1hPrice: Number(tier.cache_create_1h_unit_cost)
        ? usdPriceToDisplay(Number(tier.cache_create_1h_unit_cost))
        : '',
    })
  }

  return {
    value: tiers,
    original: {
      expression: source.expression,
      body: buildSimpleTieredExpression({ value: tiers }),
    },
  }
}

export type PeakTimeWindow = {
  id: string
  start: string
  end: string
}

export type SimplePeakPricing = {
  timezone: string
  weekdaysOnly: boolean
  windows: PeakTimeWindow[]
  peakLabel: string
  offPeakLabel: string
  peakPrices: SimpleTokenPrices
  offPeakPrices: SimpleTokenPrices
}

function parseTextPriceBody(body: string): SimpleTokenPrices | null {
  const config = tryParseVisualConfig(`tier("base", ${body})`)
  if (!config || config.tiers.length !== 1) return null
  const tier = config.tiers[0]
  if (
    Number(tier.image_unit_cost) > 0 ||
    Number(tier.image_output_unit_cost) > 0 ||
    Number(tier.audio_input_unit_cost) > 0 ||
    Number(tier.audio_output_unit_cost) > 0
  ) {
    return null
  }
  return {
    inputPrice: usdPriceToDisplay(Number(tier.input_unit_cost) || 0),
    outputPrice: usdPriceToDisplay(Number(tier.output_unit_cost) || 0),
    cacheReadPrice: Number(tier.cache_read_unit_cost)
      ? usdPriceToDisplay(Number(tier.cache_read_unit_cost))
      : '',
    cacheWritePrice: Number(tier.cache_create_unit_cost)
      ? usdPriceToDisplay(Number(tier.cache_create_unit_cost))
      : '',
    cacheWrite1hPrice: Number(tier.cache_create_1h_unit_cost)
      ? usdPriceToDisplay(Number(tier.cache_create_1h_unit_cost))
      : '',
  }
}

function peakCondition({
  timezone,
  weekdaysOnly,
  windows,
}: Pick<SimplePeakPricing, 'timezone' | 'weekdaysOnly' | 'windows'>) {
  const windowExprs = windows.map(
    (window) =>
      `hour("${timezone}") >= ${window.start.trim()} && hour("${timezone}") < ${window.end.trim()}`
  )
  const timeCondition =
    windowExprs.length === 1
      ? `(${windowExprs[0]})`
      : `(${windowExprs.map((expr) => `(${expr})`).join(' || ')})`
  return weekdaysOnly
    ? `(weekday("${timezone}") >= 1 && weekday("${timezone}") <= 5 && ${timeCondition})`
    : timeCondition
}

export function buildSimplePeakExpression(
  draft: SimplePricingDraft<SimplePeakPricing>
) {
  const input = draft.value
  const timezone = input.timezone.trim()
  if (!timezone || input.windows.length === 0) return ''
  const condition = peakCondition({ ...input, timezone })
  const peakLabel = (input.peakLabel || '高峰').replaceAll('"', '')
  const offPeakLabel = (input.offPeakLabel || '空闲').replaceAll('"', '')

  const expression = `${condition} ? tier("${peakLabel}", ${tokenPricesBodyExpr(
    input.peakPrices
  )}) : tier("${offPeakLabel}", ${tokenPricesBodyExpr(input.offPeakPrices)})`
  return versionedExpression(expression, draft.original)
}

const PEAK_EXPR_RE =
  /^([\s\S]*?)\?\s*tier\("([^"]*)",\s*([\s\S]*?)\)\s*:\s*tier\("([^"]*)",\s*([\s\S]*)\)$/

export function parseSimplePeakPricing(
  editData: ModelRatioData | null | undefined
): SimplePricingDraft<SimplePeakPricing> | null {
  const source = simpleExpression(editData)
  if (!source) return null

  const match = source.body.match(PEAK_EXPR_RE)
  if (!match) return null

  const [, rawCondition, peakLabel, peakBody, offPeakLabel, offPeakBody] = match
  const peakPrices = parseTextPriceBody(peakBody)
  const offPeakPrices = parseTextPriceBody(offPeakBody)
  if (!peakPrices || !offPeakPrices) return null

  const condition = rawCondition.trim()
  let timezone = ''
  let weekdaysOnly = false

  if (condition.includes('weekday(')) {
    const weekdayMatch = condition.match(
      /weekday\("([^"]+)"\)\s*>=\s*1\s*&&\s*weekday\("([^"]+)"\)\s*<=\s*5/
    )
    if (!weekdayMatch || weekdayMatch[1] !== weekdayMatch[2]) return null
    timezone = weekdayMatch[1]
    weekdaysOnly = true
  }

  const hourRe =
    /hour\("([^"]+)"\)\s*>=\s*(\d+)\s*&&\s*hour\("([^"]+)"\)\s*<\s*(\d+)/g
  const windows: PeakTimeWindow[] = []
  let windowMatch: RegExpExecArray | null
  while ((windowMatch = hourRe.exec(condition)) !== null) {
    if (windowMatch[1] !== windowMatch[3]) return null
    if (timezone && windowMatch[1] !== timezone) return null
    timezone = windowMatch[1]
    const start = Number(windowMatch[2])
    const end = Number(windowMatch[4])
    if (
      !Number.isInteger(start) ||
      !Number.isInteger(end) ||
      start < 0 ||
      end > 24 ||
      start >= end
    ) {
      return null
    }
    windows.push({
      id: `window-${windows.length}`,
      start: String(start),
      end: String(end),
    })
  }

  if (!timezone || windows.length === 0) return null
  // Only expose conditions whose operators and grouping survive a round trip.
  const expected = peakCondition({ timezone, weekdaysOnly, windows })
  if (
    stripOuterParens(condition).replaceAll(/\s/g, '') !==
    stripOuterParens(expected).replaceAll(/\s/g, '')
  ) {
    return null
  }

  const input = {
    timezone,
    weekdaysOnly,
    windows,
    peakLabel: peakLabel || '高峰',
    offPeakLabel: offPeakLabel || '空闲',
    peakPrices,
    offPeakPrices,
  }
  return {
    value: input,
    original: {
      expression: source.expression,
      body: buildSimplePeakExpression({ value: input }),
    },
  }
}

export type SimpleImageTokenPricing = {
  label: string
  inputPrice: string
  outputPrice: string
  cacheReadPrice: string
  cacheWritePrice: string
  cacheWrite1hPrice: string
  imageInputPrice: string
  imageOutputPrice: string
}

function optionalDisplayPrice(usd: number) {
  return usd > 0 ? usdPriceToDisplay(usd) : ''
}

export function buildSimpleImageTokenExpression(
  draft: SimplePricingDraft<SimpleImageTokenPricing>
) {
  const input = draft.value
  const parts = [
    `p * ${tierPriceToUsdString(input.inputPrice)}`,
    `c * ${tierPriceToUsdString(input.outputPrice)}`,
  ]
  if (input.cacheReadPrice !== '') {
    parts.push(`cr * ${tierPriceToUsdString(input.cacheReadPrice)}`)
  }
  if (input.cacheWritePrice !== '') {
    parts.push(`cc * ${tierPriceToUsdString(input.cacheWritePrice)}`)
  }
  if (input.cacheWrite1hPrice !== '') {
    parts.push(`cc1h * ${tierPriceToUsdString(input.cacheWrite1hPrice)}`)
  }
  if (input.imageInputPrice !== '') {
    parts.push(`img * ${tierPriceToUsdString(input.imageInputPrice)}`)
  }
  if (input.imageOutputPrice !== '') {
    parts.push(`img_o * ${tierPriceToUsdString(input.imageOutputPrice)}`)
  }
  const label = (input.label || 'base').replaceAll('"', '')
  const expression = `tier("${label}", ${parts.join(' + ')})`
  return versionedExpression(expression, draft.original)
}

export function parseSimpleImageTokenPricing(
  editData: ModelRatioData | null | undefined
): SimplePricingDraft<SimpleImageTokenPricing> | null {
  const source = simpleExpression(editData)
  if (!source) return null

  const config = tryParseVisualConfig(source.body)
  if (!config || config.tiers.length !== 1) return null
  const tier = config.tiers[0]
  if (tier.conditions.length > 0) return null
  if (Number(tier.image_output_unit_cost) <= 0) return null
  if (
    Number(tier.audio_input_unit_cost) > 0 ||
    Number(tier.audio_output_unit_cost) > 0
  ) {
    return null
  }

  const input = {
    label: tier.label || 'base',
    inputPrice: optionalDisplayPrice(Number(tier.input_unit_cost) || 0),
    outputPrice: optionalDisplayPrice(Number(tier.output_unit_cost) || 0),
    cacheReadPrice: optionalDisplayPrice(
      Number(tier.cache_read_unit_cost) || 0
    ),
    cacheWritePrice: optionalDisplayPrice(
      Number(tier.cache_create_unit_cost) || 0
    ),
    cacheWrite1hPrice: optionalDisplayPrice(
      Number(tier.cache_create_1h_unit_cost) || 0
    ),
    imageInputPrice: optionalDisplayPrice(Number(tier.image_unit_cost) || 0),
    imageOutputPrice: optionalDisplayPrice(
      Number(tier.image_output_unit_cost) || 0
    ),
  }
  return {
    value: input,
    original: {
      expression: source.expression,
      body: buildSimpleImageTokenExpression({ value: input }),
    },
  }
}

export type SimpleImagePixelTier = {
  id: string
  maxMp: string
  price: string
}

export function imageTokensForMegapixels(megapixels: string) {
  // Parse whole pixels before flooring. Floating-point MP multiplication can
  // put an exact boundary such as 0.063744 MP just below its 249th token.
  const [whole, fraction = ''] = megapixels.trim().split('.')
  const pixels =
    Number(whole) * 1_000_000 + Number(fraction.padEnd(6, '0').slice(0, 6))
  return Number.isSafeInteger(pixels) ? Math.floor(pixels / 256) : Number.NaN
}

export function buildSimpleImagePixelExpression(
  draft: SimplePricingDraft<SimpleImagePixelTier[]>
) {
  const tiers = draft.value
  if (tiers.length === 0) return ''

  const parts: string[] = []
  for (let index = 0; index < tiers.length; index += 1) {
    const tier = tiers[index]
    const priceNumber = toNumberOrNull(tier.price)
    const constant = formatPricingNumber(
      displayPriceToUsd(priceNumber ?? 0) * 1_000_000
    )
    let label = '固定'
    if (tiers.length > 1) {
      label =
        index < tiers.length - 1
          ? `≤${tier.maxMp}MP`
          : `>${tiers[index - 1]?.maxMp || ''}MP`
    }
    const body = `tier("${label.replaceAll('"', '')}", ${constant})`
    if (index < tiers.length - 1) {
      const tokens = imageTokensForMegapixels(tier.maxMp)
      parts.push(`c <= ${tokens} ? ${body}`)
    } else {
      parts.push(body)
    }
  }
  const expression = parts.join(' : ')
  return versionedExpression(expression, draft.original)
}

const PIXEL_TIER_RE =
  /(?:c\s*<=\s*(\d+)\s*\?\s*)?tier\("([^"]*)",\s*([\d.eE+-]+)\)/g

export function parseSimpleImagePixelPricing(
  editData: ModelRatioData | null | undefined
): SimplePricingDraft<SimpleImagePixelTier[]> | null {
  const source = simpleExpression(editData)
  if (!source) return null

  const expr = source.body

  PIXEL_TIER_RE.lastIndex = 0
  const thresholds: Array<number | null> = []
  const tiers: SimpleImagePixelTier[] = []
  let lastEnd = 0
  let previousThreshold = 0
  let match: RegExpExecArray | null

  while ((match = PIXEL_TIER_RE.exec(expr)) !== null) {
    const gap = expr.slice(lastEnd, match.index).trim()
    if (lastEnd === 0 ? gap !== '' : gap !== ':') return null
    lastEnd = PIXEL_TIER_RE.lastIndex

    const threshold = match[1] !== undefined ? Number(match[1]) : null
    const constant = Number(match[3])
    if (!Number.isFinite(constant) || constant <= 0) return null

    if (threshold !== null) {
      if (
        !Number.isSafeInteger(threshold * 256) ||
        threshold <= 0 ||
        threshold <= previousThreshold
      ) {
        return null
      }
      previousThreshold = threshold
    }

    thresholds.push(threshold)
    tiers.push({
      id: `tier-${tiers.length}`,
      maxMp:
        threshold !== null
          ? formatPricingNumber((threshold * 256) / 1_000_000)
          : '',
      price: usdPriceToDisplay(constant / 1_000_000),
    })
  }

  if (tiers.length === 0 || expr.slice(lastEnd).trim() !== '') return null

  for (let index = 0; index < thresholds.length; index += 1) {
    const isLast = index === thresholds.length - 1
    if (isLast) {
      if (thresholds[index] !== null) return null
    } else if (thresholds[index] === null) {
      return null
    }
  }

  return {
    value: tiers,
    original: {
      expression: source.expression,
      body: buildSimpleImagePixelExpression({ value: tiers }),
    },
  }
}

const SIMPLE_VIDEO_FIELD_LABELS: Record<string, string> = {
  seconds: 'Video seconds',
  input_seconds: 'Input video seconds',
  input_video_seconds: 'Input video duration',
  output_seconds: 'Output video seconds',
  input_images: 'Input images',
}

const SIMPLE_VIDEO_ENUM_LABELS: Record<string, string> = {
  resolution: 'Resolution',
  resolution_tier: 'Resolution tier',
  dynamic_range: 'Dynamic range',
  mode: 'Mode',
  sound: 'Sound',
  variant: 'Generation type',
  reference: 'Reference mode',
  video_input: 'Video input',
}

const SIMPLE_VIDEO_FIELD_ORDER = [
  'seconds',
  'input_seconds',
  'input_video_seconds',
  'output_seconds',
  'input_images',
]

export function getSimpleVideoUsageFieldLabelKey(field: string) {
  return SIMPLE_VIDEO_FIELD_LABELS[field] ?? field.replaceAll('_', ' ')
}

export function getSimpleVideoUsageEnumLabelKey(field: string) {
  return SIMPLE_VIDEO_ENUM_LABELS[field] ?? field.replaceAll('_', ' ')
}

export type SimpleVideoUsageTier = {
  id: string
  conditions: Record<string, string>
  prices: Record<string, string>
}

export type SimpleVideoUsagePricing = {
  enumFields: string[]
  usageFields: string[]
  tiers: SimpleVideoUsageTier[]
  original?: {
    expression: string
    branches: TaskExpressionBranch[]
    tiers: ParsedTaskTier[]
  }
}

function isSimpleVideoUsageField(
  field: string,
  schema: BillingUsageSchema
): boolean {
  const definition = schema[field]
  return (
    definition?.type === 'number' &&
    (definition.unit === 'second' || definition.unit === 'count')
  )
}

export function canUseSimpleVideoUsagePricing(
  schema: BillingUsageSchema | null | undefined
): boolean {
  if (!schema) return false
  return getTaskNumberFields(schema).some(([field]) =>
    isSimpleVideoUsageField(field, schema)
  )
}

function orderSimpleVideoUsageFields(fields: string[]): string[] {
  return [...fields].sort((left, right) => {
    const leftIndex = SIMPLE_VIDEO_FIELD_ORDER.indexOf(left)
    const rightIndex = SIMPLE_VIDEO_FIELD_ORDER.indexOf(right)
    if (leftIndex !== -1 && rightIndex !== -1) return leftIndex - rightIndex
    if (leftIndex !== -1) return -1
    if (rightIndex !== -1) return 1
    return left.localeCompare(right)
  })
}

function getSimpleVideoUsageFields(schema: BillingUsageSchema): string[] {
  const supportedFields = getTaskNumberFields(schema)
    .map(([field]) => field)
    .filter((field) => isSimpleVideoUsageField(field, schema))
  if (supportedFields.length === 0) return []

  const hasSplitSeconds =
    supportedFields.includes('input_seconds') &&
    supportedFields.includes('output_seconds')
  const selected = hasSplitSeconds
    ? supportedFields.filter((field) => field !== 'seconds')
    : supportedFields
  return orderSimpleVideoUsageFields(selected)
}

export function createDefaultSimpleVideoUsagePricing(
  schema: BillingUsageSchema | null | undefined
): SimpleVideoUsagePricing | null {
  if (!schema) return null
  const usageFields = getSimpleVideoUsageFields(schema)
  if (usageFields.length === 0) return null

  const enumFields = getTaskEnumFields(schema)
    .map(([field]) => field)
    .sort((left, right) => left.localeCompare(right))
  const combinations =
    enumFields.length > 0 ? getTaskEnumCombinations(schema) : [{}]

  return {
    enumFields,
    usageFields,
    tiers: combinations.map((conditions) => ({
      id: enumFields.length > 0 ? taskMatrixRowLabel(conditions) : 'flat',
      conditions,
      prices: Object.fromEntries(usageFields.map((field) => [field, ''])),
    })),
  }
}

function stripOuterParens(value: string): string {
  let current = value.trim()
  while (current.startsWith('(') && current.endsWith(')')) {
    let depth = 0
    let quoted = false
    let escaped = false
    let wrapsWhole = true
    for (let index = 0; index < current.length; index += 1) {
      const character = current[index]
      if (quoted) {
        if (escaped) escaped = false
        else if (character === '\\') escaped = true
        else if (character === '"') quoted = false
        continue
      }
      if (character === '"') {
        quoted = true
        continue
      }
      if (character === '(') depth += 1
      if (character === ')') depth -= 1
      if (depth === 0 && index < current.length - 1) {
        wrapsWhole = false
        break
      }
    }
    if (!wrapsWhole) break
    current = current.slice(1, -1).trim()
  }
  return current
}

function findTopLevelQuestion(expression: string): number {
  let depth = 0
  let quoted = false
  let escaped = false
  for (let index = 0; index < expression.length; index += 1) {
    const character = expression[index]
    if (quoted) {
      if (escaped) escaped = false
      else if (character === '\\') escaped = true
      else if (character === '"') quoted = false
      continue
    }
    if (character === '"') {
      quoted = true
      continue
    }
    if (character === '(') depth += 1
    else if (character === ')') depth -= 1
    else if (depth === 0 && character === '?') return index
  }
  return -1
}

function findTaskColon(expression: string, questionIndex: number): number {
  let depth = 0
  let ternaryDepth = 0
  let quoted = false
  let escaped = false
  for (let index = questionIndex + 1; index < expression.length; index += 1) {
    const character = expression[index]
    if (quoted) {
      if (escaped) escaped = false
      else if (character === '\\') escaped = true
      else if (character === '"') quoted = false
      continue
    }
    if (character === '"') {
      quoted = true
      continue
    }
    if (character === '(') {
      depth += 1
      continue
    }
    if (character === ')') {
      depth -= 1
      continue
    }
    if (depth !== 0) continue
    if (character === '?') {
      ternaryDepth += 1
      continue
    }
    if (character !== ':') continue
    if (ternaryDepth === 0) return index
    ternaryDepth -= 1
  }
  return -1
}

function splitTaskTopLevelAnd(expression: string): string[] {
  const parts: string[] = []
  let start = 0
  let depth = 0
  let quoted = false
  let escaped = false
  for (let index = 0; index < expression.length; index += 1) {
    const character = expression[index]
    if (quoted) {
      if (escaped) escaped = false
      else if (character === '\\') escaped = true
      else if (character === '"') quoted = false
      continue
    }
    if (character === '"') {
      quoted = true
      continue
    }
    if (character === '(') depth += 1
    else if (character === ')') depth -= 1
    else if (depth === 0 && expression.slice(index, index + 2) === '&&') {
      parts.push(expression.slice(start, index).trim())
      start = index + 2
      index += 1
    }
  }
  parts.push(expression.slice(start).trim())
  return parts.filter(Boolean)
}

function parseSimpleVideoUsageConditions(expression: string): string[] | null {
  const stripped = stripOuterParens(expression)
  if (!stripped) return null
  const conditions: string[] = []
  for (const part of splitTaskTopLevelAnd(stripped)) {
    const match = stripOuterParens(part).match(
      /^u\(\s*("(?:[^"\\]|\\.)*")\s*\)\s*==\s*("(?:[^"\\]|\\.)*")$/
    )
    if (!match) return null
    let field: string
    let value: string
    try {
      field = JSON.parse(match[1]) as string
      value = JSON.parse(match[2]) as string
    } catch {
      return null
    }
    conditions.push(`u(${JSON.stringify(field)}) == ${JSON.stringify(value)}`)
  }
  return conditions.length > 0 ? conditions : null
}

type TaskExpressionBranch = {
  conditions: string[]
  tierCall: string
}

function collectTaskExpressionBranches(
  expression: string,
  inherited: string[],
  branches: TaskExpressionBranch[]
): boolean {
  const node = stripOuterParens(expression)
  if (!node) return false

  const questionIndex = findTopLevelQuestion(node)
  if (questionIndex < 0) {
    if (!node.startsWith('tier(') || !node.endsWith(')')) return false
    branches.push({ conditions: inherited, tierCall: node })
    return true
  }

  const colonIndex = findTaskColon(node, questionIndex)
  if (colonIndex < 0) return false

  const conditions = parseSimpleVideoUsageConditions(
    node.slice(0, questionIndex)
  )
  if (!conditions) return false

  return (
    collectTaskExpressionBranches(
      node.slice(questionIndex + 1, colonIndex),
      [...inherited, ...conditions],
      branches
    ) &&
    collectTaskExpressionBranches(
      node.slice(colonIndex + 1),
      inherited,
      branches
    )
  )
}

function buildFlatTaskExpression(
  branches: TaskExpressionBranch[]
): string | null {
  if (branches.length === 0) return null
  const parts: string[] = []
  for (let index = 0; index < branches.length; index += 1) {
    const branch = branches[index]
    const condition = branch.conditions.join(' && ')
    const isLast = index === branches.length - 1
    if (isLast) {
      if (condition) return null
      parts.push(branch.tierCall)
      continue
    }
    if (!condition) return null
    parts.push(`${condition} ? ${branch.tierCall}`)
  }
  return parts.join(' : ')
}

function matchingUsageTier(
  tiers: ParsedTaskTier[],
  combination: Record<string, string>
): number {
  return tiers.findIndex((tier) =>
    tier.conditions.every(
      (condition) => combination[condition.field] === condition.value
    )
  )
}

function simpleVideoUsageFromParsedTiers(
  tiers: ParsedTaskTier[],
  schema: BillingUsageSchema
): SimpleVideoUsagePricing | null {
  const enumFields = getTaskEnumFields(schema)
    .map(([field]) => field)
    .sort((left, right) => left.localeCompare(right))
  const combinations =
    enumFields.length > 0 ? getTaskEnumCombinations(schema) : [{}]

  const usedFields = new Set<string>()
  for (const tier of tiers) {
    if (tier.constant > 0) return null
    for (const [field] of Object.entries(tier.unitPrices)) {
      if (!isSimpleVideoUsageField(field, schema)) return null
      usedFields.add(field)
    }
  }
  if (usedFields.size === 0) return null
  const usageFields = orderSimpleVideoUsageFields([...usedFields])

  const rows: SimpleVideoUsageTier[] = []
  for (const combination of combinations) {
    const matched = tiers[matchingUsageTier(tiers, combination)]
    if (!matched) return null
    rows.push({
      id: enumFields.length > 0 ? taskMatrixRowLabel(combination) : 'flat',
      conditions: combination,
      prices: Object.fromEntries(
        usageFields.map((field) => {
          const price = matched.unitPrices[field]
          return [field, price === undefined ? '' : usdPriceToDisplay(price)]
        })
      ),
    })
  }

  return { enumFields, usageFields, tiers: rows }
}

export function parseSimpleVideoUsagePricing(
  editData: ModelRatioData | null | undefined,
  schema: BillingUsageSchema | null | undefined
): SimpleVideoUsagePricing | null {
  const source = simpleExpression(editData)
  if (!source || !schema || !canUseSimpleVideoUsagePricing(schema)) return null

  const { billingExpr: expression, requestRuleExpr } =
    splitBillingExprAndRequestRules(source.body)
  if (requestRuleExpr || !expression) return null

  const branches: TaskExpressionBranch[] = []
  if (!collectTaskExpressionBranches(expression, [], branches)) return null
  const flatExpression = buildFlatTaskExpression(branches)
  if (!flatExpression) return null

  const tiers = parseTaskTiersFromExpr(flatExpression, schema)
  if (tiers.length !== branches.length) return null
  const pricing = simpleVideoUsageFromParsedTiers(tiers, schema)
  if (!pricing) return null
  return {
    ...pricing,
    original: { expression: source.expression, branches, tiers },
  }
}

export function buildSimpleVideoUsageExpression(
  input: SimpleVideoUsagePricing,
  schema: BillingUsageSchema | null | undefined
): string {
  if (!schema || input.usageFields.length === 0 || input.tiers.length === 0) {
    return ''
  }
  if (
    input.usageFields.some((field) => !isSimpleVideoUsageField(field, schema))
  ) {
    return ''
  }

  const original = input.original
  const branches = original ? [...original.branches] : []
  const overrides: TaskExpressionBranch[] = []
  let changed = false
  for (const tier of input.tiers) {
    const index = original
      ? matchingUsageTier(original.tiers, tier.conditions)
      : -1
    const previous = original?.tiers[index]
    const parts: string[] = []
    let edited = false
    for (const field of input.usageFields) {
      const raw = (tier.prices[field] ?? '').trim()
      const value = toNumberOrNull(raw)
      if (raw && (value === null || value < 0)) return ''
      const old = previous?.unitPrices[field]
      const same =
        old === undefined
          ? raw === ''
          : value === Number(usdPriceToDisplay(old))
      if (!same) edited = true
      if (value === null) continue
      const price =
        same && old !== undefined
          ? old
          : formatPricingNumber(displayPriceToUsd(value))
      parts.push(`u(${JSON.stringify(field)}) * ${price}`)
    }
    if (parts.length === 0) return ''
    if (!edited) continue
    changed = true
    // A partial match also covers missing usage facts. Keep it in place and
    // override only the combination edited in the table.
    const exact =
      previous &&
      input.enumFields.every((field) =>
        previous.conditions.some((condition) => condition.field === field)
      )
    const label = exact ? previous.label : taskMatrixRowLabel(tier.conditions)
    const tierCall = `tier(${JSON.stringify(label)}, ${parts.join(' + ')})`
    if (exact) {
      branches[index] = { ...branches[index], tierCall }
      continue
    }
    const conditions: string[] = []
    if (original || tier !== input.tiers.at(-1)) {
      for (const field of input.enumFields) {
        const value = tier.conditions[field]
        if (!value) return ''
        conditions.push(
          `u(${JSON.stringify(field)}) == ${JSON.stringify(value)}`
        )
      }
    }
    overrides.push({ conditions, tierCall })
  }
  if (original && !changed) return original.expression
  const version = original?.expression.trim().match(/^v\d+:/)?.[0] ?? ''
  const expression = buildFlatTaskExpression([...overrides, ...branches])
  return expression ? version + expression : ''
}
