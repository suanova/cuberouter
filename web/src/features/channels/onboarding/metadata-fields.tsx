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
import { useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { Controller, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getVendors } from '@/features/models/api'
import { VendorMutateDialog } from '@/features/models/components/dialogs/vendor-mutate-dialog'
import { EndpointTags } from '@/features/models/components/endpoint-tags'
import { vendorsQueryKeys } from '@/features/models/lib/query-keys'
import type { Vendor } from '@/features/models/types'

import type { MetadataValues } from './metadata'

type MetadataFieldsProps = {
  form: UseFormReturn<MetadataValues>
  disabled: boolean
}

export function MetadataFields(props: MetadataFieldsProps) {
  const { t } = useTranslation()
  const id = useId()
  const [createVendor, setCreateVendor] = useState(false)
  const form = props.form
  const { defaultValues } = form.formState
  const vendors = useQuery({
    queryKey: [...vendorsQueryKeys.lists(), 'onboarding'],
    staleTime: 60_000,
    queryFn: async () => {
      const rows: Vendor[] = []
      for (let p = 1; ; p++) {
        const result = await getVendors({ p, page_size: 100 })
        if (!result.success || !result.data) {
          throw new Error(result.message || t('Failed to load vendors'))
        }
        rows.push(...result.data.items)
        if (!result.data.items.length || rows.length >= result.data.total) {
          return rows
        }
      }
    },
  })
  const items = [
    { value: 0, label: t('No vendor') },
    ...(vendors.data ?? []).map((vendor) => ({
      value: vendor.id,
      label: `${vendor.name} · ${vendor.price_anchor}`,
    })),
  ]
  return (
    <fieldset
      disabled={props.disabled}
      className='grid min-w-0 gap-4 sm:grid-cols-2'
    >
      <div className='min-w-0 space-y-2'>
        <Label htmlFor={`${id}-vendor`}>{t('Vendor')}</Label>
        <div className='flex min-w-0 gap-1'>
          <Controller
            control={form.control}
            name='vendor_id'
            render={({ field }) => (
              <Select<number>
                items={items}
                value={field.value}
                disabled={props.disabled || !vendors.data}
                onValueChange={(value) => {
                  if (value !== null) field.onChange(value)
                }}
              >
                <SelectTrigger id={`${id}-vendor`} className='min-w-0 flex-1'>
                  <SelectValue>
                    {items.find((item) => item.value === field.value)?.label ??
                      `#${field.value}`}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  {items.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          />
          {!props.disabled && (
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateVendor(true)}
            >
              {t('Create Vendor')}
            </Button>
          )}
        </div>
        {vendors.isError && (
          <Button
            type='button'
            variant='link'
            size='sm'
            onClick={() => void vendors.refetch()}
          >
            {t('Failed to load vendors')} · {t('Retry')}
          </Button>
        )}
        {createVendor && (
          <VendorMutateDialog open onOpenChange={setCreateVendor} />
        )}
      </div>
      <div className='min-w-0 space-y-2'>
        <Label htmlFor={`${id}-icon`}>{t('Icon')}</Label>
        <Input
          id={`${id}-icon`}
          maxLength={128}
          placeholder={t('@lobehub/icons key')}
          {...form.register('icon')}
        />
      </div>
      <div className='min-w-0 space-y-2 sm:col-span-2'>
        <Label htmlFor={`${id}-description`}>{t('Description')}</Label>
        <Textarea
          id={`${id}-description`}
          rows={2}
          placeholder={t('Describe this model...')}
          {...form.register('description')}
        />
      </div>
      <div className='min-w-0 space-y-2 sm:col-span-2'>
        <Label htmlFor={`${id}-tags`}>{t('Tags')}</Label>
        <Input
          id={`${id}-tags`}
          maxLength={255}
          placeholder={t('Separate tags with commas')}
          {...form.register('tags')}
        />
      </div>
      <Controller
        control={form.control}
        name='endpoints'
        render={({ field }) => (
          <EndpointTags
            value={field.value}
            original={defaultValues?.endpoints ?? ''}
            disabled={props.disabled}
            onChange={field.onChange}
          />
        )}
      />
      {(['status', 'sync_official'] as const).map((name) => (
        <div key={name} className='flex items-center justify-between gap-2'>
          <Label htmlFor={id + name}>
            {name === 'status' ? t('Show in price list') : t('Official Sync')}
          </Label>
          <Controller
            control={form.control}
            name={name}
            render={({ field }) => (
              <Switch
                id={id + name}
                checked={field.value}
                disabled={props.disabled}
                onCheckedChange={field.onChange}
              />
            )}
          />
        </div>
      ))}
    </fieldset>
  )
}
