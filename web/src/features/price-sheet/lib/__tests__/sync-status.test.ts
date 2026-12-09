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

import type { PriceSheetLastSync } from '../../types'
import { syncTerminalStatus } from '../sync-status'

function lastSync(overrides: Partial<PriceSheetLastSync>): PriceSheetLastSync {
  return {
    task_id: 'task-1',
    status: 'succeeded',
    updated_at: 1,
    ...overrides,
  }
}

describe('syncTerminalStatus', () => {
  test('reports a replaced task when a different task is latest', () => {
    const stale = lastSync({ task_id: 'task-old', status: 'succeeded' })

    expect(syncTerminalStatus(stale, 'task-new')).toBe('replaced')
  })

  test('still reports replacement while the other task is running', () => {
    const other = lastSync({ task_id: 'task-other', status: 'running' })

    expect(syncTerminalStatus(other, 'task-new')).toBe('replaced')
  })

  test('reports success only for the triggered task', () => {
    const current = lastSync({ task_id: 'task-new', status: 'succeeded' })

    expect(syncTerminalStatus(current, 'task-new')).toBe('succeeded')
  })

  test('reports failure for the triggered task', () => {
    const current = lastSync({ task_id: 'task-new', status: 'failed' })

    expect(syncTerminalStatus(current, 'task-new')).toBe('failed')
  })

  test('keeps polling while the triggered task is still active', () => {
    const running = lastSync({ task_id: 'task-new', status: 'running' })

    expect(syncTerminalStatus(running, 'task-new')).toBeNull()
  })

  test('does nothing without a triggered task id', () => {
    expect(syncTerminalStatus(lastSync({}), '')).toBeNull()
  })
})
