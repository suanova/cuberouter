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

import { isAxiosError } from 'axios'
import {
  forwardRef,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import type { ModelRatioData } from '@/features/system-settings/models/model-pricing-core'
import {
  ModelPricingSheet,
  type ModelPricingEditorPanelHandle,
} from '@/features/system-settings/models/model-pricing-sheet'
import {
  getPriceDetail,
  getPriceSummary,
} from '@/features/system-settings/models/model-pricing-snapshots'
import {
  mediaRemovalNotice,
  pricingValues,
  useModelPricing,
} from '@/features/system-settings/models/model-pricing-store'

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
  const { query, saved, update } = useModelPricing(props.modelName)
  const editor = useRef<ModelPricingEditorPanelHandle>(null)
  const [draft, setDraft] = useState<ModelRatioData | null>(null)
  const [conflict, setConflict] = useState(false)
  function clearDraft() {
    setDraft(null)
    setConflict(false)
    props.onDirty(false)
  }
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
        clearDraft()
        props.onSaved()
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
      if (query.data) {
        const notice = mediaRemovalNotice(query.data, pricingValues(next), t)
        if (notice) lines.push(notice)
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

  // Removing an override changes the rate on the next ordinary save. The
  // server snapshot still includes that override until the draft is saved.
  const removedCompletionRatio =
    draft?.billingMode === 'per-token' &&
    !draft.completionRatio &&
    query.data.values.CompletionRatio != null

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
          effectiveCompletionRatio={
            removedCompletionRatio
              ? undefined
              : query.data.effectiveCompletionRatio
          }
          onSave={applyPrice}
          saveLabel={t('Apply to draft')}
        />
      )}
    </div>
  )
})
