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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  errorSharePercent,
  formatErrorType,
  groupErrorCategoriesBySource,
  sourceLabelKey,
} from '@/features/performance-metrics/lib/error-metrics'
import type { ErrorMetricsData } from '@/features/performance-metrics/types'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'

type Breakdown = ErrorMetricsData['data']['breakdown']
type Dimension = 'category' | 'node' | 'channel' | 'model'

type BreakdownRow = {
  key: string
  label: string
  count: number
  first_ts: number
  last_ts: number
  source: string
  category: string
  code: string
  clickable: boolean
  selected: boolean
}

type Props = {
  breakdown: Breakdown
  node: string | null
  channelId: number | null
  onToggleNode: (node: string) => void
  onToggleChannel: (channelId: number) => void
}

function formatTs(ts: number): string {
  if (ts <= 0) return '-'
  return dayjs(ts * 1000).format('MM-DD HH:mm')
}

function BreakdownDataRow(props: {
  row: BreakdownRow
  total: number
  dimension: Dimension
  onToggleNode: (node: string) => void
  onToggleChannel: (channelId: number) => void
}): React.JSX.Element {
  const { t } = useTranslation()
  const row = props.row

  return (
    <TableRow>
      <TableCell className='max-w-56'>
        {row.clickable ? (
          <button
            type='button'
            aria-pressed={row.selected}
            onClick={() => {
              if (props.dimension === 'node') {
                props.onToggleNode(row.key)
              } else if (props.dimension === 'channel') {
                props.onToggleChannel(Number(row.key))
              }
            }}
            className={cn(
              'truncate text-left font-medium hover:underline',
              row.selected && 'text-primary'
            )}
          >
            {row.label}
          </button>
        ) : (
          <span className='block truncate font-medium'>{row.label}</span>
        )}
      </TableCell>
      <TableCell className='text-right font-mono tabular-nums'>
        {row.count}
      </TableCell>
      <TableCell className='text-right font-mono tabular-nums'>
        {errorSharePercent(row.count, props.total)}%
      </TableCell>
      <TableCell className='font-mono text-xs whitespace-nowrap'>
        {formatTs(row.first_ts)}
      </TableCell>
      <TableCell className='font-mono text-xs whitespace-nowrap'>
        {formatTs(row.last_ts)}
      </TableCell>
      <TableCell className='max-w-56 truncate text-xs'>
        {props.dimension === 'category'
          ? '-'
          : formatErrorType(row.source, row.category, row.code, t)}
      </TableCell>
    </TableRow>
  )
}

