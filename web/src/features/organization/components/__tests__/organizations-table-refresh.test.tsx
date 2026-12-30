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
import { act, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import type { UserOrganization } from '../../types'
import { OrganizationsProvider } from '../organizations-provider'
import { OrganizationsTable } from '../organizations-table'

const fixtures = vi.hoisted(() => {
  let data: UserOrganization[] = []
  const listeners = new Set<() => void>()
  return {
    navigate: vi.fn(),
    search: {} as Record<string, unknown>,
    getData: () => data,
    setData: (next: UserOrganization[]) => {
      data = next
      for (const listener of listeners) listener()
    },
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
  }
})

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  getRouteApi: () => ({
    useSearch: () => fixtures.search,
    useNavigate: () => fixtures.navigate,
  }),
}))

vi.mock('../../hooks/use-organizations-query', async () => {
  const React = await import('react')
  return {
    useOrganizationsQuery: () => ({
      // A stable external store so replacing the data re-renders only the
      // table, the way a refetch does, without re-rendering the whole page.
      data: React.useSyncExternalStore(fixtures.subscribe, fixtures.getData),
      isLoading: false,
      isFetching: false,
    }),
  }
})

function organization(name = 'yeebo'): UserOrganization {
  return {
    id: 2,
    name,
    slug: 'yeebo',
    description: '',
    status: 'active',
    quota: 1000,
    used_quota: 100,
    member_quota_limit: 0,
    member_used_quota: 0,
    request_count: 3,
    owner_user_id: 1,
    created_by: 1,
    created_at: 0,
    updated_at: 0,
    role: 'member',
    group: 'default',
    disable_state: {
      active_sources: [],
      effective_source: '',
      can_self_enable: true,
    },
    can_self_enable: true,
    access_mode: 'workspace',
    capabilities: {
      can_view_organization: true,
      can_view_organization_wide_data: false,
      can_view_organization_usage: true,
      can_view_organization_tokens: true,
      can_view_organization_logs: true,
      can_update_organization: false,
      can_disable_organization: false,
      can_enable_organization: false,
      can_manage_members: false,
      can_manage_member_discounts: false,
      can_manage_member_models: false,
      can_manage_member_quotas: false,
      can_manage_organization_asset_libraries: false,
      can_manage_member_asset_libraries: false,
      can_manage_organization_exchange_rate: false,
      can_transfer_owner: false,
      can_add_members_directly: false,
      can_exit_organization: true,
      can_view_invites: false,
      can_create_invites: false,
      can_revoke_invites: false,
      can_manage_all_tokens: false,
      can_modify_organization_group: false,
      can_dissolve_organization: false,
      can_view_audit: false,
      can_view_organization_billing_summary: false,
      show_return_organization_center: true,
      show_return_personal_center: true,
    },
  }
}

describe('organization list pagination', () => {
  beforeEach(() => {
    fixtures.navigate.mockReset()
    fixtures.setData([organization()])
  })

  /**
   * The list is paginated from the URL, so its handlers are its only writers.
   *
   * The table's data array is replaced when the account context switches (the
   * query is keyed on the context). A table that resets its own page index on
   * that change calls `onPaginationChange`, whose route-scoped navigate used to
   * fire just after the click's own navigation and push the list URL back —
   * opening an organization looked like a dead click.
   */
  test('does not navigate when the list data is replaced', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <OrganizationsProvider>
          <OrganizationsTable />
        </OrganizationsProvider>
      </QueryClientProvider>
    )
    await screen.findByRole('button', { name: 'yeebo' })

    act(() => fixtures.setData([organization('yeebo-2')]))
    await screen.findByRole('button', { name: 'yeebo-2' })

    // The table queues its state work on a microtask; let it run before
    // asserting that no navigation was issued.
    await new Promise((resolve) => setTimeout(resolve, 0))

    expect(fixtures.navigate).not.toHaveBeenCalled()
  })
})
