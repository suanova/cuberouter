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
import { countByStatus, filterRows } from '../filters'

const rows: PriceSheetRow[] = [
  { model_name: 'Qwen3-Coder', source: '星图', status: 'ok' },
  { model_name: 'deepseek-v4-pro', source: '星图', status: 'price_mismatch' },
  { model_name: 'kimi-k3-j', source: '京东', status: 'not_in_local' },
]

describe('countByStatus', () => {
  test('counts every status plus the total', () => {
    expect(countByStatus(rows)).toEqual({
      all: 3,
      ok: 1,
      price_mismatch: 1,
      not_in_local: 1,
    })
  })
})

describe('filterRows', () => {
  test('filters by status', () => {
    const filtered = filterRows(rows, {
      status: 'price_mismatch',
      source: '',
      search: '',
    })
    expect(filtered.map((row) => row.model_name)).toEqual(['deepseek-v4-pro'])
  })

  test('filters by source', () => {
    const filtered = filterRows(rows, { status: 'all', source: '京东', search: '' })
    expect(filtered.map((row) => row.model_name)).toEqual(['kimi-k3-j'])
  })

  test('matches the search case-insensitively and combines with other filters', () => {
    expect(
      filterRows(rows, { status: 'all', source: '', search: 'QWEN' })
    ).toHaveLength(1)
    expect(
      filterRows(rows, { status: 'ok', source: '京东', search: '' })
    ).toHaveLength(0)
  })
})
