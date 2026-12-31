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
  combineBillingExpr,
  splitBillingExprAndRequestRules,
} from '@/features/pricing/lib/billing-expr'
import type { ImagePrice, VideoPrice } from '@/features/pricing/types'

import { safeJsonParse } from '../utils/json-parser'
import type { ModelRatioData, PricingMode } from './model-pricing-core'
import type { ModelPricingSnapshot } from './model-pricing-snapshots'
import { normalizeJsonString } from './utils'

export type ModelPricingSettings = {
  ModelPrice: string
  ModelRatio: string
  CacheRatio: string
  CreateCacheRatio: string
  CompletionRatio: string
  ImageRatio: string
  AudioRatio: string
  AudioCompletionRatio: string
  'billing_setting.billing_mode': string
  'billing_setting.billing_expr': string
  VideoPrice: string
  ImagePrice: string
}

export type ModelPricingOptionUpdate = {
  key: string
  value: string
}

const parseNumberMap = (raw: string) =>
  safeJsonParse<Record<string, number>>(raw, {
    fallback: {},
    silent: true,
  })

const parseModeMap = (raw: string) =>
  safeJsonParse<Record<string, string>>(raw, {
    fallback: {},
    silent: true,
  })

const parseExprMap = (raw: string) =>
  safeJsonParse<Record<string, string>>(raw, {
    fallback: {},
    silent: true,
  })

const parseVideoPriceMap = (raw: string) =>
  safeJsonParse<VideoPrice>(raw, {
    fallback: {},
    silent: true,
  })

const parseImagePriceMap = (raw: string) =>
  safeJsonParse<ImagePrice>(raw, {
    fallback: {},
    silent: true,
  })

function numberField(value: number | undefined) {
  return value === undefined ? '' : value.toString()
}

export function getModelPricingSnapshot(
  settings: ModelPricingSettings,
  modelName: string
): ModelPricingSnapshot | null {
  const name = modelName.trim()
  if (!name) return null

  const price = parseNumberMap(settings.ModelPrice)[name]
  const ratio = parseNumberMap(settings.ModelRatio)[name]
  const cacheRatio = parseNumberMap(settings.CacheRatio)[name]
  const createCacheRatio = parseNumberMap(settings.CreateCacheRatio)[name]
  const completionRatio = parseNumberMap(settings.CompletionRatio)[name]
  const imageRatio = parseNumberMap(settings.ImageRatio)[name]
  const audioRatio = parseNumberMap(settings.AudioRatio)[name]
  const audioCompletionRatio = parseNumberMap(settings.AudioCompletionRatio)[
    name
  ]
  const billingMode = parseModeMap(settings['billing_setting.billing_mode'])[
    name
  ]
  const billingExpr = parseExprMap(settings['billing_setting.billing_expr'])[
    name
  ]
  const videoPrices = parseVideoPriceMap(settings.VideoPrice)[name]
  const imagePrices = parseImagePriceMap(settings.ImagePrice)[name]

  if (videoPrices && videoPrices.rows.length > 0) {
    return {
      name,
      billingMode: 'video-per-second',
      videoPrices,
      hasConflict: false,
    }
  }
  if (imagePrices && imagePrices.rows.length > 0) {
    return {
      name,
      billingMode: 'image-per-image',
      imagePrices,
      hasConflict: false,
    }
  }
  if (billingMode === 'tiered_expr' && billingExpr) {
    const { billingExpr: pureExpr, requestRuleExpr } =
      splitBillingExprAndRequestRules(billingExpr)
    return {
      name,
      billingMode: 'tiered_expr',
      billingExpr: pureExpr,
      requestRuleExpr,
      price: numberField(price),
      ratio: numberField(ratio),
      cacheRatio: numberField(cacheRatio),
      createCacheRatio: numberField(createCacheRatio),
      completionRatio: numberField(completionRatio),
      imageRatio: numberField(imageRatio),
      audioRatio: numberField(audioRatio),
      audioCompletionRatio: numberField(audioCompletionRatio),
      hasConflict: false,
    }
  }

  const hasPrice = price !== undefined
  const hasRatio =
    ratio !== undefined ||
    completionRatio !== undefined ||
    cacheRatio !== undefined ||
    createCacheRatio !== undefined ||
    imageRatio !== undefined ||
    audioRatio !== undefined ||
    audioCompletionRatio !== undefined
  if (!hasPrice && !hasRatio) return null

  const hasConflict =
    hasPrice &&
    (completionRatio !== undefined ||
      cacheRatio !== undefined ||
      createCacheRatio !== undefined ||
      imageRatio !== undefined ||
      audioRatio !== undefined ||
      audioCompletionRatio !== undefined)

  return {
    name,
    price: numberField(price),
    ratio: numberField(ratio),
    cacheRatio: numberField(cacheRatio),
    createCacheRatio: numberField(createCacheRatio),
    completionRatio: numberField(completionRatio),
    imageRatio: numberField(imageRatio),
    audioRatio: numberField(audioRatio),
    audioCompletionRatio: numberField(audioCompletionRatio),
    billingMode: hasPrice ? 'per-request' : 'per-token',
    hasConflict,
  }
}

