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

import { PriceSheetFilters } from '../price-sheet-filters'

describe('PriceSheetFilters', () => {
  test('exposes the active status filter through aria-pressed', async () => {
    const onChange = vi.fn()
    render(
      <PriceSheetFilters
        filters={{ status: 'all', source: '星图', search: '' }}
        counts={{ all: 2, ok: 1, price_mismatch: 1, not_in_local: 0 }}
        sources={['星图']}
        onChange={onChange}
      />
    )

    expect(screen.getByRole('button', { name: /All \(2\)/ })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(
      screen.getByRole('button', { name: /Price mismatch \(1\)/ })
    ).toHaveAttribute('aria-pressed', 'false')

    await userEvent.click(
      screen.getByRole('button', { name: /Price mismatch \(1\)/ })
    )
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ status: 'price_mismatch' })
    )
  })

  test('lists only supported sources and has no all-sources option', () => {
    render(
      <PriceSheetFilters
        filters={{ status: 'all', source: '星图', search: '' }}
        counts={{ all: 2, ok: 1, price_mismatch: 1, not_in_local: 0 }}
        sources={['星图']}
        onChange={vi.fn()}
      />
    )

    expect(screen.getByRole('combobox', { name: 'Source' })).toBeInTheDocument()
    expect(screen.getByRole('option', { name: '星图' })).toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: 'All sources' })
    ).not.toBeInTheDocument()
  })
})
