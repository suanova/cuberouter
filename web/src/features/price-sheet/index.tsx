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
import { Button } from '@/components/ui/button'

import { generatePriceSheetQuote, getPriceSheetMeta } from './api'
import { BatchDiscountDialog } from './components/batch-discount-dialog'
import { PriceSheetDetailDrawer } from './components/price-sheet-detail-drawer'
import { PriceSheetFilters } from './components/price-sheet-filters'
import { PriceSheetTable } from './components/price-sheet-table'
import { pickDefaultDate } from './lib/dates'
import { applyRowDiscount } from './lib/discount'
import {
  countByStatus,
  filterRows,
  type PriceSheetFilters as PriceSheetFiltersValue,
} from './lib/filters'
import type { PriceSheetRow } from './types'

const INITIAL_FILTERS: PriceSheetFiltersValue = {
  status: 'all',
  source: '',
  search: '',
}

export function PriceSheet() {
  const { t } = useTranslation()
  const [date, setDate] = useState('')
  const [filters, setFilters] = useState<PriceSheetFiltersValue>(INITIAL_FILTERS)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [overrides, setOverrides] = useState<Map<string, number | null>>(
    new Map()
  )
  const [detailRow, setDetailRow] = useState<PriceSheetRow | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)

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

  const quote = quoteQuery.data
  useEffect(() => {
    setSelected(new Set())
    setOverrides(new Map())
    setFilters(INITIAL_FILTERS)
  }, [quote?.date])

  const displayRows = useMemo(() => {
    const rows = quote?.rows ?? []
    return rows.map((row) =>
      overrides.has(row.model_name)
        ? applyRowDiscount(row, overrides.get(row.model_name) ?? null)
        : row
    )
  }, [quote?.rows, overrides])

  const filteredRows = useMemo(
    () => filterRows(displayRows, filters),
    [displayRows, filters]
  )
  const counts = useMemo(() => countByStatus(displayRows), [displayRows])
  const sources = useMemo(
    () => [...new Set(displayRows.map((row) => row.source))],
    [displayRows]
  )

  function toggleRow(modelName: string) {
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(modelName)) {
        next.delete(modelName)
      } else {
        next.add(modelName)
      }
      return next
    })
  }

  function toggleAll(modelNames: string[], checked: boolean) {
    setSelected((current) => {
      const next = new Set(current)
      for (const name of modelNames) {
        if (checked) {
          next.add(name)
        } else {
          next.delete(name)
        }
      }
      return next
    })
  }

  function changeDiscount(modelName: string, value: number | null) {
    setOverrides((current) => {
      const next = new Map(current)
      next.set(modelName, value)
      return next
    })
  }

  function applyBatchDiscount(value: number | null) {
    setOverrides((current) => {
      const next = new Map(current)
      for (const row of filteredRows) {
        next.set(row.model_name, value)
      }
      return next
    })
    setBatchOpen(false)
  }

  function openDetail(row: PriceSheetRow) {
    setDetailRow(row)
    setDetailOpen(true)
  }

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
          quoteQuery.error instanceof Error
            ? quoteQuery.error.message
            : undefined
        }
        onRetry={() => void quoteQuery.refetch()}
        className='min-h-[260px]'
      />
    )
  } else if (displayRows.length === 0) {
    content = (
      <div className='border-border text-muted-foreground rounded-lg border border-dashed px-4 py-10 text-center text-sm'>
        {t('No models in the quote.')}
      </div>
    )
  } else {
    content = (
      <>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <PriceSheetFilters
            filters={filters}
            counts={counts}
            sources={sources}
            onChange={setFilters}
          />
          <Button
            variant='outline'
            size='sm'
            onClick={() => setBatchOpen(true)}
            disabled={filteredRows.length === 0}
          >
            {t('Batch discount')} ({filteredRows.length})
          </Button>
        </div>

        {quote?.discount_warning ? (
          <p className='text-xs text-amber-600 dark:text-amber-400'>
            {quote.discount_warning}
          </p>
        ) : null}
        {quote && quote.snapshot_dates.local !== date ? (
          <p className='text-muted-foreground text-xs'>
            {t('Using snapshot from {{date}}', {
              date: quote.snapshot_dates.local,
            })}
          </p>
        ) : null}

        <PriceSheetTable
          rows={filteredRows}
          selected={selected}
          onToggle={toggleRow}
          onToggleAll={toggleAll}
          onDiscountChange={changeDiscount}
          onOpenDetail={openDetail}
        />
      </>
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

      <PriceSheetDetailDrawer
        row={detailRow}
        open={detailOpen}
        onOpenChange={setDetailOpen}
      />
      <BatchDiscountDialog
        open={batchOpen}
        onOpenChange={setBatchOpen}
        count={filteredRows.length}
        onApply={applyBatchDiscount}
      />
    </div>
  )
}
