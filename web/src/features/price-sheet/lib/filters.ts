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
import type { PriceSheetRow, PriceSheetStatus } from '../types'

export type PriceSheetStatusFilter = 'all' | PriceSheetStatus

export type PriceSheetFilters = {
  status: PriceSheetStatusFilter
  source: string
  search: string
}

export function countByStatus(
  rows: PriceSheetRow[]
): Record<PriceSheetStatusFilter, number> {
  const counts: Record<PriceSheetStatusFilter, number> = {
    all: rows.length,
    price_mismatch: 0,
    not_in_local: 0,
    ok: 0,
  }
  for (const row of rows) {
    counts[row.status] += 1
  }
  return counts
}

// purchaseSources returns the purchase-source labels present in the quote.
// Local-only rows carry no source while only AstraFlow is supported, so they
// are skipped and the source filter lists supported sources only.
export function purchaseSources(rows: PriceSheetRow[]): string[] {
  const sources = new Set<string>()
  for (const row of rows) {
    if (row.source !== '') sources.add(row.source)
  }
  return [...sources]
}

export function filterRows(
  rows: PriceSheetRow[],
  filters: PriceSheetFilters
): PriceSheetRow[] {
  const search = filters.search.trim().toLowerCase()
  return rows.filter((row) => {
    if (filters.status !== 'all' && row.status !== filters.status) return false
    if (filters.source !== '' && row.source !== filters.source) return false
    if (search !== '' && !row.model_name.toLowerCase().includes(search)) {
      return false
    }
    return true
  })
}
