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
import { useEffect } from 'react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import {
  deleteAdminApiKey,
  fetchAdminTokenKey,
  getAdminApiKeys,
  getAdminTokenUsageSummary,
  getSelfApiKeys,
  getSelfTokenUsageSummary,
  updateAdminApiKeyStatus,
} from '../../api'
import type { ApiKey } from '../../types'
import { ApiKeysDialogs } from '../api-keys-dialogs'
import { ApiKeysProvider, useApiKeys } from '../api-keys-provider'
import { ApiKeysTable } from '../api-keys-table'

const search = vi.hoisted(() => ({ value: {} as Record<string, unknown> }))
const updateOrganizationTokenMock = vi.hoisted(() => vi.fn())
const deleteOrganizationTokenMock = vi.hoisted(() => vi.fn())
const getOrganizationGroupSourceMock = vi.hoisted(() => vi.fn())
const navigate = vi.hoisted(() => vi.fn())
const routeApi = vi.hoisted(() => ({
  useSearch: () => search.value,
  useNavigate: () => navigate,
}))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  getRouteApi: () => routeApi,
}))

vi.mock('@/features/organization/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/organization/api')>()),
  updateOrganizationToken: updateOrganizationTokenMock,
  deleteOrganizationToken: deleteOrganizationTokenMock,
  getOrganizationGroupSource: getOrganizationGroupSourceMock,
}))

vi.mock('@/lib/copy-to-clipboard', () => ({
  copyToClipboard: vi.fn().mockResolvedValue(true),
}))

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  getSelfApiKeys: vi.fn(),
  getAdminApiKeys: vi.fn(),
  getSelfTokenUsageSummary: vi.fn(),
  getAdminTokenUsageSummary: vi.fn(),
  fetchAdminTokenKey: vi.fn(),
  updateAdminApiKeyStatus: vi.fn(),
  deleteAdminApiKey: vi.fn(),
}))

const getSelfApiKeysMock = vi.mocked(getSelfApiKeys)
const getAdminApiKeysMock = vi.mocked(getAdminApiKeys)
const getSelfTokenUsageSummaryMock = vi.mocked(getSelfTokenUsageSummary)
const getAdminTokenUsageSummaryMock = vi.mocked(getAdminTokenUsageSummary)
const fetchAdminTokenKeyMock = vi.mocked(fetchAdminTokenKey)
const updateAdminApiKeyStatusMock = vi.mocked(updateAdminApiKeyStatus)
const deleteAdminApiKeyMock = vi.mocked(deleteAdminApiKey)
const copyToClipboardMock = vi.mocked(copyToClipboard)

let mobileViewport = false
Object.defineProperty(window, 'matchMedia', {
  configurable: true,
  value: (query: string) => ({
    matches: mobileViewport && query.includes('(max-width: 640px)'),
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  }),
})

function apiKey(overrides: Partial<ApiKey> = {}): ApiKey {
  return {
    id: 1,
    name: 'Personal key',
    key: 'abcd**********wxyz',
    status: 1,
    remain_quota: 1_000_000,
    used_quota: 20_000,
    unlimited_quota: false,
    expired_time: -1,
    created_time: 1_700_000_000,
    accessed_time: 1_700_000_100,
    group: 'default',
    auto_groups: null,
    cross_group_retry: false,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    scope_type: 'personal',
    ...overrides,
  }
}

const personalKey = apiKey({
  model_limits_enabled: true,
  model_limits: '',
  allow_ips: '1.2.3.4',
})

const memberOrganizationKey = apiKey({
  id: 5,
  name: 'My org key',
  scope_type: 'organization',
  organization_id: 9,
  organization_name: 'Acme',
  visibility: 'private',
  creator_user_id: 7,
  responsible_user_id: 7,
  unlimited_quota: false,
  remain_quota: 500_000,
})

const organizationKey = apiKey({
  id: 2,
  name: 'Team key',
  key: 'orgsecret1234567890',
  key_preview: 'sk-orgs********7890',
  scope_type: 'organization',
  organization_id: 9,
  organization_name: 'Acme',
  visibility: 'public',
  unlimited_quota: true,
  model_limits_enabled: true,
  model_limits: 'gpt-5',
})

