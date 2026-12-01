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

/**
 * Picks the default quote date: the latest snapshot date not after today.
 * When every snapshot is in the future (or today is unknown to the list),
 * falls back to the latest available date. Returns null with no snapshots.
 */
export function pickDefaultDate(
  dates: string[],
  today: string
): string | null {
  if (dates.length === 0) return null
  const sorted = [...dates].sort()
  for (let index = sorted.length - 1; index >= 0; index -= 1) {
    const candidate = sorted.at(index)
    if (candidate !== undefined && candidate <= today) return candidate
  }
  return sorted.at(-1) ?? null
}
