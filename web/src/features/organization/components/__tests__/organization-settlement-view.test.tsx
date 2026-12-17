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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { writeExcelSheet } from '@/lib/excel'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  currentOrganizationBillingMonth,
  recentOrganizationBillingMonths,
} from '../../lib'
import type { OrganizationBillingUserSummaryResponse } from '../../types'
import { OrganizationUsageSection } from '../organization-usage-section'

// The URL is the page's state, not this section's; the harness supplies the
// search params instead of standing up a route.
const pageRoute = vi.hoisted(() => ({
  search: {} as Record<string, unknown>,
  navigate: vi.fn(),
}))

vi.mock('../organization-page-provider', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../organization-page-provider')>()),
  useOrganizationSectionRoute: () => pageRoute,
  useOrganizationSurface: () => 'member',
}))

// The reads go through the real API functions so the test can see the wire
// params the backend would receive (`include_inactive=1`, the month range).
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    api: {
      ...actual.api,
      get: vi.fn(),
      post: vi.fn(),
      put: vi.fn(),
      patch: vi.fn(),
      delete: vi.fn(),
    },
  }
})

vi.mock('@/lib/excel', () => ({ writeExcelSheet: vi.fn() }))

const apiGetMock = vi.mocked(api.get)
const writeExcelMock = vi.mocked(writeExcelSheet)

const ORGANIZATION_ID = 7

function summaryData(
  overrides: Partial<OrganizationBillingUserSummaryResponse> = {}
): OrganizationBillingUserSummaryResponse {
  return {
    month: '2026-12',
    month_start: 1_764_547_200,
    month_end: 1_767_139_199,
    site_exchange_rate: 7.3,
    exchange_rates: [],
    items: [
      {
        responsible_user_id: 42,
        responsible_username: 'alice',
        responsible_display_name: 'Alice',
        role: 'member',
        status: 'active',
        quota: 1_000_000,
        request_count: 120,
        prompt_tokens: 1_000,
        completion_tokens: 500,
        token_count: 2,
        platform_amount: 14.6,
        settlement_amount: 16,
      },
      {
        responsible_user_id: 43,
        responsible_username: 'bob',
        responsible_display_name: 'Bob',
        role: 'member',
        status: 'removed',
        quota: 500_000,
        request_count: 40,
        prompt_tokens: 300,
        completion_tokens: 100,
        token_count: 1,
        platform_amount: 7.3,
        settlement_amount: 8.2,
      },
    ],
    ...overrides,
  }
}

function cellValue(cell: unknown): unknown {
  if (cell && typeof cell === 'object' && 'value' in cell) {
    return (cell as { value?: unknown }).value
  }
  return cell
}

function sectionElement(client: QueryClient) {
  return (
    <QueryClientProvider client={client}>
      <OrganizationUsageSection
        organizationId={ORGANIZATION_ID}
        canView
        onForbidden={() => undefined}
      />
    </QueryClientProvider>
  )
}

function renderSection(client?: QueryClient) {
  return render(
    sectionElement(
      client ??
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
    )
  )
}

function billingCall() {
  return apiGetMock.mock.calls.find(([url]) =>
    String(url).endsWith('/billing/user-summaries')
  )
}

beforeEach(() => {
  pageRoute.search = {}
  pageRoute.navigate.mockReset()
  // The settlement page is a CNY report: the amounts are already CNY and must
  // not be converted by the site rate a second time.
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
      },
    },
  }))
  apiGetMock.mockReset().mockImplementation(async (url: string) => {
    if (String(url).endsWith('/billing/user-summaries')) {
      return { data: { success: true, data: summaryData() } } as never
    }
    return { data: { success: false } } as never
  })
  writeExcelMock.mockClear()
})

