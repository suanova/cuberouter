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
import type { ErrorSeriesPoint } from '../types'

export type ErrorChartPoint = ErrorSeriesPoint & {
  tsMs: number
  /** Service error rate in percent (2 decimals), or null when hidden/unknown. */
  rate: number | null
}

export type ErrorCategoryGroup<T> = {
  source: string
  count: number
  rows: T[]
}

const SOURCE_ORDER = ['client', 'gateway', 'upstream']

const SOURCE_LABEL_KEYS: Record<string, string> = {
  client: 'Client',
  upstream: 'Upstream',
  gateway: 'Gateway',
}

const CATEGORY_LABEL_KEYS: Record<string, string> = {
  request: 'Request error',
  auth: 'Authentication',
  quota: 'Quota',
  cancelled: 'Cancelled',
  http: 'HTTP error',
  response: 'Response error',
  stream: 'Stream error',
  transport: 'Transport',
  channel: 'Channel',
  internal: 'Internal',
  overload: 'Overload',
  rate_limit: 'Rate limit',
}

const TRANSPORT_CODE_LABEL_KEYS: Record<string, string> = {
  dns: 'DNS',
  connect: 'Connect',
  timeout: 'Timeout',
  tls: 'TLS',
  reset: 'Connection reset',
  other: 'Other',
}

export function serviceErrorRate(
  point: Pick<ErrorSeriesPoint, 'upstream' | 'gateway' | 'attempts'>
): number | null {
  if (!Number.isFinite(point.attempts) || point.attempts <= 0) return null
  return (point.upstream + point.gateway) / point.attempts
}

export function canShowServiceErrorRate(
  _node: string | null,
  channelId: number | null,
  model: string | null
): boolean {
  return !channelId && !model
}

export function buildErrorChartData(
  series: ErrorSeriesPoint[],
  showRate: boolean
): ErrorChartPoint[] {
  return series.map((point) => {
    const rate = showRate ? serviceErrorRate(point) : null
    return {
      ...point,
      tsMs: point.ts * 1000,
      rate: rate === null ? null : Math.round(rate * 10000) / 100,
    }
  })
}

export function errorSharePercent(count: number, total: number): number {
  if (!Number.isFinite(total) || total <= 0) return 0
  return Math.round((count / total) * 1000) / 10
}

/**
 * Groups error type rows by attribution source: client, gateway, upstream,
 * then any unknown source alphabetically. Rows inside each group are sorted
 * by count descending with category/code as a stable tie-breaker.
 */
export function groupErrorCategoriesBySource<
  T extends { source: string; category: string; code: string; count: number },
>(rows: T[]): ErrorCategoryGroup<T>[] {
  const bySource = new Map<string, T[]>()
  for (const row of rows) {
    const list = bySource.get(row.source)
    if (list) list.push(row)
    else bySource.set(row.source, [row])
  }
  const orderedSources = [
    ...SOURCE_ORDER.filter((source) => bySource.has(source)),
    ...[...bySource.keys()]
      .filter((source) => !SOURCE_ORDER.includes(source))
      .sort(),
  ]
  return orderedSources.map((source) => {
    const groupRows = [...(bySource.get(source) ?? [])].sort((a, b) => {
      if (a.count !== b.count) return b.count - a.count
      if (a.category !== b.category) return a.category < b.category ? -1 : 1
      if (a.code !== b.code) return a.code < b.code ? -1 : 1
      return 0
    })
    return {
      source,
      count: groupRows.reduce((sum, row) => sum + row.count, 0),
      rows: groupRows,
    }
  })
}

export function sourceLabelKey(source: string): string {
  return SOURCE_LABEL_KEYS[source] ?? source
}

export function categoryLabelKey(category: string): string {
  return CATEGORY_LABEL_KEYS[category] ?? category
}

export function transportCodeLabelKey(code: string): string {
  return TRANSPORT_CODE_LABEL_KEYS[code] ?? code
}

export function formatErrorType(
  source: string,
  category: string,
  code: string,
  t: (key: string) => string
): string {
  const sourceText = t(sourceLabelKey(source))
  if (category === 'http') {
    return `${sourceText} · HTTP ${code}`
  }
  if (category === 'transport') {
    return `${sourceText} · ${t(transportCodeLabelKey(code))}`
  }
  const categoryText = t(categoryLabelKey(category))
  return code
    ? `${sourceText} · ${categoryText} (${code})`
    : `${sourceText} · ${categoryText}`
}
