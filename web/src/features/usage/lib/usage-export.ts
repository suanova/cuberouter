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
import type { Cell, CellObject } from 'write-excel-file/browser'

import { getCurrencyLabel } from '@/lib/currency'
import dayjs from '@/lib/dayjs'
import { writeExcelSheet, type ExcelSheet } from '@/lib/excel'
import { quotaUnitsToDollars } from '@/lib/format'

import type {
  SelfUsageExportData,
  SelfUsageExportItem,
  UsageTableVariant,
} from '../types'

const COUNT_FORMAT = '#,##0'
const QUANTITY_FORMAT = '#,##0.000'
const PRICE_FORMAT = '0.######'
const MONEY_FORMAT = '#,##0.######'
const DISCOUNT_FORMAT = '0.00%'

const HEADER_FILL = '#1F4E79'
const TOTAL_FILL = '#D9E1F2'
const NOTE_COLOR = '#808080'
const FONT_FAMILY = 'Microsoft YaHei'

const NOTE_ORIGINAL_AMOUNT =
  'Original amount = usage × unit price (list price); discount is weighted by original amount; discount amount = original amount − actual amount; request-billed models are charged on the request row: usage is the billable success count and unit price = original amount ÷ success count (weighted across tiers).'
const NOTE_REQUEST_COLUMNS =
  'Requests, Success, and Failed are filled only on request rows (blank on token rows); Requests = Success + Failed.'
const NOTE_FAILED_REQUESTS =
  'Failed requests incur no charge and are excluded from usage; unbilled error requests are not listed.'

const BASE_STYLE: Partial<CellObject> = {
  fontFamily: FONT_FAMILY,
  fontSize: 10,
}

const HEADER_STYLE: Partial<CellObject> = {
  ...BASE_STYLE,
  fontWeight: 'bold',
  textColor: '#FFFFFF',
  backgroundColor: HEADER_FILL,
  align: 'center',
  alignVertical: 'center',
  wrap: true,
}

const TOTAL_STYLE: Partial<CellObject> = {
  ...BASE_STYLE,
  fontWeight: 'bold',
  backgroundColor: TOTAL_FILL,
}

const NOTE_STYLE: Partial<CellObject> = {
  fontFamily: FONT_FAMILY,
  fontSize: 9,
  fontStyle: 'italic',
  textColor: NOTE_COLOR,
}

export interface UsageExportSheetOptions {
  variant?: UsageTableVariant
  filenamePrefix?: string
}

interface ExportColumn {
  key: string
  header: string
  width: number
}

function textCell(value: string, style: Partial<CellObject> = {}): CellObject {
  return { ...BASE_STYLE, ...style, value }
}

function numberCell(
  value: number,
  format: string,
  style: Partial<CellObject> = {}
): CellObject {
  return { ...BASE_STYLE, ...style, value, type: Number, format }
}

function emptyCell(style: Partial<CellObject> = {}): CellObject {
  return { ...BASE_STYLE, ...style }
}

function buildColumns(
  t: (key: string) => string,
  options: {
    showUser: boolean
    showBillingAccount: boolean
    timeHeader: string
    currency: string
  }
): ExportColumn[] {
  const columns: ExportColumn[] = [
    { key: 'date', header: options.timeHeader, width: 13 },
  ]
  if (options.showUser) {
    columns.push({ key: 'user', header: t('User'), width: 16 })
  }
  if (options.showBillingAccount) {
    columns.push({
      key: 'billingAccount',
      header: t('Billing Account'),
      width: 18,
    })
  }
  columns.push(
    { key: 'model', header: t('Model'), width: 26 },
    { key: 'apiKey', header: t('API Key'), width: 20 },
    { key: 'type', header: t('Type'), width: 30 },
    { key: 'requests', header: t('Requests'), width: 10 },
    { key: 'success', header: t('Success'), width: 10 },
    { key: 'failed', header: t('Failed'), width: 10 },
    { key: 'usage', header: t('Usage'), width: 16 },
    { key: 'unit', header: t('Unit'), width: 10 },
    {
      key: 'unitPrice',
      header: `${t('Unit Price')} (${options.currency})`,
      width: 18,
    },
    { key: 'discount', header: t('Discount Rate'), width: 9 },
    {
      key: 'original',
      header: `${t('Original Cost')} (${options.currency})`,
      width: 17,
    },
    {
      key: 'discountAmount',
      header: `${t('Discount Amount')} (${options.currency})`,
      width: 17,
    },
    {
      key: 'actual',
      header: `${t('Actual Cost')} (${options.currency})`,
      width: 17,
    }
  )
  return columns
}

function isTokenItem(itemType: string): boolean {
  return itemType !== 'request' && itemType !== 'fee' && itemType !== 'other'
}

function userCellValue(
  item: SelfUsageExportItem,
  variant: UsageTableVariant | undefined
): string {
  if (variant === 'site') {
    return item.user_name || item.responsible_name || '-'
  }
  return item.responsible_name || '-'
}