describe('organization settlement view', () => {
  test('toggles from request detail to member settlement through the URL', async () => {
    renderSection()

    const detail = await screen.findByRole('button', { name: 'Usage detail' })
    const settlement = screen.getByRole('button', {
      name: 'Member settlement',
    })
    expect(detail).toHaveAttribute('aria-pressed', 'true')
    expect(settlement).toHaveAttribute('aria-pressed', 'false')

    await userEvent.click(settlement)

    await waitFor(() => {
      expect(pageRoute.navigate).toHaveBeenCalled()
    })
    const options = pageRoute.navigate.mock.calls[0]?.[0] as {
      search: (previous: Record<string, unknown>) => Record<string, unknown>
    }
    expect(options.search({ page: 2 })).toMatchObject({
      page: 2,
      usageView: 'settlement',
    })
  })

  test('renders the settlement view from the URL search state', async () => {
    pageRoute.search = { usageView: 'settlement' }
    renderSection()

    expect(await screen.findByText('Alice')).toBeInTheDocument()

    for (const header of [
      'Member',
      'Status',
      'Quota',
      'Platform amount',
      'Settlement amount',
      'Requests',
    ]) {
      expect(
        screen.getByRole('columnheader', { name: header })
      ).toBeInTheDocument()
    }

    const aliceRow = screen.getByText('Alice').closest('tr')
    expect(aliceRow).not.toBeNull()
    expect(
      within(aliceRow as HTMLElement).getByText('Active')
    ).toBeInTheDocument()
    expect(
      within(aliceRow as HTMLElement).getByText('1,000,000')
    ).toBeInTheDocument()
    expect(
      within(aliceRow as HTMLElement).getByText('¥14.6')
    ).toBeInTheDocument()
    expect(within(aliceRow as HTMLElement).getByText('¥16')).toBeInTheDocument()
    expect(within(aliceRow as HTMLElement).getByText('120')).toBeInTheDocument()
  })

  test('queries the default current month and asks for inactive members', async () => {
    pageRoute.search = { usageView: 'settlement' }
    renderSection()

    await screen.findByText('Alice')

    expect(billingCall()?.[0]).toBe(
      `/api/organizations/${ORGANIZATION_ID}/billing/user-summaries`
    )
    expect(billingCall()?.[1]).toEqual({
      params: {
        month: currentOrganizationBillingMonth(),
        include_inactive: 1,
      },
    })
  })

  test('sends the selected month range and labels a removed member', async () => {
    pageRoute.search = {
      usageView: 'settlement',
      usageSettlementStart: '2026-10',
      usageSettlementEnd: '2026-12',
    }
    renderSection()

    expect(await screen.findByText('Bob')).toBeInTheDocument()

    expect(billingCall()?.[1]).toEqual({
      params: {
        start_month: '2026-10',
        end_month: '2026-12',
        include_inactive: 1,
      },
    })

    const bobRow = screen.getByText('Bob').closest('tr')
    expect(bobRow).not.toBeNull()
    expect(
      within(bobRow as HTMLElement).getByText('Removed')
    ).toBeInTheDocument()
  })

  test('exports the settlement rows with the platform and settlement columns', async () => {
    pageRoute.search = { usageView: 'settlement' }
    renderSection()

    await screen.findByText('Alice')

    await userEvent.click(screen.getByRole('button', { name: 'Export' }))

    await waitFor(() => {
      expect(writeExcelMock).toHaveBeenCalled()
    })

    const sheet = writeExcelMock.mock.calls[0]?.[0]
    expect(sheet).toBeDefined()
    expect(sheet?.rows[0].map(cellValue)).toEqual([
      'Member',
      'Status',
      'Quota',
      'Platform amount (CNY)',
      'Settlement amount (CNY)',
      'Requests',
    ])
    expect(sheet?.rows[2].map(cellValue)).toEqual([
      'Bob',
      'Removed',
      500_000,
      7.3,
      8.2,
      40,
    ])
    expect(sheet?.filename).toContain('2026-12')
    expect(sheet?.filename.endsWith('.xlsx')).toBe(true)
  })

  test('shows settlement amounts and export headers as CNY when display currency is USD', async () => {
    useSystemConfigStore.setState((state) => ({
      config: {
        ...state.config,
        currency: {
          ...DEFAULT_CURRENCY_CONFIG,
          quotaDisplayType: 'USD',
          usdExchangeRate: 1,
        },
      },
    }))
    pageRoute.search = { usageView: 'settlement' }
    renderSection()

    await screen.findByText('Alice')
    const aliceRow = screen.getByText('Alice').closest('tr')
    expect(aliceRow).not.toBeNull()
    expect(
      within(aliceRow as HTMLElement).getByText('¥14.6')
    ).toBeInTheDocument()
    expect(within(aliceRow as HTMLElement).getByText('¥16')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(writeExcelMock).toHaveBeenCalled())
    const sheet = writeExcelMock.mock.calls[0]?.[0]
    expect(sheet?.rows[0].map(cellValue)).toContain('Platform amount (CNY)')
    expect(sheet?.rows[0].map(cellValue)).toContain('Settlement amount (CNY)')
  })

  test('normalizes both endpoints when narrowing a reordered range from the start selector', async () => {
    const months = recentOrganizationBillingMonths()
    pageRoute.search = {
      usageView: 'settlement',
      usageSettlementStart: months[0],
      usageSettlementEnd: months[3],
    }
    renderSection()

    await screen.findByText('Alice')
    await userEvent.click(screen.getByRole('combobox', { name: 'From month' }))
    await userEvent.click(
      await screen.findByRole('option', { name: months[2] })
    )

    await waitFor(() => expect(pageRoute.navigate).toHaveBeenCalled())
    const options = pageRoute.navigate.mock.calls.at(-1)?.[0] as {
      search: (previous: Record<string, unknown>) => Record<string, unknown>
    }
    expect(options.search({})).toMatchObject({
      usageSettlementStart: months[2],
      usageSettlementEnd: months[0],
    })
  })

  test('normalizes both endpoints when narrowing a reordered range from the end selector', async () => {
    const months = recentOrganizationBillingMonths()
    pageRoute.search = {
      usageView: 'settlement',
      usageSettlementStart: months[0],
      usageSettlementEnd: months[3],
    }
    renderSection()

    await screen.findByText('Alice')
    await userEvent.click(screen.getByRole('combobox', { name: 'To month' }))
    await userEvent.click(
      await screen.findByRole('option', { name: months[2] })
    )

    await waitFor(() => expect(pageRoute.navigate).toHaveBeenCalled())
    const options = pageRoute.navigate.mock.calls.at(-1)?.[0] as {
      search: (previous: Record<string, unknown>) => Record<string, unknown>
    }
    expect(options.search({})).toMatchObject({
      usageSettlementStart: months[3],
      usageSettlementEnd: months[2],
    })
  })

  test('disables export and marks the table pending while placeholder rows show another period', async () => {
    const months = recentOrganizationBillingMonths()
    const firstMonth = months[1]
    const nextMonth = months[0]
    pageRoute.search = {
      usageView: 'settlement',
      usageSettlementStart: firstMonth,
      usageSettlementEnd: firstMonth,
    }
    let resolveNext: ((value: unknown) => void) | undefined
    let calls = 0
    apiGetMock.mockImplementation((url: string) => {
      if (String(url).endsWith('/billing/user-summaries')) {
        calls += 1
        if (calls === 1) {
          return Promise.resolve({
            data: {
              success: true,
              data: summaryData({ month: firstMonth }),
            },
          }) as never
        }
        return new Promise((resolve) => {
          resolveNext = resolve
        }) as never
      }
      return Promise.resolve({ data: { success: false } } as never)
    })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const view = renderSection(queryClient)
    expect(await screen.findByText('Alice')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()

    pageRoute.search = {
      usageView: 'settlement',
      usageSettlementStart: nextMonth,
      usageSettlementEnd: nextMonth,
    }
    view.rerender(sectionElement(queryClient))

    const exportButton = screen.getByRole('button', { name: 'Export' })
    await waitFor(() => expect(exportButton).toBeDisabled())
    expect(screen.getByRole('status')).toHaveTextContent('Loading...')
    expect(screen.getByText('Alice')).toBeInTheDocument()

    resolveNext?.({
      data: { success: true, data: summaryData({ month: nextMonth }) },
    })
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
    )
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  test('shows an empty state when no member was charged in the range', async () => {
    pageRoute.search = { usageView: 'settlement' }
    apiGetMock.mockImplementation(async (url: string) => {
      if (String(url).endsWith('/billing/user-summaries')) {
        return {
          data: { success: true, data: summaryData({ items: [] }) },
        } as never
      }
      return { data: { success: false } } as never
    })
    renderSection()

    expect(
      await screen.findByText('No member was charged in this range.')
    ).toBeInTheDocument()
  })

  test('offers a retry instead of an endless skeleton when the read fails', async () => {
    pageRoute.search = { usageView: 'settlement' }
    apiGetMock.mockRejectedValueOnce(new Error('network'))
    renderSection()

    expect(await screen.findByRole('alert')).toHaveTextContent('Failed to load')

    apiGetMock.mockImplementation(async (url: string) => {
      if (String(url).endsWith('/billing/user-summaries')) {
        return { data: { success: true, data: summaryData() } } as never
      }
      return { data: { success: false } } as never
    })
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))

    await waitFor(() => {
      expect(screen.getByText('Alice')).toBeInTheDocument()
    })
  })
})
