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

export type AssetLibraryConfigResponse = {
  success: boolean
  message?: string
  data?: {
    AssetProviderChannels: string
  }
}

export type AssetLibraryWarningsResponse = {
  success: boolean
  message?: string
  data?: {
    warnings: string[]
  }
}

export async function getAssetLibraryConfig() {
  const res = await api.get<AssetLibraryConfigResponse>(
    '/api/admin/asset-library/config'
  )
  return res.data
}

export async function updateAssetLibraryConfig(AssetProviderChannels: string) {
  const res = await api.put<AssetLibraryConfigResponse>(
    '/api/admin/asset-library/config',
    { AssetProviderChannels }
  )
  return res.data
}

export async function validateAssetLibraryConfig(
  AssetProviderChannels: string
) {
  const res = await api.post<AssetLibraryWarningsResponse>(
    '/api/admin/asset-library/config/validate',
    { AssetProviderChannels }
  )
  return res.data
}
