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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  combineBillingExpr,
  splitBillingExprAndRequestRules,
} from '@/features/pricing/lib/billing-expr'
import type { ImagePriceTable, VideoPriceTable } from '@/features/pricing/types'
import {
  getInitialPricingMode,
  toNumberOrNull,
  type ModelRatioData,
} from '@/features/system-settings/models/model-pricing-core'
import { api } from '@/lib/api'

const path = '/api/option/model-pricing'
const ratioFields = {
  ratio: 'ModelRatio',
  completionRatio: 'CompletionRatio',
  cacheRatio: 'CacheRatio',
  createCacheRatio: 'CreateCacheRatio',
  imageRatio: 'ImageRatio',
  audioRatio: 'AudioRatio',
  audioCompletionRatio: 'AudioCompletionRatio',
} as const

type RatioField = keyof typeof ratioFields
type PricingValues = Partial<
  Record<(typeof ratioFields)[RatioField], number>
> & {
  ModelPrice?: number
  VideoPrice?: VideoPriceTable
  ImagePrice?: ImagePriceTable
  'billing_setting.billing_mode'?: string
  'billing_setting.billing_expr'?: string
}

type PricingSnapshot = {
  name: string
  version: string
  billingKey: string
  lockedCompletionRatio?: number
  effectiveCompletionRatio?: number
  values: PricingValues
}

type PricingResponse = {
  success: boolean
  message?: string
  data?: PricingSnapshot
}

function pricingDraft(snapshot: PricingSnapshot): ModelRatioData {
  const values = snapshot.values
  const draft: ModelRatioData = {
    name: snapshot.name,
    price: values.ModelPrice?.toString(),
    videoPrices: values.VideoPrice,
    imagePrices: values.ImagePrice,
    ...splitBillingExprAndRequestRules(
      values['billing_setting.billing_expr'] ?? ''
    ),
  }
  for (const field of Object.keys(ratioFields) as RatioField[]) {
    draft[field] = values[ratioFields[field]]?.toString()
  }
  if (snapshot.lockedCompletionRatio != null) {
    draft.completionRatio = snapshot.lockedCompletionRatio.toString()
  }
  draft.billingMode =
    values['billing_setting.billing_mode'] === 'tiered_expr'
      ? 'tiered_expr'
      : getInitialPricingMode(draft)
  return draft
}

// Send only the active mode. Inactive tab fields cannot silently replace a
// deliberate mode switch, and an explicit zero stays distinct from a blank.
export function pricingValues(draft: ModelRatioData): PricingValues {
  switch (draft.billingMode) {
    case 'tiered_expr':
      return {
        'billing_setting.billing_mode': 'tiered_expr',
        'billing_setting.billing_expr': combineBillingExpr(
          draft.billingExpr ?? '',
          draft.requestRuleExpr ?? ''
        ),
      }
    case 'video-per-second':
      return { VideoPrice: draft.videoPrices }
    case 'image-per-image':
      return { ImagePrice: draft.imagePrices }
    case 'per-request':
      return { ModelPrice: toNumberOrNull(draft.price) ?? undefined }
    default: {
      const values: PricingValues = {}
      for (const field of Object.keys(ratioFields) as RatioField[]) {
        const n = toNumberOrNull(draft[field])
        if (n !== null) values[ratioFields[field]] = n
      }
      return values
    }
  }
}

// A price table replaces a mode, not just the submitted field. Mirror
// ModelPricing.entryName and UpdateModelPricing for both save dialogs.
export function mediaRemovalNotice(
  current: PricingSnapshot,
  next: PricingValues,
  t: TFunction
): string {
  const old = current.values
  const media = Boolean(next.VideoPrice || next.ImagePrice)
  if (!media && !old.VideoPrice && !old.ImagePrice) return ''

  const removed: string[] = []
  if (old.VideoPrice && !next.VideoPrice) removed.push(t('Video pricing'))
  if (old.ImagePrice && !next.ImagePrice) removed.push(t('Price per image'))

  // Expressions keep fallback prices. Exact media tables do not replace
  // base rates that are shared with other variants of the model.
  if (!next['billing_setting.billing_expr']) {
    if (
      old['billing_setting.billing_expr'] ||
      old['billing_setting.billing_mode'] === 'tiered_expr'
    ) {
      removed.push(t('Custom pricing'))
    }
    if (!media || current.billingKey === current.name) {
      if (old.ModelPrice != null && next.ModelPrice == null) {
        removed.push(t('Per-request'))
      }
      if (old.ModelRatio != null && next.ModelRatio == null) {
        removed.push(t('Input price'))
      }
      if (
        old.CompletionRatio != null &&
        next.CompletionRatio == null &&
        !(current.lockedCompletionRatio != null && next.ModelRatio != null)
      ) {
        removed.push(t('Completion price'))
      }
      if (old.AudioRatio != null && next.AudioRatio == null) {
        removed.push(t('Audio input price'))
      }
      if (
        old.AudioCompletionRatio != null &&
        next.AudioCompletionRatio == null
      ) {
        removed.push(t('Audio output price'))
      }
    }
    if (old.CacheRatio != null && next.CacheRatio == null) {
      removed.push(t('Cache read price'))
    }
    if (old.CreateCacheRatio != null && next.CreateCacheRatio == null) {
      removed.push(t('Cache write price'))
    }
    if (old.ImageRatio != null && next.ImageRatio == null) {
      removed.push(t('Image input price'))
    }
  }
  if (!removed.length) return ''
  return t('Saving will remove {{prices}} for {{model}}.', {
    prices: removed.join(' · '),
    model: current.name,
  })
}

export function useModelPricing(modelName: string) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const key = ['model-pricing', modelName]
  const query = useQuery({
    queryKey: key,
    queryFn: async () => {
      const { data } = await api.get<PricingResponse>(path, {
        params: { model: modelName },
      })
      if (!data.success || !data.data || data.data.name !== modelName) {
        throw new Error(data.message || t('Loading failed'))
      }
      return data.data
    },
    enabled: Boolean(modelName),
    meta: { errorPolicy: 'local' },
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    gcTime: 0,
    retry: false,
  })
  const saved = useMemo(
    () => query.data && pricingDraft(query.data),
    [query.data]
  )
  const update = useMutation({
    mutationFn: async (values: PricingValues) => {
      const { data } = await api.put<PricingResponse>(
        path,
        { name: modelName, version: query.data?.version, values },
        { skipErrorHandler: true, skipBusinessError: true }
      )
      if (!data.success || !data.data || data.data.name !== modelName) {
        throw new Error(data.message || t('Invalid model pricing'))
      }
      return data.data
    },
    onSuccess: (result) => {
      queryClient.setQueryData(key, result)
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
      void queryClient.invalidateQueries({ queryKey: ['pricing'] })
    },
  })

  return { query, saved, update }
}
