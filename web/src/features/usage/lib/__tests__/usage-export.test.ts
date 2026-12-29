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
import { describe, expect, test } from 'vitest'

import { getCurrencyLabel } from '@/lib/currency'
import { quotaUnitsToDollars } from '@/lib/format'

import type {
  SelfUsageExportData,
  SelfUsageExportItem,
  UsageExportGranularity,
} from '../../types'
import { buildSelfUsageExportSheet } from '../usage-export'

function cellValue(cell: unknown): unknown {
  if (cell && typeof cell === 'object') {
    if ('value' in cell) {
      return (cell as { value?: unknown }).value ?? null
    }
    return null
  }
  return cell ?? null
}

function cellObject(cell: unknown): Record<string, unknown> {
  return cell && typeof cell === 'object'
    ? (cell as Record<string, unknown>)
    : {}
}

function item(
  overrides: Partial<SelfUsageExportItem> = {}
): SelfUsageExportItem {
  return {
    date: '2026-11-19',
    type: 'input_token',
    billing_account_type: 'personal',
    organization_id: 0,
    organization_name: '',
    token_id: 1,
    token_name: 'key-1',
    model_name: 'gpt-6.1-terra-b',
    quantity: 146949,
    request_count: 0,
    success_count: 0,
    failure_count: 0,
    original_quota: 1_072_700,
    quota: 772_400,
    ...overrides,
  }
}

function exportData(
  granularity: UsageExportGranularity,
  items: SelfUsageExportItem[] = [item()]
): SelfUsageExportData {
  return {
    granularity,
    items,
    total: items.length,
    exported: items.length,
    truncated: false,
  }
}

function translate(key: string): string {
  return key
}

function costHeader(label: string): string {
  return `${label} (${getCurrencyLabel()})`
}

