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

import { acceptOrganizationInvite, getOrganizationInvite } from '../../api'
import { alignOrganizationAccountContext } from '../../lib'
import { OrganizationInviteLanding } from '../organization-invite-landing'

const routerMocks = vi.hoisted(() => ({ navigate: vi.fn() }))

vi.mock('@tanstack/react-router', () => ({
  getRouteApi: () => ({ useParams: () => ({ token: 'invite-token' }) }),
  useNavigate: () => routerMocks.navigate,
}))

vi.mock('@/lib/account-context', () => ({
  refreshAccountContexts: vi.fn(async () => ({ current: null, contexts: [] })),
}))

vi.mock('../../lib', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib')>()),
  alignOrganizationAccountContext: vi.fn(async () => true),
}))

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), success: vi.fn() },
}))

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  getOrganizationInvite: vi.fn(),
  acceptOrganizationInvite: vi.fn(),
}))

const getInviteMock = vi.mocked(getOrganizationInvite)
const acceptInviteMock = vi.mocked(acceptOrganizationInvite)
const alignContextMock = vi.mocked(alignOrganizationAccountContext)

function renderLanding(): void {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <OrganizationInviteLanding />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  routerMocks.navigate.mockReset()
  alignContextMock.mockReset().mockResolvedValue(true)
  getInviteMock.mockReset().mockResolvedValue({
    success: true,
    data: {
      id: 12,
      organization_id: 4,
      organization_name: '汇率测试组织',
      organization_slug: 'orgrate-demo',
      role: 'member',
      target_email: 'invitee3@example.com',
      status: 'pending',
      inviter_user_id: 1,
      inviter_username: 'root',
      inviter_display_name: 'Root User',
      current_user_id: 20,
      current_user_email: 'invitee3@example.com',
      email_matched: true,
      expired_at: 1_800_000_000,
    },
  })
  acceptInviteMock.mockReset().mockResolvedValue({ success: true })
})

describe('organization invite landing', () => {
  test('redirects an accepted member to the usage page', async () => {
    renderLanding()

    const acceptButton = await screen.findByRole('button', {
      name: 'Accept invitation',
    })
    await waitFor(() => expect(acceptButton).toBeEnabled())
    await userEvent.click(acceptButton)

    await waitFor(() =>
      expect(routerMocks.navigate).toHaveBeenCalledWith({
        to: '/usage',
        search: { scope: 'self', overviewOrganizationId: '4' },
      })
    )
    expect(alignContextMock).toHaveBeenCalledWith(4, expect.anything())
  })

  test('redirects a cancelled visit to the usage page', async () => {
    renderLanding()

    const cancelButton = await screen.findByRole('button', { name: 'Cancel' })
    await userEvent.click(cancelButton)

    expect(routerMocks.navigate).toHaveBeenCalledWith({ to: '/usage' })
  })
})
