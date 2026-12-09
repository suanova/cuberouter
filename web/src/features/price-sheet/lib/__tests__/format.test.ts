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

import { formatPrice } from '../format'

describe('formatPrice', () => {
  test('renders integers without decimal places', () => {
    expect(formatPrice(6)).toBe('6')
  })

  test('rounds to four decimal places', () => {
    expect(formatPrice(349.99996)).toBe('350')
  })

  test('keeps tiny prices precise instead of rounding to four decimals', () => {
    expect(formatPrice(0.00006)).toBe('0.00006')
  })

  test('never renders tiny prices in exponent notation', () => {
    expect(formatPrice(1e-7)).toBe('0.0000001')
    expect(formatPrice(1.5e-10)).toBe('0.00000000015')
  })
})
