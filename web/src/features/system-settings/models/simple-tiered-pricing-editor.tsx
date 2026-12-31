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
import { nanoid } from 'nanoid'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useBillingCurrency } from '@/lib/currency'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import { LabeledPriceInput } from './model-pricing-inputs'
import type { SimpleTokenTier } from './model-pricing-simple'

type SimpleTieredPricingEditorProps = {
  tiers: SimpleTokenTier[]
  onChange: (tiers: SimpleTokenTier[]) => void
}

type TierPriceField = Exclude<keyof SimpleTokenTier, 'id' | 'label' | 'maxLen'>

const PRICE_FIELDS: Array<{
  field: TierPriceField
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

export function SimpleTieredPricingEditor(
  props: SimpleTieredPricingEditorProps
) {
  const { t } = useTranslation()
  const { symbol: currencySymbol } = useBillingCurrency()

  const updateTier = (index: number, patch: Partial<SimpleTokenTier>) => {
    props.onChange(
      props.tiers.map((tier, tierIndex) =>
        tierIndex === index ? { ...tier, ...patch } : tier
      )
    )
  }

  const addTier = () => {
    const last = props.tiers.at(-1)
    if (!last) return
    const previousLimit = Number(props.tiers.at(-2)?.maxLen || 0)
    const nextLimit = String(
      previousLimit > 0 ? previousLimit + 128000 : 128000
    )
    const labels = new Set(props.tiers.map((tier) => tier.label))
    let suffix = props.tiers.length
    while (labels.has(`tier_${suffix}`)) suffix++
    const nextTier: SimpleTokenTier = {
      ...last,
      id: nanoid(),
      label: `tier_${suffix}`,
      maxLen: nextLimit,
    }
    const nextTiers = [...props.tiers]
    nextTiers.splice(props.tiers.length - 1, 0, nextTier)
    props.onChange(nextTiers)
  }

  const removeTier = (index: number) => {
    if (props.tiers.length <= 2) return
    const nextTiers = props.tiers.filter((_, tierIndex) => tierIndex !== index)
    const last = nextTiers.at(-1)
    if (last) nextTiers[nextTiers.length - 1] = { ...last, maxLen: '' }
    props.onChange(nextTiers)
  }

  return (
    <div className='space-y-3'>
      <div className='flex items-center justify-between gap-3'>
        <div>
          <h4 className='text-sm font-semibold'>
            {t('Tiered by input length')}
          </h4>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Each tier applies when the full input length is at most its limit.'
            )}
          </p>
        </div>
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
          {t('{{symbol}}/1M tokens', { symbol: currencySymbol })}
        </span>
      </div>

      {props.tiers.map((tier, index) => {
        const isLast = index === props.tiers.length - 1
        return (
          <div key={tier.id} className='space-y-3 rounded-lg border p-3'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex flex-wrap items-center gap-2'>
                <Badge variant='outline'>
                  {t('Tier')} {index + 1}
                </Badge>
                {isLast ? (
                  <div className='flex items-center gap-2'>
                    <span className='text-muted-foreground text-xs'>
                      {t('Fallback tier')}
                    </span>
                    {props.tiers[index - 1]?.maxLen && (
                      <span className='font-mono text-sm'>
                        len &gt; {props.tiers[index - 1]?.maxLen}
                      </span>
                    )}
                  </div>
                ) : (
                  <div className='flex items-center gap-1.5 text-sm'>
                    <span className='font-mono'>len ≤</span>
                    <Input
                      value={tier.maxLen}
                      onChange={(event) => {
                        const value = event.target.value.trim()
                        if (value === '' || numericDraftRegex.test(value)) {
                          updateTier(index, { maxLen: value })
                        }
                      }}
                      inputMode='numeric'
                      placeholder='200000'
                      className='h-7 w-32 font-mono'
                      aria-label={t('Input length limit')}
                    />
                  </div>
                )}
              </div>
              <Button
                type='button'
                variant='ghost'
                size='icon'
                onClick={() => removeTier(index)}
                disabled={props.tiers.length <= 2}
                aria-label={t('Remove tier')}
              >
                <Trash2 className='text-destructive h-4 w-4' />
              </Button>
            </div>

            <div className='grid gap-3 sm:grid-cols-2'>
              {PRICE_FIELDS.map((item) => (
                <LabeledPriceInput
                  key={item.field}
                  label={t(item.labelKey)}
                  value={tier[item.field]}
                  placeholder={usdPriceToDisplay(item.placeholderUsd)}
                  onChange={(value) => {
                    if (numericDraftRegex.test(value)) {
                      updateTier(index, { [item.field]: value })
                    }
                  }}
                />
              ))}
            </div>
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
