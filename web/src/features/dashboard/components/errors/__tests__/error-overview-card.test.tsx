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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { getErrorMetrics } from '@/features/performance-metrics/api'
import type { ErrorMetricsData } from '@/features/performance-metrics/types'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ErrorOverviewCard } from '../error-overview-card'

vi.mock('@/features/performance-metrics/api', () => ({
  getErrorMetrics: vi.fn(),
}))

const getErrorMetricsMock = vi.mocked(getErrorMetrics)

const EMPTY_BREAKDOWN: ErrorMetricsData['data']['breakdown'] = {
  by_category: [],
  by_node: [],
  by_channel: [],
  by_model: [],
}

function metricsData(): ErrorMetricsData {
  return {
    success: true,
    data: {
      hours: 24,
      step_seconds: 60,
      series: [
        {
          ts: 1_760_000_000,
          client: 1,
          upstream: 2,
          gateway: 1,
          attempts: 100,
        },
        {
          ts: 1_760_000_060,
          client: 0,
          upstream: 0,
          gateway: 0,
          attempts: 50,
        },
      ],
      breakdown: {
        by_category: [
          {
            source: 'upstream',
            category: 'http',
            code: '500',
            count: 2,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_060,
          },
        ],
        by_node: [
          {
            node_name: 'node-a',
            count: 2,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_060,
            top_source: 'upstream',
            top_category: 'http',
            top_code: '500',
          },
          {
            node_name: '',
            count: 1,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_000,
            top_source: 'client',
            top_category: 'cancelled',
            top_code: 'request_cancelled',
          },
        ],
        by_channel: [
          {
            channel_id: 7,
            channel_name: 'chan-a',
            count: 2,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_060,
            top_source: 'upstream',
            top_category: 'http',
            top_code: '500',
          },
          {
            channel_id: 0,
            channel_name: '',
            count: 1,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_000,
            top_source: 'client',
            top_category: 'cancelled',
            top_code: 'request_cancelled',
          },
        ],
        by_model: [
          {
            model_name: 'model-a',
            count: 3,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_060,
            top_source: 'upstream',
            top_category: 'http',
            top_code: '500',
          },
        ],
      },
    },
  }
}

function renderCard() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <ErrorOverviewCard />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'admin', role: ROLE.ADMIN })
  getErrorMetricsMock.mockReset()
})

afterEach(() => {
  useAuthStore.getState().auth.reset()
})

describe('ErrorOverviewCard', () => {
  test('renders a skeleton while the first request is pending', () => {
    getErrorMetricsMock.mockReturnValue(new Promise(() => undefined))
    const { container } = renderCard()

    expect(
      container.querySelector('[data-slot="skeleton"]')
    ).toBeInTheDocument()
    expect(screen.queryByText('No error data yet')).not.toBeInTheDocument()
  })

  test('shows the empty state when the API returns no buckets', async () => {
    getErrorMetricsMock.mockResolvedValue({
      success: true,
      data: {
        hours: 24,
        step_seconds: 60,
        series: [],
        breakdown: EMPTY_BREAKDOWN,
      },
    })
    renderCard()

    expect(
      (await screen.findAllByText('No error data yet')).length
    ).toBeGreaterThan(0)
  })

  test('shows the failure state inside the card when the request fails', async () => {
    getErrorMetricsMock.mockRejectedValue(new Error('boom'))
    renderCard()

    expect(
      await screen.findByText('Failed to load error metrics')
    ).toBeInTheDocument()
    expect(screen.getByText('Error monitoring')).toBeInTheDocument()
  })

  test('refetches with the selected time range', async () => {
    getErrorMetricsMock.mockResolvedValue(metricsData())
    renderCard()
    await screen.findByText('Upstream · HTTP 500')

    const rangeTrigger = screen.getAllByRole('combobox')[0]
    await userEvent.click(rangeTrigger)
    await userEvent.click(screen.getByRole('option', { name: 'Last 1 hour' }))

    await waitFor(() => {
      expect(getErrorMetricsMock).toHaveBeenCalledWith({
        hours: 1,
        node: undefined,
        channelId: undefined,
      })
    })
  })

  test('labels the summary as all-source when a source filter is active', async () => {
    getErrorMetricsMock.mockResolvedValue(metricsData())
    renderCard()
    await screen.findByText('Upstream · HTTP 500')

    const sourceTrigger = screen.getAllByRole('combobox')[1]
    await userEvent.click(sourceTrigger)
    await userEvent.click(screen.getByRole('option', { name: 'Client' }))

    expect(
      screen.getByText(
        'Source filter affects chart bars only; rate, summary and breakdown cover all sources.'
      )
    ).toBeInTheDocument()
    expect(screen.getByText('Total errors:')).toHaveTextContent(
      'Total errors: 4'
    )
  })

  test('toggles a node filter row and clears it from the active filter chip', async () => {
    getErrorMetricsMock.mockResolvedValue(metricsData())
    renderCard()
    await screen.findByText('Upstream · HTTP 500')

    await userEvent.click(screen.getByRole('button', { name: 'Node' }))
    await userEvent.click(screen.getByRole('button', { name: 'node-a' }))

    expect(
      await screen.findByRole('button', { name: /Node: node-a/ })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(getErrorMetricsMock).toHaveBeenLastCalledWith({
        hours: 24,
        node: 'node-a',
        channelId: undefined,
      })
    })

    await userEvent.click(screen.getByRole('button', { name: /Node: node-a/ }))

    await waitFor(() => {
      expect(
        screen.queryByRole('button', { name: /Node: node-a/ })
      ).not.toBeInTheDocument()
      expect(screen.getByText('Total errors:')).toHaveTextContent(
        'Total errors: 4'
      )
    })
  })

  test('shows attempts as unavailable while a channel filter is active', async () => {
    getErrorMetricsMock.mockImplementation((query) => {
      const data = metricsData()
      if (query?.channelId) {
        return Promise.resolve({
          ...data,
          data: {
            ...data.data,
            series: data.data.series.map((point) => ({
              ...point,
              attempts: 0,
            })),
          },
        })
      }
      return Promise.resolve(data)
    })
    renderCard()
    await screen.findByText('Upstream · HTTP 500')

    await userEvent.click(screen.getByRole('button', { name: 'Channel' }))
    await userEvent.click(screen.getByRole('button', { name: '#7 chan-a' }))

    expect(
      await screen.findByRole('button', { name: /Channel: #7/ })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(getErrorMetricsMock).toHaveBeenLastCalledWith({
        hours: 24,
        node: undefined,
        channelId: 7,
      })
    })
    expect(screen.getByText('Attempts:')).toHaveTextContent('Attempts: -')
    expect(screen.getByText('Service error rate:')).toHaveTextContent(
      'Service error rate: -'
    )
  })
})
