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
import { describe, expect, it } from 'vitest'

import {
  buildErrorChartData,
  canShowServiceErrorRate,
  errorSharePercent,
  formatErrorType,
  groupErrorCategoriesBySource,
  serviceErrorRate,
} from '../error-metrics'

describe('serviceErrorRate', () => {
  it('returns null when attempts are zero', () => {
    expect(
      serviceErrorRate({ upstream: 2, gateway: 1, attempts: 0 })
    ).toBeNull()
  })

  it('excludes client errors from the service error rate', () => {
    expect(
      serviceErrorRate({ upstream: 1, gateway: 1, attempts: 10 })
    ).toBeCloseTo(0.2)
  })
})

describe('canShowServiceErrorRate', () => {
  it('allows node-only filtering', () => {
    expect(canShowServiceErrorRate('node-1', null, null)).toBe(true)
  })

  it('hides the rate under channel or model filters', () => {
    expect(canShowServiceErrorRate(null, 7, null)).toBe(false)
    expect(canShowServiceErrorRate(null, null, 'm1')).toBe(false)
  })
})

describe('buildErrorChartData', () => {
  it('converts ts to milliseconds and computes a rounded percent rate', () => {
    const data = buildErrorChartData(
      [{ ts: 60, client: 1, upstream: 2, gateway: 1, attempts: 10 }],
      true
    )
    expect(data).toEqual([
      {
        ts: 60,
        tsMs: 60000,
        client: 1,
        upstream: 2,
        gateway: 1,
        attempts: 10,
        rate: 30,
      },
    ])
  })

  it('drops the rate when the line is hidden', () => {
    const data = buildErrorChartData(
      [{ ts: 60, client: 1, upstream: 0, gateway: 0, attempts: 5 }],
      false
    )
    expect(data[0]?.rate).toBeNull()
  })
})

describe('errorSharePercent', () => {
  it('returns zero for an empty total', () => {
    expect(errorSharePercent(2, 0)).toBe(0)
  })

  it('returns one decimal percent', () => {
    expect(errorSharePercent(1, 3)).toBe(33.3)
  })
})

describe('groupErrorCategoriesBySource', () => {
  const row = (
    source: string,
    category: string,
    code: string,
    count: number
  ) => ({ source, category, code, count })

  it('orders known sources client, gateway, upstream and appends unknown sources last', () => {
    const groups = groupErrorCategoriesBySource([
      row('upstream', 'http', '500', 2),
      row('partner', 'internal', 'custom', 3),
      row('gateway', 'transport', 'dns', 1),
      row('client', 'request', 'invalid_request', 4),
    ])

    expect(groups.map((group) => group.source)).toEqual([
      'client',
      'gateway',
      'upstream',
      'partner',
    ])
  })

  it('sorts rows within a group by count descending then category and code', () => {
    const groups = groupErrorCategoriesBySource([
      row('client', 'cancelled', 'request_cancelled', 1),
      row('client', 'request', 'invalid_request', 4),
      row('client', 'auth', 'b_code', 2),
      row('client', 'auth', 'a_code', 2),
      row('client', 'cancelled', 'aa_code', 2),
    ])

    expect(groups[0]?.rows.map((item) => item.code)).toEqual([
      'invalid_request',
      'a_code',
      'b_code',
      'aa_code',
      'request_cancelled',
    ])
    expect(groups[0]?.count).toBe(11)
  })

  it('returns no groups for empty input', () => {
    expect(groupErrorCategoriesBySource([])).toEqual([])
  })
})

describe('formatErrorType', () => {
  const t = (key: string) => key

  it('formats upstream HTTP errors with status code', () => {
    expect(formatErrorType('upstream', 'http', '500', t)).toBe(
      'Upstream · HTTP 500'
    )
  })

  it('formats transport errors with the transport code label', () => {
    expect(formatErrorType('gateway', 'transport', 'dns', t)).toBe(
      'Gateway · DNS'
    )
  })

  it('formats other categories with their code', () => {
    expect(formatErrorType('client', 'quota', 'bad', t)).toBe(
      'Client · Quota (bad)'
    )
  })
})
