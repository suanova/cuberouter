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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { getOrganizations } from '@/features/organization/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import {
  exportSelfUsage,
  exportSiteUsage,
  getSelfUsage,
  getSiteUsage,
} from '../api'
import { UsagePage, type UsageSearch } from '../index'
import type { SelfUsageData, SiteUsageData } from '../types'

function setDisplay(type: CurrencyDisplayType, rate = 1): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: rate,
        customCurrencyExchangeRate: rate,
      },
    },
  }))
}

vi.mock('../api', () => ({
  getSelfUsage: vi.fn(),
  exportSelfUsage: vi.fn(),
  getSiteUsage: vi.fn(),
  exportSiteUsage: vi.fn(),
}))
vi.mock('@/features/organization/api', () => ({ getOrganizations: vi.fn() }))
vi.mock('../components/usage-date-range-picker', () => ({
  UsageDateRangePicker: () => <div data-testid='date-range-picker' />,
}))
vi.mock('../components/usage-charts', () => ({
  UsageCharts: (props: { points: SelfUsageData['charts'] }) => (
    <div
      data-testid='usage-charts'
      data-points-total={props.points.reduce(
        (sum, point) => sum + point.quota,
        0
      )}
    />
  ),
}))
vi.mock('../components/usage-table', () => ({
  UsageTable: (props: {
    data: SelfUsageData
    onExport: (granularity: 'day' | 'hour') => void
  }) => {
    const row = props.data.rows.items[0]
    return (
      <div
        data-testid='usage-table'
        data-total-quota={props.data.totals.quota}
        data-row-original-quota={row?.original_quota}
        data-row-discount-rate={row?.discount_rate}
      >
        {row?.model_name}
        <button type='button' onClick={() => props.onExport('hour')}>
          export-hour
        </button>
      </div>
    )
  },
}))
const exportFileMock = vi.hoisted(() => ({
  buildSelfUsageExportSheet: vi.fn(() => ({
    rows: [],
    columns: [],
    filename: 'usage.xlsx',
  })),
  writeSelfUsageExportFile: vi.fn(),
}))
vi.mock('../lib/usage-export', () => exportFileMock)

const getSelfUsageMock = vi.mocked(getSelfUsage)
const exportSelfUsageMock = vi.mocked(exportSelfUsage)
const getSiteUsageMock = vi.mocked(getSiteUsage)
const exportSiteUsageMock = vi.mocked(exportSiteUsage)
const getOrganizationsMock = vi.mocked(getOrganizations)

function usageData(backfillComplete: boolean): SelfUsageData {
  const stat = {
    request_count: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    cache_tokens: 0,
    quota: 0,
    remaining_quota: 0,
  }
  return {
    backfill_complete: backfillComplete,
    range: {
      start: '2026-11-03',
      end: '2026-11-03',
      start_timestamp: 0,
      end_timestamp: 0,
    },
    overview: { personal: stat, organization: null },
    rows: {
      page: 1,
      page_size: 20,
      total: 1,
      items: [
        {
          date: '2026-11-03',
          type: 'text',
          billing_account_type: 'personal',
          organization_id: 0,
          organization_name: '',
          token_id: 1,
          token_name: 'k1',
          model_name: 'gpt-4o',
          request_count: 1,
          success_count: 1,
          failure_count: 0,
          prompt_tokens: 0,
          completion_tokens: 0,
          cache_tokens: 0,
          quota: 0,
          original_quota: 0,
          discount_rate: 1,
        },
      ],
    },
    totals: {
      request_count: 0,
      success_count: 0,
      failure_count: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      cache_tokens: 0,
      quota: 0,
    },
    charts: [],
    filter_options: { models: [], tokens: [] },
  }
}

function siteUsageData(): SiteUsageData {
  const data = usageData(true)
  return {
    backfill_complete: true,
    range: data.range,
    rows: {
      page: 1,
      page_size: 20,
      total: 1,
      items: [
        {
          ...data.rows.items[0],
          user_id: 101,
          user_name: 'Alice Chen',
        },
      ],
    },
    totals: data.totals,
    charts: [],
    filter_options: {
      models: [],
      tokens: [],
      users: [],
      organizations: [],
    },
  }
}

