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
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { getCapacityMetrics } from '@/features/performance-metrics/api'
import type { CapacityMetricsData } from '@/features/performance-metrics/types'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { CapacityOverviewCard } from '../capacity-overview-card'

const capturedCharts = vi.hoisted(() => ({
  lineKeys: [] as Array<string | undefined>,
  series: [] as unknown[],
}))

vi.mock('@/features/performance-metrics/api', () => ({
  getCapacityMetrics: vi.fn(),
}))

vi.mock('recharts', async (importOriginal) => {
  const actual = await importOriginal<typeof import('recharts')>()
  const { createElement } = await import('react')
  return {
    ...actual,
    LineChart: (props: { data?: unknown; children?: ReactNode }) => {
      capturedCharts.series.push(props.data)
      return createElement('div', null, props.children)
    },
    Line: (props: { dataKey?: string }) => {
      capturedCharts.lineKeys.push(props.dataKey)
      return createElement('div', { 'data-line-key': props.dataKey })
    },
  }
})

const getCapacityMetricsMock = vi.mocked(getCapacityMetrics)

function capacityData(): CapacityMetricsData {
  return {
    success: true,
    data: {
      series: [
        {
          ts: 1_760_000_000,
          attempts: 120,
          rejected_503: 2,
          rejected_429: 3,
          inflight_peak: 8,
        },
        {
          ts: 1_760_000_060,
          attempts: 60,
          rejected_503: 1,
          rejected_429: 0,
          inflight_peak: 5,
        },
      ],
    },
  }
}

function renderCard() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <CapacityOverviewCard />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'admin', role: ROLE.ADMIN })
  getCapacityMetricsMock.mockReset()
  capturedCharts.lineKeys.length = 0
  capturedCharts.series.length = 0
})

afterEach(() => {
  useAuthStore.getState().auth.reset()
})

describe('CapacityOverviewCard', () => {
  test('renders only the RPS and inflight peak charts', async () => {
    getCapacityMetricsMock.mockResolvedValue(capacityData())
    renderCard()

    expect(await screen.findByText('RPS')).toBeInTheDocument()
    expect(screen.getByText('Inflight peak')).toBeInTheDocument()
    expect(screen.queryByText('Rejected 503')).not.toBeInTheDocument()
    expect(screen.queryByText('Rate limit 429')).not.toBeInTheDocument()
  })

  test('plots rps and inflight peak series under the matching labels', async () => {
    getCapacityMetricsMock.mockResolvedValue(capacityData())
    renderCard()
    await screen.findByText('RPS')

    expect(capturedCharts.lineKeys).toEqual(['rps', 'inflight_peak'])
    const expectedSeries = [
      { tsMs: 1_760_000_000_000, rps: 2, inflight_peak: 8 },
      { tsMs: 1_760_000_060_000, rps: 1, inflight_peak: 5 },
    ]
    expect(capturedCharts.series).toEqual([expectedSeries, expectedSeries])
  })

  test('shows two chart placeholders while loading', () => {
    getCapacityMetricsMock.mockReturnValue(new Promise(() => undefined))
    const { container } = renderCard()

    expect(screen.getByText('Capacity (24h)')).toBeInTheDocument()
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(4)
    expect(screen.queryByText('Rejected 503')).not.toBeInTheDocument()
    expect(screen.queryByText('Rate limit 429')).not.toBeInTheDocument()
  })
})
