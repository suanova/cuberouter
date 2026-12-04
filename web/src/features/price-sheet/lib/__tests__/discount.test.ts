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
import { applyRowDiscount } from '../discount'

const tokenRow: PriceSheetRow = {
  row_key: 'astraflow|qwen3-coder',
  model_name: 'qwen3-coder',
  source: '星图',
  status: 'ok',
  discount_allowed: true,
  price_in: 6,
  price_out: 24,
}

describe('applyRowDiscount', () => {
  test('applies a discount to token input and output prices', () => {
    const row = applyRowDiscount(tokenRow, 0.9)

    expect(row.discount).toBe(0.9)
    expect(row.discounted_in).toBeCloseTo(5.4)
    expect(row.discounted_out).toBeCloseTo(21.6)
  })

  test('applies a discount to every per-unit charge line', () => {
    const unitRow: PriceSheetRow = {
      row_key: 'astraflow|video-model',
      model_name: 'video-model',
      source: '星图',
      status: 'ok',
      discount_allowed: true,
      price_items: [{ label: '视频生成', price: 0.25, unit: '秒' }],
    }

    const row = applyRowDiscount(unitRow, 0.8)

    expect(row.deal_items).toHaveLength(1)
    expect(row.deal_items?.[0]?.price).toBeCloseTo(0.2)
    expect(row.deal_items?.[0]?.unit).toBe('秒')
  })

  test('clearing the discount removes every discounted value', () => {
    const discounted = applyRowDiscount(tokenRow, 0.9)
    const cleared = applyRowDiscount(discounted, null)

    expect(cleared.discount).toBeUndefined()
    expect(cleared.discounted_in).toBeUndefined()
    expect(cleared.discounted_out).toBeUndefined()
    expect(cleared.deal_items).toBeUndefined()
  })

  test('ignores discounts on rows without a source list price', () => {
    const localRow: PriceSheetRow = {
      row_key: 'local|glm-5-a',
      model_name: 'glm-5-a',
      source: '',
      status: 'ok',
      price_in: 1,
      price_out: 2,
    }

    const row = applyRowDiscount(localRow, 0.5)

    expect(row.discount).toBeUndefined()
    expect(row.discounted_in).toBeUndefined()
    expect(row.discounted_out).toBeUndefined()
  })
})
