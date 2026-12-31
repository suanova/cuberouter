/*
Copyright (C) 2023-2026 QuantumNous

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
import { Plus, Trash2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { getOffPeakWindowLabel } from '@/features/pricing/lib/video-price'
import type { OffPeakWindow, VideoPriceTable } from '@/features/pricing/types'
import { useBillingCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import {
  addVideoPriceRowDraft,
  rebaseVideoPriceDrafts,
  removeVideoPriceRowDraft,
  updateVideoPriceRowDraft,
  videoPriceDraftsFromTable,
  videoPriceTableFromDrafts,
  type VideoPriceRowDraft,
} from './video-price-drafts'

export type VideoPriceEditorProps = {
  modelName?: string
  table: VideoPriceTable
  simpleMode?: boolean
  offPeakWindow?: OffPeakWindow
  onChange: (table: VideoPriceTable) => void
}

function tableHasOffPeakDiscount(table: VideoPriceTable): boolean {
  return table.rows.some(
    (row) => Math.abs(row.normal_price - row.off_peak_price) > 1e-12
  )
}

export const VideoPriceEditor = function VideoPriceEditor(
  props: VideoPriceEditorProps
) {
  const { t } = useTranslation()
  const { symbol: currencySymbol, exchangeRate } = useBillingCurrency()
  const [offPeakEnabled, setOffPeakEnabled] = useState(() =>
    props.simpleMode ? tableHasOffPeakDiscount(props.table) : true
  )
  const showOffPeak = !props.simpleMode || offPeakEnabled
  const [drafts, setDrafts] = useState<VideoPriceRowDraft[]>(() => {
    const rows = videoPriceDraftsFromTable(props.table)
    // A table saved with discounts disabled has no separate off-peak draft.
    if (!showOffPeak) {
      for (const row of rows) row.offPeakPrice = ''
    }
    return rows
  })
  // 草稿按加载时的汇率换算成显示货币;汇率变化时 rebase(保留底层 USD 意图),
  // 否则后续任一行的编辑会按新汇率重换算整张旧汇率草稿,写错未编辑行的价。
  const draftRateRef = useRef(exchangeRate)

  useEffect(() => {
    const nextRate = exchangeRate
    const prevRate = draftRateRef.current
    if (nextRate === prevRate) return
    draftRateRef.current = nextRate
    setDrafts((prev) => rebaseVideoPriceDrafts(prev, prevRate, nextRate))
  }, [exchangeRate])

  const handleDraftsChange = (
    nextDrafts: VideoPriceRowDraft[],
    useOffPeak = showOffPeak
  ) => {
    setDrafts(nextDrafts)
    // Only the effective prices follow the switch. Keep the original drafts
    // available for re-enabling and for exchange-rate changes.
    const effective = useOffPeak
      ? nextDrafts
      : nextDrafts.map((row) => ({ ...row, offPeakPrice: row.normalPrice }))
    props.onChange(videoPriceTableFromDrafts(effective))
  }

  const handleRowChange = (id: string, patch: Partial<VideoPriceRowDraft>) => {
    const index = drafts.findIndex((draft) => draft.id === id)
    if (index === -1) return
    handleDraftsChange(updateVideoPriceRowDraft(drafts, index, patch))
  }

  const handleOffPeakToggle = (checked: boolean) => {
    setOffPeakEnabled(checked)
    const nextDrafts = checked
      ? drafts.map((row) => ({
          ...row,
          offPeakPrice: row.offPeakPrice || row.normalPrice,
        }))
      : drafts
    handleDraftsChange(nextDrafts, checked)
  }

  const handleAddRow = () => handleDraftsChange(addVideoPriceRowDraft(drafts))

  const handleRemoveRow = (id: string) => {
    const index = drafts.findIndex((draft) => draft.id === id)
    if (index === -1) return
    handleDraftsChange(removeVideoPriceRowDraft(drafts, index))
  }

  const windowLabel = getOffPeakWindowLabel(props.offPeakWindow)
  const offPeakWindowText = windowLabel
    ? t('Off-peak window: {{start}} - {{end}}', {
        start: windowLabel.start,
        end: windowLabel.crossesMidnight
          ? `${t('Next day')} ${windowLabel.end}`
          : windowLabel.end,
      })
    : t('No off-peak window is configured; off-peak prices will not apply.')

  const rowGridClass = cn(
    'grid items-center gap-2',
    showOffPeak
      ? 'grid-cols-[minmax(0,1fr)_minmax(100px,150px)_minmax(100px,150px)_auto]'
      : 'grid-cols-[minmax(0,1fr)_minmax(100px,150px)_auto]'
  )

  return (
    <FieldGroup className='gap-4'>
      {props.simpleMode && (
        <div className='space-y-3 rounded-lg border p-3'>
          <div className='flex items-start justify-between gap-3'>
            <div className='space-y-1'>
              <Label htmlFor='simple-video-off-peak'>
                {t('Enable off-peak price')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Charged per second of generated video, with prices by resolution.'
                )}
              </p>
            </div>
            <Switch
              id='simple-video-off-peak'
              checked={offPeakEnabled}
              onCheckedChange={handleOffPeakToggle}
              aria-label={t('Enable off-peak price')}
            />
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('When disabled, the off-peak price equals the normal price.')}
          </p>
          <div className='text-muted-foreground space-y-1 text-xs'>
            <p>{offPeakWindowText}</p>
            {windowLabel && (
              <p>
                {t(
                  'Off-peak prices apply during the global off-peak window configured in System Settings.'
                )}
              </p>
            )}
          </div>
        </div>
      )}
      <div className='space-y-2'>
        <div className={rowGridClass}>
          <span className='text-muted-foreground text-xs'>
            {t('Resolution')}
          </span>
          <span className='text-muted-foreground text-xs'>
            {t('Video price ({{symbol}}/s)', { symbol: currencySymbol })}
          </span>
          {showOffPeak && (
            <span className='text-muted-foreground text-xs'>
              {t('Off-peak price ({{symbol}}/s)', { symbol: currencySymbol })}
            </span>
          )}
          <span />
        </div>
        {drafts.map((draft) => (
          <div key={draft.id} className={rowGridClass}>
            <Input
              value={draft.resolution}
              placeholder='1080p'
              onChange={(event) =>
                handleRowChange(draft.id, { resolution: event.target.value })
              }
            />
            <InputGroup>
              <InputGroupAddon>{currencySymbol}</InputGroupAddon>
              <InputGroupInput
                inputMode='decimal'
                value={draft.normalPrice}
                placeholder={usdPriceToDisplay(0.75)}
                onChange={(event) => {
                  const value = event.target.value
                  if (numericDraftRegex.test(value)) {
                    handleRowChange(draft.id, { normalPrice: value })
                  }
                }}
              />
            </InputGroup>
            {showOffPeak && (
              <InputGroup>
                <InputGroupAddon>{currencySymbol}</InputGroupAddon>
                <InputGroupInput
                  inputMode='decimal'
                  value={draft.offPeakPrice}
                  placeholder={usdPriceToDisplay(0.375)}
                  onChange={(event) => {
                    const value = event.target.value
                    if (numericDraftRegex.test(value)) {
                      handleRowChange(draft.id, { offPeakPrice: value })
                    }
                  }}
                />
              </InputGroup>
            )}
            <Button
              variant='ghost'
              size='icon'
              onClick={() => handleRemoveRow(draft.id)}
              aria-label={t('Delete')}
            >
              <Trash2 className='text-destructive h-4 w-4' />
            </Button>
          </div>
        ))}
      </div>
      <Button
        type='button'
        variant='outline'
        size='sm'
        onClick={handleAddRow}
        className='w-fit'
      >
        <Plus data-icon='inline-start' />
        {t('Add resolution')}
      </Button>
    </FieldGroup>
  )
}
