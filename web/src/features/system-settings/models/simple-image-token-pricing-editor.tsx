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
import { useTranslation } from 'react-i18next'

import { Field, FieldLabel } from '@/components/ui/field'
import { useBillingCurrency } from '@/lib/currency'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import { PriceInput } from './model-pricing-inputs'
import type { SimpleImageTokenPricing } from './model-pricing-simple'

type PriceField = keyof Omit<SimpleImageTokenPricing, 'label'>

const PRICE_FIELDS: Array<{
  field: PriceField
  labelKey: string
  placeholderUsd: number
}> = [
  { field: 'inputPrice', labelKey: 'Input price', placeholderUsd: 5 },
  { field: 'outputPrice', labelKey: 'Completion price', placeholderUsd: 0 },
  {
    field: 'cacheReadPrice',
    labelKey: 'Cache read price',
    placeholderUsd: 1.25,
  },
  {
    field: 'cacheWritePrice',
    labelKey: 'Cache write price',
    placeholderUsd: 1.25,
  },
  {
    field: 'cacheWrite1hPrice',
    labelKey: '1h cache write price',
    placeholderUsd: 2,
  },
  {
    field: 'imageInputPrice',
    labelKey: 'Image input price',
    placeholderUsd: 8,
  },
  {
    field: 'imageOutputPrice',
    labelKey: 'Image output price',
    placeholderUsd: 30,
  },
]

type SimpleImageTokenPricingEditorProps = {
  value: SimpleImageTokenPricing
  onChange: (value: SimpleImageTokenPricing) => void
}

export function SimpleImageTokenPricingEditor(
  props: SimpleImageTokenPricingEditorProps
) {
  const { t } = useTranslation()
  const { symbol: currencySymbol } = useBillingCurrency()

  return (
    <div className='space-y-3'>
      <div className='flex items-start justify-between gap-3'>
        <div>
          <h4 className='text-sm font-semibold'>{t('Image token pricing')}</h4>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Billed by tokens: text input/output, cache, and image input/output tokens.'
            )}
          </p>
        </div>
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
          {t('{{symbol}}/1M tokens', { symbol: currencySymbol })}
        </span>
      </div>
      <div className='grid gap-3 sm:grid-cols-2'>
        {PRICE_FIELDS.map((item) => (
          <Field key={item.field} className='gap-1.5'>
            <FieldLabel>{t(item.labelKey)}</FieldLabel>
            <PriceInput
              value={props.value[item.field]}
              placeholder={usdPriceToDisplay(item.placeholderUsd)}
              onChange={(value) => {
                if (numericDraftRegex.test(value)) {
                  props.onChange({ ...props.value, [item.field]: value })
                }
              }}
            />
          </Field>
        ))}
      </div>
    </div>
  )
}
