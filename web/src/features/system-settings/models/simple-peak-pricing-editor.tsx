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
import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { COMMON_TIMEZONES } from '@/features/pricing/lib/billing-expr'
import { useBillingCurrency } from '@/lib/currency'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import { PriceInput } from './model-pricing-inputs'
import type {
  PeakTimeWindow,
  SimplePeakPricing,
  SimpleTokenPrices,
} from './model-pricing-simple'

const PRICE_FIELDS: Array<{
  field: keyof SimpleTokenPrices
  labelKey: string
  placeholderUsd: number
}> = [
  { field: 'inputPrice', labelKey: 'Input price', placeholderUsd: 3 },
  { field: 'outputPrice', labelKey: 'Completion price', placeholderUsd: 15 },
  {
    field: 'cacheReadPrice',
    labelKey: 'Cache read price',
    placeholderUsd: 0.3,
  },
  {
    field: 'cacheWritePrice',
    labelKey: 'Cache write price',
    placeholderUsd: 3.75,
  },
  {
    field: 'cacheWrite1hPrice',
    labelKey: '1h cache write price',
    placeholderUsd: 6,
  },
]

type PriceCardProps = {
  title: string
  prices: SimpleTokenPrices
  onChange: (prices: SimpleTokenPrices) => void
}

function PriceCard(props: PriceCardProps) {
  const { t } = useTranslation()

  return (
    <div className='space-y-3 rounded-lg border p-3'>
      <h5 className='text-sm font-medium'>{props.title}</h5>
      <div className='grid gap-3 sm:grid-cols-2'>
        {PRICE_FIELDS.map((item) => (
          <Field key={item.field} className='gap-1.5'>
            <FieldLabel>{t(item.labelKey)}</FieldLabel>
            <PriceInput
              value={props.prices[item.field]}
              placeholder={usdPriceToDisplay(item.placeholderUsd)}
              onChange={(value) => {
                if (numericDraftRegex.test(value)) {
                  props.onChange({ ...props.prices, [item.field]: value })
                }
              }}
            />
          </Field>
        ))}
      </div>
    </div>
  )
}

type SimplePeakPricingEditorProps = {
  value: SimplePeakPricing
  onChange: (value: SimplePeakPricing) => void
}

export function SimplePeakPricingEditor(props: SimplePeakPricingEditorProps) {
  const { t } = useTranslation()
  const { symbol: currencySymbol } = useBillingCurrency()

  const updateWindow = (index: number, patch: Partial<PeakTimeWindow>) => {
    props.onChange({
      ...props.value,
      windows: props.value.windows.map((window, windowIndex) =>
        windowIndex === index ? { ...window, ...patch } : window
      ),
    })
  }

  const addWindow = () => {
    const last = props.value.windows.at(-1)
    const start = last ? Math.min(Number(last.end) || 0, 23) : 9
    const end = Math.min(start + 2, 24)
    props.onChange({
      ...props.value,
      windows: [
        ...props.value.windows,
        {
          id: `window-${Date.now()}`,
          start: String(start),
          end: String(end),
        },
      ],
    })
  }

  const removeWindow = (index: number) => {
    if (props.value.windows.length <= 1) return
    props.onChange({
      ...props.value,
      windows: props.value.windows.filter(
        (_, windowIndex) => windowIndex !== index
      ),
    })
  }

  return (
    <div className='space-y-4'>
      <div className='flex items-start justify-between gap-3'>
        <div>
          <h4 className='text-sm font-semibold'>
            {t('Peak / off-peak pricing')}
          </h4>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Peak hours use the peak price; all other times use the off-peak price.'
            )}
          </p>
        </div>
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
          {t('{{symbol}}/1M tokens', { symbol: currencySymbol })}
        </span>
      </div>

      <div className='space-y-3 rounded-lg border p-3'>
        <div className='grid gap-3 sm:grid-cols-2'>
          <Field className='gap-1.5'>
            <FieldLabel>{t('Timezone')}</FieldLabel>
            <Select
              items={COMMON_TIMEZONES}
              value={props.value.timezone}
              onValueChange={(value) => {
                if (value) props.onChange({ ...props.value, timezone: value })
              }}
            >
              <SelectTrigger size='sm' className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {COMMON_TIMEZONES.map((timezone) => (
                    <SelectItem key={timezone.value} value={timezone.value}>
                      {timezone.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>

          <Field className='gap-1.5'>
            <FieldLabel>{t('Peak days')}</FieldLabel>
            <RadioGroup
              value={props.value.weekdaysOnly ? 'weekdays' : 'everyday'}
              onValueChange={(value) =>
                props.onChange({
                  ...props.value,
                  weekdaysOnly: value === 'weekdays',
                })
              }
              className='flex h-8 flex-wrap items-center gap-4'
            >
              <div className='flex items-center gap-2'>
                <RadioGroupItem value='everyday' id='peak-days-everyday' />
                <Label htmlFor='peak-days-everyday' className='font-normal'>
                  {t('Every day')}
                </Label>
              </div>
              <div className='flex items-center gap-2'>
                <RadioGroupItem value='weekdays' id='peak-days-weekdays' />
                <Label htmlFor='peak-days-weekdays' className='font-normal'>
                  {t('Weekdays (Mon–Fri)')}
                </Label>
              </div>
            </RadioGroup>
          </Field>
        </div>

        <div className='space-y-2'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-sm font-medium'>
              {t('Peak time windows')}
            </span>
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='h-8'
              onClick={addWindow}
            >
              <Plus className='mr-1 h-4 w-4' />
              {t('Add time window')}
            </Button>
          </div>
          <FieldDescription>
            {t('Time windows cannot cross midnight.')}
          </FieldDescription>
          {props.value.windows.map((window, index) => (
            <div key={window.id} className='flex flex-wrap items-end gap-2'>
              <Field className='w-28 gap-1'>
                <FieldLabel className='text-xs'>{t('Start hour')}</FieldLabel>
                <Input
                  value={window.start}
                  inputMode='numeric'
                  onChange={(event) => {
                    const value = event.target.value.trim()
                    if (/^\d*$/.test(value)) {
                      updateWindow(index, { start: value })
                    }
                  }}
                  aria-label={t('Start hour')}
                />
              </Field>
              <Field className='w-28 gap-1'>
                <FieldLabel className='text-xs'>{t('End hour')}</FieldLabel>
                <Input
                  value={window.end}
                  inputMode='numeric'
                  onChange={(event) => {
                    const value = event.target.value.trim()
                    if (/^\d*$/.test(value)) {
                      updateWindow(index, { end: value })
                    }
                  }}
                  aria-label={t('End hour')}
                />
              </Field>
              <Button
                type='button'
                variant='ghost'
                size='icon'
                className='mb-0.5'
                onClick={() => removeWindow(index)}
                disabled={props.value.windows.length <= 1}
                aria-label={t('Remove time window')}
              >
                <Trash2 className='text-destructive h-4 w-4' />
              </Button>
            </div>
          ))}
        </div>
      </div>

      <PriceCard
        title={t('Peak prices')}
        prices={props.value.peakPrices}
        onChange={(prices) =>
          props.onChange({ ...props.value, peakPrices: prices })
        }
      />
      <PriceCard
        title={t('Off-peak prices')}
        prices={props.value.offPeakPrices}
        onChange={(prices) =>
          props.onChange({ ...props.value, offPeakPrices: prices })
        }
      />
    </div>
  )
}
