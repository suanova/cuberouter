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

import { formatCurrency } from '../format'

describe('formatCurrency', () => {
  test('keeps exactly two fraction digits for whole and short amounts', () => {
    expect(formatCurrency(12)).toBe('12.00')
    expect(formatCurrency(12.5)).toBe('12.50')
    expect(formatCurrency(10.8)).toBe('10.80')
    expect(formatCurrency('10.8')).toBe('10.80')
  })

  test('keeps two fraction digits for amounts below one', () => {
    expect(formatCurrency(0.01)).toBe('0.01')
    expect(formatCurrency(0.1)).toBe('0.10')
    expect(formatCurrency(0.004)).toBe('0.00')
  })

  test('returns a dash for non-finite input', () => {
    expect(formatCurrency(Number.NaN)).toBe('-')
    expect(formatCurrency('not-a-number')).toBe('-')
  })
})
