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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { useBillingCurrency } from '@/lib/currency'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import type { SimpleImagePixelTier } from './model-pricing-simple'

type SimpleImagePixelPricingEditorProps = {
  tiers: SimpleImagePixelTier[]
  onChange: (tiers: SimpleImagePixelTier[]) => void
}

export function SimpleImagePixelPricingEditor(
  props: SimpleImagePixelPricingEditorProps
) {
  const { t } = useTranslation()
  const id = useId()
  const { symbol: currencySymbol } = useBillingCurrency()

  const updateTier = (index: number, patch: Partial<SimpleImagePixelTier>) => {
    props.onChange(
      props.tiers.map((tier, tierIndex) =>
        tierIndex === index ? { ...tier, ...patch } : tier
      )
    )
  }

  const addTier = () => {
    if (props.tiers.length === 0) {
      props.onChange([
        { id: `tier-${Date.now()}-0`, maxMp: '2.61', price: '' },
        { id: `tier-${Date.now()}-1`, maxMp: '', price: '' },
      ])
      return
    }
    if (props.tiers.length === 1) {
      const only = props.tiers[0]
      props.onChange([
        { ...only, maxMp: '2.61' },
        { id: `tier-${Date.now()}`, maxMp: '', price: only.price },
      ])
      return
    }
    const last = props.tiers.at(-1)
    const previous = props.tiers.at(-2)
    if (!last) return
    const nextMp = String(Number(previous?.maxMp || 0) + 2)
    const nextTiers = [...props.tiers]
    nextTiers.splice(props.tiers.length - 1, 0, {
      id: `tier-${Date.now()}`,
      maxMp: nextMp,
      price: last.price,
    })
    props.onChange(nextTiers)
  }

  const removeTier = (index: number) => {
    if (props.tiers.length <= 1) return
    const nextTiers = props.tiers
      .filter((_, tierIndex) => tierIndex !== index)
      .map((tier, tierIndex, array) =>
        tierIndex === array.length - 1 ? { ...tier, maxMp: '' } : tier
      )
    props.onChange(nextTiers)
  }

  return (
    <div className='space-y-3'>
      <div className='flex items-start justify-between gap-3'>
        <div>
          <h4 className='text-sm font-semibold'>
            {t('Tiered by output pixels')}
          </h4>
          <p className='text-muted-foreground text-xs'>
            {t('Price per image, with optional tiers by output megapixels.')}
          </p>
        </div>
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
          {t('Image price ({{symbol}}/image)', { symbol: currencySymbol })}
        </span>
      </div>

      {props.tiers.map((tier, index) => {
        const isLast = index === props.tiers.length - 1
        const single = props.tiers.length === 1
        const previousMp = props.tiers[index - 1]?.maxMp || ''
        let limitNode = (
          <span className='text-muted-foreground text-xs'>
            {t('Up to this output size')}
          </span>
        )
        if (single) {
          limitNode = (
            <span className='text-muted-foreground text-xs'>
              {t('Fixed per image')}
            </span>
          )
        } else if (isLast) {
          limitNode = (
            <span className='font-mono text-sm'>&gt; {previousMp} MP</span>
          )
        }
        return (
          <div
            key={tier.id}
            className='flex flex-wrap items-end gap-3 rounded-lg border p-3'
          >
            <div className='flex min-w-[180px] flex-1 flex-col gap-1.5'>
              <div className='flex items-center gap-2'>
                <Badge variant='outline'>
                  {t('Tier')} {index + 1}
                </Badge>
                {limitNode}
              </div>
              {!single && !isLast && (
                <Field className='gap-1'>
                  <FieldLabel
                    htmlFor={`${id}-limit-${tier.id}`}
                    className='text-xs'
                  >
                    {t('Output size limit (MP)')}
                  </FieldLabel>
                  <Input
                    id={`${id}-limit-${tier.id}`}
                    value={tier.maxMp}
                    inputMode='decimal'
                    placeholder='2.61'
                    className='h-8 w-32 font-mono'
                    onChange={(event) => {
                      const value = event.target.value.trim()
                      if (value === '' || numericDraftRegex.test(value)) {
                        updateTier(index, { maxMp: value })
                      }
                    }}
                  />
                </Field>
              )}
            </div>

            <Field className='w-44 gap-1'>
              <FieldLabel
                htmlFor={`${id}-price-${tier.id}`}
                className='text-xs'
              >
                {t('Price per image')}
              </FieldLabel>
              <InputGroup>
                <InputGroupAddon>{currencySymbol}</InputGroupAddon>
                <InputGroupInput
                  inputMode='decimal'
                  id={`${id}-price-${tier.id}`}
                  value={tier.price}
                  placeholder={usdPriceToDisplay(0.02)}
                  onChange={(event) => {
                    const value = event.target.value
                    if (numericDraftRegex.test(value)) {
                      updateTier(index, { price: value })
                    }
                  }}
                />
              </InputGroup>
            </Field>

            <Button
              type='button'
              variant='ghost'
              size='icon'
              className='mb-1'
              onClick={() => removeTier(index)}
              disabled={single}
              aria-label={t('Remove tier')}
            >
              <Trash2 className='text-destructive h-4 w-4' />
            </Button>
          </div>
        )
      })}

      <Button
        type='button'
        variant='outline'
        size='sm'
        className='w-fit'
        onClick={addTier}
      >
        <Plus className='mr-1 h-4 w-4' />
        {t('Add tier')}
      </Button>
    </div>
  )
}
