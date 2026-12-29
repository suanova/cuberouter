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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  defaultStringifySearch,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { PageFooterProvider } from '@/components/layout/components/page-footer'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getAllLogs, getLogStats } from '../../api'
import { usageLogSchema } from '../../data/schema'
import { UsageLogsProvider, useUsageLogsContext } from '../usage-logs-provider'
import { UsageLogsTable } from '../usage-logs-table'

// Node cannot resolve the external icon catalog's fluent-emoji directory imports.
vi.mock('@lobehub/icons', () => ({}))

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
      {mounted ? <UsageLogsTable logCategory='common' /> : null}
    </>
  )
}

async function renderLogs(
  search: Record<string, unknown> = {},
  section: 'common' | 'task' | 'drawing' = 'common',
  switchScope = false
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute({ component: Outlet })
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
    component: Outlet,
  })
  const logs = createRoute({
    getParentRoute: () => authenticated,
    path: 'usage-logs/$section',
    component: function LogPage() {
      const [footer, setFooter] = useState<HTMLDivElement | null>(null)
      return (
        <PageFooterProvider container={footer}>
          <UsageLogsProvider>
            {switchScope ? (
              <ScopeHarness />
            ) : (
              <UsageLogsTable logCategory={section} />
            )}
          </UsageLogsProvider>
          <div ref={setFooter} />
        </PageFooterProvider>
      )
    },
  })
  const history = createMemoryHistory({
    initialEntries: [`/usage-logs/${section}${defaultStringifySearch(search)}`],
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([logs])]),
    history,
  })
  const replacements: string[] = []
  history.subscribe(({ action, location }) => {
    if (action.type === 'REPLACE') replacements.push(location.href)
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('button', {
    name: switchScope ? 'start-self' : /^(Reset|Filter)$/,
  })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  return { router, replacements }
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
  let total = 1
  afterEach(() => {
    api.defaults.adapter = adapter
    useAuthStore.getState().auth.reset()
    vi.restoreAllMocks()
  })

  beforeEach(() => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
    requests.length = 0
    total = 1
    api.defaults.adapter = async (config) => {
      const url = new URL(config.url ?? '', 'http://localhost')
      const response = { config, status: 200, statusText: 'OK', headers: {} }
      if (url.pathname === '/api/organizations') {
        return { ...response, data: { success: true, data: [] } }
      }
      if (url.pathname === '/api/status') {
        return { ...response, data: { success: true, data: {} } }
      }
      requests.push(url)
      if (url.pathname.endsWith('/stat')) {
        return {
          ...response,
          data: {
            success: true,
            data: { personal_quota: 30, rpm: 1, tpm: 24 },
          },
        }
      }
      const page = Number(url.searchParams.get('p'))
      const size = Number(url.searchParams.get('page_size'))
      const items = []
      if (url.pathname.startsWith('/api/log') && (page - 1) * size < total) {
        items.push(
          usageLogSchema.parse({
            id: 1,
            user_id: 2,
            created_at: 1700000000,
            type: 2,
            content: '',
            token_name: 'Demo key',
            model_name:
              url.searchParams.get('model_name') === 'video'
                ? 'Video-Pro'
                : 'Astra-XL',
          })
        )
      }
      return { ...response, data: { success: true, data: { items, total } } }
    }
    useAuthStore.getState().auth.setUser(null)
  })

  test.each(['common', 'task', 'drawing'] as const)(
    '%s refreshes unchanged filters in place with empty fields and a shared page size',
    async (section) => {
      const { router } = await renderLogs(
        {
          startTime: 1700000000000,
          endTime: 1700003600000,
          page: 1,
          pageSize: 50,
          type: [],
          channel: '',
          ...(section === 'common' ? { model: 'astra' } : { filter: '354' }),
        },
        section
      )
      const href = router.history.location.href
      const count = section === 'common' ? 2 : 1
      expect(requests).toHaveLength(count)
      const initial = requests.splice(0)
      const list = initial.find((url) => !url.pathname.endsWith('/stat'))
      expect(list?.searchParams.get('page_size')).toBe('50')
      await userEvent.click(screen.getByRole('button', { name: 'Search' }))
      await waitFor(() => expect(requests).toHaveLength(count))
      expect(router.history.location.href).toBe(href)
      expect(requests.map(String).sort()).toEqual(initial.map(String).sort())
    }
  )

  test.each(['common', 'task', 'drawing'] as const)(
    '%s returns to the first page when submitting unchanged filters from page 2',
    async (section) => {
      total = 51
      const filters =
        section === 'common' ? { model: 'astra' } : { filter: '354' }
      const { router } = await renderLogs(
        {
          startTime: 1700000000000,
          endTime: 1700003600000,
          page: 2,
          pageSize: 50,
          ...filters,
        },
        section
      )
      const previous = screen.getByRole('button', {
        name: 'Go to previous page',
      })
      expect(previous).toBeEnabled()
      await userEvent.click(screen.getByRole('button', { name: 'Search' }))
      await waitFor(() => expect(previous).toBeDisabled())
      expect(router.state.location.search).toMatchObject({
        ...filters,
        page: 1,
        pageSize: 50,
      })
    }
  )

  test('an out-of-range log link is replaced once and shows the first matching row', async () => {
    const { router, replacements } = await renderLogs({
      page: 2,
      pageSize: 50,
      model: 'astra',
    })
    expect(await screen.findByText('Astra-XL')).toBeVisible()
    expect(replacements).toHaveLength(1)
    expect(router.state.location.search).toEqual({
      model: 'astra',
      pageSize: 50,
    })
    expect(
      screen.getByRole('button', { name: 'Go to previous page' })
    ).toBeDisabled()
  })

  test('changing the model sends only the new list and stats requests', async () => {
    const { router } = await renderLogs({
      startTime: 1700000000000,
      endTime: 1700003600000,
      page: 1,
      pageSize: 50,
      type: ['0'],
      model: 'astra',
    })
    expect(await screen.findByText('Astra-XL')).toBeVisible()
    requests.length = 0
    await userEvent.click(screen.getByRole('button', { name: /Expand/ }))
    const model = screen.getByPlaceholderText('Model Name')
    await userEvent.clear(model)
    await userEvent.type(model, 'video')
    await userEvent.click(screen.getByRole('button', { name: 'Search' }))
    expect(await screen.findByText('Video-Pro')).toBeVisible()
    expect(requests.map((url) => url.pathname).sort()).toEqual([
      '/api/log/self',
      '/api/log/self/stat',
    ])
    for (const url of requests) {
      expect(url.searchParams.get('model_name')).toBe('video')
    }
    expect(router.state.location.search).toMatchObject({ pageSize: 50 })
  })

  test('explains partial matching before the user opens advanced filters', async () => {
    await renderLogs()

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
      await renderLogs()
      expect(await screen.findByText('Astra-XL')).toBeVisible()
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
    await renderLogs()

    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: /Expand/ }))
    expect(screen.getByPlaceholderText('Organization ID')).toBeInTheDocument()
  })

  test('a stale admin billing type is neither shown nor counted', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    await renderLogs({ billingAccountType: 'organization' })

    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reset' })).toBeDisabled()
  })

  test('personal view keeps the billing selector', async () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'member',
      role: ROLE.USER,
    })
    await renderLogs()

    expect(screen.getByText('All Billing Types')).toBeInTheDocument()
  })

  test('an admin scope switch does not re-emit a hidden billing type', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    const { router } = await renderLogs(
      { billingAccountType: 'organization' },
      'common',
      true
    )

    await userEvent.click(screen.getByRole('button', { name: 'start-self' }))
    await userEvent.click(screen.getByRole('button', { name: 'to-all' }))
    expect(screen.queryByText('All Billing Types')).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty(
        'billingAccountType'
      )
    )
  })
})
