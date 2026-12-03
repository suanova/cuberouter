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

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

import type {
  PriceSheetFilters as PriceSheetFiltersValue,
  PriceSheetStatusFilter,
} from '../lib/filters'

type PriceSheetFiltersProps = {
  filters: PriceSheetFiltersValue
  counts: Record<PriceSheetStatusFilter, number>
  sources: string[]
  onChange: (filters: PriceSheetFiltersValue) => void
}

const STATUS_OPTIONS: Array<{
  value: PriceSheetStatusFilter
  label: string
}> = [
  { value: 'all', label: 'All' },
  { value: 'price_mismatch', label: 'Price mismatch' },
  { value: 'not_in_local', label: 'Not in local' },
  { value: 'ok', label: 'No warnings' },
]

export function PriceSheetFilters(props: PriceSheetFiltersProps) {
  const { t } = useTranslation()

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <div
        className='flex flex-wrap gap-1'
        role='group'
        aria-label={t('Status filter')}
      >
        {STATUS_OPTIONS.map((option) => (
          <Button
            key={option.value}
            size='sm'
            variant={
              props.filters.status === option.value ? 'default' : 'outline'
            }
            aria-pressed={props.filters.status === option.value}
            onClick={() =>
              props.onChange({ ...props.filters, status: option.value })
            }
          >
            {t(option.label)} ({props.counts[option.value]})
          </Button>
        ))}
      </div>

      <select
        value={props.filters.source}
        aria-label={t('Source')}
        onChange={(event) =>
          props.onChange({ ...props.filters, source: event.target.value })
        }
        className='border-input bg-background h-8 rounded-md border px-2 text-sm'
      >
        <option value=''>{t('All sources')}</option>
        {props.sources.map((source) => (
          <option key={source} value={source}>
            {source}
          </option>
        ))}
      </select>

      <Input
        value={props.filters.search}
        placeholder={t('Search models')}
        aria-label={t('Search models')}
        onChange={(event) =>
          props.onChange({ ...props.filters, search: event.target.value })
        }
        className='h-8 w-48'
      />
    </div>
  )
}
