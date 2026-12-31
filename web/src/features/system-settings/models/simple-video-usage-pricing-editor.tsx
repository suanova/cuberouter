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
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import type { BillingUsageSchema } from '@/features/pricing/types'
import { useBillingCurrency } from '@/lib/currency'

import { numericDraftRegex, usdPriceToDisplay } from './model-pricing-core'
import {
  getSimpleVideoUsageEnumLabelKey,
  getSimpleVideoUsageFieldLabelKey,
  type SimpleVideoUsagePricing,
  type SimpleVideoUsageTier,
} from './model-pricing-simple'

type SimpleVideoUsagePricingEditorProps = {
  value: SimpleVideoUsagePricing
  schema: BillingUsageSchema
  onChange: (value: SimpleVideoUsagePricing) => void
}

export function SimpleVideoUsagePricingEditor(
  props: SimpleVideoUsagePricingEditorProps
) {
  const { t } = useTranslation()
  const { symbol: currencySymbol } = useBillingCurrency()

  const updatePrice = (
    tier: SimpleVideoUsageTier,
    field: string,
    value: string
  ) => {
    props.onChange({
      ...props.value,
      tiers: props.value.tiers.map((item) =>
        item.id === tier.id
          ? { ...item, prices: { ...item.prices, [field]: value } }
          : item
      ),
    })
  }

  const getUnitText = (field: string) => {
    const unit = props.schema[field]?.unit
    if (unit === 'second') return `${currencySymbol}/${t('second')}`
    if (field === 'input_images') return `${currencySymbol}/${t('image')}`
    return `${currencySymbol}/${t('unit')}`
  }

  const getPlaceholder = (field: string) => {
    const unit = props.schema[field]?.unit
    return usdPriceToDisplay(unit === 'second' ? 0.4 : 0.03)
  }

  const priceInput = (tier: SimpleVideoUsageTier, field: string) => (
    <InputGroup className='h-8 min-w-28'>
      <InputGroupAddon>{currencySymbol}</InputGroupAddon>
      <InputGroupInput
        inputMode='decimal'
        value={tier.prices[field] ?? ''}
        placeholder={getPlaceholder(field)}
        onChange={(event) => {
          const value = event.target.value
          if (numericDraftRegex.test(value)) {
            updatePrice(tier, field, value)
          }
        }}
        aria-label={`${t(getSimpleVideoUsageFieldLabelKey(field))}: ${tier.id}`}
      />
    </InputGroup>
  )

  return (
    <div className='space-y-3'>
      <div className='flex items-start justify-between gap-3'>
        <div>
          <h4 className='text-sm font-semibold'>{t('Usage-based pricing')}</h4>
          <p className='text-muted-foreground text-xs'>
            {t('Charged by actual usage such as seconds and image inputs.')}
          </p>
        </div>
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
          {t('Unit prices in {{symbol}}', { symbol: currencySymbol })}
        </span>
      </div>

      {props.value.enumFields.length > 0 ? (
        <>
          <p className='text-muted-foreground text-xs'>
            {t('Each row prices one combination of {{fields}}.', {
              fields: props.value.enumFields
                .map((field) => t(getSimpleVideoUsageEnumLabelKey(field)))
                .join(', '),
            })}
          </p>
          <div className='overflow-x-auto rounded-lg border'>
            <Table className='min-w-max'>
              <TableHeader>
                <TableRow>
                  {props.value.enumFields.map((field) => (
                    <TableHead key={field} scope='col'>
                      {t(getSimpleVideoUsageEnumLabelKey(field))}
                    </TableHead>
                  ))}
                  {props.value.usageFields.map((field) => (
                    <TableHead key={field} scope='col' className='min-w-36'>
                      <div className='flex flex-col gap-0.5'>
                        <span>
                          {t(getSimpleVideoUsageFieldLabelKey(field))}
                        </span>
                        <span className='text-muted-foreground text-[11px] font-normal'>
                          {getUnitText(field)}
                        </span>
                      </div>
                    </TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {props.value.tiers.map((tier) => (
                  <TableRow key={tier.id}>
                    {props.value.enumFields.map((field) => (
                      <TableCell key={field}>
                        <code>{tier.conditions[field] ?? ''}</code>
                      </TableCell>
                    ))}
                    {props.value.usageFields.map((field) => (
                      <TableCell key={field}>
                        {priceInput(tier, field)}
                      </TableCell>
                    ))}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </>
      ) : (
        <div className='grid gap-3 sm:grid-cols-2'>
          {props.value.usageFields.map((field) => {
            const tier = props.value.tiers[0]
            if (!tier) return null
            return (
              <Field key={field} className='gap-1.5'>
                <FieldLabel className='flex items-center justify-between gap-2'>
                  <span>{t(getSimpleVideoUsageFieldLabelKey(field))}</span>
                  <span className='text-muted-foreground text-xs font-normal'>
                    {getUnitText(field)}
                  </span>
                </FieldLabel>
                {priceInput(tier, field)}
              </Field>
            )
          })}
        </div>
      )}
    </div>
  )
}
