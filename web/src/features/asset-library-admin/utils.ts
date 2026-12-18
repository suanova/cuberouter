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

export type AssetLibraryFormValues = {
  key: string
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

function asObject(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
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

export function emptyAssetLibrary(): AssetLibraryFormValues {
  return {
    key: '',
    channelId: '',
    projectName: ASSET_DEFAULT_PROJECT,
    endpoint: ASSET_DEFAULT_ENDPOINT,
    region: ASSET_DEFAULT_REGION,
    qps: ASSET_DEFAULT_QPS,
    groups: '',
  }
}

export function parseAssetLibraries(raw: string): AssetLibraryFormValues[] {
  const root = parseJsonObject(raw)
  const libraries: AssetLibraryFormValues[] = []
  for (const [key, value] of Object.entries(root)) {
    const entry = asObject(value)
    const groups = Array.isArray(entry.groups)
      ? entry.groups.filter((item): item is string => typeof item === 'string')
      : []
    libraries.push({
      key,
      channelId: positiveIntegerString(entry.channel_id),
      projectName: trimmedString(entry.project_name, ASSET_DEFAULT_PROJECT),
      endpoint: trimmedString(entry.endpoint, ASSET_DEFAULT_ENDPOINT),
      region: trimmedString(entry.region, ASSET_DEFAULT_REGION),
      qps: positiveIntegerString(entry.qps) || ASSET_DEFAULT_QPS,
      groups: parseAssetGroupsInput(groups.join(',')).join(', '),
    })
  }
  return libraries
}

export function serializeAssetLibraries(
  originalRaw: string,
  libraries: AssetLibraryFormValues[]
): string {
  const originalRoot = parseJsonObject(originalRaw)
  const entries: [string, Record<string, unknown>][] = []
  for (const library of libraries) {
    const key = library.key.trim()
    if (!key) continue
    const originalEntry = Object.hasOwn(originalRoot, key)
      ? asObject(originalRoot[key])
      : {}
    const entry: Record<string, unknown> = {}
    if (
      typeof originalEntry.provider === 'string' &&
      originalEntry.provider.trim()
    ) {
      entry.provider = originalEntry.provider.trim()
    }
    const channelId = Number(library.channelId.trim())
    if (Number.isInteger(channelId) && channelId > 0) {
      entry.channel_id = channelId
    }
    const projectName = library.projectName.trim()
    if (projectName) entry.project_name = projectName
    const endpoint = library.endpoint.trim()
    if (endpoint) entry.endpoint = endpoint
    const region = library.region.trim()
    if (region) entry.region = region
    const qps = Number(library.qps.trim())
    if (Number.isInteger(qps) && qps > 0) {
      entry.qps = qps
    }
    const groups = parseAssetGroupsInput(library.groups)
    if (groups.length > 0) {
      entry.groups = groups
    }
    entries.push([key, entry])
  }
  return JSON.stringify(Object.fromEntries(entries))
}
