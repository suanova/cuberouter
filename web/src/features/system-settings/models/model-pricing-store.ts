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