const adminPersonalKey = apiKey({
  id: 11,
  name: 'Alice key',
  owner_username: 'alice',
  owner_display_name: 'Alice Chen',
})

beforeEach(() => {
  mobileViewport = false
  window.localStorage.clear()
  updateOrganizationTokenMock.mockReset()
  deleteOrganizationTokenMock.mockReset().mockResolvedValue({ success: true })
  getOrganizationGroupSourceMock.mockReset().mockResolvedValue({
    success: true,
    data: {},
  })
  search.value = {
    page: 1,
    pageSize: 20,
    filter: '',
    token: '',
    status: [],
  }
  navigate.mockReset()
  copyToClipboardMock.mockClear().mockResolvedValue(true)
  getSelfApiKeysMock.mockReset().mockResolvedValue({
    success: true,
    data: {
      items: [personalKey, organizationKey],
      total: 2,
      page: 1,
      page_size: 20,
    },
  })
  getAdminApiKeysMock.mockReset()
  getSelfTokenUsageSummaryMock.mockReset().mockResolvedValue({
    success: true,
    data: {
      items: [{ token_id: 1, today_quota: 0, last_30d_quota: 7_246_900 }],
    },
  })
  getAdminTokenUsageSummaryMock.mockReset().mockResolvedValue({
    success: true,
    data: { items: [] },
  })
  fetchAdminTokenKeyMock.mockReset()
  updateAdminApiKeyStatusMock.mockReset()
  deleteAdminApiKeyMock.mockReset()
})

let currentClient: QueryClient | null = null

function renderTable(): QueryClient {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  currentClient = client
  render(
    <QueryClientProvider client={client}>
      <ApiKeysProvider>
        <ApiKeysTable />
        <ApiKeysDialogs />
      </ApiKeysProvider>
    </QueryClientProvider>
  )
  return client
}

function AllScopeSwitcher() {
  const { setViewScope } = useApiKeys()
  useEffect(() => setViewScope('all'), [setViewScope])
  return null
}

function renderAllTable(): void {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  currentClient = client
  render(
    <QueryClientProvider client={client}>
      <ApiKeysProvider>
        <AllScopeSwitcher />
        <ApiKeysTable />
        <ApiKeysDialogs />
      </ApiKeysProvider>
    </QueryClientProvider>
  )
}

async function findRow(name: string): Promise<HTMLElement> {
  // The cost summary resolves after the list and re-renders the row cells;
  // wait for the page's summary query to settle so the returned row is not
  // replaced mid-test. The disabled empty-ids query stays pending forever, so
  // only queries for a non-empty page of ids count.
  await waitFor(() => {
    const client = currentClient
    if (!client) return
    const queries = client
      .getQueryCache()
      .findAll({ queryKey: ['keys-usage-summary'] })
    const active = queries.filter((query) => {
      const ids = query.queryKey[3]
      return typeof ids === 'string' && ids.length > 0
    })
    expect(active.length).toBeGreaterThan(0)
    expect(active.every((query) => query.state.status !== 'pending')).toBe(true)
  })
  const cell = await screen.findByText(name)
  const row = cell.closest('tr')
  if (!row) throw new Error(`row for ${name} not found`)
  return row
}

async function openViewMenu(): Promise<void> {
  // Row actions are also named "View"; the column menu is the dropdown trigger.
  const trigger = screen
    .getAllByRole('button', { name: 'View' })
    .find(
      (button) => button.getAttribute('data-slot') === 'dropdown-menu-trigger'
    )
  if (!trigger) throw new Error('View menu trigger not found')
  await userEvent.click(trigger)
}

