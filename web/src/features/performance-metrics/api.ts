/*
Copyright (C) 2023-2026 QuantumNous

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
import { api } from '@/lib/api'

import type {
  CapacityMetricsData,
  ErrorMetricsData,
  PerformanceMetricsData,
  PerfSummaryAllData,
} from './types'

export async function getPerfMetricsSummary(
  hours = 24
): Promise<PerfSummaryAllData> {
  const res = await api.get<PerfSummaryAllData>('/api/perf-metrics/summary', {
    params: { hours },
  })
  return res.data
}

export async function getPerfMetrics(
  modelName: string,
  hours = 24
): Promise<PerformanceMetricsData> {
  const res = await api.get<PerformanceMetricsData>('/api/perf-metrics', {
    params: {
      model: modelName,
      hours,
    },
  })
  return res.data
}

/** Gateway capacity series over the last `hours` (admin-gated endpoint). */
export async function getCapacityMetrics(
  hours = 24
): Promise<CapacityMetricsData> {
  const res = await api.get<CapacityMetricsData>('/api/capacity-metrics', {
    params: { hours },
  })
  return res.data
}

export type ErrorMetricsQuery = {
  hours?: number
  node?: string
  channelId?: number
  model?: string
}

/** Admin-only error monitoring series and breakdown. */
export async function getErrorMetrics(
  query: ErrorMetricsQuery = {}
): Promise<ErrorMetricsData> {
  const res = await api.get<ErrorMetricsData>('/api/error-metrics', {
    params: {
      hours: query.hours ?? 24,
      node: query.node || undefined,
      channel_id: query.channelId || undefined,
      model: query.model || undefined,
    },
  })
  return res.data
}
