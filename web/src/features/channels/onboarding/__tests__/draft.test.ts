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

import { transformChannelToFormDefaults } from '../../lib'
import { channelSchema } from '../../types'
import {
  channelChanges,
  channelConfigurationMatches,
  parseMapping,
  upstreamName,
} from '../draft'

describe('Platform model mapping', () => {
  test.each(['{', 'null', '[]', '{"model":1}'])(
    'rejects malformed model mapping %s',
    (json) => expect(parseMapping(json)).toBeNull()
  )

  test('follows chained aliases, including self references and literal property names', () => {
    const map = parseMapping(
      '{"__proto__":"public","public":"vendor","vendor":"vendor"}'
    )
    if (!map) throw new Error('Expected a valid mapping')
    expect(upstreamName(map, '__proto__')).toBe('vendor')
    expect(upstreamName(map, 'constructor')).toBe('constructor')
  })

  test('rejects cycles reached through an intermediate alias', () => {
    const map = parseMapping('{"public":"x","x":"y","y":"x"}')
    if (!map) throw new Error('Expected a valid mapping')
    expect(upstreamName(map, 'public')).toBeNull()
  })
})

describe('Channel draft', () => {
  const saved = channelSchema.parse({
    id: 42,
    type: 1,
    key: '',
    status: 1,
    name: 'Lab',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'public',
    group: 'default',
    setting: '{"custom":42}',
    settings: '{"allow_service_tier":true}',
  })

  test('a mapping edit preserves hidden credentials and provider options', () => {
    const model_mapping = '{"public":"vendor"}'
    const draft = transformChannelToFormDefaults(saved)
    expect(channelChanges(saved, draft)).toEqual({})
    expect(channelChanges(saved, { ...draft, model_mapping })).toEqual({
      model_mapping,
    })
  })

  test('health check updates do not invalidate an edit, configuration updates do', () => {
    const live = { ...saved, test_time: 42, response_time: 100 }
    expect(channelConfigurationMatches(saved, live)).toBe(true)
    expect(channelConfigurationMatches(saved, { ...live, models: 'b' })).toBe(
      false
    )
    expect(channelConfigurationMatches(saved, { ...live, status: 2 })).toBe(
      false
    )
  })
})
