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
// ----------------------------------------------------------------------------
// Pricing Types
// ----------------------------------------------------------------------------

export type PricingVendor = {
  id: number
  name: string
  icon?: string
  description?: string
}

export type BillingUsageUnit = 'second' | 'count' | 'token' | 'credit'

export type BillingUsageFieldSchema = {
  type?: 'number' | 'boolean'
  unit?: BillingUsageUnit
  enum?: string[]
  description?: string | Record<string, string>
}

export type BillingUsageSchema = Record<string, BillingUsageFieldSchema>

export type BillingUsageExample = {
  label: string
  facts: Record<string, string | number>
}

export type PricingModel = {
  id: number
  model_name: string
  description?: string
  icon?: string
  vendor_id?: number
  vendor_name?: string
  vendor_icon?: string
  vendor_description?: string
  quota_type: number
  model_ratio: number
  completion_ratio: number
  model_price?: number
  cache_ratio?: number | null
  create_cache_ratio?: number | null
  image_ratio?: number | null
  audio_ratio?: number | null
  audio_completion_ratio?: number | null
  /** Currency anchor inherited from the vendor; only USD prices use an organization rate. */
  price_anchor?: 'CNY' | 'USD'
  enable_groups: string[]
  tags?: string
  supported_endpoint_types?: string[]
  key?: string
  group_ratio?: Record<string, number>
  /** Billing mode (e.g. "tiered_expr") used to flag dynamic pricing */
  billing_mode?: string
  /** Raw expression describing dynamic / tiered billing */
  billing_expr?: string
  /** Per-second video price table, present when the model is billed per second */
  video_prices?: VideoPriceTable
  /** Per-image price table (quality tiers), present when the model is billed per image */
  image_prices?: ImagePriceTable
  /** Task-plugin usage facts and their billing units. */
  billing_usage_schema?: BillingUsageSchema
  /** Display-only labeled usage vectors for pricing examples. */
  billing_usage_examples?: BillingUsageExample[]
  /** Pricing version returned by backend, useful for cache busting */
  pricing_version?: string
  /**
   * Optional model metadata fields reserved for backend-provided catalog data.
   * Keep them data-driven; do not synthesize display values on the client.
   */
  context_length?: number
  max_output_tokens?: number
  knowledge_cutoff?: string
  release_date?: string
  parameter_count?: string
  input_modalities?: Modality[]
  output_modalities?: Modality[]
  capabilities?: ModelCapability[]
}

/** Input/output modalities supported by a model. */
export type Modality = 'text' | 'image' | 'audio' | 'video' | 'file'

/** Functional capabilities a model exposes. */
export type ModelCapability =
  | 'function_calling'
  | 'streaming'
  | 'vision'
  | 'json_mode'
  | 'structured_output'
  | 'reasoning'
  | 'tools'
  | 'system_prompt'
  | 'web_search'
  | 'code_interpreter'
  | 'caching'
  | 'embeddings'

/** One resolution tier of a per-second video price table. */
export type VideoPriceRow = {
  resolution: string
  normal_price: number
  off_peak_price: number
}

/** Per-second video price table for a model (backend json field `video_prices`). */
export type VideoPriceTable = {
  rows: VideoPriceRow[]
}

/** Admin option `VideoPrice`: map of model name -> video price table. */
export type VideoPrice = Record<string, VideoPriceTable>

/** Fixed quality tiers of a per-image price table (match the image request `quality` field). */
export type ImagePriceTier = 'fast' | 'standard' | 'high'

/**
 * One row of a per-image price table (USD per image).
 * Quality-based tables set `tier`; resolution-based tables set `resolution` (WIDTHxHEIGHT).
 */
export type ImagePriceRow = {
  tier?: ImagePriceTier
  resolution?: string
  price: number
}

/** Per-image price table for a model (backend json field `image_prices`). */
export type ImagePriceTable = {
  /** Default resolution used when the request omits `size` (resolution tables only). */
  default_resolution?: string
  rows: ImagePriceRow[]
}

/** Admin option `ImagePrice`: map of model name -> image price table. */
export type ImagePrice = Record<string, ImagePriceTable>

/** Admin option `OffPeakWindow`: window during which off-peak prices apply. */
export type OffPeakWindow = {
  start_hour: number
  end_hour: number
  timezone: string
}

/** Top-level payload of `GET /api/pricing`. */
export type PricingResponse = {
  pricings: PricingModel[]
  off_peak_window: OffPeakWindow
}

export type PricingData = {
  success: boolean
  message?: string
  data: PricingResponse
  vendors: PricingVendor[]
  group_ratio: Record<string, number>
  /**
   * Per-model discounts of the current viewer (`GET /api/pricing`), as
   * multipliers of the list price. Absent means no discount; an anonymous
   * viewer always gets an empty map.
   */
  user_model_discounts?: Record<string, number>
  usable_group: Record<string, { desc: string; ratio: number }>
  supported_endpoint: Record<string, string>
  auto_groups: string[]
  /**
   * Organization settlement USD→CNY rate of the current viewer's organization
   * context. 0 or absent means no override — display follows the site rate.
   */
  organization_exchange_rate?: number
  /** Unix time (seconds) from which the organization rate applies; 0 when none. */
  organization_exchange_rate_effective_at?: number
}

export type TokenUnit = 'M' | 'K'
export type PriceType =
  | 'input'
  | 'output'
  | 'cache'
  | 'create_cache'
  | 'image'
  | 'audio_input'
  | 'audio_output'
export type QuotaType = 0 | 1 // 0: token-based, 1: per-request
