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
import { Download } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatCnyAmount } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { listOrganizationBillingUserSummaries } from '../api'
import { organizationMemberStatusMeta } from '../constants'
import { useOrganizationResourceSection } from '../hooks/use-organization-paged-query'
import {
  buildOrganizationSettlementExportSheet,
  organizationBillingMonthRange,
  organizationBillingResponsibleName,
  recentOrganizationBillingMonths,
  writeOrganizationSettlementExportFile,
} from '../lib'
import type { OrganizationBillingUserSummaryResponse } from '../types'
import {
  useOrganizationSectionRoute,
  useOrganizationSurface,
} from './organization-page-provider'

type OrganizationSettlementViewProps = {
  organizationId: number
  /** Leaves the page when the backend refuses the read. */
  onForbidden: () => void
}

/**
 * What the organization owes each member for a month or month range.
 *
 * The rows come from the organization's billing ledger, not from the
 * request-level usage table: the ledger already covers text, tasks and
 * Midjourney, applies refunds, and resolves each record at the exchange rate in
 * effect when it happened. Each row therefore carries two amounts side by side —
 * the platform view (`quota × site rate`) and the settlement view (each record
 * at its own rate) — and both are already CNY, so they are formatted directly
 * rather than converted again.
 *
 * The range is `YYYY-MM` months and defaults to the current month on both
 * sides; a wider range narrows back down with the same two selects. Members who
 * exited or were removed are included (the request asks for inactive members)
 * because their consumption still has to be settled.
 */
export function OrganizationSettlementView(
  props: OrganizationSettlementViewProps
) {
  const { t } = useTranslation()
  const { search, navigate } = useOrganizationSectionRoute()
  const surface = useOrganizationSurface()

  const range = organizationBillingMonthRange(
    search.usageSettlementStart,
    search.usageSettlementEnd
  )
  const months = recentOrganizationBillingMonths()
  const monthItems = months.map((month) => ({ value: month, label: month }))

  // A single month goes as `month`; a wider selection as the range pair. The
  // endpoint rejects neither spelling, but the response names the window it
  // answered, which the export file name carries.
  const params =
    range.start === range.end
      ? { month: range.start, include_inactive: true }
      : {
          start_month: range.start,
          end_month: range.end,
          include_inactive: true,
        }

  const summaries =
    useOrganizationResourceSection<OrganizationBillingUserSummaryResponse>({
      surface,
      organizationId: props.organizationId,
      resource: 'billing-user-settlements',
      params,
      query: () =>
        listOrganizationBillingUserSummaries(
          surface,
          props.organizationId,
          params
        ),
      onForbidden: props.onForbidden,
    })

  const [exporting, setExporting] = useState(false)
  const items = summaries.data?.items ?? []
  const expectedMonth =
    range.start === range.end ? range.start : `${range.start}~${range.end}`
  // Placeholder rows from the previous period stay visible while the new range
  // loads, but they must not be exported as the selected period.
  const pending =
    summaries.isPlaceholderData ||
    (summaries.data !== undefined && summaries.data.month !== expectedMonth)
  // The section hook turns a failed read into `undefined`; without an explicit
  // state that would leave the loading placeholder on screen forever.
  const failed =
    !summaries.data && !summaries.isLoading && !summaries.isFetching

  const updateRange = (nextStart: string, nextEnd: string) => {
    const normalized = organizationBillingMonthRange(nextStart, nextEnd)
    navigate({
      search: (previous) => ({
        ...previous,
        usageSettlementStart: normalized.start,
        usageSettlementEnd: normalized.end,
      }),
    })
  }

  const handleExport = async () => {
    if (!summaries.data || pending) return
    setExporting(true)
    try {
      await writeOrganizationSettlementExportFile(
        buildOrganizationSettlementExportSheet(summaries.data, t)
      )
    } catch {
      toast.error(t('The export could not be prepared.'))
    } finally {
      setExporting(false)
    }
  }

  return (
    <div className='flex h-full min-h-0 flex-col gap-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <Select
          items={monthItems}
          value={range.start}
          onValueChange={(value) => {
            if (typeof value !== 'string') return
            updateRange(value, range.end)
          }}
        >
          <SelectTrigger size='sm' aria-label={t('From month')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {monthItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          items={monthItems}
          value={range.end}
          onValueChange={(value) => {
            if (typeof value !== 'string') return
            updateRange(range.start, value)
          }}
        >
          <SelectTrigger size='sm' aria-label={t('To month')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {monthItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={handleExport}
          disabled={items.length === 0 || exporting || pending}
        >
          <Download className='size-4' />
          {t('Export')}
        </Button>
      </div>

      {failed ? (
        <div
          role='alert'
          className='border-destructive/40 bg-destructive/5 text-destructive flex items-center justify-between gap-3 rounded-lg border px-4 py-2 text-sm'
        >
          {t('Failed to load')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={summaries.refetch}
          >
            {t('Retry')}
          </Button>
        </div>
      ) : (
        <div
          className='min-h-[320px] flex-1 overflow-auto rounded-lg border'
          aria-busy={pending}
        >
          {pending && items.length > 0 ? (
            <div
              role='status'
              className='text-muted-foreground border-b px-3 py-2 text-xs'
            >
              {t('Loading...')}
            </div>
          ) : null}
          {items.length === 0 ? (
            <div className='text-muted-foreground flex h-48 items-center justify-center px-4 text-sm'>
              {pending || summaries.isLoading
                ? t('Loading...')
                : t('No member was charged in this range.')}
            </div>
          ) : (
            <Table className='text-sm'>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Member')}</TableHead>
                  <TableHead>{t('Status')}</TableHead>
                  <TableHead className='text-right'>{t('Quota')}</TableHead>
                  <TableHead className='text-right'>
                    {t('Platform amount')}
                  </TableHead>
                  <TableHead className='text-right'>
                    {t('Settlement amount')}
                  </TableHead>
                  <TableHead className='text-right'>{t('Requests')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((row) => {
                  const status = organizationMemberStatusMeta(row.status)
                  return (
                    <TableRow key={row.responsible_user_id}>
                      <TableCell className='font-medium whitespace-nowrap'>
                        {organizationBillingResponsibleName(row)}
                      </TableCell>
                      <TableCell>
                        <StatusBadge variant={status.variant} copyable={false}>
                          {t(status.labelKey)}
                        </StatusBadge>
                      </TableCell>
                      <TableCell className='text-right'>
                        {formatNumber(row.quota ?? 0)}
                      </TableCell>
                      <TableCell className='text-right'>
                        {formatCnyAmount(row.platform_amount)}
                      </TableCell>
                      <TableCell className='text-right font-medium'>
                        {formatCnyAmount(row.settlement_amount)}
                      </TableCell>
                      <TableCell className='text-right'>
                        {formatNumber(row.request_count ?? 0)}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </div>
      )}
    </div>
  )
}
