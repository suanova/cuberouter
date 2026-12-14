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
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { PricingModel } from '../../types'
import { usePricingColumns } from '../pricing-columns'

// @lobehub/icons transitively imports @emoji-mart JSON assets that vitest's
// externalized ESM loader rejects. Icon rendering is irrelevant to the price
// columns under test, so the icon loader boundary is stubbed.
vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
        customCurrencyExchangeRate: 7.3,
      },
    },
  }))
})

function pricingModel(overrides: Partial<PricingModel>): PricingModel {
  return {
    id: 1,
    model_name: 'test-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['default'],
    ...overrides,
  }
}

// The input/output pair lives in one span whose "/" separator is a child
// element, so match on the element's overall text content.
function getByExactTextContent(text: string): HTMLElement {
  return screen.getByText((_content, element) => element?.textContent === text)
}

/**
 * Renders one pricing-table cell through the real table API, so the assertion
 * covers the column definition the pricing table mounts rather than a copy of
 * its rendering logic.
 */
function PricingCell(props: {
  model: PricingModel
  columnId: string
  organizationExchangeRate?: number
  showRechargePrice?: boolean
}) {
  const columns = usePricingColumns({
    tokenUnit: 'M',
    priceRate: props.showRechargePrice ? 4 : 1,
    usdExchangeRate: 7.3,
    showRechargePrice: props.showRechargePrice ?? false,
    organizationExchangeRate: props.organizationExchangeRate,
  })
  const table = useReactTable({
    data: [props.model],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0].getVisibleCells()
    .find((candidate) => candidate.column.id === props.columnId)

  if (!cell) return null

  return <>{flexRender(cell.column.columnDef.cell, cell.getContext())}</>
}

describe('pricing table organization rate', () => {
  test('USD-anchored token row prices input and output at the organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({ price_anchor: 'USD' })}
        columnId='price'
        organizationExchangeRate={8}
      />
    )

    // input = $2/1M, output = $4/1M at ¥8.0; the site rate would read ¥14.6/¥29.2
    expect(getByExactTextContent('¥16/¥32')).toBeInTheDocument()
    expect(
      screen.queryByText(
        (_content, element) => element?.textContent === '¥14.6/¥29.2'
      )
    ).not.toBeInTheDocument()
  })

  test('CNY-anchored token row keeps the site rate', () => {
    render(
      <PricingCell
        model={pricingModel({ price_anchor: 'CNY' })}
        columnId='price'
        organizationExchangeRate={8}
      />
    )

    expect(getByExactTextContent('¥14.6/¥29.2')).toBeInTheDocument()
    expect(
      screen.queryByText(
        (_content, element) => element?.textContent === '¥16/¥32'
      )
    ).not.toBeInTheDocument()
  })

  test('USD-anchored per-request row prices the request at the organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({
          quota_type: 1,
          model_price: 4,
          price_anchor: 'USD',
        })}
        columnId='price'
        organizationExchangeRate={8}
      />
    )

    expect(screen.getByText('¥32')).toBeInTheDocument()
    expect(screen.queryByText('¥29.2')).not.toBeInTheDocument()
  })

  test('USD-anchored video row prices the per-second rate at the organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({
          price_anchor: 'USD',
          video_prices: {
            rows: [
              { resolution: '720p', normal_price: 0.75, off_peak_price: 0.5 },
            ],
          },
        })}
        columnId='price'
        organizationExchangeRate={8}
      />
    )

    expect(screen.getByText('¥6/s')).toBeInTheDocument()
    expect(screen.queryByText('¥5.475/s')).not.toBeInTheDocument()
  })

  test('USD-anchored image row prices each tier at the organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({
          price_anchor: 'USD',
          image_prices: {
            rows: [{ tier: 'standard', price: 0.5 }],
          },
        })}
        columnId='price'
        organizationExchangeRate={8}
      />
    )

    expect(screen.getByText('¥4/image')).toBeInTheDocument()
    expect(screen.queryByText('¥3.65/image')).not.toBeInTheDocument()
  })

  test('USD-anchored cached row prices cache reads at the organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({ price_anchor: 'USD', cache_ratio: 0.5 })}
        columnId='cached_price'
        organizationExchangeRate={8}
      />
    )

    // cache read = $1/1M at ¥8.0; the site rate would read ¥7.3
    expect(screen.getByText('¥8')).toBeInTheDocument()
    expect(screen.queryByText('¥7.3')).not.toBeInTheDocument()
  })

  test('recharge-price display keeps the site rate even with an organization rate', () => {
    render(
      <PricingCell
        model={pricingModel({ price_anchor: 'USD' })}
        columnId='price'
        organizationExchangeRate={8}
        showRechargePrice
      />
    )

    // recharge: $2 × 4 / 7.3, displayed at the site 7.3 → ¥8 (not ¥8.7671)
    expect(getByExactTextContent('¥8/¥16')).toBeInTheDocument()
    expect(
      screen.queryByText(
        (_content, element) => element?.textContent === '¥8.7671/¥17.5342'
      )
    ).not.toBeInTheDocument()
  })
})
