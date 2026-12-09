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

export type PriceSheetSource = {
  key: string
  label: string
  enabled: boolean
}

export type PriceSheetLastSync = {
  task_id: string
  status: 'pending' | 'running' | 'succeeded' | 'failed'
  updated_at: number
  error?: string
}

export type PriceSheetMeta = {
  today: string
  snapshot_dates: Record<string, string[]>
  discount_columns: string[]
  sources: PriceSheetSource[]
  configured: boolean
  last_sync?: PriceSheetLastSync | null
}

export type PriceSheetPriceItem = {
  label: string
  price: number
  unit?: string
}

export type PriceSheetSourceRate = {
  charge_item: string
  price: number
  unit?: string
}

export type PriceSheetSourceTier = {
  condition: string
  // Upstream tiers without rates serialize as null.
  rates?: PriceSheetSourceRate[]
}

export type PriceSheetSourceDetail = {
  model_name: string
  manufacturer?: string
  tiers: PriceSheetSourceTier[]
}

export type PriceSheetUnitPrice = {
  label: string
  price: number
  unit: string
}

export type PriceSheetVideoPrice = {
  resolution: string
  normal: number
  off_peak: number
}

export type PriceSheetLocalDetail = {
  model_name: string
  provider?: string
  // token_priced marks models billed per token; per-request/video/image
  // models leave input/output at 0 without meaning "free tokens".
  token_priced?: boolean
  input: number
  output: number
  cache_read: number
  cache_write: number
  image_input: number
  audio_input: number
  audio_output: number
  unit_prices?: PriceSheetUnitPrice[]
  video_prices?: PriceSheetVideoPrice[]
  unresolved_expr?: boolean
}

export type PriceSheetStatus = 'ok' | 'price_mismatch' | 'not_in_local'

export type PriceSheetRow = {
  row_key: string
  model_name: string
  source: string
  source_key?: string
  status: PriceSheetStatus
  discount_allowed?: boolean
  price_in?: number
  price_out?: number
  discount?: number
  discounted_in?: number
  discounted_out?: number
  price_items?: PriceSheetPriceItem[]
  deal_items?: PriceSheetPriceItem[]
  mismatch_msg?: string
  source_detail?: PriceSheetSourceDetail
  local_detail?: PriceSheetLocalDetail
}

export type PriceSheetQuote = {
  date: string
  snapshot_dates: Record<string, string>
  discount_mmdd: string
  discount_warning?: string
  rows: PriceSheetRow[]
  unmatched_discount?: string[]
}

export type DiscountUploadPreview = {
  source: string
  source_label: string
  date_col: string
  model_count: number
  matched: number
  unmatched: string[]
}

export type PriceSheetSyncTrigger = {
  task_id: string
  created: boolean
  // Server-side update time of the returned task; the page uses it instead of
  // its own clock to tell stale metadata (previous task) from a newer task.
  updated_at: number
}
