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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import type { OrganizationInviteLink } from '../../types'
import { OrganizationInviteLinkDialog } from '../organization-invite-link-dialog'

const fixtures = vi.hoisted(() => ({
  copyToClipboard: vi.fn(async () => true),
  toastError: vi.fn(),
  toastSuccess: vi.fn(),
}))

vi.mock('@/lib/copy-to-clipboard', () => ({
  copyToClipboard: fixtures.copyToClipboard,
}))

vi.mock('sonner', () => ({
  toast: { error: fixtures.toastError, success: fixtures.toastSuccess },
}))

function inviteLink(
  overrides: Partial<OrganizationInviteLink> = {}
): OrganizationInviteLink {
  return {
    invite_id: 12,
    target_email: 'target@example.com',
    role: 'member',
    invite_url: 'https://router.example/organization/invite/fresh-token',
    expired_at: 1_800_000_000,
    ...overrides,
  }
}

function renderDialog(
  link: OrganizationInviteLink | null = inviteLink()
): ReturnType<typeof vi.fn> {
  const onOpenChange = vi.fn()
  render(
    <OrganizationInviteLinkDialog link={link} onOpenChange={onOpenChange} />
  )
  return onOpenChange
}

beforeEach(() => {
  fixtures.copyToClipboard.mockReset().mockResolvedValue(true)
  fixtures.toastError.mockReset()
  fixtures.toastSuccess.mockReset()
})

afterEach(() => {
  fixtures.copyToClipboard.mockClear()
})

describe('organization invite link dialog', () => {
  test('shows the generated link with its recipient and role', () => {
    renderDialog()

    const input = screen.getByRole('textbox', { name: 'Invitation link' })
    expect(input).toHaveValue(
      'https://router.example/organization/invite/fresh-token'
    )
    expect(input).toHaveAttribute('readonly')
    expect(screen.getByText('target@example.com')).toBeInTheDocument()
    expect(screen.getByText('Member')).toBeInTheDocument()
  })

  test('copies the generated link and confirms the copy', async () => {
    renderDialog()

    await userEvent.click(screen.getByRole('button', { name: 'Copy Link' }))

    expect(fixtures.copyToClipboard).toHaveBeenCalledWith(
      'https://router.example/organization/invite/fresh-token'
    )
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Copied' })).toBeInTheDocument()
    )
  })

  test('reports a failed clipboard copy without showing the copied state', async () => {
    fixtures.copyToClipboard.mockResolvedValueOnce(false)
    renderDialog()

    await userEvent.click(screen.getByRole('button', { name: 'Copy Link' }))

    await waitFor(() => expect(fixtures.toastError).toHaveBeenCalled())
    expect(
      screen.getByRole('button', { name: 'Copy Link' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Copied' })
    ).not.toBeInTheDocument()
  })

  test('closes through the dialog footer action', async () => {
    const onOpenChange = renderDialog()

    await userEvent.click(screen.getByText('Close', { selector: 'button' }))

    expect(onOpenChange).toHaveBeenCalledWith(false)
  })
})
