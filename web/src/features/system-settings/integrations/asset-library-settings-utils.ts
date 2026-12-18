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
export const ASSET_DEFAULT_ENDPOINT = 'https://ark.cn-beijing.volcengineapi.com'
export const ASSET_DEFAULT_REGION = 'cn-beijing'
export const ASSET_DEFAULT_PROJECT = 'default'
export const ASSET_DEFAULT_QPS = '8'

export type AssetProviderChannelFormValues = {
  channelId: string
  projectName: string
  endpoint: string
  region: string
  qps: string
  groups: string
}

function parseJsonObject(raw: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(raw)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    // Fall back to an empty object for malformed option values.
  }
  return {}
}

function positiveIntegerString(value: unknown): string {
  if (typeof value === 'number') {
    return Number.isInteger(value) && value > 0 ? String(value) : ''
  }
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (/^\d+$/.test(trimmed) && Number(trimmed) > 0) {
      return trimmed
    }
  }
  return ''
}

function trimmedString(value: unknown, fallback: string): string {
  if (typeof value !== 'string') return fallback
  const trimmed = value.trim()
  return trimmed || fallback
}

export function parseAssetGroupsInput(text: string): string[] {
  const seen = new Set<string>()
  const groups: string[] = []
  for (const raw of text.split(/[,\n]/)) {
    const group = raw.trim()
    if (!group || seen.has(group)) continue
    seen.add(group)
    groups.push(group)
  }
  return groups
}

export function parseAssetProviderChannels(
  raw: string
): AssetProviderChannelFormValues {
  const root = parseJsonObject(raw)
  const arkValue = root.ark
  const ark =
    arkValue && typeof arkValue === 'object' && !Array.isArray(arkValue)
      ? (arkValue as Record<string, unknown>)
      : {}

  const groups = Array.isArray(ark.groups)
    ? ark.groups
        .filter((item): item is string => typeof item === 'string')
        .join(',')
    : ''

  return {
    channelId: positiveIntegerString(ark.channel_id),
    projectName: trimmedString(ark.project_name, ASSET_DEFAULT_PROJECT),
    endpoint: trimmedString(ark.endpoint, ASSET_DEFAULT_ENDPOINT),
    region: trimmedString(ark.region, ASSET_DEFAULT_REGION),
    qps: positiveIntegerString(ark.qps) || ASSET_DEFAULT_QPS,
    groups: parseAssetGroupsInput(groups).join(', '),
  }
}

export function serializeAssetProviderChannels(
  originalRaw: string,
  values: AssetProviderChannelFormValues
): string {
  const root = parseJsonObject(originalRaw)
  const ark: Record<string, unknown> = {}

  const channelId = Number(values.channelId.trim())
  if (Number.isInteger(channelId) && channelId > 0) {
    ark.channel_id = channelId
  }

  const projectName = values.projectName.trim()
  if (projectName) ark.project_name = projectName

  const endpoint = values.endpoint.trim()
  if (endpoint) ark.endpoint = endpoint

  const region = values.region.trim()
  if (region) ark.region = region

  const qps = Number(values.qps.trim())
  if (Number.isInteger(qps) && qps > 0) {
    ark.qps = qps
  }

  const groups = parseAssetGroupsInput(values.groups)
  if (groups.length > 0) {
    ark.groups = groups
  }

  root.ark = ark
  return JSON.stringify(root)
}
