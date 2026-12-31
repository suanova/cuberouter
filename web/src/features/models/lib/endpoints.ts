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

import type { TFunction } from 'i18next'

import { ENDPOINT_TEMPLATES } from '../constants'

export const protocolNames = {
  openai: 'Chat Completions',
  'openai-response': 'Responses',
  anthropic: 'Anthropic Messages',
  gemini: 'Gemini',
  'openai-response-compact': 'Responses Compact',
  embeddings: 'Embeddings',
  'jina-rerank': 'Rerank',
  'image-generation': 'Images',
}

const manualNames: Record<string, string> = {
  ...protocolNames,
  'openai-alpha-search': 'Alpha Search',
  'openai-video': 'OpenAI Video',
  'ark-video': 'Ark Video',
  'video-generation': 'Video Generation',
}

export function protocolLabel(key: string, t: TFunction) {
  return Object.hasOwn(manualNames, key) ? t(manualNames[key]) : key
}

export const endpointOptions: Record<string, { path: string; method: string }> =
  {
    ...ENDPOINT_TEMPLATES,
    'openai-alpha-search': { path: '/v1/alpha/search', method: 'POST' },
    'openai-video': { path: '/v1/videos', method: 'POST' },
    'ark-video': { path: '/v1/videos/generations/tasks', method: 'POST' },
  }

export type EndpointMap = Record<
  string,
  string | { path: string; method?: string }
>

// A rule can inherit custom protocol names from matching models without
// their paths. Only the tag editor may hold unresolved names in a draft.
export type EndpointSelection = Record<string, EndpointMap[string] | null>

export function hasEndpointPaths(
  entries: EndpointSelection
): entries is EndpointMap {
  return Object.values(entries).every((entry) => entry !== null)
}

export function isInferredEndpoints(raw: string) {
  return raw.trimStart().startsWith('[') && parseEndpointSelection(raw) !== null
}

export function parseEndpoints(raw: string): EndpointMap | null {
  const entries = parseEndpointSelection(raw)
  return entries && hasEndpointPaths(entries) ? entries : null
}

export function parseEndpointSelection(raw: string): EndpointSelection | null {
  if (!raw.trim()) return {}
  try {
    const entries: unknown = JSON.parse(raw)
    // The model detail API fills empty configuration with inferred protocol names.
    if (Array.isArray(entries)) {
      if (!entries.every((key) => typeof key === 'string' && key.trim())) {
        return null
      }
      return Object.fromEntries(
        entries.map((key: string) => [
          key,
          Object.hasOwn(endpointOptions, key) ? endpointOptions[key] : null,
        ])
      )
    }
    if (!entries || typeof entries !== 'object') {
      return null
    }
    const valid = Object.entries(entries).every(([key, value]) => {
      const path = typeof value === 'string' ? value : value?.path
      return (
        key.trim() !== '' && typeof path === 'string' && path.startsWith('/')
      )
    })
    return valid ? (entries as EndpointMap) : null
  } catch {
    return null
  }
}

// Restore the original string for a net-zero edit, including legacy short paths.
export function serializeEndpoints(entries: EndpointMap, original: string) {
  const initial = parseEndpoints(original)
  const keys = Object.keys(entries)
  if (
    initial &&
    keys.length === Object.keys(initial).length &&
    keys.every(
      (key) =>
        Object.hasOwn(initial, key) &&
        JSON.stringify(initial[key]) === JSON.stringify(entries[key])
    )
  ) {
    return original
  }
  return keys.length ? JSON.stringify(entries, null, 2) : ''
}
