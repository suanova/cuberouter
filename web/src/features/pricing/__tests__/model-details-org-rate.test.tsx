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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { ModelDetailsContent } from '../components/model-details'
import type { PricingModel } from '../types'

// @lobehub/icons transitively imports @emoji-mart JSON assets that vitest's
// externalized ESM loader rejects. Icon rendering is irrelevant to the
// pricing/group contracts under test, so the icon loader boundary is stubbed.
vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

// @visactor/vchart ships ESM that vitest's externalized loader cannot resolve.
// Charts live on the performance tab, which is never opened here, so the chart
// boundary is stubbed.
vi.mock('@visactor/react-vchart', () => ({
  VChart: () => null,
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

function renderDetails(
  model: PricingModel,
  options: {
    organizationExchangeRate?: number
    showRechargePrice?: boolean
    priceRate?: number
    usdExchangeRate?: number
  } = {}
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <ModelDetailsContent
        model={model}
        groupRatio={{}}
        usableGroup={{}}
        endpointMap={{}}
        autoGroups={[]}
        priceRate={options.priceRate ?? 1}
        usdExchangeRate={options.usdExchangeRate ?? 7.3}
        organizationExchangeRate={options.organizationExchangeRate}
        showRechargePrice={options.showRechargePrice}
        tokenUnit='M'
      />
    </QueryClientProvider>
  )
}

const dynamicModel = pricingModel({
  price_anchor: 'USD',
  billing_mode: 'tiered_expr',
  billing_expr: 'tier("base", p * 2 + c * 4)',
})

describe('ModelDetailsContent organization rate', () => {
  test('standard mode shows the organization rate in the summary and breakdown', () => {
    renderDetails(dynamicModel, { organizationExchangeRate: 8 })

    expect(screen.getByText('¥16')).toBeInTheDocument()
    expect(screen.getByText('¥32')).toBeInTheDocument()
    expect(
      screen.getAllByText((content) => content.includes('¥16.0000')).length
    ).toBeGreaterThan(0)
    expect(screen.queryByText('¥14.6')).not.toBeInTheDocument()
  })

  test('recharge mode keeps the site rate in the summary and breakdown', () => {
    renderDetails(dynamicModel, {
      organizationExchangeRate: 8,
      showRechargePrice: true,
      priceRate: 4,
    })

    // Summary uses the recharge rate at the site conversion: ¥8 / ¥16.
    expect(screen.getByText('¥8')).toBeInTheDocument()
    expect(screen.getByText('¥16')).toBeInTheDocument()
    // Breakdown stays on the site rate instead of the organization rate.
    expect(
      screen.getAllByText((content) => content.includes('¥14.6000')).length
    ).toBeGreaterThan(0)
    expect(
      screen.queryAllByText((content) => content.includes('¥16.0000')).length
    ).toBe(0)
  })

  test('recharge mode keeps the site rate in the video price table', () => {
    renderDetails(
      pricingModel({
        price_anchor: 'USD',
        video_prices: {
          rows: [
            { resolution: '720p', normal_price: 0.75, off_peak_price: 0.5 },
          ],
        },
      }),
      { organizationExchangeRate: 8, showRechargePrice: true }
    )

    expect(screen.getByText('Video price (¥/s)')).toBeInTheDocument()
    expect(screen.getByText('5.475')).toBeInTheDocument()
    expect(screen.queryByText('6')).not.toBeInTheDocument()
  })
})
