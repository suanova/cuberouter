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
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import * as mobile from '@/hooks/use-mobile'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import * as api from '../../api'
import type { Model } from '../../types'
import { DataTableBulkActions } from '../data-table-bulk-actions'
import { DataTableRowActions } from '../data-table-row-actions'
import { MissingModelsDialog } from '../dialogs/missing-models-dialog'
import { PrefillGroupManagement } from '../dialogs/prefill-group-management'
import { ModelsPrimaryButtons } from '../models-primary-buttons'
import { ModelsProvider } from '../models-provider'

const originalUser = useAuthStore.getState().auth.user

afterEach(() => {
  useAuthStore.getState().auth.setUser(originalUser)
  vi.restoreAllMocks()
})

function ModelActions() {
  const table = useReactTable<Model>({
    columns: [{ accessorKey: 'model_name' }],
    data: [
      {
        id: 7,
        model_name: 'lab-model',
        status: 1,
        sync_official: 1,
        name_rule: 0,
        created_time: 1,
        updated_time: 1,
      },
    ],
    initialState: { rowSelection: { '0': true } },
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <>
      <ModelsPrimaryButtons />
      <DataTableRowActions row={table.getRow('0')} />
      <DataTableBulkActions table={table} />
    </>
  )
}

function setMetadataAccess(write: boolean) {
  useAuthStore.getState().auth.setUser({
    id: 8,
    username: 'editor',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: { channel: { read: true }, model_metadata: { write } },
    },
  })
}

function renderMetadata(write: boolean, children: React.ReactNode) {
  setMetadataAccess(write)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <ModelsProvider>{children}</ModelsProvider>
    </QueryClientProvider>
  )
}

test('read-only metadata preserves copying and viewing but blocks row and bulk changes', async () => {
  const user = userEvent.setup()
  renderMetadata(false, <ModelActions />)
  expect(screen.getByRole('button', { name: 'Add Model' })).toBeDisabled()
  expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Disable' })
  ).not.toBeInTheDocument()
  for (const name of [
    'Enable selected models',
    'Disable selected models',
    'Delete selected models',
  ]) {
    expect(screen.getByRole('button', { name })).toBeDisabled()
  }
  expect(screen.getByRole('button', { name: 'Copy model names' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  expect(
    await screen.findByRole('menuitem', { name: 'Missing Models' })
  ).not.toHaveAttribute('aria-disabled', 'true')
  for (const name of ['Sync Upstream', 'Manage Vendors']) {
    expect(screen.getByRole('menuitem', { name })).toHaveAttribute(
      'aria-disabled',
      'true'
    )
  }
})

test('missing models remain visible without offering an indirect write path', async () => {
  vi.spyOn(api, 'getMissingModels').mockResolvedValue({
    success: true,
    data: ['new-model'],
  })
  renderMetadata(false, <MissingModelsDialog open onOpenChange={vi.fn()} />)
  expect(await screen.findByText('new-model')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Configure' })).toBeDisabled()
})

test('explicit metadata writers can add and edit models without channel write access', () => {
  renderMetadata(true, <ModelActions />)
  expect(screen.getByRole('button', { name: 'Add Model' })).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Edit' })).toBeEnabled()
  expect(
    screen.getByRole('button', { name: 'Delete selected models' })
  ).toBeEnabled()
})

test.each([false, true])(
  'shared groups remain readable without write actions (mobile=%s)',
  async (isMobile) => {
    vi.spyOn(mobile, 'useIsMobile').mockReturnValue(isMobile)
    vi.spyOn(api, 'getPrefillGroups').mockResolvedValue({
      success: true,
      data: [
        { id: 3, name: 'Shared models', type: 'model', items: ['lab-model'] },
      ],
    })
    const user = userEvent.setup()
    renderMetadata(true, <PrefillGroupManagement open onOpenChange={vi.fn()} />)
    expect(await screen.findByText('Shared models')).toBeVisible()
    expect(screen.getByRole('button', { name: 'New Group' })).toBeEnabled()
    expect(
      screen.getByRole('button', {
        name: isMobile ? 'Delete group' : 'Open menu',
      })
    ).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Edit group' }))
    expect(await screen.findByDisplayValue('Shared models')).toBeVisible()
    act(() => setMetadataAccess(false))
    expect(await screen.findByText('lab-model')).toBeVisible()
    expect(screen.queryByDisplayValue('Shared models')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeVisible()
    for (const name of [
      'New Group',
      'Edit group',
      'Delete group',
      'Open menu',
    ]) {
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
    }
  }
)
