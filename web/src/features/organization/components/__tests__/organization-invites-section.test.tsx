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

import {
  createOrganizationInvite,
  listOrganizationInvites,
  regenerateOrganizationInviteLink,
} from '../../api'
import type { OrganizationInviteRow } from '../../types'
import { OrganizationInvitesSection } from '../organization-invites-section'

const pageRoute = vi.hoisted(() => ({ search: {}, navigate: vi.fn() }))
const toastMocks = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))

vi.mock('sonner', () => ({ toast: toastMocks }))

vi.mock(
  '@/features/organization/components/organization-page-provider',
  async (importOriginal) => ({
    ...(await importOriginal<
      typeof import('@/features/organization/components/organization-page-provider')
    >()),
    useOrganizationSectionRoute: () => pageRoute,
  })
)

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  createOrganizationInvite: vi.fn(),
  listOrganizationInvites: vi.fn(),
  regenerateOrganizationInviteLink: vi.fn(),
}))

const createInviteMock = vi.mocked(createOrganizationInvite)
const listInvitesMock = vi.mocked(listOrganizationInvites)
const regenerateLinkMock = vi.mocked(regenerateOrganizationInviteLink)

const ORGANIZATION_ID = 7
const INVITE_ID = 12

function inviteRow(
  overrides: Partial<OrganizationInviteRow> = {}
): OrganizationInviteRow {
  return {
    id: INVITE_ID,
    organization_id: ORGANIZATION_ID,
    target_email: 'target@example.com',
    role: 'member',
    status: 'pending',
    delivery_status: 'sent',
    created_at: 1_799_999_000,
    updated_at: 1_799_999_100,
    ...overrides,
  }
}

function renderSection(
  props: {
    canCreateInvites?: boolean
    canRevokeInvites?: boolean
    readOnly?: boolean
  } = {}
): void {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <OrganizationInvitesSection
        organizationId={ORGANIZATION_ID}
        canViewInvites
        canCreateInvites={props.canCreateInvites ?? true}
        canRevokeInvites={props.canRevokeInvites ?? true}
        canManageMemberModels={false}
        canManageMemberQuotas={false}
        readOnly={props.readOnly ?? false}
        onForbidden={() => undefined}
      />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  createInviteMock.mockReset()
  listInvitesMock.mockReset()
  regenerateLinkMock.mockReset()
  toastMocks.error.mockReset()
  toastMocks.success.mockReset()
})

describe('organization invitations section', () => {
  test('regenerates a pending invitation link and opens it for copying', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: { page: 1, page_size: 10, total: 1, items: [inviteRow()] },
    })
    regenerateLinkMock.mockResolvedValue({
      success: true,
      data: {
        invite_id: INVITE_ID,
        target_email: 'target@example.com',
        role: 'member',
        invite_url: 'https://router.example/organization/invite/fresh-token',
        expired_at: 1_800_000_000,
      },
    })
    renderSection()

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Regenerate link' })
    )

    expect(regenerateLinkMock).toHaveBeenCalledWith(ORGANIZATION_ID, INVITE_ID)
    const input = await screen.findByRole('textbox', {
      name: 'Invitation link',
    })
    expect(input).toHaveValue(
      'https://router.example/organization/invite/fresh-token'
    )
    await waitFor(() => expect(listInvitesMock).toHaveBeenCalledTimes(2))
  })

  test('leaves regeneration out for a caller without the create capability', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: { page: 1, page_size: 10, total: 1, items: [inviteRow()] },
    })
    renderSection({ canCreateInvites: false })

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)

    expect(
      screen.queryByRole('menuitem', { name: 'Regenerate link' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Revoke' })).toBeInTheDocument()
  })

  test('does not reopen a link dialog after a successful retry', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: {
        page: 1,
        page_size: 10,
        total: 1,
        items: [inviteRow({ delivery_status: 'failed' })],
      },
    })
    createInviteMock.mockResolvedValue({
      success: true,
      data: {
        id: INVITE_ID,
        organization_id: ORGANIZATION_ID,
        target_email: 'target@example.com',
        role: 'member',
        status: 'pending',
        invite_url: 'https://router.example/organization/invite/retry-token',
        expired_at: 1_800_000_000,
      },
    })
    renderSection()

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Retry' })
    )
    const confirm = await screen.findByRole('alertdialog')
    await userEvent.click(
      within(confirm).getByRole('button', { name: 'Retry' })
    )

    expect(createInviteMock).toHaveBeenCalledWith(ORGANIZATION_ID, {
      email: 'target@example.com',
      role: 'member',
    })
    await waitFor(() => expect(listInvitesMock).toHaveBeenCalledTimes(2))
    expect(
      screen.queryByRole('textbox', { name: 'Invitation link' })
    ).not.toBeInTheDocument()
  })

  test('shows the fallback link when retrying hits a delivery failure', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: {
        page: 1,
        page_size: 10,
        total: 1,
        items: [inviteRow({ delivery_status: 'failed' })],
      },
    })
    createInviteMock.mockRejectedValue({
      response: {
        data: {
          code: 'organization_invite_delivery_failed',
          delivery_status: 'failed',
          invite_id: INVITE_ID,
          invite_url:
            'https://router.example/organization/invite/retry-failed-token',
          expired_at: 1_800_000_000,
        },
      },
    })
    renderSection()

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Retry' })
    )
    const confirm = await screen.findByRole('alertdialog')
    await userEvent.click(
      within(confirm).getByRole('button', { name: 'Retry' })
    )

    const input = await screen.findByRole('textbox', {
      name: 'Invitation link',
    })
    expect(input).toHaveValue(
      'https://router.example/organization/invite/retry-failed-token'
    )
  })

  test('translates access denied when regenerating a link fails', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: { page: 1, page_size: 10, total: 1, items: [inviteRow()] },
    })
    regenerateLinkMock.mockRejectedValue({
      response: {
        data: {
          code: 'organization_access_denied',
          message: 'permission denied',
        },
      },
    })
    renderSection()

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Regenerate link' })
    )

    await waitFor(() =>
      expect(toastMocks.error).toHaveBeenCalledWith(
        'You cannot regenerate invitation links in this organization'
      )
    )
    expect(
      screen.queryByRole('textbox', { name: 'Invitation link' })
    ).not.toBeInTheDocument()
    const [menuAfter] = await screen.findAllByRole('button', {
      name: 'Open menu',
    })
    await userEvent.click(menuAfter)
    expect(
      await screen.findByRole('menuitem', { name: 'Regenerate link' })
    ).toBeInTheDocument()
  })

  test('offers regeneration for an expired invitation', async () => {
    listInvitesMock.mockResolvedValue({
      success: true,
      data: {
        page: 1,
        page_size: 10,
        total: 1,
        items: [inviteRow({ status: 'expired' })],
      },
    })
    renderSection()

    const [menu] = await screen.findAllByRole('button', { name: 'Open menu' })
    await userEvent.click(menu)

    expect(
      screen.getByRole('menuitem', { name: 'Regenerate link' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Revoke' })
    ).not.toBeInTheDocument()
  })
})
