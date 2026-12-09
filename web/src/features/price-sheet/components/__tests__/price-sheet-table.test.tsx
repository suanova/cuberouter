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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { PriceSheetRow } from '../../types'
import { PriceSheetTable } from '../price-sheet-table'

const rows: PriceSheetRow[] = [
  {
    row_key: 'astraflow|qwen3-coder',
    model_name: 'qwen3-coder',
    source: '星图',
    status: 'ok',
    discount_allowed: true,
    price_in: 6,
    price_out: 24,
  },
  {
    row_key: 'astraflow|deepseek-v4-pro',
    model_name: 'deepseek-v4-pro',
    source: '星图',
    status: 'price_mismatch',
    discount_allowed: true,
    price_in: 1,
    price_out: 2,
    mismatch_msg: '价格与 CubeRouter 不一致',
  },
]

function renderTable(
  overrides: {
    rows?: PriceSheetRow[]
    selected?: Set<string>
  } = {}
) {
  const props = {
    rows: overrides.rows ?? rows,
    selected: overrides.selected ?? new Set<string>(),
    onToggle: vi.fn(),
    onToggleAll: vi.fn(),
    onDiscountChange: vi.fn(),
    onOpenDetail: vi.fn(),
  }
  const rendered = render(<PriceSheetTable {...props} />)
  return { props, ...rendered }
}

describe('PriceSheetTable', () => {
  test('renders model names and token prices', () => {
    renderTable()

    expect(screen.getByText('qwen3-coder')).toBeInTheDocument()
    expect(screen.getByText(/Input 6 \/ Output 24/)).toBeInTheDocument()
  })

  test('shows a dash for a local-only row without a purchase source', () => {
    renderTable({
      rows: [
        {
          row_key: 'local|glm-5-a',
          model_name: 'glm-5-a',
          source: '',
          status: 'ok',
          price_in: 1,
          price_out: 2,
        },
      ],
    })

    const row = screen.getByText('glm-5-a').closest('tr')
    expect(row).not.toBeNull()
    if (!row) return
    expect(within(row).getAllByRole('cell')[3]).toHaveTextContent('-')
    expect(
      screen.queryByLabelText(/Discount for glm-5-a/)
    ).not.toBeInTheDocument()
  })

  test('clicking a row checkbox reports the model name', async () => {
    const { props } = renderTable()

    await userEvent.click(
      screen.getByRole('checkbox', { name: /Select row qwen3-coder/ })
    )

    expect(props.onToggle).toHaveBeenCalledWith('astraflow|qwen3-coder')
  })

  test('selection survives filtered re-renders', () => {
    const selected = new Set(['astraflow|deepseek-v4-pro'])
    const { props, rerender } = renderTable({ selected })

    expect(
      screen.getByRole('checkbox', { name: /Select row deepseek-v4-pro/ })
    ).toBeChecked()

    rerender(<PriceSheetTable {...props} rows={[rows[0]]} />)
    expect(
      screen.queryByRole('checkbox', { name: /Select row deepseek-v4-pro/ })
    ).not.toBeInTheDocument()

    rerender(<PriceSheetTable {...props} rows={rows} />)
    expect(
      screen.getByRole('checkbox', { name: /Select row deepseek-v4-pro/ })
    ).toBeChecked()
  })

  test('editing the discount reports the parsed value', () => {
    const { props } = renderTable()
    const input = screen.getByLabelText(/Discount for qwen3-coder/)

    fireEvent.change(input, { target: { value: '0.8' } })
    expect(props.onDiscountChange).toHaveBeenLastCalledWith(
      'astraflow|qwen3-coder',
      0.8
    )
  })

  test('clearing an existing discount reports null', () => {
    const { props } = renderTable({
      rows: [{ ...rows[0], discount: 0.5 }],
    })
    const input = screen.getByLabelText(/Discount for qwen3-coder/)

    fireEvent.change(input, { target: { value: '' } })
    expect(props.onDiscountChange).toHaveBeenLastCalledWith(
      'astraflow|qwen3-coder',
      null
    )
  })
})

test('ignores discount values outside the 0..1 range', () => {
  const { props } = renderTable()
  const input = screen.getByLabelText(/Discount for qwen3-coder/)

  fireEvent.change(input, { target: { value: '-0.5' } })
  expect(props.onDiscountChange).not.toHaveBeenCalled()

  fireEvent.change(input, { target: { value: '1.5' } })
  expect(props.onDiscountChange).not.toHaveBeenCalled()
})

test('translates backend labels and units', () => {
  renderTable({
    rows: [
      {
        row_key: 'local|wan-video',
        model_name: 'wan-video',
        source: '',
        status: 'ok',
        price_items: [{ label: '视频生成时长', price: 0.25, unit: '秒' }],
      },
    ],
  })

  expect(
    screen.getByText(/Video generation duration：0\.25\/sec/)
  ).toBeInTheDocument()
})

test('status markers stay keyboard-focusable', () => {
  renderTable()

  const marker = screen.getByLabelText('Price mismatch')
  expect(marker).toHaveAttribute('tabindex', '0')
  marker.focus()
  expect(marker).toHaveFocus()
})

test('status tooltips open on keyboard focus for both markers', async () => {
  renderTable({
    rows: [
      rows[1],
      {
        row_key: 'astraflow|star-only',
        model_name: 'star-only',
        source: '星图',
        status: 'not_in_local',
      },
    ],
  })

  const mismatch = screen.getByLabelText('Price mismatch')
  mismatch.focus()
  expect(
    await screen.findByText('价格与 CubeRouter 不一致', {}, { timeout: 3000 })
  ).toBeInTheDocument()

  const missing = screen.getByLabelText('Not in local')
  missing.focus()
  expect(
    await screen.findByText('Not in local', {}, { timeout: 3000 })
  ).toBeInTheDocument()
})

test('updates the displayed label and unit on a language switch', async () => {
  renderTable({
    rows: [
      {
        row_key: 'local|wan-video',
        model_name: 'wan-video',
        source: '',
        status: 'ok',
        price_items: [{ label: '视频生成时长', price: 0.25, unit: '秒' }],
      },
    ],
  })
  expect(
    screen.getByText(/Video generation duration：0\.25\/sec/)
  ).toBeInTheDocument()

  i18next.addResourceBundle('zh', 'translation', {
    'Video generation duration': '影片生成時長（測試）',
    sec: '秒（測試）',
  })
  await act(async () => {
    await i18next.changeLanguage('zh')
  })

  expect(
    await screen.findByText(/影片生成時長（測試）：0\.25\/秒（測試）/)
  ).toBeInTheDocument()
})

afterEach(async () => {
  i18next.removeResourceBundle('zh', 'translation')
  await i18next.changeLanguage('en')
})
