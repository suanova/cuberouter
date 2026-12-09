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
 * prices are not rounded away (mirrors the Go export formatting, which never
 * uses exponent notation).
 */
export function formatPrice(value: number): string {
  if (value !== 0 && Math.abs(value) < 1 / ROUNDING_FACTOR) {
    return toPlainDecimal(value)
  }
  return String(Math.round(value * ROUNDING_FACTOR) / ROUNDING_FACTOR)
}

// toPlainDecimal expands JS exponent notation ("1e-7") into a plain decimal
// ("0.0000001") while keeping String()'s shortest round-trip digits, matching
// the Go export formatting.
function toPlainDecimal(value: number): string {
  const text = String(value)
  const match = /^(-?)(\d)(?:\.(\d+))?e([+-]\d+)$/.exec(text)
  if (!match) {
    return text
  }
  const sign = match[1]
  const digits = `${match[2]}${match[3] ?? ''}`
  const exponent = Number(match[4])
  if (exponent < 0) {
    return `${sign}0.${'0'.repeat(-exponent - 1)}${digits}`
  }
  const integerDigits = 1 + exponent
  if (integerDigits >= digits.length) {
    return sign + digits.padEnd(integerDigits, '0')
  }
  return `${sign}${digits.slice(0, integerDigits)}.${digits.slice(integerDigits)}`
}

