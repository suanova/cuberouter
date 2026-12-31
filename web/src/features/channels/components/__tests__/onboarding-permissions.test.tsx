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

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { DataTableRowActions } from '../data-table-row-actions'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
}))

const originalUser = useAuthStore.getState().auth.user
afterEach(() => useAuthStore.getState().auth.setUser(originalUser))

function setReadAccess(read: boolean) {
  useAuthStore.getState().auth.setUser({
    id: 8,
    username: 'viewer',
    role: ROLE.ADMIN,
    permissions: { admin_permissions: { channel: { read } } },
  })
}

function ChannelRow() {
  const row = channelSchema.parse({
    id: 3,
    type: 1,
    name: 'mock',
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
  const table = useReactTable({
    columns: [{ accessorKey: 'name' }],
    data: [row],
    getCoreRowModel: getCoreRowModel(),
  })
  return <DataTableRowActions row={table.getRow('0')} />
}

test('an existing channel row loses its onboarding entry when read access is revoked', async () => {
  setReadAccess(true)
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ChannelRow />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  expect(
    await screen.findByRole('menuitem', { name: 'Model onboarding' })
  ).toBeVisible()
  act(() => setReadAccess(false))
  expect(
    screen.queryByRole('menuitem', { name: 'Model onboarding' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('menuitem', { name: 'Test Connection' })
  ).toBeVisible()
})
