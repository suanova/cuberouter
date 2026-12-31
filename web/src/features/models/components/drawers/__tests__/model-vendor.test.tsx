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
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { ModelMutateDrawer } from '../model-mutate-drawer'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn() },
}))

const model = {
  id: 42,
  version: 'current',
  model_name: 'chat-mini',
  vendor_id: 7,
  name_rule: 0,
  status: 1,
  sync_official: 1,
  created_time: 0,
  updated_time: 0,
}
const unassigned = { ...model, id: 43, model_name: 'chat-max', vendor_id: 0 }

function renderDrawer(vendorsReady = Promise.resolve()) {
  vi.mocked(api.get).mockImplementation(async (url: string) => {
    if (url === '/api/vendors/') await vendorsReady
    const results: Record<string, unknown> = {
      '/api/models/42': model,
      '/api/models/43': unassigned,
      '/api/vendors/': {
        items: [
          { id: 7, name: 'North' },
          { id: 8, name: 'South' },
        ],
      },
    }
    return { data: { success: true, data: results[url] ?? [] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const drawer = (row: typeof model) => (
    <QueryClientProvider client={client}>
      <ModelMutateDrawer open onOpenChange={vi.fn()} currentRow={row} />
    </QueryClientProvider>
  )
  const view = render(drawer(model))
  return {
    user: userEvent.setup(),
    switchTo: (row: typeof model) => view.rerender(drawer(row)),
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.put).mockResolvedValue({ data: { success: true } })
})

test('first open shows the saved vendor when options arrive late and preserves it when editing the description', async () => {
  let release!: () => void
  const vendorsReady = new Promise<void>((resolve) => {
    release = resolve
  })
  const { user } = renderDrawer(vendorsReady)
  await screen.findByDisplayValue('chat-mini')
  const vendor = screen.getByRole('combobox', { name: 'Vendor' })
  release()
  await waitFor(() => expect(vendor).toHaveTextContent('North'))
  await user.type(screen.getByRole('textbox', { name: 'Description' }), 'New')
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({ id: 42, vendor_id: 7, description: 'New' }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('switching to a model with no vendor clears the old selection and submits a new vendor ID', async () => {
  const { user, switchTo } = renderDrawer()
  await screen.findByDisplayValue('chat-mini')
  const vendor = screen.getByRole('combobox', { name: 'Vendor' })
  await waitFor(() => expect(vendor).toHaveTextContent('North'))
  switchTo(unassigned)
  await screen.findByDisplayValue('chat-max')
  expect(vendor).toHaveTextContent('Select vendor')
  await user.click(vendor)
  await user.click(await screen.findByRole('option', { name: 'South' }))
  expect(vendor).toHaveTextContent('South')
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({ id: 43, vendor_id: 8 }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('a metadata editor without root access never loads global pricing options', async () => {
  renderDrawer()
  await screen.findByDisplayValue('chat-mini')
  expect(
    screen.queryByRole('button', { name: /Set pricing|Edit pricing/ })
  ).not.toBeInTheDocument()
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).not.toContain(
    '/api/option/'
  )
})
