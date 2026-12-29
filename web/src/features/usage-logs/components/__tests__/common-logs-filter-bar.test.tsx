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
import { useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getAllLogs, getLogStats } from '../../api'
import { CommonLogsFilterBar } from '../common-logs-filter-bar'
import { TaskLogsFilterBar } from '../task-logs-filter-bar'
import { UsageLogsProvider, useUsageLogsContext } from '../usage-logs-provider'
import { UsageLogsTable } from '../usage-logs-table'

const routeState = vi.hoisted(() => ({
  search: {} as Record<string, unknown>,
}))
const navigateMock = vi.hoisted(() => vi.fn())

vi.mock('@tanstack/react-router', () => ({
  getRouteApi: () => ({
    useSearch: () => routeState.search,
    useNavigate: () => navigateMock,
  }),
  useNavigate: () => navigateMock,
}))
vi.mock('@/components/data-table', async () => ({
  useDataTable: (await import('@/components/data-table/hooks/use-data-table'))
    .useDataTable,
  DataTableViewOptions: () => null,
  DataTablePage: ({ toolbar }: { toolbar: ReactNode }) => toolbar,
}))
vi.mock('../../lib/columns', () => ({ useColumnsByCategory: () => [] }))
vi.mock('../usage-logs-mobile-card', () => ({
  UsageLogsMobileList: () => null,
}))
vi.mock('@/features/organization/api', () => ({
  getOrganizations: vi.fn().mockResolvedValue({ data: [] }),
}))

