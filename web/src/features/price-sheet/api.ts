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
import { api } from '@/lib/api'

import type {
  DiscountUploadPreview,
  PriceSheetMeta,
  PriceSheetQuote,
  PriceSheetSettings,
  PriceSheetSyncTrigger,
} from './types'

interface ApiEnvelope<T> {
  success: boolean
  message: string
  data?: T
}

export async function getPriceSheetMeta(): Promise<ApiEnvelope<PriceSheetMeta>> {
  const response = await api.get('/api/price_sheet/meta')
  return response.data
}

export async function generatePriceSheetQuote(
  date: string
): Promise<ApiEnvelope<PriceSheetQuote>> {
  const response = await api.post('/api/price_sheet/quote', { date })
  return response.data
}

export async function uploadPriceSheetDiscounts(
  file: File
): Promise<ApiEnvelope<DiscountUploadPreview>> {
  const form = new FormData()
  form.append('file', file)
  const response = await api.post('/api/price_sheet/discounts', form)
  return response.data
}

export async function triggerPriceSheetSync(): Promise<
  ApiEnvelope<PriceSheetSyncTrigger>
> {
  const response = await api.post('/api/price_sheet/sync')
  return response.data
}

export async function getPriceSheetSettings(): Promise<
  ApiEnvelope<PriceSheetSettings>
> {
  const response = await api.get('/api/price_sheet/settings')
  return response.data
}

export async function updatePriceSheetSettings(payload: {
  astraflow_public_api_key?: string
  astraflow_private_api_key?: string
}): Promise<ApiEnvelope<PriceSheetSettings>> {
  const response = await api.put('/api/price_sheet/settings', payload)
  return response.data
}

export interface ExportPriceSheetResult {
  blob: Blob
  filename?: string
}

interface ExportErrorEnvelope {
  success?: boolean
  message?: string
}

/**
 * Exports the quote as an xlsx. Backend errors arrive as HTTP 200 JSON
 * envelopes through axios `responseType: 'blob'`, so the blob text is checked
 * before treating it as a file (same pattern as the user CSV export).
 */
export async function exportPriceSheetQuote(payload: {
  date: string
  models?: string[]
  discounts?: Record<string, number | null>
}): Promise<ExportPriceSheetResult> {
  const response = await api.post('/api/price_sheet/export', payload, {
    responseType: 'blob',
    skipErrorHandler: true,
  })
  const blob = response.data as Blob

  const text = await blob.text()
  let envelope: ExportErrorEnvelope | null = null
  try {
    envelope = JSON.parse(text) as ExportErrorEnvelope
  } catch {
    envelope = null
  }
  if (envelope && envelope.success === false) {
    throw new Error(envelope.message || 'Export failed')
  }

  const disposition = response.headers?.['content-disposition'] as
    | string
    | undefined
  const filenameMatch = disposition?.match(/filename=([^;]+)/)
  return { blob, filename: filenameMatch?.[1] }
}
