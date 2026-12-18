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
  parseAssetGroupsInput,
  parseAssetProviderChannels,
  serializeAssetProviderChannels,
} from '../asset-library-settings-utils'

describe('parseAssetProviderChannels', () => {
  test('fills defaults when the option is empty or invalid', () => {
    expect(parseAssetProviderChannels('{}')).toEqual({
      channelId: '',
      projectName: 'default',
      endpoint: 'https://ark.cn-beijing.volcengineapi.com',
      region: 'cn-beijing',
      qps: '8',
      groups: '',
    })
    expect(parseAssetProviderChannels('not-json')).toEqual(
      parseAssetProviderChannels('{}')
    )
  })

  test('reads existing ark configuration and normalizes groups', () => {
    const raw = JSON.stringify({
      ark: {
        channel_id: 54,
        project_name: 'plant',
        endpoint: 'https://ark.example.com',
        region: 'cn-shanghai',
        qps: 12,
        groups: [' yiguang ', 'default', 'yiguang'],
      },
    })

    expect(parseAssetProviderChannels(raw)).toEqual({
      channelId: '54',
      projectName: 'plant',
      endpoint: 'https://ark.example.com',
      region: 'cn-shanghai',
      qps: '12',
      groups: 'yiguang, default',
    })
  })

  test('normalizes comma and newline separated groups', () => {
    expect(parseAssetGroupsInput(' yiguang, default\nyiguang , ')).toEqual([
      'yiguang',
      'default',
    ])
  })
})

describe('serializeAssetProviderChannels', () => {
  test('writes the ark object while preserving other providers', () => {
    const original = JSON.stringify({ other: { channel_id: 9 } })

    const serialized = serializeAssetProviderChannels(original, {
      channelId: '54',
      projectName: 'plant',
      endpoint: 'https://ark.example.com',
      region: 'cn-beijing',
      qps: '10',
      groups: 'yiguang, default, yiguang',
    })

    expect(JSON.parse(serialized)).toEqual({
      other: { channel_id: 9 },
      ark: {
        channel_id: 54,
        project_name: 'plant',
        endpoint: 'https://ark.example.com',
        region: 'cn-beijing',
        qps: 10,
        groups: ['yiguang', 'default'],
      },
    })
  })

  test('omits optional ark fields left blank', () => {
    const serialized = serializeAssetProviderChannels('{}', {
      channelId: '54',
      projectName: '',
      endpoint: '',
      region: '',
      qps: '',
      groups: '',
    })

    expect(JSON.parse(serialized)).toEqual({ ark: { channel_id: 54 } })
  })
})
