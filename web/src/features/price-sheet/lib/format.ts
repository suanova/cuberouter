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
const ROUNDING_FACTOR = 10_000

/**
 * Formats a CNY price for display: at most four decimal places with trailing
 * zeros trimmed. Prices below 0.0001 keep their full precision so tiny cache
 * prices are not rounded away (mirrors the Go export formatting).
 */
export function formatPrice(value: number): string {
  if (value !== 0 && Math.abs(value) < 1 / ROUNDING_FACTOR) {
    return String(value)
  }
  return String(Math.round(value * ROUNDING_FACTOR) / ROUNDING_FACTOR)
}
