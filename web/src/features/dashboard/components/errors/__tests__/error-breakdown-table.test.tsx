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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { describe, expect, test, vi } from 'vitest'

import type { ErrorMetricsData } from '@/features/performance-metrics/types'

import { ErrorBreakdownTable } from '../error-breakdown-table'

type Breakdown = ErrorMetricsData['data']['breakdown']

const BREAKDOWN: Breakdown = {
  by_category: [
    {
      source: 'upstream',
      category: 'http',
      code: '500',
      count: 2,
      first_ts: 1_760_000_000,
      last_ts: 1_760_000_060,
    },
    {
      source: 'client',
      category: 'request',
      code: 'invalid_request',
      count: 3,
      first_ts: 1_760_000_000,
      last_ts: 1_760_000_060,
    },
    {
      source: 'gateway',
      category: 'transport',
      code: 'dns',
      count: 1,
      first_ts: 1_760_000_000,
      last_ts: 1_760_000_000,
    },
    {
      source: 'client',
      category: 'cancelled',
      code: 'request_cancelled',
      count: 1,
      first_ts: 1_760_000_000,
      last_ts: 1_760_000_000,
    },
    {
      source: 'upstream',
      category: 'http',
      code: '502',
      count: 5,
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
}

const EMPTY_BREAKDOWN: Breakdown = {
  by_category: [],
  by_node: [],
  by_channel: [],
  by_model: [],
}

function renderTable(
  overrides: Partial<ComponentProps<typeof ErrorBreakdownTable>> = {}
) {
  const props: ComponentProps<typeof ErrorBreakdownTable> = {
    breakdown: BREAKDOWN,
    node: null,
    channelId: null,
    onToggleNode: vi.fn(),
    onToggleChannel: vi.fn(),
    ...overrides,
  }
  render(<ErrorBreakdownTable {...props} />)
  return props
}

describe('ErrorBreakdownTable', () => {
  test('renders error types without filterable rows', () => {
    renderTable()

    expect(screen.getByText('Upstream · HTTP 500')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Upstream · HTTP 500' })
    ).not.toBeInTheDocument()
  })

  test('groups error types by source in client-gateway-upstream order', () => {
    renderTable()

    const headers = screen.getAllByRole('rowheader')
    expect(headers).toHaveLength(3)
    expect(headers[0]).toHaveTextContent('Client')
    expect(headers[1]).toHaveTextContent('Gateway')
    expect(headers[2]).toHaveTextContent('Upstream')
  })

  test('sorts rows within each source group by error count descending', () => {
    renderTable()

    const labels = screen
      .getAllByText(/^(Client|Gateway|Upstream) · /)
      .map((element) => element.textContent)
    expect(labels).toEqual([
      'Client · Request error (invalid_request)',
      'Client · Cancelled (request_cancelled)',
      'Gateway · DNS',
      'Upstream · HTTP 502',
      'Upstream · HTTP 500',
    ])
  })

  test('shows per-source subtotal and share in the group header', () => {
    renderTable()

    const headers = screen.getAllByRole('rowheader')
    expect(headers[0]).toHaveTextContent('Client')
    expect(headers[0]).toHaveTextContent('4 · 33.3%')
    expect(headers[1]).toHaveTextContent('1 · 8.3%')
    expect(headers[2]).toHaveTextContent('7 · 58.3%')
  })

  test('renders each source group in its own table body', () => {
    renderTable()

    const bodies = screen.getByRole('table').querySelectorAll('tbody')
    expect(bodies).toHaveLength(3)
    expect(within(bodies[0]).getAllByRole('rowheader')).toHaveLength(1)
    expect(
      within(bodies[0]).getByText('Client · Request error (invalid_request)')
    ).toBeInTheDocument()
    expect(
      within(bodies[0]).queryByText('Gateway · DNS')
    ).not.toBeInTheDocument()
    expect(within(bodies[1]).getByText('Gateway · DNS')).toBeInTheDocument()
    expect(
      within(bodies[2]).getByText('Upstream · HTTP 502')
    ).toBeInTheDocument()
    expect(
      within(bodies[2]).queryByText('Client · Request error (invalid_request)')
    ).not.toBeInTheDocument()
  })

  test('keeps a single table body for non-category dimensions', async () => {
    renderTable()

    await userEvent.click(screen.getByRole('button', { name: 'Node' }))

    expect(screen.getByRole('table').querySelectorAll('tbody')).toHaveLength(1)
  })

  test('places unknown sources after the known sources alphabetically', () => {
    renderTable({
      breakdown: {
        ...EMPTY_BREAKDOWN,
        by_category: [
          {
            source: 'zeta',
            category: 'internal',
            code: 'custom',
            count: 1,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_000,
          },
          {
            source: 'partner',
            category: 'internal',
            code: 'custom',
            count: 4,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_000,
          },
          {
            source: 'upstream',
            category: 'http',
            code: '500',
            count: 2,
            first_ts: 1_760_000_000,
            last_ts: 1_760_000_000,
          },
        ],
      },
    })

    const headers = screen.getAllByRole('rowheader')
    expect(headers).toHaveLength(3)
    expect(headers[0]).toHaveTextContent('Upstream')
    expect(headers[1]).toHaveTextContent('partner')
    expect(headers[2]).toHaveTextContent('zeta')
  })

  test('toggles the node filter from a named node row', async () => {
    const props = renderTable()

    await userEvent.click(screen.getByRole('button', { name: 'Node' }))
    await userEvent.click(screen.getByRole('button', { name: 'node-a' }))

    expect(props.onToggleNode).toHaveBeenCalledWith('node-a')
  })

  test('does not make an empty node name clickable', async () => {
    renderTable()

    await userEvent.click(screen.getByRole('button', { name: 'Node' }))

    expect(screen.getByText('-')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '-' })).not.toBeInTheDocument()
  })

  test('toggles the channel filter only for positive channel ids', async () => {
    const props = renderTable()

    await userEvent.click(screen.getByRole('button', { name: 'Channel' }))
    await userEvent.click(screen.getByRole('button', { name: '#7 chan-a' }))

    expect(props.onToggleChannel).toHaveBeenCalledWith(7)
    expect(screen.getByText('#0')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '#0' })).not.toBeInTheDocument()
  })

  test('marks the selected node row as pressed', async () => {
    renderTable({ node: 'node-a' })

    await userEvent.click(screen.getByRole('button', { name: 'Node' }))

    expect(screen.getByRole('button', { name: 'node-a' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
  })

  test('shows the empty state when there are no breakdown rows', () => {
    renderTable({ breakdown: EMPTY_BREAKDOWN })

    expect(screen.getByText('No error data yet')).toBeInTheDocument()
  })
})