function buildItemCells(
  item: SelfUsageExportItem,
  t: (key: string) => string,
  variant: UsageTableVariant | undefined
): Record<string, Cell> {
  const isRequest = item.type === 'request'
  const tokenItem = isTokenItem(item.type)
  const displayQuantity = tokenItem ? item.quantity / 1000 : item.quantity
  const missingOriginalAmount = item.original_quota <= 0 && item.quota !== 0
  const originalAmount = quotaUnitsToDollars(item.original_quota)
  const actualAmount = quotaUnitsToDollars(item.quota)
  const discountAmount = quotaUnitsToDollars(item.original_quota - item.quota)
  const unitPrice =
    !missingOriginalAmount && displayQuantity > 0
      ? originalAmount / displayQuantity
      : null
  const discount =
    !missingOriginalAmount && item.original_quota > 0
      ? item.quota / item.original_quota
      : null
  const billingAccount =
    item.billing_account_type === 'organization'
      ? item.organization_name || '-'
      : t('Personal')

  return {
    date: textCell(item.date),
    user: textCell(userCellValue(item, variant)),
    billingAccount: textCell(billingAccount),
    model: textCell(item.model_name || '-'),
    apiKey: textCell(item.token_name || '-'),
    type: textCell(item.type),
    requests: isRequest
      ? numberCell(item.request_count, COUNT_FORMAT)
      : emptyCell(),
    success: isRequest
      ? numberCell(item.success_count, COUNT_FORMAT)
      : emptyCell(),
    failed: isRequest
      ? numberCell(item.failure_count, COUNT_FORMAT)
      : emptyCell(),
    usage: numberCell(displayQuantity, QUANTITY_FORMAT),
    unit: textCell(tokenItem ? t('Thousand tokens') : t('Times')),
    unitPrice:
      unitPrice === null ? emptyCell() : numberCell(unitPrice, PRICE_FORMAT),
    discount:
      discount === null ? emptyCell() : numberCell(discount, DISCOUNT_FORMAT),
    original: missingOriginalAmount
      ? emptyCell()
      : numberCell(originalAmount, MONEY_FORMAT),
    discountAmount: missingOriginalAmount
      ? emptyCell()
      : numberCell(discountAmount, MONEY_FORMAT),
    actual: numberCell(actualAmount, MONEY_FORMAT),
  }
}

/**
 * The spreadsheet mirrors the unified usage export spec: token-billed usage
 * splits into per-type line items, request-billed models emit one request row,
 * and the total row sums only monetary columns.
 */
export function buildSelfUsageExportSheet(
  data: SelfUsageExportData,
  t: (key: string) => string,
  options: UsageExportSheetOptions = {}
): ExcelSheet {
  const currency = getCurrencyLabel()
  const timeHeader = data.granularity === 'hour' ? t('Time') : t('Date')
  const organization = options.variant === 'organization'
  const site = options.variant === 'site'
  const showUser = site || organization
  const showBillingAccount = site || !organization

  const exportColumns = buildColumns(t, {
    showUser,
    showBillingAccount,
    timeHeader,
    currency,
  })

  const headers = exportColumns.map((column) =>
    textCell(column.header, HEADER_STYLE)
  )

  const itemRows = data.items.map((item) => {
    const cells = buildItemCells(item, t, options.variant)
    return exportColumns.map((column) => cells[column.key] ?? emptyCell())
  })

  const totalOriginalQuota = data.items.reduce(
    (sum, item) => sum + item.original_quota,
    0
  )
  const totalQuota = data.items.reduce((sum, item) => sum + item.quota, 0)
  const totalCells: Record<string, Cell> = {
    date: textCell(t('Total'), TOTAL_STYLE),
    original: numberCell(
      quotaUnitsToDollars(totalOriginalQuota),
      MONEY_FORMAT,
      TOTAL_STYLE
    ),
    discountAmount: numberCell(
      quotaUnitsToDollars(totalOriginalQuota - totalQuota),
      MONEY_FORMAT,
      TOTAL_STYLE
    ),
    actual: numberCell(
      quotaUnitsToDollars(totalQuota),
      MONEY_FORMAT,
      TOTAL_STYLE
    ),
  }
  const totalRow = exportColumns.map(
    (column) => totalCells[column.key] ?? emptyCell(TOTAL_STYLE)
  )

  const noteRows = [
    NOTE_ORIGINAL_AMOUNT,
    NOTE_REQUEST_COLUMNS,
    NOTE_FAILED_REQUESTS,
  ].map((note) => [textCell(t(note), NOTE_STYLE)])

  let defaultFilenamePrefix = 'usage'
  if (organization) {
    defaultFilenamePrefix = 'organization-usage'
  }
  if (site) {
    defaultFilenamePrefix = 'site-usage'
  }

  return {
    rows: [headers, ...itemRows, totalRow, ...noteRows],
    columns: exportColumns.map((column) => ({ width: column.width })),
    filename: `${options.filenamePrefix ?? defaultFilenamePrefix}-${data.granularity}-${dayjs().format('YYYY-MM-DD-HHmmss')}.xlsx`,
    sheet:
      data.granularity === 'hour' ? t('Hourly Details') : t('Daily Details'),
    stickyRowsCount: 1,
  }
}

/** Writes the sheet through the browser build, which triggers a download. */
export async function writeSelfUsageExportFile(
  sheet: ExcelSheet
): Promise<void> {
  await writeExcelSheet(sheet)
}
