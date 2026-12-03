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
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  exportPriceSheetQuote,
  generatePriceSheetQuote,
  getPriceSheetMeta,
  getPriceSheetSettings,
  triggerPriceSheetSync,
  uploadPriceSheetDiscounts,
} from './api'
import { PriceSheetSettingsDialog } from './components/price-sheet-settings-dialog'
import { BatchDiscountDialog } from './components/batch-discount-dialog'
import { PriceSheetDetailDrawer } from './components/price-sheet-detail-drawer'
import { PriceSheetFilters } from './components/price-sheet-filters'
import { PriceSheetTable } from './components/price-sheet-table'
import { PriceSheetToolbar } from './components/price-sheet-toolbar'
import { pickDefaultDate } from './lib/dates'
import { applyRowDiscount } from './lib/discount'
import { resolveExportModels } from './lib/export-models'
import {
  countByStatus,
  filterRows,
  type PriceSheetFilters as PriceSheetFiltersValue,
} from './lib/filters'
import { syncTerminalStatus } from './lib/sync-status'
import type { DiscountUploadPreview, PriceSheetRow } from './types'

const INITIAL_FILTERS: PriceSheetFiltersValue = {
  status: 'all',
  source: '',
  search: '',
}

const SYNC_POLL_INTERVAL_MS = 5000

export function PriceSheet() {
  const { t } = useTranslation()
  const canManageSettings = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )

  const [date, setDate] = useState('')
  const [filters, setFilters] = useState<PriceSheetFiltersValue>(INITIAL_FILTERS)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [overrides, setOverrides] = useState<Map<string, number | null>>(
    new Map()
  )
  const [detailRow, setDetailRow] = useState<PriceSheetRow | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [uploadPreview, setUploadPreview] =
    useState<DiscountUploadPreview | null>(null)
  const [syncPolling, setSyncPolling] = useState(false)
  const [syncTaskId, setSyncTaskId] = useState('')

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

  const settingsQuery = useQuery({
    queryKey: ['price-sheet', 'settings'],
    enabled: settingsOpen && canManageSettings,
    queryFn: async () => {
      const response = await getPriceSheetSettings()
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
    setUploadPreview(null)
  }, [quote?.date])

  const refetchMeta = metaQuery.refetch
  useEffect(() => {
    if (!syncPolling) return
    const interval = setInterval(() => {
      void refetchMeta()
    }, SYNC_POLL_INTERVAL_MS)
    return () => clearInterval(interval)
  }, [syncPolling, refetchMeta])

  const refetchQuote = quoteQuery.refetch
  const terminalSyncStatus = syncTerminalStatus(meta?.last_sync, syncTaskId)
  const lastSyncError = meta?.last_sync?.error
  useEffect(() => {
    if (!syncPolling || terminalSyncStatus === null) return
    setSyncPolling(false)
    if (terminalSyncStatus === 'succeeded') {
      toast.success(t('Sync finished.'))
      void refetchQuote()
      return
    }
    toast.error(lastSyncError || t('Sync failed.'))
  }, [syncPolling, terminalSyncStatus, lastSyncError, refetchQuote, t])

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

  const exportLabel =
    selected.size > 0
      ? t('Export Excel ({{count}} selected)', { count: selected.size })
      : t('Export Excel (current filter)')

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

  async function handleUpload(file: File) {
    try {
      const response = await uploadPriceSheetDiscounts(file)
      if (!response.success || !response.data) {
        throw new Error(response.message || t('Upload failed.'))
      }
      setUploadPreview(response.data)
      await refetchMeta()
      await refetchQuote()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Upload failed.'))
    }
  }

  async function handleExport() {
    if (date === '') return
    const models = resolveExportModels(displayRows, filteredRows, selected)
    if (models === null) {
      toast.info(t('No models to export.'))
      return
    }
    const discounts: Record<string, number | null> = {}
    overrides.forEach((value, modelName) => {
      discounts[modelName] = value
    })

    try {
      const result = await exportPriceSheetQuote({ date, models, discounts })
      const url = URL.createObjectURL(result.blob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = result.filename ?? `price-sheet-${date}.xlsx`
      anchor.click()
      URL.revokeObjectURL(url)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Export failed.'))
    }
  }

  async function handleSync() {
    try {
      const response = await triggerPriceSheetSync()
      if (!response.success) {
        throw new Error(response.message || t('Sync failed.'))
      }
      const taskId = response.data?.task_id ?? ''
      setSyncTaskId(taskId)
      setSyncPolling(taskId !== '')
      void refetchMeta()
      toast.info(
        t('Sync triggered. The snapshot appears when the task finishes.')
      )
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Sync failed.'))
    }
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
        {t('AstraFlow API key is not configured.')}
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

        {uploadPreview ? (
          <p className='text-muted-foreground text-xs'>
            {t(
              'Discount sheet preview: {{matched}} matched, {{unmatched}} unmatched',
              {
                matched: uploadPreview.matched,
                unmatched: uploadPreview.unmatched.length,
              }
            )}
            {uploadPreview.unmatched.length > 0
              ? ` — ${uploadPreview.unmatched.join(', ')}`
              : ''}
          </p>
        ) : null}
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

      <PriceSheetToolbar
        date={date}
        dates={availableDates}
        onDateChange={setDate}
        canManageSettings={canManageSettings}
        onOpenSettings={() => setSettingsOpen(true)}
        onUpload={(file) => void handleUpload(file)}
        onExport={() => void handleExport()}
        exportLabel={exportLabel}
        onSync={() => void handleSync()}
        syncing={syncPolling}
      />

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
      <PriceSheetSettingsDialog
        open={settingsOpen}
        onOpenChange={setSettingsOpen}
        settings={settingsQuery.data ?? null}
        onSaved={() => void refetchMeta()}
      />
    </div>
  )
}