export function getModelPricingData(
  settings: ModelPricingSettings,
  modelName: string
): ModelRatioData | null {
  const snapshot = getModelPricingSnapshot(settings, modelName)
  if (!snapshot) return null

  return {
    name: snapshot.name,
    price: snapshot.price,
    ratio: snapshot.ratio,
    cacheRatio: snapshot.cacheRatio,
    createCacheRatio: snapshot.createCacheRatio,
    completionRatio: snapshot.completionRatio,
    imageRatio: snapshot.imageRatio,
    audioRatio: snapshot.audioRatio,
    audioCompletionRatio: snapshot.audioCompletionRatio,
    billingMode: snapshot.billingMode as PricingMode | undefined,
    billingExpr: snapshot.billingExpr,
    requestRuleExpr: snapshot.requestRuleExpr,
    videoPrices: snapshot.videoPrices,
    imagePrices: snapshot.imagePrices,
  }
}

const setIfPresent = (
  target: Record<string, number>,
  name: string,
  value: string | undefined
) => {
  if (!value) return
  const parsed = Number.parseFloat(value)
  if (Number.isFinite(parsed)) target[name] = parsed
}

function serializeIfChanged(
  key: string,
  previousRaw: string,
  nextMap: Record<string, unknown>
): ModelPricingOptionUpdate | null {
  const nextValue = JSON.stringify(nextMap)
  if (normalizeJsonString(previousRaw) === normalizeJsonString(nextValue)) {
    return null
  }
  return { key, value: nextValue }
}

export function buildModelPricingOptionUpdates(
  settings: ModelPricingSettings,
  data: ModelRatioData
): ModelPricingOptionUpdate[] {
  const name = data.name.trim()
  if (!name) return []

  const priceMap = parseNumberMap(settings.ModelPrice)
  const ratioMap = parseNumberMap(settings.ModelRatio)
  const cacheMap = parseNumberMap(settings.CacheRatio)
  const createCacheMap = parseNumberMap(settings.CreateCacheRatio)
  const completionMap = parseNumberMap(settings.CompletionRatio)
  const imageMap = parseNumberMap(settings.ImageRatio)
  const audioMap = parseNumberMap(settings.AudioRatio)
  const audioCompletionMap = parseNumberMap(settings.AudioCompletionRatio)
  const billingModeMap = parseModeMap(settings['billing_setting.billing_mode'])
  const billingExprMap = parseExprMap(settings['billing_setting.billing_expr'])
  const videoPriceMap = parseVideoPriceMap(settings.VideoPrice)
  const imagePriceMap = parseImagePriceMap(settings.ImagePrice)

  delete priceMap[name]
  delete ratioMap[name]
  delete cacheMap[name]
  delete createCacheMap[name]
  delete completionMap[name]
  delete imageMap[name]
  delete audioMap[name]
  delete audioCompletionMap[name]
  delete billingModeMap[name]
  delete billingExprMap[name]
  delete videoPriceMap[name]
  delete imagePriceMap[name]

  if (data.billingMode === 'video-per-second') {
    if (data.videoPrices && data.videoPrices.rows.length > 0) {
      videoPriceMap[name] = data.videoPrices
    }
  } else if (data.billingMode === 'image-per-image') {
    if (data.imagePrices && data.imagePrices.rows.length > 0) {
      imagePriceMap[name] = data.imagePrices
    }
  } else if (data.billingMode === 'tiered_expr') {
    const expr = combineBillingExpr(
      data.billingExpr || '',
      data.requestRuleExpr || ''
    )
    if (expr) {
      billingModeMap[name] = 'tiered_expr'
      billingExprMap[name] = expr
    }
    setIfPresent(priceMap, name, data.price)
    setIfPresent(ratioMap, name, data.ratio)
    setIfPresent(cacheMap, name, data.cacheRatio)
    setIfPresent(createCacheMap, name, data.createCacheRatio)
    setIfPresent(completionMap, name, data.completionRatio)
    setIfPresent(imageMap, name, data.imageRatio)
    setIfPresent(audioMap, name, data.audioRatio)
    setIfPresent(audioCompletionMap, name, data.audioCompletionRatio)
  } else if (data.price) {
    setIfPresent(priceMap, name, data.price)
  } else {
    setIfPresent(ratioMap, name, data.ratio)
    setIfPresent(cacheMap, name, data.cacheRatio)
    setIfPresent(createCacheMap, name, data.createCacheRatio)
    setIfPresent(completionMap, name, data.completionRatio)
    setIfPresent(imageMap, name, data.imageRatio)
    setIfPresent(audioMap, name, data.audioRatio)
    setIfPresent(audioCompletionMap, name, data.audioCompletionRatio)
  }

  return [
    serializeIfChanged('ModelPrice', settings.ModelPrice, priceMap),
    serializeIfChanged('ModelRatio', settings.ModelRatio, ratioMap),
    serializeIfChanged('CacheRatio', settings.CacheRatio, cacheMap),
    serializeIfChanged(
      'CreateCacheRatio',
      settings.CreateCacheRatio,
      createCacheMap
    ),
    serializeIfChanged(
      'CompletionRatio',
      settings.CompletionRatio,
      completionMap
    ),
    serializeIfChanged('ImageRatio', settings.ImageRatio, imageMap),
    serializeIfChanged('AudioRatio', settings.AudioRatio, audioMap),
    serializeIfChanged(
      'AudioCompletionRatio',
      settings.AudioCompletionRatio,
      audioCompletionMap
    ),
    serializeIfChanged(
      'billing_setting.billing_mode',
      settings['billing_setting.billing_mode'],
      billingModeMap
    ),
    serializeIfChanged(
      'billing_setting.billing_expr',
      settings['billing_setting.billing_expr'],
      billingExprMap
    ),
    serializeIfChanged('VideoPrice', settings.VideoPrice, videoPriceMap),
    serializeIfChanged('ImagePrice', settings.ImagePrice, imagePriceMap),
  ].filter((update): update is ModelPricingOptionUpdate => update !== null)
}

