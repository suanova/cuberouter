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

import {
  getOrganizationMemberAssetLibraries,
  updateOrganizationMemberAssetLibraries,
} from '../../api'
import type { OrganizationMemberRow } from '../../types'
import { OrganizationMemberAssetLibrariesDialog } from '../organization-member-asset-libraries-dialog'

const toastMocks = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))

vi.mock('sonner', () => ({ toast: toastMocks }))

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  getOrganizationMemberAssetLibraries: vi.fn(),
  updateOrganizationMemberAssetLibraries: vi.fn(),
}))

const getMock = vi.mocked(getOrganizationMemberAssetLibraries)
const updateMock = vi.mocked(updateOrganizationMemberAssetLibraries)

const ORGANIZATION_ID = 7
const MEMBER_USER_ID = 9
const DESCRIPTION =
  'Choose the organization asset libraries this member may use. Clear the selection to revoke access to all asset libraries.'
const AVAILABLE = [
  { library_id: 'wumi-ark', project_name: 'default' },
  { library_id: 'video-ark', project_name: 'video-project' },
]
const member: OrganizationMemberRow = {
  id: 3,
  organization_id: ORGANIZATION_ID,
  user_id: MEMBER_USER_ID,
  role: 'member',
  status: 'active',
  username: 'bob',
  display_name: 'Bob Member',
  email: 'bob@example.com',
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((promiseResolve, promiseReject) => {
    resolve = promiseResolve
    reject = promiseReject
  })
  return { promise, reject, resolve }
}

function renderDialog(
  props: { canManage?: boolean; onOpenChange?: (open: boolean) => void } = {}
) {
  const onOpenChange = props.onOpenChange ?? vi.fn()
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <OrganizationMemberAssetLibrariesDialog
        organizationId={ORGANIZATION_ID}
        member={member}
        canManage={props.canManage ?? true}
        onOpenChange={onOpenChange}
      />
    </QueryClientProvider>
  )
  return { onOpenChange, queryClient }
}

function checkboxFor(libraryId: string): HTMLElement {
  return screen.getByRole('checkbox', { name: libraryId })
}

beforeEach(() => {
  getMock.mockReset().mockResolvedValue({
    library_ids: ['wumi-ark'],
    available: AVAILABLE,
  })
  updateMock.mockReset().mockResolvedValue({ success: true })
  toastMocks.error.mockReset()
  toastMocks.success.mockReset()
})

describe('organization member asset libraries dialog', () => {
  test('loads the available libraries and checks the stored assignment', async () => {
    renderDialog()

    expect(
      await screen.findByRole('checkbox', { name: 'wumi-ark' })
    ).toHaveAttribute('aria-checked', 'true')
    expect(checkboxFor('video-ark')).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByText('default')).toBeInTheDocument()
    expect(screen.getByText('video-project')).toBeInTheDocument()
    expect(screen.getByText(DESCRIPTION)).toBeInTheDocument()
    expect(getMock).toHaveBeenCalledWith(
      'member',
      ORGANIZATION_ID,
      MEMBER_USER_ID
    )
  })

  test('saves the whole selection as the replacement assignment', async () => {
    const { onOpenChange } = renderDialog()
    await screen.findByRole('checkbox', { name: 'wumi-ark' })

    await userEvent.click(checkboxFor('video-ark'))
    expect(checkboxFor('video-ark')).toHaveAttribute('aria-checked', 'true')

    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(updateMock).toHaveBeenCalledWith(
        'member',
        ORGANIZATION_ID,
        MEMBER_USER_ID,
        ['wumi-ark', 'video-ark']
      )
    )
    expect(toastMocks.success).toHaveBeenCalledWith(
      'Member asset libraries updated'
    )
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  test('sends an empty list when every library is unchecked', async () => {
    const { onOpenChange } = renderDialog()
    await screen.findByRole('checkbox', { name: 'wumi-ark' })

    await userEvent.click(checkboxFor('wumi-ark'))
    expect(checkboxFor('wumi-ark')).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByText(DESCRIPTION)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(updateMock).toHaveBeenCalledWith(
        'member',
        ORGANIZATION_ID,
        MEMBER_USER_ID,
        []
      )
    )
    expect(toastMocks.success).toHaveBeenCalledWith(
      'Member asset libraries updated'
    )
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  test('keeps the dialog open and shows the server refusal when the save fails', async () => {
    updateMock.mockRejectedValue({
      response: {
        status: 400,
        data: { success: false, message: 'unknown asset library: missing-ark' },
      },
    })
    const { onOpenChange } = renderDialog()
    await screen.findByRole('checkbox', { name: 'wumi-ark' })

    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'unknown asset library: missing-ark'
    )
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(toastMocks.success).not.toHaveBeenCalled()
    expect(
      screen.getByRole('heading', { name: 'Asset Libraries' })
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  test('keeps the dialog open when the server answers success false', async () => {
    updateMock.mockResolvedValue({
      success: false,
      message: 'member not active',
    })
    const { onOpenChange } = renderDialog()
    await screen.findByRole('checkbox', { name: 'wumi-ark' })

    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'member not active'
    )
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(toastMocks.success).not.toHaveBeenCalled()
  })

  test('keeps saving unavailable until the assignment loads', async () => {
    const pending = deferred<{
      library_ids: string[]
      available: { library_id: string; project_name: string }[]
    }>()
    getMock.mockReturnValue(pending.promise)
    renderDialog()

    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()

    pending.resolve({ library_ids: ['wumi-ark'], available: AVAILABLE })
    await screen.findByRole('checkbox', { name: 'wumi-ark' })

    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  test('shows a load failure and keeps saving unavailable', async () => {
    getMock.mockRejectedValue(new Error('member not active'))
    renderDialog()

    expect(await screen.findByText('Failed to load')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  test('disables the controls when the caller may not manage the assignment', async () => {
    renderDialog({ canManage: false })
    const checkbox = await screen.findByRole('checkbox', { name: 'wumi-ark' })

    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await userEvent.click(checkbox)
    await userEvent.click(checkboxFor('video-ark'))
    expect(checkbox).toHaveAttribute('aria-checked', 'true')
    expect(checkboxFor('video-ark')).toHaveAttribute('aria-checked', 'false')
  })

  test('refreshes the assignment read after a save', async () => {
    renderDialog()
    await screen.findByRole('checkbox', { name: 'wumi-ark' })
    expect(getMock).toHaveBeenCalledTimes(1)

    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(getMock).toHaveBeenCalledTimes(2))
  })
})
