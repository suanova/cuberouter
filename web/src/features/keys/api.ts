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
  ApiKey,
  ApiResponse,
  GetApiKeysParams,
  GetApiKeysResponse,
  GetAdminApiKeysParams,
  GetSelfApiKeysParams,
  ApiKeyFormData,
  TokenAutoGroupsConfig,
  TokenUsageSummaryResponse,
} from './types'

// ============================================================================
// API Key Management
// ============================================================================

// Get paginated API keys list
export async function getApiKeys(
  params: GetApiKeysParams = {}
): Promise<GetApiKeysResponse> {
  const { p = 1, size = 10 } = params
  const res = await api.get(`/api/token/?p=${p}&size=${size}`)
  return res.data
}

// Get the caller's personal keys and the organization keys they may use, in
// one paginated list. The backend performs the union and the filtering so the
// page count and totals stay correct.
export async function getSelfApiKeys(
  params: GetSelfApiKeysParams = {}
): Promise<GetApiKeysResponse> {
  const res = await api.get('/api/token/self/all', { params })
  return res.data
}

// Get every user's personal keys for an administrator. The backend applies the
// role hierarchy and returns only masked keys.
export async function getAdminApiKeys(
  params: GetAdminApiKeysParams = {}
): Promise<GetApiKeysResponse> {
  const { p = 1, size = 10 } = params
  const res = await api.get('/api/admin/token/', {
    params: { ...params, p, size },
  })
  return res.data
}

// Fetch the real (unmasked) key of another user's token as an administrator.
// The backend records an audit log for each reveal.
export async function fetchAdminTokenKey(
  id: number
): Promise<{ success: boolean; message?: string; data?: { key: string } }> {
  const res = await api.post(`/api/admin/token/${id}/key`)
  return res.data
}

// Enable or disable another user's personal key as an administrator.
export async function updateAdminApiKeyStatus(
  id: number,
  status: number
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put(`/api/admin/token/${id}/status`, { status })
  return res.data
}

// Delete another user's personal key as an administrator.
export async function deleteAdminApiKey(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/admin/token/${id}`)
  return res.data
}

// Get single API key by ID
export async function getApiKey(id: number): Promise<ApiResponse<ApiKey>> {
  const res = await api.get(`/api/token/${id}`)
  return res.data
}

// Get the current user's global Auto order and the per-token selection limit.
export async function getTokenAutoGroups(): Promise<
  ApiResponse<TokenAutoGroupsConfig>
> {
  const res = await api.get('/api/token/auto-groups')
  return res.data
}

// Create a new API key
export async function createApiKey(
  data: ApiKeyFormData
): Promise<ApiResponse<ApiKey>> {
  const res = await api.post('/api/token/', data)
  return res.data
}

// Update an existing API key
export async function updateApiKey(
  data: ApiKeyFormData & { id: number }
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/', data)
  return res.data
}

// Delete a single API key
export async function deleteApiKey(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/token/${id}/`)
  return res.data
}

// Batch delete multiple API keys
export async function batchDeleteApiKeys(
  ids: number[]
): Promise<ApiResponse<number>> {
  const res = await api.post('/api/token/batch', { ids })
  return res.data
}

// Update API key status (enable/disable)
export async function updateApiKeyStatus(
  id: number,
  status: number
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/?status_only=true', { id, status })
  return res.data
}

// Fetch the real (unmasked) key for a token by ID
export async function fetchTokenKey(
  id: number
): Promise<{ success: boolean; message?: string; data?: { key: string } }> {
  const res = await api.post(`/api/token/${id}/key`)
  return res.data
}

// Get today's and the last 30 days' spend for the caller's visible keys.
export async function getSelfTokenUsageSummary(
  tokenIds: number[]
): Promise<TokenUsageSummaryResponse> {
  const res = await api.get('/api/token/usage-summary', {
    params: { token_ids: tokenIds.join(',') },
  })
  return res.data
}

// Get today's and the last 30 days' spend for the keys visible to an
// administrator.
export async function getAdminTokenUsageSummary(
  tokenIds: number[]
): Promise<TokenUsageSummaryResponse> {
  const res = await api.get('/api/admin/token/usage-summary', {
    params: { token_ids: tokenIds.join(',') },
  })
  return res.data
}

// Batch fetch real (unmasked) keys for multiple tokens
export async function fetchTokenKeysBatch(ids: number[]): Promise<{
  success: boolean
  message?: string
  data?: { keys: Record<number, string> }
}> {
  const res = await api.post('/api/token/batch/keys', { ids })
  return res.data
}
