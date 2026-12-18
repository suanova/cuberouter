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
import { describe, expect, test } from 'vitest'

import {
  emptyAssetLibrary,
  parseAssetGroupsInput,
  parseAssetLibraries,
  serializeAssetLibraries,
} from '../utils'

describe('parseAssetLibraries', () => {
  test('parses multiple libraries and fills defaults', () => {
    const raw = JSON.stringify({
      yiguang: {
        channel_id: 4,
        project_name: 'sf',
        endpoint: 'https://ark.example.com',
        region: 'cn-shanghai',
        qps: 12,
        groups: ['yiguang'],
      },
      supplier_b: { channel_id: 9 },
    })

    expect(parseAssetLibraries(raw)).toEqual([
      {
        key: 'yiguang',
        channelId: '4',
        projectName: 'sf',
        endpoint: 'https://ark.example.com',
        region: 'cn-shanghai',
        qps: '12',
        groups: 'yiguang',
      },
      {
        key: 'supplier_b',
        channelId: '9',
        projectName: 'default',
        endpoint: 'https://ark.cn-beijing.volcengineapi.com',
        region: 'cn-beijing',
        qps: '8',
        groups: '',
      },
    ])
  })

  test('returns an empty list for malformed option values', () => {
    expect(parseAssetLibraries('not-json')).toEqual([])
    expect(parseAssetLibraries('{}')).toEqual([])
  })

  test('normalizes comma and newline separated groups', () => {
    expect(parseAssetGroupsInput(' yiguang, default\nyiguang , ')).toEqual([
      'yiguang',
      'default',
    ])
  })
})

describe('serializeAssetLibraries', () => {
  test('writes all libraries and preserves the stored provider', () => {
    const original = JSON.stringify({
      yiguang: { provider: 'ark', channel_id: 4 },
    })
    const serialized = serializeAssetLibraries(original, [
      {
        ...emptyAssetLibrary(),
        key: 'yiguang',
        channelId: '4',
        projectName: 'sf',
        groups: 'yiguang, default, yiguang',
      },
      {
        ...emptyAssetLibrary(),
        key: 'supplier_b',
        channelId: '9',
        projectName: 'other',
        groups: 'supplier_b',
      },
    ])

    expect(JSON.parse(serialized)).toEqual({
      yiguang: {
        provider: 'ark',
        channel_id: 4,
        project_name: 'sf',
        endpoint: 'https://ark.cn-beijing.volcengineapi.com',
        region: 'cn-beijing',
        qps: 8,
        groups: ['yiguang', 'default'],
      },
      supplier_b: {
        channel_id: 9,
        project_name: 'other',
        endpoint: 'https://ark.cn-beijing.volcengineapi.com',
        region: 'cn-beijing',
        qps: 8,
        groups: ['supplier_b'],
      },
    })
  })

  test('drops entries without a library id and all libraries when empty', () => {
    expect(serializeAssetLibraries('{}', [])).toBe('{}')
    expect(
      JSON.parse(
        serializeAssetLibraries('{}', [{ ...emptyAssetLibrary(), key: ' ' }])
      )
    ).toEqual({})
  })

  test('keeps a __proto__ library id as an own property', () => {
    const original = '{"__proto__":{"provider":"ark","channel_id":4}}'
    const serialized = serializeAssetLibraries(original, [
      {
        ...emptyAssetLibrary(),
        key: '__proto__',
        channelId: '4',
        projectName: 'sf',
      },
    ])

    const parsed = JSON.parse(serialized) as Record<string, unknown>
    expect(Object.hasOwn(parsed, '__proto__')).toBe(true)
    expect(parsed['__proto__']).toEqual({
      provider: 'ark',
      channel_id: 4,
      project_name: 'sf',
      endpoint: 'https://ark.cn-beijing.volcengineapi.com',
      region: 'cn-beijing',
      qps: 8,
    })
    expect(Object.getPrototypeOf(parsed)).toBe(Object.prototype)
  })
})
