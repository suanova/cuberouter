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
import { describe, expect, test, vi } from 'vitest'

import type { PriceSheetRow } from '../../types'
import { PriceSheetDetailDrawer } from '../price-sheet-detail-drawer'

describe('PriceSheetDetailDrawer', () => {
  test('renders a source without tiers instead of crashing', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|no-tiers',
      model_name: 'no-tiers',
      source: '星图',
      status: 'not_in_local',
      source_detail: {
        model_name: 'no-tiers',
        // Upstream can return a model with no tiers; JSON carries null.
        tiers: null as unknown as [],
      },
    }

    render(<PriceSheetDetailDrawer row={row} open onOpenChange={vi.fn()} />)

    expect(screen.getByText('no-tiers')).toBeInTheDocument()
    expect(screen.getByText('Purchase source')).toBeInTheDocument()
  })
})