export function buildModelPricingRenameUpdates(
  settings: ModelPricingSettings,
  oldName: string,
  newName: string
): ModelPricingOptionUpdate[] {
  const from = oldName.trim()
  const to = newName.trim()
  if (!from || !to || from === to) return []

  const maps: Array<[string, Record<string, unknown>]> = [
    ['ModelPrice', parseNumberMap(settings.ModelPrice)],
    ['ModelRatio', parseNumberMap(settings.ModelRatio)],
    ['CacheRatio', parseNumberMap(settings.CacheRatio)],
    ['CreateCacheRatio', parseNumberMap(settings.CreateCacheRatio)],
    ['CompletionRatio', parseNumberMap(settings.CompletionRatio)],
    ['ImageRatio', parseNumberMap(settings.ImageRatio)],
    ['AudioRatio', parseNumberMap(settings.AudioRatio)],
    ['AudioCompletionRatio', parseNumberMap(settings.AudioCompletionRatio)],
    [
      'billing_setting.billing_mode',
      parseModeMap(settings['billing_setting.billing_mode']),
    ],
    [
      'billing_setting.billing_expr',
      parseExprMap(settings['billing_setting.billing_expr']),
    ],
    ['VideoPrice', parseVideoPriceMap(settings.VideoPrice)],
    ['ImagePrice', parseImagePriceMap(settings.ImagePrice)],
  ]

  const updates: ModelPricingOptionUpdate[] = []
  const currentByKey: Record<string, string> = {
    ModelPrice: settings.ModelPrice,
    ModelRatio: settings.ModelRatio,
    CacheRatio: settings.CacheRatio,
    CreateCacheRatio: settings.CreateCacheRatio,
    CompletionRatio: settings.CompletionRatio,
    ImageRatio: settings.ImageRatio,
    AudioRatio: settings.AudioRatio,
    AudioCompletionRatio: settings.AudioCompletionRatio,
    'billing_setting.billing_mode': settings['billing_setting.billing_mode'],
    'billing_setting.billing_expr': settings['billing_setting.billing_expr'],
    VideoPrice: settings.VideoPrice,
    ImagePrice: settings.ImagePrice,
  }

  for (const [key, map] of maps) {
    if (!(from in map)) continue
    map[to] = map[from]
    delete map[from]
    const update = serializeIfChanged(key, currentByKey[key], map)
    if (update) updates.push(update)
  }

  return updates
}
