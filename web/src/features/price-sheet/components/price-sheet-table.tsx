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
import type { TFunction } from 'i18next'
import { Circle, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import { formatPrice } from '../lib/format'
import { priceLabelText, priceUnitText } from '../lib/labels'
import type { PriceSheetPriceItem, PriceSheetRow } from '../types'

type PriceSheetTableProps = {
  rows: PriceSheetRow[]
  selected: Set<string>
  onToggle: (rowKey: string) => void
  onToggleAll: (rowKeys: string[], checked: boolean) => void
  onDiscountChange: (rowKey: string, value: number | null) => void
  onOpenDetail: (row: PriceSheetRow) => void
}

function priceItemText(item: PriceSheetPriceItem, t: TFunction): string {
  const unit = item.unit ? `/${priceUnitText(t, item.unit)}` : ''
  return `${priceLabelText(t, item.label)}：${formatPrice(item.price)}${unit}`
}

function priceLines(
  row: PriceSheetRow,
  kind: 'list' | 'deal',
  t: TFunction
): string {
  if (kind === 'deal') {
    if (row.discount === undefined) return '-'
    if (row.discounted_in !== undefined && row.discounted_out !== undefined) {
      return `${t('Input')} ${formatPrice(row.discounted_in)} / ${t('Output')} ${formatPrice(row.discounted_out)}`
    }
    const dealLines = (row.deal_items ?? []).map((item) =>
      priceItemText(item, t)
    )
    return dealLines.length > 0 ? dealLines.join('\n') : '-'
  }

  if (row.price_in !== undefined && row.price_out !== undefined) {
    return `${t('Input')} ${formatPrice(row.price_in)} / ${t('Output')} ${formatPrice(row.price_out)}`
  }
  const listLines = (row.price_items ?? []).map((item) =>
    priceItemText(item, t)
  )
  if (listLines.length > 0) return listLines.join('\n')
  if (row.local_detail?.unresolved_expr) {
    return t('Priced by billing expression')
  }
  return '-'
}

function StatusMarker(props: { row: PriceSheetRow }) {
  const { t } = useTranslation()

  if (props.row.status === 'price_mismatch') {
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              data-status='price_mismatch'
              className='inline-flex text-amber-600 dark:text-amber-400'
              aria-label={t('Price mismatch')}
              tabIndex={0}
            />
          }
        >
          <TriangleAlert className='size-4' aria-hidden='true' />
        </TooltipTrigger>
        <TooltipContent className='max-w-xs text-xs'>
          {props.row.mismatch_msg || t('Price mismatch')}
        </TooltipContent>
      </Tooltip>
    )
  }
  if (props.row.status === 'not_in_local') {
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              data-status='not_in_local'
              className='text-destructive inline-flex'
              aria-label={t('Not in local')}
              tabIndex={0}
            />
          }
        >
          <Circle className='size-4' aria-hidden='true' />
        </TooltipTrigger>
        <TooltipContent className='text-xs'>{t('Not in local')}</TooltipContent>
      </Tooltip>
    )
  }
  return null
}

export function PriceSheetTable(props: PriceSheetTableProps) {
  const { t } = useTranslation()
  const visibleKeys = props.rows.map((row) => row.row_key)
  const allSelected =
    visibleKeys.length > 0 &&
    visibleKeys.every((key) => props.selected.has(key))
  const someSelected = visibleKeys.some((key) => props.selected.has(key))

  return (
    <div className='shrink-0 overflow-x-auto rounded-md border'>
      <Table className='min-w-[960px]'>
        <TableHeader>
          <TableRow className='bg-muted/40 hover:bg-muted/40'>
            <TableHead className='h-9 w-10 px-3'>
              <Checkbox
                checked={allSelected}
                indeterminate={!allSelected && someSelected}
                onCheckedChange={(checked) =>
                  props.onToggleAll(visibleKeys, checked === true)
                }
                aria-label={t('Select all')}
              />
            </TableHead>
            <TableHead className='h-9 w-8' aria-label={t('Status filter')} />
            <TableHead className='h-9'>{t('Model')}</TableHead>
            <TableHead className='h-9 w-24'>{t('Source')}</TableHead>
            <TableHead className='h-9'>{t('List price')}</TableHead>
            <TableHead className='h-9 w-28'>{t('Discount')}</TableHead>
            <TableHead className='h-9'>{t('Deal price')}</TableHead>
            <TableHead className='h-9 w-20' />
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.rows.map((row) => (
            <TableRow key={row.row_key}>
              <TableCell className='px-3'>
                <Checkbox
                  checked={props.selected.has(row.row_key)}
                  onCheckedChange={() => props.onToggle(row.row_key)}
                  aria-label={`${t('Select row')} ${row.model_name}${row.source ? ` (${row.source})` : ''}`}
                />
              </TableCell>
              <TableCell>
                <StatusMarker row={row} />
              </TableCell>
              <TableCell className='font-medium'>{row.model_name}</TableCell>
              <TableCell>{row.source || '-'}</TableCell>
              <TableCell className='text-sm whitespace-pre-line'>
                {priceLines(row, 'list', t)}
              </TableCell>
              <TableCell>
                {row.discount_allowed ? (
                  <Input
                    type='number'
                    min={0}
                    max={1}
                    step={0.01}
                    value={row.discount ?? ''}
                    onChange={(event) => {
                      const raw = event.target.value
                      if (raw === '') {
                        props.onDiscountChange(row.row_key, null)
                        return
                      }
                      const value = Number(raw)
                      if (!Number.isFinite(value) || value < 0 || value > 1) {
                        return
                      }
                      props.onDiscountChange(row.row_key, value)
                    }}
                    aria-label={`${t('Discount for')} ${row.model_name}${row.source ? ` (${row.source})` : ''}`}
                    className='h-8 w-20'
                  />
                ) : (
                  <span className='text-muted-foreground'>-</span>
                )}
              </TableCell>
              <TableCell className='text-sm whitespace-pre-line'>
                {priceLines(row, 'deal', t)}
              </TableCell>
              <TableCell>
                <Button
                  variant='ghost'
                  size='sm'
                  onClick={() => props.onOpenDetail(row)}
                >
                  {t('Details')}
                </Button>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
