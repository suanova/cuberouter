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
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import type { SelfUsageData } from '../../types'
import { UsageCharts } from '../usage-charts'
import { UsageTable } from '../usage-table'

function setDisplay(type: CurrencyDisplayType, rate = 1): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: rate,
        customCurrencyExchangeRate: rate,
      },
    },
  }))
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

vi.mock('@/components/data-table', () => ({
  useDataTable: () => ({ table: {} }),
  DataTablePage: (props: { afterTable?: React.ReactNode }) => (
    <div data-testid='data-table'>{props.afterTable}</div>
  ),
}))

vi.mock(
  '@/features/dashboard/components/models/consumption-distribution-chart',
  () => ({
    ConsumptionDistributionChart: (props: {
      data: Array<{ count?: number; quota?: number }>
      loading?: boolean
      timeGranularity?: string
      timePoints?: string[]
      minTrendPoints?: number
      formatQuota?: (rawQuota: number) => string
      showChartTypeToggle?: boolean
    }) => {
      const total = props.data.reduce((sum, item) => sum + (item.quota ?? 0), 0)
      const totalText = props.formatQuota
        ? props.formatQuota(total)
        : String(total)
      return (
        <div
          data-testid='consumption-chart'
          data-count={props.data[0]?.count}
          data-loading={props.loading}
          data-granularity={props.timeGranularity}
          data-time-points={props.timePoints?.length ?? 0}
          data-window={props.minTrendPoints}
          data-has-formatter={Boolean(props.formatQuota)}
          data-show-toggle={props.showChartTypeToggle}
        >
          <span data-testid='chart-total'>{`Total: ${totalText}`}</span>
        </div>
      )
    },
  })
)

function usageData(): SelfUsageData {
  const entries = [
    { date: '2026-11-03', model: 'gpt-4o', requests: 2, quota: 410_959 },
    { date: '2026-11-04', model: 'gpt-4o', requests: 1, quota: 410_959 },
  ]
  return {
    backfill_complete: true,
    range: {
      start: '2026-11-03',
      end: '2026-11-04',
      start_timestamp: 0,
      end_timestamp: 0,
    },
    overview: {
      personal: {
        request_count: 0,
        prompt_tokens: 0,
        completion_tokens: 0,
        cache_tokens: 0,
        quota: 0,
        remaining_quota: 0,
      },
      organization: null,
    },
    rows: {
      page: 1,
      page_size: 20,
      total: entries.length,
      items: entries.map((entry) => ({
        date: entry.date,
        type: 'text',
        billing_account_type: 'personal',
        organization_id: 0,
        organization_name: '',
        token_id: 1,
        token_name: 'k1',
        model_name: entry.model,
        request_count: entry.requests,
        success_count: entry.requests,
        failure_count: 0,
        prompt_tokens: 0,
        completion_tokens: 0,
        cache_tokens: 0,
        quota: entry.quota,
        original_quota: entry.quota,
        discount_rate: 1,
      })),
    },
    totals: {
      request_count: entries.reduce((sum, entry) => sum + entry.requests, 0),
      success_count: entries.reduce((sum, entry) => sum + entry.requests, 0),
      failure_count: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      cache_tokens: 0,
      quota: entries.reduce((sum, entry) => sum + entry.quota, 0),
    },
    charts: entries.map((entry) => ({
      date: entry.date,
      model_name: entry.model,
      request_count: entry.requests,
      quota: entry.quota,
    })),
    filter_options: { models: [], tokens: [] },
  }
}

describe('UsageCharts', () => {
  test('draws a single day as twelve two-hour buckets', () => {
    render(
      <UsageCharts
        points={[
          {
            date: '2026-11-03 10:00',
            model_name: 'gpt-4o',
            request_count: 3,
            quota: 37,
          },
        ]}
        loading={false}
        singleDay
      />
    )

    const chart = screen.getByTestId('consumption-chart')
    expect(chart).toHaveAttribute('data-granularity', 'hour-of-day')
    expect(chart).toHaveAttribute('data-time-points', '12')
    expect(chart).toHaveAttribute('data-count', '3')
  })

  test('renders the cost bar chart from the shared series without extra padding', () => {
    render(
      <UsageCharts
        points={[
          {
            date: '2026-11-03',
            model_name: 'gpt-4o',
            request_count: 3,
            quota: 37,
          },
        ]}
        loading={false}
      />
    )

    const chart = screen.getByTestId('consumption-chart')
    expect(chart).toHaveAttribute('data-count', '3')
    expect(chart).toHaveAttribute('data-loading', 'false')
    expect(chart).toHaveAttribute('data-granularity', 'day')
    expect(chart).toHaveAttribute('data-time-points', '0')
    expect(chart).toHaveAttribute('data-window', '0')
    expect(chart).toHaveAttribute('data-has-formatter', 'true')
    expect(chart).toHaveAttribute('data-show-toggle', 'false')
  })

  test('formats the chart total with exactly two decimals', () => {
    setDisplay('CNY', 7.3)
    render(
      <UsageCharts
        points={[
          {
            date: '2026-11-03',
            model_name: 'gpt-4o',
            request_count: 2,
            quota: 250_000,
          },
          {
            date: '2026-11-04',
            model_name: 'gpt-4o',
            request_count: 1,
            quota: 250_000,
          },
        ]}
        loading={false}
      />
    )

    expect(screen.getByTestId('chart-total')).toHaveTextContent('Total: ¥7.30')
  })

  test('keeps the chart Total equal to the table total for the same filtered data', () => {
    setDisplay('CNY', 7.3)
    const data = usageData()

    render(
      <>
        <UsageCharts points={data.charts} loading={false} />
        <UsageTable
          data={data}
          loading={false}
          filtering={false}
          organizations={[]}
          initialFilters={{}}
          page={1}
          pageSize={20}
          exporting={null}
          onExport={() => undefined}
          onFiltersChange={() => undefined}
          onPageChange={() => undefined}
        />
      </>
    )

    const tableTotal =
      screen.getByText('Actual Cost').nextElementSibling?.textContent
    expect(tableTotal).toBe('¥12.00')
    expect(screen.getByTestId('chart-total').textContent).toBe(
      `Total: ${tableTotal}`
    )
  })
})
