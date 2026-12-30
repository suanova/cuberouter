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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  getOrganizationMemberAssetLibraries,
  listOrganizationMembers,
} from '../../api'
import type { OrganizationMemberRow } from '../../types'
import { OrganizationMembersSection } from '../organization-members-section'

// The URL is the page's state, not this section's; the harness supplies a fixed
// empty set of search params instead of standing up a route.
const pageRoute = vi.hoisted(() => ({ search: {}, navigate: vi.fn() }))

vi.mock(
  '@/features/organization/components/organization-page-provider',
  async (importOriginal) => ({
    ...(await importOriginal<
      typeof import('@/features/organization/components/organization-page-provider')
    >()),
    useOrganizationSectionRoute: () => pageRoute,
  })
)

// The settings dialog's model options come from the pricing list, which has
// nothing to say about the entry under test.
vi.mock('@/features/pricing/hooks/use-pricing-data', () => ({
  usePricingData: () => ({ models: [] }),
}))

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  listOrganizationMembers: vi.fn(),
  getOrganizationMemberAssetLibraries: vi.fn(),
}))

const listMembersMock = vi.mocked(listOrganizationMembers)
const getMemberAssetLibrariesMock = vi.mocked(
  getOrganizationMemberAssetLibraries
)

const ORGANIZATION_ID = 7
const MEMBER_USER_ID = 9
const ACTOR_USER_ID = 1

function memberRow(
  overrides: Partial<OrganizationMemberRow> = {}
): OrganizationMemberRow {
  return {
    id: 3,
    organization_id: ORGANIZATION_ID,
    user_id: MEMBER_USER_ID,
    role: 'member',
    status: 'active',
    username: 'bob',
    display_name: 'Bob Member',
    email: 'bob@example.com',
    ...overrides,
  }
}

function ownerSelfRow(): OrganizationMemberRow {
  return memberRow({
    user_id: ACTOR_USER_ID,
    role: 'owner',
    username: 'alice',
    display_name: 'Alice Owner',
    email: 'alice@example.com',
  })
}

function renderSection(props: {
  canManageMemberModels: boolean
  canManageMemberDiscounts: boolean
  canManageMemberQuotas: boolean
  canManageMemberAssetLibraries?: boolean
  actorRole?: string
  currentUserId?: number
  isPlatformAdministrator?: boolean
}): void {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <OrganizationMembersSection
        organizationId={ORGANIZATION_ID}
        actorRole={props.actorRole ?? 'owner'}
        currentUserId={props.currentUserId ?? ACTOR_USER_ID}
        canView
        canManageMembers
        canAddMembersDirectly={false}
        canExitOrganization={false}
        canManageMemberDiscounts={props.canManageMemberDiscounts}
        canManageMemberModels={props.canManageMemberModels}
        canManageMemberQuotas={props.canManageMemberQuotas}
        canManageMemberAssetLibraries={
          props.canManageMemberAssetLibraries ?? false
        }
        isPlatformAdministrator={props.isPlatformAdministrator ?? false}
        readOnly={false}
        onForbidden={() => undefined}
        onLeftOrganization={() => undefined}
      />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  listMembersMock.mockReset().mockResolvedValue({
    success: true,
    data: { page: 1, page_size: 10, total: 1, items: [memberRow()] },
  })
  getMemberAssetLibrariesMock.mockReset().mockResolvedValue({
    library_ids: [],
    available: [],
  })
})

describe('organization members section', () => {
  test('offers the quota entry when only the quota grant is held', async () => {
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: true,
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menus[0])

    expect(
      await screen.findByRole('menuitem', { name: 'Add quota' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Model Settings' })
    ).not.toBeInTheDocument()
  })

  test('leaves the settings entry out when no member-management grant is held', async () => {
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menus[0])

    // The menu itself is still there — an owner may disable or remove this
    // member — so what is asserted is the missing item, not a missing menu.
    expect(
      screen.queryByRole('menuitem', { name: 'Model Settings' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Add quota' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Remove' })).toBeInTheDocument()
  })

  test('offers the asset library entry on the owner’s own row and opens the assignment dialog', async () => {
    listMembersMock.mockResolvedValue({
      success: true,
      data: { page: 1, page_size: 10, total: 1, items: [ownerSelfRow()] },
    })
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
      canManageMemberAssetLibraries: true,
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menus[0])
    const entry = await screen.findByRole('menuitem', {
      name: 'Asset Libraries',
    })
    await userEvent.click(entry)

    expect(
      await screen.findByRole('heading', { name: 'Asset Libraries' })
    ).toBeInTheDocument()
    expect(getMemberAssetLibrariesMock).toHaveBeenCalledWith(
      'member',
      ORGANIZATION_ID,
      ACTOR_USER_ID
    )
  })

  test('offers the asset library entry on active rows above the actor’s rank', async () => {
    listMembersMock.mockResolvedValue({
      success: true,
      data: {
        page: 1,
        page_size: 10,
        total: 3,
        items: [
          memberRow({
            id: 4,
            user_id: 10,
            role: 'owner',
            username: 'olga',
            display_name: 'Olga Owner',
          }),
          memberRow({
            id: 5,
            user_id: ACTOR_USER_ID,
            role: 'admin',
            username: 'adam',
            display_name: 'Adam Admin',
          }),
          memberRow({
            id: 6,
            user_id: 12,
            role: 'admin',
            username: 'amira',
            display_name: 'Amira Admin',
          }),
        ],
      },
    })
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
      canManageMemberAssetLibraries: true,
      actorRole: 'admin',
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    expect(menus).toHaveLength(3)
    for (const menu of menus) {
      await userEvent.click(menu)
      expect(
        await screen.findByRole('menuitem', { name: 'Asset Libraries' })
      ).toBeInTheDocument()
      await userEvent.keyboard('{Escape}')
    }
  })

  test('leaves the asset library entry out of a platform administrator row menu', async () => {
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
      canManageMemberAssetLibraries: true,
      actorRole: '',
      isPlatformAdministrator: true,
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menus[0])

    expect(
      await screen.findByRole('menuitem', { name: 'Edit' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Asset Libraries' })
    ).not.toBeInTheDocument()
  })

  test('renders no row menu when only the asset library grant is held, on a row the actor may not change', async () => {
    listMembersMock.mockResolvedValue({
      success: true,
      data: { page: 1, page_size: 10, total: 1, items: [ownerSelfRow()] },
    })
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
      canManageMemberAssetLibraries: false,
    })

    expect(await screen.findByText('Alice Owner')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Open menu' })
    ).not.toBeInTheDocument()
  })

  test('leaves the asset library entry out for a disabled member row', async () => {
    listMembersMock.mockResolvedValue({
      success: true,
      data: {
        page: 1,
        page_size: 10,
        total: 1,
        items: [memberRow({ status: 'disabled' })],
      },
    })
    renderSection({
      canManageMemberModels: false,
      canManageMemberDiscounts: false,
      canManageMemberQuotas: false,
      canManageMemberAssetLibraries: true,
    })

    const menus = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menus[0])

    expect(
      await screen.findByRole('menuitem', { name: 'Enable' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Asset Libraries' })
    ).not.toBeInTheDocument()
  })
})