describe('buildSelfUsageExportSheet', () => {
  test('renders personal daily token rows with template columns and formats', () => {
    const sheet = buildSelfUsageExportSheet(exportData('day'), translate)
    const headers = sheet.rows[0].map(cellValue)
    expect(headers).toEqual([
      'Date',
      'Billing Account',
      'Model',
      'API Key',
      'Type',
      'Requests',
      'Success',
      'Failed',
      'Usage',
      'Unit',
      costHeader('Unit Price'),
      'Discount Rate',
      costHeader('Original Cost'),
      costHeader('Discount Amount'),
      costHeader('Actual Cost'),
    ])
    const row = sheet.rows[1]
    expect(row.map(cellValue)).toEqual([
      '2026-11-19',
      'Personal',
      'gpt-6.1-terra-b',
      'key-1',
      'input_token',
      null,
      null,
      null,
      146.949,
      'Thousand tokens',
      quotaUnitsToDollars(1_072_700) / 146.949,
      772_400 / 1_072_700,
      quotaUnitsToDollars(1_072_700),
      quotaUnitsToDollars(1_072_700 - 772_400),
      quotaUnitsToDollars(772_400),
    ])
    expect(cellObject(row[8]).format).toBe('#,##0.000')
    expect(cellObject(row[10]).format).toBe('0.######')
    expect(cellObject(row[11]).format).toBe('0.00%')
    expect(cellObject(row[12]).format).toBe('#,##0.######')
    expect(cellObject(row[14]).format).toBe('#,##0.######')
    expect(cellObject(sheet.rows[0][0])).toMatchObject({
      fontWeight: 'bold',
      textColor: '#FFFFFF',
      backgroundColor: '#1F4E79',
      align: 'center',
      wrap: true,
    })
    expect(cellObject(sheet.rows[0][0]).filter).toBeUndefined()
    expect(sheet.sheet).toBe('Daily Details')
    expect(sheet.stickyRowsCount).toBe(1)
    expect(sheet.filename).toMatch(/^usage-day-\d{4}-\d{2}-\d{2}-\d{6}\.xlsx$/)
  })

  test('renders request rows with counts and weighted per-request price', () => {
    const sheet = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          type: 'request',
          quantity: 2,
          request_count: 3,
          success_count: 2,
          failure_count: 1,
          original_quota: 2_500_000,
          quota: 2_000_000,
        }),
      ]),
      translate
    )
    const row = sheet.rows[1]
    expect(row.map(cellValue)).toEqual([
      '2026-11-19',
      'Personal',
      'gpt-6.1-terra-b',
      'key-1',
      'request',
      3,
      2,
      1,
      2,
      'Times',
      quotaUnitsToDollars(2_500_000) / 2,
      0.8,
      quotaUnitsToDollars(2_500_000),
      quotaUnitsToDollars(500_000),
      quotaUnitsToDollars(2_000_000),
    ])
    expect(cellObject(row[5]).format).toBe('#,##0')
    expect(cellObject(row[8]).format).toBe('#,##0.000')
  })

  test('renders all-failed request rows without a unit price or discount', () => {
    const sheet = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          type: 'request',
          quantity: 0,
          request_count: 1,
          success_count: 0,
          failure_count: 1,
          original_quota: 0,
          quota: 0,
        }),
      ]),
      translate
    )
    const row = sheet.rows[1]
    expect(row.map(cellValue).slice(4, 15)).toEqual([
      'request',
      1,
      0,
      1,
      0,
      'Times',
      null,
      null,
      0,
      0,
      0,
    ])
  })

  test('renders fee rows without original-price data without negative discount', () => {
    const sheet = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          type: 'fee',
          quantity: 1,
          original_quota: 0,
          quota: 20_000,
        }),
      ]),
      translate
    )
    const row = sheet.rows[1]
    expect(row.map(cellValue).slice(4, 15)).toEqual([
      'fee',
      null,
      null,
      null,
      1,
      'Times',
      null,
      null,
      null,
      null,
      quotaUnitsToDollars(20_000),
    ])
  })

  test('renders a total row with only monetary sums and styled notes', () => {
    const items = [
      item({ original_quota: 1_000_000, quota: 800_000 }),
      item({
        type: 'output_token',
        quantity: 100000,
        original_quota: 500_000,
        quota: 500_000,
      }),
      item({
        type: 'request',
        quantity: 2,
        request_count: 3,
        success_count: 2,
        failure_count: 1,
        original_quota: 300_000,
        quota: 200_000,
      }),
    ]
    const sheet = buildSelfUsageExportSheet(exportData('day', items), translate)
    const totalRow = sheet.rows[items.length + 1]
    expect(totalRow.map(cellValue)).toEqual([
      'Total',
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      quotaUnitsToDollars(1_800_000),
      quotaUnitsToDollars(1_800_000 - 1_500_000),
      quotaUnitsToDollars(1_500_000),
    ])
    expect(cellObject(totalRow[0])).toMatchObject({
      fontWeight: 'bold',
      backgroundColor: '#D9E1F2',
    })
    expect(cellObject(totalRow[14]).format).toBe('#,##0.######')

    const notes = sheet.rows.slice(items.length + 2)
    expect(notes).toHaveLength(3)
    expect(cellValue(notes[0][0])).toBe(
      'Original amount = usage × unit price (list price); discount is weighted by original amount; discount amount = original amount − actual amount; request-billed models are charged on the request row: usage is the billable success count and unit price = original amount ÷ success count (weighted across tiers).'
    )
    expect(cellValue(notes[1][0])).toBe(
      'Requests, Success, and Failed are filled only on request rows (blank on token rows); Requests = Success + Failed.'
    )
    expect(cellValue(notes[2][0])).toBe(
      'Failed requests incur no charge and are excluded from usage; unbilled error requests are not listed.'
    )
    expect(cellObject(notes[0][0])).toMatchObject({
      fontStyle: 'italic',
      textColor: '#808080',
      fontSize: 9,
    })
    expect(cellObject(notes[0][0]).merge).toBeUndefined()
  })

  test('renders organization and site variants with their dimension columns', () => {
    const organization = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          billing_account_type: 'organization',
          organization_name: 'Acme',
          responsible_user_id: 101,
          responsible_name: 'Alice Chen',
        }),
      ]),
      translate,
      { variant: 'organization', filenamePrefix: 'organization-usage' }
    )
    expect(organization.rows[0].map(cellValue).slice(0, 6)).toEqual([
      'Date',
      'User',
      'Model',
      'API Key',
      'Type',
      'Requests',
    ])
    expect(cellValue(organization.rows[1][1])).toBe('Alice Chen')
    expect(organization.filename).toMatch(
      /^organization-usage-day-\d{4}-\d{2}-\d{2}-\d{6}\.xlsx$/
    )

    const site = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          billing_account_type: 'organization',
          organization_name: 'Acme',
          user_id: 101,
          user_name: 'Alice Chen',
        }),
      ]),
      translate,
      { variant: 'site' }
    )
    expect(site.rows[0].map(cellValue).slice(0, 7)).toEqual([
      'Date',
      'User',
      'Billing Account',
      'Model',
      'API Key',
      'Type',
      'Requests',
    ])
    expect(cellValue(site.rows[1][1])).toBe('Alice Chen')
    expect(cellValue(site.rows[1][2])).toBe('Acme')
    expect(site.filename).toMatch(/^site-usage-day-/)
  })

  test('renders hourly exports with time header, sheet name and filename', () => {
    const sheet = buildSelfUsageExportSheet(
      exportData('hour', [item({ date: '2026-11-19 10:00' })]),
      translate
    )
    expect(cellValue(sheet.rows[0][0])).toBe('Time')
    expect(cellValue(sheet.rows[1][0])).toBe('2026-11-19 10:00')
    expect(sheet.sheet).toBe('Hourly Details')
    expect(sheet.filename).toMatch(/^usage-hour-/)
  })

  test('renders personal organization-billed rows with the billing account name', () => {
    const sheet = buildSelfUsageExportSheet(
      exportData('day', [
        item({
          billing_account_type: 'organization',
          organization_name: 'Acme',
        }),
      ]),
      translate
    )
    expect(cellValue(sheet.rows[1][1])).toBe('Acme')
  })
})