describe('ApiKeysTable', () => {
  test('renders personal and organization keys in one table', async () => {
    renderTable()

    await screen.findByText('Personal key')
    await screen.findByText('Team key')

    for (const header of [
      'Name',
      'Status',
      'API Key',
      'Billing Account',
      'Cost',
      'Created',
      'Last Used',
      'Actions',
    ]) {
      expect(
        screen.getByRole('columnheader', { name: header })
      ).toBeInTheDocument()
    }
    for (const header of [
      'Group',
      'IP Restriction',
      'Expires',
      'Quota',
      'Models',
    ]) {
      expect(
        screen.queryByRole('columnheader', { name: header })
      ).not.toBeInTheDocument()
    }
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()

    expect(screen.getByText('sk-abcd**********wxyz')).toBeInTheDocument()
    expect(screen.getByText('sk-orgs********7890')).toBeInTheDocument()
    expect(screen.queryByText('sk-orgsecret1234567890')).not.toBeInTheDocument()
    expect(screen.getByText('Personal')).toBeInTheDocument()
    expect(screen.getByText('Acme')).toBeInTheDocument()

    const organizationRow = await findRow('Team key')
    expect(
      within(organizationRow).queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    expect(
      within(organizationRow).queryByRole('button', { name: 'Delete' })
    ).not.toBeInTheDocument()
    expect(
      within(organizationRow).queryByRole('button', { name: 'Disable' })
    ).not.toBeInTheDocument()
    expect(
      within(organizationRow).getByRole('button', { name: 'View' })
    ).toBeInTheDocument()
    expect(
      within(organizationRow).getByRole('button', { name: 'Copy API key' })
    ).toBeInTheDocument()

    const personalRow = await findRow('Personal key')
    for (const name of ['Disable', 'Edit', 'View', 'Delete']) {
      expect(
        within(personalRow).getByRole('button', { name })
      ).toBeInTheDocument()
    }
    expect(
      within(personalRow).queryByRole('button', { name: 'Open menu' })
    ).not.toBeInTheDocument()
  })

  test('renders per-key cost usage and falls back for keys without a summary', async () => {
    renderTable()
    await screen.findByText('Personal key')
    await screen.findByText(formatQuota(7_246_900))
    const personalRow = await findRow('Personal key')
    expect(
      within(personalRow).getByText(formatQuota(7_246_900))
    ).toBeInTheDocument()
    const organizationRow = await findRow('Team key')
    expect(within(organizationRow).getAllByText('-').length).toBe(2)
  })

  test('keeps the list and shows dashes when the cost summary request fails', async () => {
    getSelfTokenUsageSummaryMock.mockRejectedValue(new Error('summary failed'))
    renderTable()

    const personalRow = await findRow('Personal key')
    expect(within(personalRow).getAllByText('-').length).toBe(2)
    await screen.findByText('Team key')
  })

  test('offers billing account and cost in the View menu and hides cost', async () => {
    renderTable()
    await screen.findByText('Personal key')

    await openViewMenu()
    expect(
      await screen.findByRole('menuitemcheckbox', { name: 'Billing Account' })
    ).toHaveAttribute('aria-checked', 'true')
    const costToggle = await screen.findByRole('menuitemcheckbox', {
      name: 'Cost',
    })
    expect(costToggle).toHaveAttribute('aria-checked', 'true')

    await userEvent.click(costToggle)
    await waitFor(() => {
      expect(
        screen.queryByRole('columnheader', { name: 'Cost' })
      ).not.toBeInTheDocument()
    })
  })

  test('hides the billing account column from the View menu', async () => {
    renderTable()
    await screen.findByText('Personal key')

    await openViewMenu()
    const billingToggle = await screen.findByRole('menuitemcheckbox', {
      name: 'Billing Account',
    })
    await userEvent.click(billingToggle)
    await waitFor(() => {
      expect(
        screen.queryByRole('columnheader', { name: 'Billing Account' })
      ).not.toBeInTheDocument()
    })
  })

  test('shows read-only details for an organization key', async () => {
    renderTable()

    const organizationRow = await findRow('Team key')
    await userEvent.click(
      within(organizationRow).getByRole('button', { name: 'View' })
    )

    const sheet = await screen.findByRole('dialog')
    expect(within(sheet).getByText('API Key Details')).toBeInTheDocument()
    expect(within(sheet).getByText('Acme')).toBeInTheDocument()
    expect(within(sheet).getByText('Public')).toBeInTheDocument()
    expect(within(sheet).getByText('gpt-5')).toBeInTheDocument()
    expect(within(sheet).getByText('Unlimited')).toBeInTheDocument()
    expect(
      within(sheet).getByText(
        'Depends on the quota actually allocated to you by the organization.'
      )
    ).toBeInTheDocument()
  })

  test('shows personal key details without the organization quota note', async () => {
    renderTable()

    const personalRow = await findRow('Personal key')
    await userEvent.click(
      within(personalRow).getByRole('button', { name: 'View' })
    )

    const sheet = await screen.findByRole('dialog')
    expect(within(sheet).getByText('API Key Details')).toBeInTheDocument()
    expect(within(sheet).getByText('No models allowed')).toBeInTheDocument()
    expect(within(sheet).getByText('IP Restriction')).toBeInTheDocument()
    expect(within(sheet).getByText('1.2.3.4')).toBeInTheDocument()
    expect(within(sheet).getByText('Remaining quota')).toBeInTheDocument()
    expect(within(sheet).getByText('Used Quota')).toBeInTheDocument()
    expect(
      within(sheet).queryByText(
        'Depends on the quota actually allocated to you by the organization.'
      )
    ).not.toBeInTheDocument()
  })

  test('lets a member edit, disable and delete their own private organization key', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'member',
      role: 1,
    })
    getSelfApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [memberOrganizationKey],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
    updateOrganizationTokenMock.mockResolvedValue({ success: true })
    renderTable()

    const row = await findRow('My org key')
    expect(
      within(row).getByRole('button', { name: 'Edit' })
    ).toBeInTheDocument()
    expect(
      within(row).getByRole('button', { name: 'Delete' })
    ).toBeInTheDocument()

    await userEvent.click(within(row).getByRole('button', { name: 'Disable' }))
    await waitFor(() =>
      expect(updateOrganizationTokenMock).toHaveBeenCalledTimes(1)
    )
    expect(updateOrganizationTokenMock).toHaveBeenCalledWith(
      'member',
      9,
      5,
      expect.objectContaining({
        name: 'My org key',
        status: 2,
        visibility: 'private',
        responsible_user_id: 7,
        original_remain_quota: 500_000,
      }),
      { accountContextId: 9 }
    )
  })

  test('edits a held organization key from the personal page', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'member',
      role: 1,
    })
    getSelfApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [memberOrganizationKey],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
    updateOrganizationTokenMock.mockResolvedValue({ success: true })
    renderTable()

    const row = await findRow('My org key')
    await userEvent.click(within(row).getByRole('button', { name: 'Edit' }))

    expect(await screen.findByText('Edit organization key')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() =>
      expect(updateOrganizationTokenMock).toHaveBeenCalledWith(
        'member',
        9,
        5,
        expect.objectContaining({ name: 'My org key' }),
        { accountContextId: 9 }
      )
    )
  })

  test('deletes a held organization key from the personal page', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'member',
      role: 1,
    })
    getSelfApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [memberOrganizationKey],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
    renderTable()

    const row = await findRow('My org key')
    await userEvent.click(within(row).getByRole('button', { name: 'Delete' }))

    const dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByText('Delete organization key')
    ).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() =>
      expect(deleteOrganizationTokenMock).toHaveBeenCalledWith(
        'member',
        9,
        5,
        { accountContextId: 9 }
      )
    )
  })

  test('lets a member disable a handed-over private organization key', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'member',
      role: 1,
    })
    getSelfApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [{ ...memberOrganizationKey, creator_user_id: 99 }],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
    renderTable()

    const row = await findRow('My org key')
    expect(
      within(row).getByRole('button', { name: 'Disable' })
    ).toBeInTheDocument()
    expect(
      within(row).getByRole('button', { name: 'Edit' })
    ).toBeInTheDocument()
  })

  test('offers no actions for a private organization key held by someone else', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'member',
      role: 1,
    })
    getSelfApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [{ ...memberOrganizationKey, responsible_user_id: 99 }],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
    renderTable()

    const row = await findRow('My org key')
    expect(within(row).queryByRole('button', { name: 'Disable' })).toBeNull()
    expect(within(row).queryByRole('button', { name: 'Edit' })).toBeNull()
    expect(within(row).queryByRole('button', { name: 'Delete' })).toBeNull()
  })

  test('copies an organization key directly from the list', async () => {
    renderTable()

    const organizationRow = await findRow('Team key')
    await userEvent.click(
      within(organizationRow).getByRole('button', { name: 'Copy API key' })
    )

    await waitFor(() => {
      expect(copyToClipboardMock).toHaveBeenCalledWith('sk-orgsecret1234567890')
    })
  })

  test('passes status, keyword and token filters to the combined endpoint', async () => {
    search.value = {
      page: 2,
      pageSize: 10,
      filter: 'team',
      token: 'orgs',
      status: ['1'],
    }
    renderTable()

    await waitFor(() => {
      expect(getSelfApiKeysMock).toHaveBeenCalledWith({
        p: 2,
        size: 10,
        keyword: 'team',
        token: 'orgs',
        status: 1,
      })
    })
  })

  test('renders mobile cards with billing attribution and last used time', async () => {
    mobileViewport = true
    renderTable()

    await screen.findByText('Personal key')
    await screen.findByText('Team key')

    expect(screen.getByText('Acme')).toBeInTheDocument()
    expect(screen.getByText('Personal')).toBeInTheDocument()
    expect(screen.getAllByText('Last Used')).toHaveLength(2)
  })
})

