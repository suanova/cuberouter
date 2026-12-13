/*
Copyright (C) 2023-2026 QuantumNous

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
 * Mirrors the server's NormalizePhone: strip separators, drop one leading
 * international prefix, then hold mainland numbers to the mobile shape.
 */
export function normalizePhoneForValidation(raw: string): string {
  let value = raw.replaceAll(/[\s()-]/g, '')
  if (value.startsWith('+')) value = value.slice(1)
  else if (value.startsWith('00')) value = value.slice(2)
  if (value.length === 13 && value.startsWith('86')) value = value.slice(2)
  return value
}

export function isValidMainlandMobile(raw: string): boolean {
  return /^1[3-9]\d{9}$/.test(normalizePhoneForValidation(raw))
}
