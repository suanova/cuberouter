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
import type { PriceSheetRow } from '../types'

/**
 * Resolves the model names to export: the selected rows when any are
 * selected, otherwise the current filtered rows. Returns null when there is
 * nothing to export, so the caller can avoid the backend's "empty = all"
 * fallback and never export the full quote under a "current filter" label.
 */
export function resolveExportModels(
  rows: PriceSheetRow[],
  filteredRows: PriceSheetRow[],
  selected: Set<string>
): string[] | null {
  if (selected.size > 0) {
    return rows
      .filter((row) => selected.has(row.model_name))
      .map((row) => row.model_name)
  }
  if (filteredRows.length === 0) return null
  return filteredRows.map((row) => row.model_name)
}
