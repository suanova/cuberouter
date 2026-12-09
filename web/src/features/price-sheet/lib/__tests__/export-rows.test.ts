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
import { resolveExportRowKeys } from '../export-rows'

const rows: PriceSheetRow[] = [
  { row_key: 'astraflow|a', model_name: 'a', source: '星图', status: 'ok' },
  { row_key: 'astraflow|b', model_name: 'b', source: '星图', status: 'ok' },
  { row_key: 'local|c', model_name: 'c', source: '', status: 'ok' },
]

describe('resolveExportRowKeys', () => {
  test('exports the filtered rows when nothing is selected', () => {
    expect(resolveExportRowKeys(rows, [rows[0], rows[2]], new Set())).toEqual([
      'astraflow|a',
      'local|c',
    ])
  })

  test('exports selected rows in quote order', () => {
    expect(
      resolveExportRowKeys(rows, [rows[0]], new Set(['local|c', 'astraflow|b']))
    ).toEqual(['astraflow|b', 'local|c'])
  })

  test('returns null when the filter matches nothing and nothing is selected', () => {
    expect(resolveExportRowKeys(rows, [], new Set())).toBeNull()
  })

  test('returns null when no selected key matches the quote', () => {
    expect(
      resolveExportRowKeys(rows, [rows[0]], new Set(['astraflow|old']))
    ).toBeNull()
  })
})
