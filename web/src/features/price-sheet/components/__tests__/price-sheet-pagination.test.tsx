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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, test, vi } from 'vitest'

import { PriceSheetPagination } from '../price-sheet-pagination'

describe('PriceSheetPagination', () => {
  test('disables previous on the first page and moves to the next page', async () => {
    const onPageChange = vi.fn()
    render(
      <PriceSheetPagination
        page={1}
        pageSize={20}
        total={45}
        onPageChange={onPageChange}
      />
    )

    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    expect(screen.getByText(/Page 1 of 3/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Next page' }))
    expect(onPageChange).toHaveBeenCalledWith(2)
  })

  test('disables next on the last page and moves to the previous page', async () => {
    const onPageChange = vi.fn()
    render(
      <PriceSheetPagination
        page={3}
        pageSize={20}
        total={45}
        onPageChange={onPageChange}
      />
    )

    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled()
    expect(screen.getByText(/Page 3 of 3/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Previous page' }))
    expect(onPageChange).toHaveBeenCalledWith(2)
  })
})