function renderBar(
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  }),
  section: 'common' | 'task' | 'drawing' = 'common'
) {
  return render(
    <QueryClientProvider client={client}>
      <UsageLogsProvider>
        {section === 'common' ? (
          <CommonLogsFilterBar table={{} as never} />
        ) : (
          <TaskLogsFilterBar table={{} as never} logCategory={section} />
        )}
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

// Mounts the bar only after switching to "Only Mine", then switches back to
// "All" — the draft lives across the scope change, like the real page.
function ScopeHarness() {
  const { setViewScope } = useUsageLogsContext()
  const [mounted, setMounted] = useState(false)
  return (
    <>
      <button
        type='button'
        onClick={() => {
          setViewScope('self')
          setMounted(true)
        }}
      >
        start-self
      </button>
      <button type='button' onClick={() => setViewScope('all')}>
        to-all
      </button>
      {mounted ? <CommonLogsFilterBar table={{} as never} /> : null}
    </>
  )
}

function renderScopeHarness() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <UsageLogsProvider>
        <ScopeHarness />
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

test('a common log search shows one notification per distinct list or stats error', async () => {
  const original = api.defaults.adapter
  const previous = new Set(toast.getToasts().map((item) => item.id))
  const notifications = () =>
    toast.getToasts().filter((item) => !previous.has(item.id))
  let statsError = 'Invalid log filter'
  api.defaults.adapter = async (config) => ({
    config,
    status: 200,
    statusText: 'OK',
    headers: {},
    data: {
      success: false,
      message: config.url?.includes('/stat?')
        ? statsError
        : 'Invalid log filter',
    },
  })
  try {
    const params = { request_id: 'a' }
    await Promise.all([getAllLogs(params), getLogStats(params)])
    expect(notifications()).toMatchObject([{ title: 'Invalid log filter' }])

    statsError = 'Log statistics unavailable'
    await getLogStats(params)
    expect(notifications()).toMatchObject([
      { title: 'Invalid log filter' },
      { title: 'Log statistics unavailable' },
    ])
  } finally {
    api.defaults.adapter = original
    for (const item of notifications()) toast.dismiss(item.id)
  }
})

describe('log filter bars', () => {
  const adapter = api.defaults.adapter
  const requests: URL[] = []
  afterEach(() => {
    api.defaults.adapter = adapter
  })

  beforeEach(() => {
    routeState.search = {}
    navigateMock.mockClear()
    requests.length = 0
    api.defaults.adapter = async (config) => {
      requests.push(new URL(config.url ?? '', 'http://localhost'))
      return {
        config,
        status: 200,
        statusText: 'OK',
        headers: {},
        data: { success: true, data: { items: [], total: 1 } },
      }
    }
    useAuthStore.getState().auth.setUser(null)
  })

  test.each(['common', 'task', 'drawing'] as const)(
    '%s refreshes unchanged filters in place with empty fields and a shared page size',
    async (section) => {
      routeState.search = {
        startTime: 1700000000000,
        endTime: 1700003600000,
        page: 1,
        pageSize: 50,
        type: [],
        channel: '',
        ...(section === 'common' ? { model: 'astra' } : { filter: '354' }),
      }
      const client = new QueryClient()
      render(
        <QueryClientProvider client={client}>
          <UsageLogsProvider>
            <UsageLogsTable logCategory={section} />
          </UsageLogsProvider>
        </QueryClientProvider>
      )
      const count = section === 'common' ? 2 : 1
      await waitFor(() => expect(requests).toHaveLength(count))
      const initial = requests.splice(0)
      const list = initial.find((url) => !url.pathname.endsWith('/stat'))
      expect(list?.searchParams.get('page_size')).toBe('50')
      await userEvent.click(screen.getByRole('button', { name: 'Search' }))
      expect(navigateMock).not.toHaveBeenCalled()
      await waitFor(() => expect(requests).toHaveLength(count))
      expect(requests.map(String).sort()).toEqual(initial.map(String).sort())
    }
  )

  test.each(['common', 'task', 'drawing'] as const)(
    '%s returns to the first page when submitting unchanged filters from page 2',
    async (section) => {
      const filters =
        section === 'common' ? { model: 'astra' } : { filter: '354' }
      routeState.search = {
        startTime: 1700000000000,
        endTime: 1700003600000,
        page: 2,
        pageSize: 50,
        ...filters,
      }
      renderBar(new QueryClient(), section)
      await userEvent.click(screen.getByRole('button', { name: 'Search' }))
      expect(navigateMock).toHaveBeenCalledWith(
        expect.objectContaining({
          search: expect.objectContaining({
            ...filters,
            page: 1,
            pageSize: 50,
          }),
        })
      )
    }
  )

  test('an out-of-range log link replaces the URL only once while navigation is pending', async () => {
    routeState.search = { page: 2, pageSize: 50, model: 'astra' }
    const client = new QueryClient()
    const table = () => (
      <QueryClientProvider client={client}>
        <UsageLogsProvider>
          <UsageLogsTable logCategory='common' />
        </UsageLogsProvider>
      </QueryClientProvider>
    )
    const view = render(table())
    await waitFor(() => expect(navigateMock).toHaveBeenCalled())
    view.rerender(table())
    expect(navigateMock).toHaveBeenCalledTimes(1)
    const redirect = navigateMock.mock.calls[0][0]
    expect(redirect.replace).toBe(true)
    expect(redirect.search(routeState.search)).toEqual({
      model: 'astra',
      pageSize: 50,
      page: undefined,
    })
  })

  test('changing the model sends only the new list and stats requests', async () => {
    const client = new QueryClient()
    routeState.search = {
      startTime: 1700000000000,
      endTime: 1700003600000,
      page: 1,
      pageSize: 50,
      type: ['0'],
      model: 'astra',
    }
    const table = () => (
      <QueryClientProvider client={client}>
        <UsageLogsProvider>
          <UsageLogsTable logCategory='common' />
        </UsageLogsProvider>
      </QueryClientProvider>
    )
    const view = render(table())
    await waitFor(() => expect(requests).toHaveLength(2))
    requests.length = 0
    await userEvent.click(screen.getByRole('button', { name: /Expand/ }))
    const model = screen.getByPlaceholderText('Model Name')
    await userEvent.clear(model)
    await userEvent.type(model, 'video')
    await userEvent.click(screen.getByRole('button', { name: 'Search' }))
    expect(navigateMock).toHaveBeenCalledTimes(1)
    routeState.search = navigateMock.mock.calls[0][0].search
    view.rerender(table())
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(requests.map((url) => url.pathname).sort()).toEqual([
      '/api/log/self',
      '/api/log/self/stat',
    ])
    for (const url of requests) {
      expect(url.searchParams.get('model_name')).toBe('video')
    }
    expect(routeState.search.pageSize).toBe(50)
  })

  test('explains partial matching before the user opens advanced filters', () => {
    renderBar()

    expect(
      screen.getByText(
        'Text filters match 2+ characters anywhere, ignoring case. Use % as a wildcard. Channel and organization IDs match exactly.'
      )
    ).toBeVisible()
  })

  test('shows the matching rules inside the mobile filter drawer', async () => {
    const matchMedia = window.matchMedia
    const media = vi
      .spyOn(window, 'matchMedia')
      .mockImplementation((query) => ({
        ...matchMedia(query),
        matches: query === '(max-width: 640px)',
      }))
    try {
      renderBar()
      await userEvent.click(screen.getByRole('button', { name: 'Filter' }))
      expect(await screen.findByRole('dialog')).toHaveAccessibleDescription(
        'Text filters match 2+ characters anywhere, ignoring case. Use % as a wildcard. Channel and organization IDs match exactly. Adjust filters, then search to refresh the logs.'
      )
    } finally {
      media.mockRestore()
    }
  })

  test('admin view hides the billing selector and keeps the organization filter', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    renderBar()

    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: /Expand/ }))
    expect(screen.getByPlaceholderText('Organization ID')).toBeInTheDocument()
  })

  test('a stale admin billing type is neither shown nor counted', () => {
    routeState.search = { billingAccountType: 'organization' }
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    renderBar()

    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reset' })).toBeDisabled()
  })

  test('personal view keeps the billing selector', () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'member',
      role: ROLE.USER,
    })
    renderBar()

    expect(screen.getByText('All Billing Types')).toBeInTheDocument()
  })

  test('an admin scope switch does not re-emit a hidden billing type', async () => {
    routeState.search = { billingAccountType: 'organization' }
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    renderScopeHarness()

    await userEvent.click(screen.getByRole('button', { name: 'start-self' }))
    await userEvent.click(screen.getByRole('button', { name: 'to-all' }))
    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Search' }))
    const lastCall = navigateMock.mock.calls.at(-1)?.[0] as
      | { search?: Record<string, unknown> }
      | undefined
    expect(lastCall?.search).not.toHaveProperty('billingAccountType')
  })
})