function renderUsagePage(
  search: UsageSearch,
  organizations: { id: number; name: string }[] = []
) {
  getOrganizationsMock.mockResolvedValue({
    success: true,
    data: organizations as never,
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const ui = (nextSearch: UsageSearch) => (
    <QueryClientProvider client={client}>
      <UsagePage search={nextSearch} onSearchChange={() => undefined} />
    </QueryClientProvider>
  )
  const rendered = render(ui(search))
  return {
    rerender: (nextSearch: UsageSearch) => rendered.rerender(ui(nextSearch)),
  }
}

describe('UsagePage', () => {
  beforeEach(() => {
    useAuthStore.getState().auth.setUser(null)
    useSystemConfigStore.setState((state) => ({
      config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
    }))
    vi.clearAllMocks()
  })

  test('shows only the preparation notice until the history backfill completes', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(false),
    })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    expect(
      await screen.findByText('History is still being prepared.')
    ).toBeInTheDocument()
    expect(screen.queryByText('Personal')).not.toBeInTheDocument()
    expect(screen.queryByTestId('usage-charts')).not.toBeInTheDocument()
    expect(screen.queryByTestId('usage-table')).not.toBeInTheDocument()
  })

  test('renders usage content accessibly once the history backfill completes', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    const table = await screen.findByTestId('usage-table')
    expect(
      screen.queryByText('History is still being prepared.')
    ).not.toBeInTheDocument()
    expect(table.closest('[aria-hidden="true"]')).toBeNull()
    expect(screen.getByText('Personal')).toBeInTheDocument()
    expect(await screen.findByTestId('usage-charts')).toBeInTheDocument()
  })

  test('keeps the previous rows visible while the next range loads', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })

    const page = renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })
    const table = await screen.findByTestId('usage-table')
    expect(table).toHaveTextContent('gpt-4o')

    getSelfUsageMock.mockReturnValue(new Promise(() => undefined))
    page.rerender({ start: '2026-11-02', end: '2026-11-02' })

    await waitFor(() => {
      expect(getSelfUsageMock).toHaveBeenCalledTimes(2)
    })
    expect(screen.getByTestId('usage-table')).toHaveTextContent('gpt-4o')
  })

  test('shows an error state instead of zero figures when the request fails', async () => {
    getSelfUsageMock.mockRejectedValue(new Error('boom'))

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    expect(await screen.findByText('Failed to load')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByText('Personal')).not.toBeInTheDocument()
    expect(screen.queryByTestId('usage-charts')).not.toBeInTheDocument()
    expect(screen.queryByTestId('usage-table')).not.toBeInTheDocument()
  })

  test('falls back to a member organization when the URL id is unknown', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })

    renderUsagePage(
      {
        start: '2026-11-03',
        end: '2026-11-03',
        overviewOrganizationId: '999',
      },
      [{ id: 9, name: 'Acme' }]
    )

    await waitFor(() => {
      const calls = getSelfUsageMock.mock.calls
      const last = calls.at(-1)?.[0]
      expect(last?.overview_organization_id).toBe(9)
    })
    expect(
      getSelfUsageMock.mock.calls.some(
        (call) => call[0].overview_organization_id === 999
      )
    ).toBe(false)
  })

  test('exports the applied filters at the chosen granularity', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })
    exportSelfUsageMock.mockResolvedValue({
      success: true,
      data: {
        granularity: 'hour',
        items: [
          {
            date: '2026-11-03 10:00',
            type: 'input_token',
            billing_account_type: 'personal',
            organization_id: 0,
            organization_name: '',
            token_id: 1,
            token_name: 'key-1',
            model_name: 'gpt-4o',
            quantity: 100,
            request_count: 0,
            success_count: 0,
            failure_count: 0,
            original_quota: 10,
            quota: 10,
          },
        ],
        total: 1,
        exported: 1,
        truncated: false,
      },
    })

    renderUsagePage(
      {
        start: '2026-11-03',
        end: '2026-11-03',
        model: 'gpt-4o',
        token: 'key-1',
        tokenId: '1',
        billingAccountType: 'organization',
        organizationId: '9',
      },
      [{ id: 9, name: 'Acme' }]
    )

    await userEvent.click(
      await screen.findByRole('button', { name: 'export-hour' })
    )
    await waitFor(() => expect(exportSelfUsageMock).toHaveBeenCalled())
    expect(exportSelfUsageMock).toHaveBeenCalledWith({
      start: '2026-11-03',
      end: '2026-11-03',
      granularity: 'hour',
      model_name: 'gpt-4o',
      token_name: 'key-1',
      token_id: 1,
      billing_account_type: 'organization',
      organization_id: 9,
    })
    await waitFor(() =>
      expect(exportFileMock.writeSelfUsageExportFile).toHaveBeenCalled()
    )
  })

  test('normal users only see their own usage without a scope switch', async () => {
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    expect(await screen.findByTestId('usage-table')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'All' })).not.toBeInTheDocument()
    expect(getSiteUsageMock).not.toHaveBeenCalled()
  })

  test('admins default to site-wide usage without the account overview', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.ADMIN,
    })
    getSiteUsageMock.mockResolvedValue({
      success: true,
      data: siteUsageData(),
    })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    const table = await screen.findByTestId('usage-table')
    expect(table).toHaveTextContent('gpt-4o')
    expect(screen.queryByText('Personal')).not.toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'All' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(getSiteUsageMock).toHaveBeenCalledTimes(1)
    expect(getSelfUsageMock).not.toHaveBeenCalled()
  })

  test('admins can view only their own usage', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.ADMIN,
    })
    getSelfUsageMock.mockResolvedValue({
      success: true,
      data: usageData(true),
    })

    renderUsagePage({
      start: '2026-11-03',
      end: '2026-11-03',
      scope: 'self',
    })

    expect(await screen.findByText('Personal')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Only Mine' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(getSelfUsageMock).toHaveBeenCalledTimes(1)
    expect(getSiteUsageMock).not.toHaveBeenCalled()
  })

  test('exports site-wide rows through the site endpoint with user columns', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.ADMIN,
    })
    getSiteUsageMock.mockResolvedValue({
      success: true,
      data: siteUsageData(),
    })
    exportSiteUsageMock.mockResolvedValue({
      success: true,
      data: {
        granularity: 'hour',
        items: [
          {
            date: '2026-11-03 10:00',
            type: 'input_token',
            billing_account_type: 'personal',
            organization_id: 0,
            organization_name: '',
            token_id: 1,
            token_name: 'key-1',
            model_name: 'gpt-4o',
            quantity: 100,
            request_count: 0,
            success_count: 0,
            failure_count: 0,
            original_quota: 10,
            quota: 10,
          },
        ],
        total: 1,
        exported: 1,
        truncated: false,
      },
    })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    await userEvent.click(
      await screen.findByRole('button', { name: 'export-hour' })
    )
    await waitFor(() => expect(exportSiteUsageMock).toHaveBeenCalled())
    expect(exportSelfUsageMock).not.toHaveBeenCalled()
    expect(exportFileMock.buildSelfUsageExportSheet).toHaveBeenCalledWith(
      expect.objectContaining({ granularity: 'hour' }),
      expect.any(Function),
      { variant: 'site' }
    )
  })

  test('site-wide requests and exports omit a stale billing filter', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.ADMIN,
    })
    getSiteUsageMock.mockResolvedValue({
      success: true,
      data: siteUsageData(),
    })
    exportSiteUsageMock.mockResolvedValue({
      success: true,
      data: {
        granularity: 'hour',
        items: [
          {
            date: '2026-11-03 10:00',
            type: 'input_token',
            billing_account_type: 'personal',
            organization_id: 0,
            organization_name: '',
            token_id: 1,
            token_name: 'key-1',
            model_name: 'gpt-4o',
            quantity: 100,
            request_count: 0,
            success_count: 0,
            failure_count: 0,
            original_quota: 10,
            quota: 10,
          },
        ],
        total: 1,
        exported: 1,
        truncated: false,
      },
    })

    renderUsagePage({
      start: '2026-11-03',
      end: '2026-11-03',
      billingAccountType: 'organization',
    })

    await screen.findByTestId('usage-table')
    expect(getSiteUsageMock.mock.calls[0]?.[0]).not.toHaveProperty(
      'billing_account_type'
    )

    await userEvent.click(screen.getByRole('button', { name: 'export-hour' }))
    await waitFor(() => expect(exportSiteUsageMock).toHaveBeenCalled())
    expect(exportSiteUsageMock.mock.calls[0]?.[0]).not.toHaveProperty(
      'billing_account_type'
    )
  })

  test('renders the personal overview cost with exactly two decimals', async () => {
    setDisplay('CNY', 7.3)
    const data = usageData(true)
    data.overview.personal.quota = 821_918
    getSelfUsageMock.mockResolvedValue({ success: true, data })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    expect(await screen.findByText('¥12.00')).toBeInTheDocument()
    expect(screen.queryByText('¥12')).not.toBeInTheDocument()
  })

  test('passes the shared totals and new cost fields to the chart and table', async () => {
    const data = usageData(true)
    data.rows.items[0] = {
      ...data.rows.items[0],
      quota: 500_000,
      original_quota: 640_000,
      discount_rate: 0.78125,
    }
    data.totals.quota = 500_000
    data.charts = [
      {
        date: '2026-11-03',
        model_name: 'gpt-4o',
        request_count: 1,
        quota: 500_000,
      },
    ]
    getSelfUsageMock.mockResolvedValue({ success: true, data })

    renderUsagePage({ start: '2026-11-03', end: '2026-11-03' })

    const table = await screen.findByTestId('usage-table')
    expect(table).toHaveAttribute('data-total-quota', '500000')
    expect(table).toHaveAttribute('data-row-original-quota', '640000')
    expect(table).toHaveAttribute('data-row-discount-rate', '0.78125')
    const chart = await screen.findByTestId('usage-charts')
    expect(chart).toHaveAttribute('data-points-total', '500000')
  })
})
