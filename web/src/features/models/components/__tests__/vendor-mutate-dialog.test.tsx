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

import { createVendor, updateVendor } from '../../api'
import type { Vendor } from '../../types'
import { VendorMutateDialog } from '../dialogs/vendor-mutate-dialog'

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), success: vi.fn() },
}))

vi.mock('../../api', () => ({
  createVendor: vi.fn(),
  updateVendor: vi.fn(),
}))

const createVendorMock = vi.mocked(createVendor)
const updateVendorMock = vi.mocked(updateVendor)

const USD_VENDOR: Vendor = {
  id: 7,
  name: 'Anthropic',
  description: 'Upstream vendor',
  icon: '',
  status: 1,
  price_anchor: 'USD',
  created_time: 0,
  updated_time: 0,
}

function renderDialog(currentVendor: Vendor | null = null): void {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <VendorMutateDialog
        open
        onOpenChange={vi.fn()}
        currentVendor={currentVendor}
      />
    </QueryClientProvider>
  )
}

function anchorSelect(): HTMLElement {
  return screen.getByRole('combobox', { name: 'Pricing anchor' })
}

beforeEach(() => {
  createVendorMock.mockResolvedValue({ success: true })
  updateVendorMock.mockResolvedValue({ success: true })
})

describe('VendorMutateDialog pricing anchor', () => {
  test('defaults a new vendor to the CNY pricing anchor', () => {
    renderDialog()

    expect(anchorSelect()).toHaveTextContent('CNY')
  })

  test('loads a USD vendor and submits the USD anchor on update', async () => {
    const user = userEvent.setup()
    renderDialog(USD_VENDOR)

    expect(anchorSelect()).toHaveTextContent('USD')

    await user.click(screen.getByRole('button', { name: 'Update' }))

    expect(updateVendorMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 7, price_anchor: 'USD' })
    )
  })

  test('submits the anchor picked for a new vendor', async () => {
    const user = userEvent.setup()
    renderDialog()

    await user.type(
      screen.getByRole('textbox', { name: 'Vendor Name *' }),
      'OpenAI'
    )
    await user.click(anchorSelect())
    await user.click(await screen.findByRole('option', { name: 'USD' }))
    await user.click(screen.getByRole('button', { name: 'Create' }))

    expect(createVendorMock).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'OpenAI', price_anchor: 'USD' })
    )
  })
})