export function ErrorBreakdownTable(props: Props): React.JSX.Element {
  const { t } = useTranslation()
  const [dimension, setDimension] = useState<Dimension>('category')

  const rows = useMemo<BreakdownRow[]>(() => {
    if (dimension === 'category') {
      return props.breakdown.by_category.map((row) => ({
        key: `${row.source}\x00${row.category}\x00${row.code}`,
        label: formatErrorType(row.source, row.category, row.code, t),
        count: row.count,
        first_ts: row.first_ts,
        last_ts: row.last_ts,
        source: row.source,
        category: row.category,
        code: row.code,
        clickable: false,
        selected: false,
      }))
    }
    if (dimension === 'node') {
      return props.breakdown.by_node.map((row) => ({
        key: row.node_name,
        label: row.node_name || '-',
        count: row.count,
        first_ts: row.first_ts,
        last_ts: row.last_ts,
        source: row.top_source,
        category: row.top_category,
        code: row.top_code,
        clickable: row.node_name !== '',
        selected: props.node === row.node_name,
      }))
    }
    if (dimension === 'channel') {
      return props.breakdown.by_channel.map((row) => ({
        key: String(row.channel_id),
        label: `#${row.channel_id}${row.channel_name ? ` ${row.channel_name}` : ''}`,
        count: row.count,
        first_ts: row.first_ts,
        last_ts: row.last_ts,
        source: row.top_source,
        category: row.top_category,
        code: row.top_code,
        clickable: row.channel_id > 0,
        selected: props.channelId === row.channel_id,
      }))
    }
    return props.breakdown.by_model.map((row) => ({
      key: row.model_name,
      label: row.model_name || '-',
      count: row.count,
      first_ts: row.first_ts,
      last_ts: row.last_ts,
      source: row.top_source,
      category: row.top_category,
      code: row.top_code,
      clickable: false,
      selected: false,
    }))
  }, [dimension, props.breakdown, props.channelId, props.node, t])

  const total = useMemo(
    () => rows.reduce((sum, row) => sum + row.count, 0),
    [rows]
  )

  const categoryGroups = useMemo(
    () => (dimension === 'category' ? groupErrorCategoriesBySource(rows) : []),
    [dimension, rows]
  )

  const dimensions: Array<{ value: Dimension; label: string }> = [
    { value: 'category', label: t('Error type') },
    { value: 'node', label: t('Node') },
    { value: 'channel', label: t('Channel') },
    { value: 'model', label: t('Model') },
  ]

  return (
    <div className='space-y-2'>
      <div className='flex flex-wrap gap-1'>
        {dimensions.map((item) => (
          <button
            key={item.value}
            type='button'
            aria-pressed={dimension === item.value}
            onClick={() => setDimension(item.value)}
            className={cn(
              'rounded-md px-2 py-1 text-xs font-medium transition-colors',
              dimension === item.value
                ? 'bg-primary text-primary-foreground'
                : 'bg-muted/60 text-muted-foreground hover:bg-muted'
            )}
          >
            {item.label}
          </button>
        ))}
      </div>
      {rows.length === 0 ? (
        <div className='text-muted-foreground flex h-20 items-center justify-center rounded-md border border-dashed text-xs'>
          {t('No error data yet')}
        </div>
      ) : (
        <div className='max-h-72 overflow-auto rounded-md border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Dimension')}</TableHead>
                <TableHead className='text-right'>{t('Errors')}</TableHead>
                <TableHead className='text-right'>{t('Share')}</TableHead>
                <TableHead>{t('First seen')}</TableHead>
                <TableHead>{t('Last seen')}</TableHead>
                <TableHead>{t('Main error type')}</TableHead>
              </TableRow>
            </TableHeader>
            {dimension === 'category' ? (
              categoryGroups.map((group) => (
                <TableBody
                  key={`group-${group.source}`}
                  className='[&>tr[data-error-group]]:h-9'
                >
                  <TableRow
                    data-error-group='true'
                    className='bg-muted/40 hover:bg-muted/40'
                  >
                    <TableHead
                      scope='rowgroup'
                      colSpan={6}
                      className='h-auto py-1.5'
                    >
                      <div className='flex items-center justify-between gap-2 text-xs'>
                        <span className='font-medium'>
                          {t(sourceLabelKey(group.source))}
                        </span>
                        <span className='text-muted-foreground font-mono tabular-nums'>
                          {group.count} ·{' '}
                          {errorSharePercent(group.count, total)}%
                        </span>
                      </div>
                    </TableHead>
                  </TableRow>
                  {group.rows.map((row) => (
                    <BreakdownDataRow
                      key={row.key}
                      row={row}
                      total={total}
                      dimension={dimension}
                      onToggleNode={props.onToggleNode}
                      onToggleChannel={props.onToggleChannel}
                    />
                  ))}
                </TableBody>
              ))
            ) : (
              <TableBody>
                {rows.map((row) => (
                  <BreakdownDataRow
                    key={row.key}
                    row={row}
                    total={total}
                    dimension={dimension}
                    onToggleNode={props.onToggleNode}
                    onToggleChannel={props.onToggleChannel}
                  />
                ))}
              </TableBody>
            )}
          </Table>
        </div>
      )}
    </div>
  )
}
