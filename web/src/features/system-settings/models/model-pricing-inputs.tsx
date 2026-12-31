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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Field, FieldLabel } from '@/components/ui/field'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { Switch } from '@/components/ui/switch'
import { getBillingCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'

import {
  SettingsControlGroup,
  SettingsSwitchField,
} from '../components/settings-form-layout'

type PriceInputProps = {
  id?: string
  'aria-label'?: string
  value: string
  placeholder?: string
  disabled?: boolean
  /** Unit shown in the suffix, e.g. 1M or 1K; defaults to 1M. */
  unit?: string
  onChange: (value: string) => void
}

export function LabeledPriceInput({
  label,
  ...props
}: PriceInputProps & { label: string }) {
  const id = useId()
  return (
    <Field className='gap-1.5'>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <PriceInput {...props} id={id} />
    </Field>
  )
}

export function PriceInput(props: PriceInputProps) {
  const symbol = getBillingCurrency().symbol
  const unit = props.unit ?? '1M'
  return (
    <InputGroup>
      <InputGroupAddon>{symbol}</InputGroupAddon>
      <InputGroupInput
        id={props.id}
        aria-label={props['aria-label']}
        inputMode='decimal'
        value={props.value}
        placeholder={props.placeholder}
        disabled={props.disabled}
        onChange={(event) => props.onChange(event.target.value)}
      />
      <InputGroupAddon align='inline-end'>{`${symbol}/${unit}`}</InputGroupAddon>
    </InputGroup>
  )
}

export function PriceLane(props: {
  title: string
  description: string
  placeholder: string
  value: string
  enabled: boolean
  disabled?: boolean
  onEnabledChange: (checked: boolean) => void
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const symbol = getBillingCurrency().symbol
  const effectiveDisabled = props.disabled || !props.enabled

  return (
    <SettingsControlGroup
      className={cn('space-y-3', effectiveDisabled && 'opacity-75')}
      data-disabled={effectiveDisabled || undefined}
    >
      <SettingsSwitchField
        checked={props.enabled}
        disabled={props.disabled}
        onCheckedChange={props.onEnabledChange}
        label={props.title}
        description={props.description}
        aria-label={props.title}
      />
      <PriceInput
        aria-label={props.title}
        value={props.value}
        placeholder={props.placeholder}
        disabled={effectiveDisabled}
        onChange={props.onChange}
      />
      <p className='text-muted-foreground text-xs'>
        {props.enabled
          ? t('Price in {{symbol}} per 1M tokens.', { symbol })
          : t('Disabled lanes are omitted on save.')}
      </p>
    </SettingsControlGroup>
  )
}

export function CompactPriceLane(props: {
  title: string
  placeholder: string
  value: string
  enabled: boolean
  disabled?: boolean
  hint?: string
  onEnabledChange: (checked: boolean) => void
  onChange: (value: string) => void
}) {
  const id = useId()
  const effectiveDisabled = props.disabled || !props.enabled

  return (
    <div className='space-y-1.5'>
      <div className='flex items-center justify-between gap-2'>
        <label htmlFor={id} className='text-sm font-medium'>
          {props.title}
        </label>
        <Switch
          checked={props.enabled}
          disabled={props.disabled}
          onCheckedChange={props.onEnabledChange}
          aria-label={props.title}
        />
      </div>
      <PriceInput
        id={id}
        value={props.value}
        placeholder={props.placeholder}
        disabled={effectiveDisabled}
        onChange={props.onChange}
      />
      {props.hint && (
        <p className='text-muted-foreground text-xs'>{props.hint}</p>
      )}
    </div>
  )
}
