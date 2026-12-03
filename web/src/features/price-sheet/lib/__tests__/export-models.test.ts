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
import { describe, expect, test } from 'vitest'

import type { PriceSheetRow } from '../../types'
import { resolveExportModels } from '../export-models'

const rows: PriceSheetRow[] = [
  { model_name: 'a', source: '星图', status: 'ok' },
  { model_name: 'b', source: '星图', status: 'ok' },
  { model_name: 'c', source: '其他', status: 'ok' },
]

describe('resolveExportModels', () => {
  test('exports the filtered rows when nothing is selected', () => {
    expect(resolveExportModels(rows, [rows[0], rows[2]], new Set())).toEqual([
      'a',
      'c',
    ])
  })

  test('exports selected rows in quote order', () => {
    expect(resolveExportModels(rows, [rows[0]], new Set(['c', 'b']))).toEqual([
      'b',
      'c',
    ])
  })

  test('returns null when the filter matches nothing and nothing is selected', () => {
    expect(resolveExportModels(rows, [], new Set())).toBeNull()
  })
})