describe('ApiKeysTable all-users scope', () => {
  beforeEach(() => {
    getAdminApiKeysMock.mockResolvedValue({
      success: true,
      data: {
        items: [adminPersonalKey],
        total: 1,
        page: 1,
        page_size: 20,
      },
    })
  })

  test('shows the owner and hides edit and billing account', async () => {
    renderAllTable()

    const row = await findRow('Alice key')
    expect(
      screen.getByRole('columnheader', { name: 'Owner' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('columnheader', { name: 'Billing Account' })
    ).not.toBeInTheDocument()
    expect(within(row).getByText('alice')).toBeInTheDocument()
    expect(
      within(row).queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    for (const name of ['Disable', 'View', 'Delete']) {
      expect(within(row).getByRole('button', { name })).toBeInTheDocument()
    }
  })

  test('shows the cost column with the admin usage summary', async () => {
    getAdminTokenUsageSummaryMock.mockResolvedValue({
      success: true,
      data: {
        items: [
          { token_id: 11, today_quota: 123_456, last_30d_quota: 7_246_900 },
        ],
      },
    })
    renderAllTable()

    expect(
      screen.getByRole('columnheader', { name: 'Cost' })
    ).toBeInTheDocument()
    await screen.findByText(formatQuota(123_456))
    const row = await findRow('Alice key')
    expect(within(row).getByText(formatQuota(123_456))).toBeInTheDocument()
    expect(within(row).getByText(formatQuota(7_246_900))).toBeInTheDocument()
    expect(getAdminTokenUsageSummaryMock).toHaveBeenCalledWith([11])
  })

  test('sends the username filter to the admin endpoint', async () => {
    search.value = {
      page: 1,
      pageSize: 20,
      filter: '',
      token: '',
      status: [],
      username: 'alice',
    }
    renderAllTable()

    await waitFor(() => {
      expect(getAdminApiKeysMock).toHaveBeenCalledWith({
        p: 1,
        size: 20,
        keyword: undefined,
        token: undefined,
        status: undefined,
        username: 'alice',
      })
    })
  })

  test('uses admin endpoints for status, delete and key reveal', async () => {
    updateAdminApiKeyStatusMock.mockResolvedValue({ success: true })
    deleteAdminApiKeyMock.mockResolvedValue({ success: true })
    fetchAdminTokenKeyMock.mockResolvedValue({
      success: true,
      data: { key: 'alice-full-key' },
    })
    renderAllTable()

    let row = await findRow('Alice key')
    await userEvent.click(within(row).getByRole('button', { name: 'Disable' }))
    await waitFor(() =>
      expect(updateAdminApiKeyStatusMock).toHaveBeenCalledWith(11, 2)
    )

    row = await findRow('Alice key')
    await userEvent.click(
      within(row).getByRole('button', { name: 'Copy API key' })
    )
    await waitFor(() => expect(fetchAdminTokenKeyMock).toHaveBeenCalledWith(11))
    await waitFor(() =>
      expect(copyToClipboardMock).toHaveBeenCalledWith('sk-alice-full-key')
    )

    row = await findRow('Alice key')
    await userEvent.click(within(row).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog')
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Delete' })
    )
    await waitFor(() => expect(deleteAdminApiKeyMock).toHaveBeenCalledWith(11))
  })
})

afterEach(() => {
  useAuthStore.getState().auth.setUser(null)
})
