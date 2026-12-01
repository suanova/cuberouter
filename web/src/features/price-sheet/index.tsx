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
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { generatePriceSheetQuote, getPriceSheetMeta } from './api'
import { pickDefaultDate } from './lib/dates'

export function PriceSheet() {
  const { t } = useTranslation()
  const [date, setDate] = useState('')

  const metaQuery = useQuery({
    queryKey: ['price-sheet', 'meta'],
    queryFn: async () => {
      const response = await getPriceSheetMeta()
      if (!response.success || !response.data) {
        throw new Error(
          response.message || t('Failed to load the price sheet.')
        )
      }
      return response.data
    },
  })

  const meta = metaQuery.data
  const availableDates = useMemo(() => {
    if (!meta) return []
    const dates = new Set<string>()
    Object.values(meta.snapshot_dates).forEach((list) => {
      list.forEach((item) => dates.add(item))
    })
    return [...dates].sort()
  }, [meta])

  useEffect(() => {
    if (!meta) return
    setDate((current) => {
      if (current !== '' && availableDates.includes(current)) return current
      return pickDefaultDate(availableDates, meta.today) ?? ''
    })
  }, [meta, availableDates])

  const quoteQuery = useQuery({
    queryKey: ['price-sheet', 'quote', date],
    enabled: date !== '',
    queryFn: async () => {
      const response = await generatePriceSheetQuote(date)
      if (!response.success || !response.data) {
        throw new Error(
          response.message || t('Failed to load the price sheet.')
        )
      }
      return response.data
    },
  })

  if (metaQuery.isLoading) {
    return (
      <div className='flex flex-1 items-center justify-center p-6'>
        <LoadingState message={t('Loading price sheet…')} />
      </div>
    )
  }
  if (metaQuery.isError) {
    return (
      <div className='flex flex-1 p-6'>
        <ErrorState
          title={t('Failed to load the price sheet.')}
          description={
            metaQuery.error instanceof Error
              ? metaQuery.error.message
              : undefined
          }
          onRetry={() => void metaQuery.refetch()}
          className='min-h-[260px] w-full'
        />
      </div>
    )
  }

  const needsSetup = !meta?.configured
  const noSnapshot = availableDates.length === 0

  let content: ReactNode
  if (needsSetup) {
    content = (
      <div className='border-border text-muted-foreground rounded-lg border border-dashed px-4 py-10 text-center text-sm'>
        {t('AstraFlow API keys are not configured.')}
      </div>
    )
  } else if (noSnapshot) {
    content = (
      <div className='border-border text-muted-foreground rounded-lg border border-dashed px-4 py-10 text-center text-sm'>
        {t('No price snapshot yet. Run a sync first.')}
      </div>
    )
  } else if (quoteQuery.isLoading) {
    content = <LoadingState message={t('Generating quote…')} />
  } else if (quoteQuery.isError) {
    content = (
      <ErrorState
        title={t('Failed to load the price sheet.')}
        description={
          quoteQuery.error instanceof Error ? quoteQuery.error.message : undefined
        }
        onRetry={() => void quoteQuery.refetch()}
        className='min-h-[260px]'
      />
    )
  } else {
    content = (
      <div className='border-border text-muted-foreground rounded-lg border border-dashed px-4 py-10 text-center text-sm'>
        {t('{{count}} models in the quote for {{date}}', {
          count: quoteQuery.data?.rows.length ?? 0,
          date,
        })}
      </div>
    )
  }

  return (
    <div className='flex flex-1 flex-col gap-4 p-4 sm:p-6'>
      <header className='flex flex-col gap-1'>
        <h1 className='text-xl font-semibold'>{t('Price Sheet')}</h1>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Compare purchase-source prices with local prices and export a discounted sales quote.'
          )}
        </p>
      </header>

      <div className='flex flex-wrap items-end gap-3'>
        <label className='flex flex-col gap-1 text-sm'>
          <span className='text-muted-foreground'>{t('Quote date')}</span>
          <select
            value={date}
            disabled={noSnapshot}
            onChange={(event) => setDate(event.target.value)}
            className='border-input bg-background h-9 min-w-40 rounded-md border px-3 text-sm disabled:opacity-50'
          >
            {availableDates.map((item) => (
              <option key={item} value={item}>
                {item}
              </option>
            ))}
          </select>
        </label>
      </div>

      {content}
    </div>
  )
}
