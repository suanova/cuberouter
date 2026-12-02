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
import { describe, expect, test } from 'vitest'

import { formatQuota } from '@/lib/format'

import type { ApiKey } from '../../types'
import { ApiKeyUsageCell } from '../api-key-usage-cell'

function apiKey(overrides: Partial<ApiKey> = {}): ApiKey {
  return {
    id: 1,
    name: 'key',
    key: 'masked',
    status: 1,
    remain_quota: 3_000_000,
    used_quota: 1_000_000,
    unlimited_quota: false,
    expired_time: -1,
    created_time: 1_700_000_000,
    accessed_time: 1_700_000_100,
    group: 'default',
    auto_groups: null,
    cross_group_retry: false,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    scope_type: 'personal',
    ...overrides,
  }
}

describe('ApiKeyUsageCell', () => {
  test('renders today, last 30 days and quota usage with a progress bar', () => {
    render(
      <ApiKeyUsageCell
        apiKey={apiKey()}
        summary={{
          token_id: 1,
          today_quota: 123_456,
          last_30d_quota: 7_246_900,
        }}
      />
    )

    expect(screen.getByText('Today')).toBeInTheDocument()
    expect(screen.getByText(formatQuota(123_456))).toBeInTheDocument()
    expect(screen.getByText('Last 30 days')).toBeInTheDocument()
    expect(screen.getByText(formatQuota(7_246_900))).toBeInTheDocument()
    expect(
      screen.getByText(`${formatQuota(1_000_000)} / ${formatQuota(4_000_000)}`)
    ).toBeInTheDocument()
    expect(
      screen.getByRole('progressbar', { name: 'Quota' })
    ).toBeInTheDocument()
  })

  test('shows unlimited keys without quota progress', () => {
    render(
      <ApiKeyUsageCell
        apiKey={apiKey({ unlimited_quota: true })}
        summary={{ token_id: 1, today_quota: 0, last_30d_quota: 0 }}
      />
    )

    expect(screen.getByText('Unlimited')).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
  })

  test('falls back to dashes while the summary is unavailable', () => {
    render(<ApiKeyUsageCell apiKey={apiKey()} summary={undefined} />)

    expect(screen.getByText('Today')).toBeInTheDocument()
    expect(screen.getAllByText('-').length).toBe(2)
  })

  test('clamps the progress bar for zero and over-used totals', () => {
    const { rerender } = render(
      <ApiKeyUsageCell apiKey={apiKey({ used_quota: 0, remain_quota: 0 })} />
    )
    expect(screen.getByRole('progressbar')).toHaveAttribute(
      'aria-valuenow',
      '0'
    )

    rerender(
      <ApiKeyUsageCell
        apiKey={apiKey({ used_quota: 2_000_000, remain_quota: -1_000_000 })}
      />
    )
    expect(screen.getByRole('progressbar')).toHaveAttribute(
      'aria-valuenow',
      '100'
    )
  })
})
