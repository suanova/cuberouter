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
import { isAxiosError } from 'axios'
import {
  forwardRef,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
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
import {
  ModelPricingSheet,
  type ModelPricingEditorPanelHandle,
} from '@/features/system-settings/models/model-pricing-sheet'
import {
  getPriceDetail,
  getPriceSummary,
} from '@/features/system-settings/models/model-pricing-snapshots'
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
function pricingValues(draft: ModelRatioData): PricingValues {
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

export type PricingSectionHandle = {
  save: () => Promise<void>
  preview: () => string[]
}

type PricingSectionProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  modelName: string
  onDirty: (dirty: boolean) => void
  onState: (label: string) => void
  onSaved: () => void
}

export const PricingSection = forwardRef<
  PricingSectionHandle,
  PricingSectionProps
>(function PricingSection(props, ref) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const key = ['model-pricing', props.modelName]
  const editor = useRef<ModelPricingEditorPanelHandle>(null)
  const [draft, setDraft] = useState<ModelRatioData | null>(null)
  const [conflict, setConflict] = useState(false)
  function clearDraft() {
    setDraft(null)
    setConflict(false)
    props.onDirty(false)
  }
  const query = useQuery({
    queryKey: key,
    queryFn: async () => {
      const { data } = await api.get<PricingResponse>(path, {
        params: { model: props.modelName },
      })
      if (!data.success || !data.data) {
        throw new Error(data.message || t('Loading failed'))
      }
      return data.data
    },
    enabled: Boolean(props.modelName),
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    gcTime: 0,
    retry: false,
  })
  const saved = useMemo(
    () => query.data && pricingDraft(query.data),
    [query.data]
  )
  const state = saved
    ? getPriceSummary({ ...saved, hasConflict: false }, t, true)
    : t(query.isError ? 'Loading failed' : 'Loading...')
  const label = draft
    ? getPriceSummary({ ...draft, hasConflict: false }, t, true)
    : state
  const reportState = useEffectEvent(props.onState)
  useEffect(() => {
    reportState(label)
  }, [label])

  const update = useMutation({
    mutationFn: async (values: PricingValues) => {
      const { data } = await api.put<PricingResponse>(
        path,
        { name: props.modelName, version: query.data?.version, values },
        { skipErrorHandler: true, skipBusinessError: true }
      )
      if (!data.success || !data.data) {
        throw new Error(data.message || t('Invalid model pricing'))
      }
      return data.data
    },
    onSuccess: (result) => {
      queryClient.setQueryData(key, result)
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
      void queryClient.invalidateQueries({ queryKey: ['pricing'] })
      clearDraft()
      props.onSaved()
    },
  })

  async function applyPrice() {
    const committed = await editor.current?.commitDraft()
    if (!committed || !saved || committed.name !== props.modelName) return
    const values = pricingValues(committed)
    if (
      (committed.billingMode === 'per-token' && values.ModelRatio == null) ||
      (committed.billingMode === 'per-request' && values.ModelPrice == null) ||
      (committed.billingMode === 'tiered_expr' &&
        !values['billing_setting.billing_expr']) ||
      (committed.billingMode === 'video-per-second' &&
        !values.VideoPrice?.rows.length) ||
      (committed.billingMode === 'image-per-image' &&
        !values.ImagePrice?.rows.length)
    ) {
      toast.error(t('Invalid model pricing'))
      return
    }

    const changed =
      JSON.stringify(values) !== JSON.stringify(pricingValues(saved))
    setDraft(changed ? committed : null)
    props.onDirty(changed)
    props.onOpenChange(false)
  }

  useImperativeHandle(ref, () => ({
    async save() {
      if (!draft) return
      if (conflict) {
        throw new Error(t('Pricing changed elsewhere. Reload before saving.'))
      }
      const values = pricingValues(draft)
      try {
        await update.mutateAsync(values)
      } catch (error) {
        if (isAxiosError(error) && error.response?.status === 409) {
          setConflict(true)
          throw new Error(t('Pricing changed elsewhere. Reload before saving.'))
        }
        throw error
      }
    },
    preview() {
      if (!draft) return []
      const next = { ...draft, hasConflict: false }
      const lines = [`${props.modelName} · ${state} → ${label}`]
      if (next.billingMode === 'per-token') lines.push(getPriceDetail(next, t))
      if (next.billingMode === 'image-per-image') {
        for (const row of next.imagePrices?.rows ?? []) {
          lines.push(`${row.resolution || row.tier} · USD ${row.price}`)
        }
      }
      if (next.billingMode === 'video-per-second') {
        for (const row of next.videoPrices?.rows ?? []) {
          lines.push(
            `${row.resolution} · USD ${row.normal_price} / ${row.off_peak_price}`
          )
        }
      }
      return lines
    },
  }))

  if (!saved || !query.data) {
    if (query.isError) {
      return (
        <div role='alert' className='flex items-center gap-2'>
          {t('Loading failed')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => void query.refetch()}
          >
            {t('Retry')}
          </Button>
        </div>
      )
    }
    return <p role='status'>{t('Loading...')}</p>
  }

  return (
    <div className='min-w-0 space-y-2 px-4 [&:has(>button)]:pb-3 [&:has(>p)]:pb-3'>
      {query.data.billingKey !== props.modelName && (
        <p className='text-muted-foreground text-xs wrap-anywhere'>
          {t('Shared billing key for base prices and ratios: {{key}}', {
            key: query.data.billingKey,
          })}
        </p>
      )}
      {draft && !conflict && (
        <Button
          type='button'
          variant='ghost'
          size='sm'
          disabled={update.isPending}
          onClick={clearDraft}
        >
          {t('Discard changes')}
        </Button>
      )}
      {conflict && (
        <div
          role='alert'
          className='text-destructive flex flex-wrap items-center gap-2 text-sm'
        >
          {t('Pricing changed elsewhere. Reload before saving.')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={query.isFetching}
            onClick={async () => {
              const result = await query.refetch()
              if (!result.isSuccess) return
              clearDraft()
            }}
          >
            {t('Discard pricing draft and reload')}
          </Button>
        </div>
      )}
      {props.open && (
        <ModelPricingSheet
          ref={editor}
          open
          onOpenChange={props.onOpenChange}
          editData={draft ?? saved}
          simplePricingOnly
          lockedCompletionRatio={query.data.lockedCompletionRatio}
          onSave={applyPrice}
          saveLabel={t('Apply to draft')}
        />
      )}
    </div>
  )
})
