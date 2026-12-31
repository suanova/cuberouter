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
import {
  type ChannelFormValues,
  transformChannelToFormDefaults,
  transformFormDataToUpdatePayload,
  validateModelMappingJson,
} from '../lib'
import type { Channel } from '../types'

export function parseMapping(value?: string): Map<string, string> | null {
  if (!validateModelMappingJson(value ?? '').valid) return null
  return new Map(Object.entries<string>(JSON.parse(value?.trim() || '{}')))
}

// Follow the same chain and terminal self-reference as ModelMappedHelper.
export function upstreamName(
  mapping: Map<string, string>,
  name: string
): string | null {
  const seen = new Set<string>()
  let target = name
  while (mapping.has(target)) {
    const next = mapping.get(target)
    if (!next || next === target) break
    if (seen.has(next)) return null
    seen.add(target)
    target = next
  }
  return target
}

// Scope the write to fields edited here. In particular an alias change must
// never regenerate provider settings or submit a blank key.
export function channelChanges(saved: Channel, draft: ChannelFormValues) {
  const base = transformFormDataToUpdatePayload(
    transformChannelToFormDefaults(saved),
    saved.id
  )
  const patch = transformFormDataToUpdatePayload(draft, saved.id)
  for (const field of Object.keys(patch) as Array<keyof Channel>) {
    if (patch[field] === base[field]) delete patch[field]
  }
  if (saved.channel_info?.is_multi_key && patch.key && draft.key_mode) {
    return { ...patch, key_mode: draft.key_mode }
  }
  return patch
}

export function channelConfigurationMatches(saved: Channel, live: Channel) {
  const fields = [
    'name',
    'type',
    'group',
    'models',
    'model_mapping',
    'status',
    'setting',
    'settings',
    'base_url',
    'weight',
    'priority',
    'test_model',
    'param_override',
    'header_override',
    'status_code_mapping',
    'openai_organization',
    'other',
    'tag',
    'auto_ban',
    'remark',
  ] as const
  return fields.every((key) => saved[key] === live[key])
}
