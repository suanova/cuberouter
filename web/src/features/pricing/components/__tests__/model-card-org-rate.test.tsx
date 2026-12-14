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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { PricingModel } from '../../types'
import { ModelCard } from '../model-card'

// @lobehub/icons transitively imports @emoji-mart JSON assets that vitest's
// externalized ESM loader rejects. Icon rendering is irrelevant to the price
// contracts under test, so the icon loader boundary is stubbed.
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

function renderCard(model: PricingModel, organizationExchangeRate?: number) {
  render(
    <ModelCard
      model={model}
      onClick={() => undefined}
      organizationExchangeRate={organizationExchangeRate}
    />
  )
}

const videoPrices = {
  rows: [{ resolution: '720p', normal_price: 0.75, off_peak_price: 0.5 }],
}

const imagePrices = {
  rows: [{ tier: 'standard' as const, price: 0.5 }],
}

describe('ModelCard organization rate', () => {
  test('USD-anchored token model prices input and output at the organization rate', () => {
    renderCard(pricingModel({ price_anchor: 'USD' }), 8)

    // input = $2/1M, output = $4/1M; converted at ¥8.0 instead of the site 7.3
    expect(screen.getByText('¥16')).toBeInTheDocument()
    expect(screen.getByText('¥32')).toBeInTheDocument()
    expect(screen.queryByText('¥14.6')).not.toBeInTheDocument()
  })

  test('USD-anchored per-request model prices the request at the organization rate', () => {
    renderCard(
      pricingModel({ quota_type: 1, model_price: 4, price_anchor: 'USD' }),
      8
    )

    expect(screen.getByText('¥32')).toBeInTheDocument()
    expect(screen.queryByText('¥29.2')).not.toBeInTheDocument()
  })

  test('USD-anchored video model prices the per-second rate at the organization rate', () => {
    renderCard(
      pricingModel({ price_anchor: 'USD', video_prices: videoPrices }),
      8
    )

    // $0.75/s × 8.0 = ¥6/s (site rate would read ¥5.475/s)
    expect(screen.getByText('From ¥6/s')).toBeInTheDocument()
    expect(screen.queryByText('From ¥5.475/s')).not.toBeInTheDocument()
  })

  test('USD-anchored image model prices each tier at the organization rate', () => {
    renderCard(
      pricingModel({ price_anchor: 'USD', image_prices: imagePrices }),
      8
    )

    // $0.5/image × 8.0 = ¥4/image (site rate would read ¥3.65/image)
    expect(screen.getByText('¥4/image')).toBeInTheDocument()
    expect(screen.queryByText('¥3.65/image')).not.toBeInTheDocument()
  })

  test('CNY-anchored token model keeps the site rate', () => {
    renderCard(pricingModel({ price_anchor: 'CNY' }), 8)

    expect(screen.getByText('¥14.6')).toBeInTheDocument()
    expect(screen.getByText('¥29.2')).toBeInTheDocument()
    expect(screen.queryByText('¥16')).not.toBeInTheDocument()
  })

  test('CNY-anchored per-request model keeps the site rate', () => {
    renderCard(
      pricingModel({ quota_type: 1, model_price: 4, price_anchor: 'CNY' }),
      8
    )

    expect(screen.getByText('¥29.2')).toBeInTheDocument()
    expect(screen.queryByText('¥32')).not.toBeInTheDocument()
  })

  test('CNY-anchored video model keeps the site rate', () => {
    renderCard(
      pricingModel({ price_anchor: 'CNY', video_prices: videoPrices }),
      8
    )

    expect(screen.getByText('From ¥5.475/s')).toBeInTheDocument()
    expect(screen.queryByText('From ¥6/s')).not.toBeInTheDocument()
  })

  test('CNY-anchored image model keeps the site rate', () => {
    renderCard(
      pricingModel({ price_anchor: 'CNY', image_prices: imagePrices }),
      8
    )

    expect(screen.getByText('¥3.65/image')).toBeInTheDocument()
    expect(screen.queryByText('¥4/image')).not.toBeInTheDocument()
  })
})
