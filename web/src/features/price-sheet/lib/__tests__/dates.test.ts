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

import { pickDefaultDate } from '../dates'

describe('pickDefaultDate', () => {
  test('picks the latest date not after today', () => {
    expect(pickDefaultDate(['2026-11-29', '2026-11-30'], '2026-12-01')).toBe(
      '2026-11-30'
    )
  })

  test('prefers today when a snapshot exists for today', () => {
    expect(pickDefaultDate(['2026-12-01', '2026-11-30'], '2026-12-01')).toBe(
      '2026-12-01'
    )
  })

  test('returns null when no snapshot dates exist', () => {
    expect(pickDefaultDate([], '2026-12-01')).toBeNull()
  })

  test('falls back to the latest date when every snapshot is in the future', () => {
    expect(pickDefaultDate(['2026-12-02', '2026-12-03'], '2026-12-01')).toBe(
      '2026-12-03'
    )
  })
})
