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
import { render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import type { PriceSheetRow } from '../../types'
import { PriceSheetDetailDrawer } from '../price-sheet-detail-drawer'

function renderRow(row: PriceSheetRow): void {
  render(<PriceSheetDetailDrawer row={row} open onOpenChange={vi.fn()} />)
}

describe('PriceSheetDetailDrawer', () => {
  test('renders a source without tiers instead of crashing', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|no-tiers',
      model_name: 'no-tiers',
      source: '星图',
      status: 'not_in_local',
      source_detail: {
        model_name: 'no-tiers',
        // Upstream can return a model with no tiers; JSON carries null.
        tiers: null as unknown as [],
      },
    }

    renderRow(row)

    expect(screen.getByText('no-tiers')).toBeInTheDocument()
    expect(screen.getByText('Purchase source')).toBeInTheDocument()
  })

  test('renders a tier with null rates instead of crashing', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|null-rates',
      model_name: 'null-rates',
      source: '星图',
      status: 'not_in_local',
      source_detail: {
        model_name: 'null-rates',
        tiers: [{ condition: 'base', rates: null as unknown as [] }],
      },
    }

    renderRow(row)

    expect(screen.getByText('Purchase source')).toBeInTheDocument()
  })

  test('shows a meaningful condition for a single tier', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|seedance',
      model_name: 'seedance',
      source: '星图',
      status: 'ok',
      source_detail: {
        model_name: 'seedance',
        tiers: [
          {
            condition: '720P',
            rates: [
              { charge_item: 'video_duration', price: 0.25, unit: 'second' },
            ],
          },
        ],
      },
    }

    renderRow(row)

    expect(screen.getByText('720P')).toBeInTheDocument()
  })

  test('hides the default tier condition', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|kling',
      model_name: 'kling',
      source: '星图',
      status: 'ok',
      source_detail: {
        model_name: 'kling',
        tiers: [
          {
            condition: 'base',
            rates: [{ charge_item: 'input', price: 1, unit: 'token' }],
          },
        ],
      },
    }

    renderRow(row)

    expect(screen.queryByText('base')).not.toBeInTheDocument()
  })

  test('does not compare token prices for a non-token-priced local model', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|wan-video',
      model_name: 'wan-video',
      source: '星图',
      status: 'ok',
      price_in: 6,
      price_out: 24,
      local_detail: {
        model_name: 'wan-video',
        input: 0,
        output: 0,
        cache_read: 0,
        cache_write: 0,
        image_input: 0,
        audio_input: 0,
        audio_output: 0,
        unit_prices: [{ label: '按次', price: 5, unit: '次' }],
      },
    }

    renderRow(row)

    expect(screen.queryByText('Input')).not.toBeInTheDocument()
    expect(screen.queryByText('Output')).not.toBeInTheDocument()
    expect(screen.getByText('Per call')).toBeInTheDocument()
  })

  test('still compares zero token prices for a token-priced model', () => {
    const row: PriceSheetRow = {
      row_key: 'astraflow|free-tokens',
      model_name: 'free-tokens',
      source: '星图',
      status: 'price_mismatch',
      price_in: 6,
      price_out: 24,
      local_detail: {
        model_name: 'free-tokens',
        token_priced: true,
        input: 0,
        output: 0,
        cache_read: 0,
        cache_write: 0,
        image_input: 0,
        audio_input: 0,
        audio_output: 0,
      },
    }

    renderRow(row)

    expect(screen.getByText('Input')).toBeInTheDocument()
    expect(screen.getByText('Output')).toBeInTheDocument()
    expect(screen.getAllByText('✗')).toHaveLength(2)
  })
})

test('accepts the backend relative tolerance on large prices', () => {
  const row: PriceSheetRow = {
    row_key: 'astraflow|large-price',
    model_name: 'large-price',
    source: '星图',
    status: 'ok',
    price_in: 200,
    local_detail: {
      model_name: 'large-price',
      token_priced: true,
      input: 200.00029,
      output: 0,
      cache_read: 0,
      cache_write: 0,
      image_input: 0,
      audio_input: 0,
      audio_output: 0,
    },
  }

  renderRow(row)

  expect(screen.getByText('✓')).toBeInTheDocument()
})

test('still flags a real token-price mismatch', () => {
  const row: PriceSheetRow = {
    row_key: 'astraflow|real-mismatch',
    model_name: 'real-mismatch',
    source: '星图',
    status: 'price_mismatch',
    price_in: 200,
    local_detail: {
      model_name: 'real-mismatch',
      token_priced: true,
      input: 201,
      output: 0,
      cache_read: 0,
      cache_write: 0,
      image_input: 0,
      audio_input: 0,
      audio_output: 0,
    },
  }

  renderRow(row)

  expect(screen.getByText('✗')).toBeInTheDocument()
})
