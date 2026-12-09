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
    id: 10,
    task_id: 'task-1',
    status: 'succeeded',
    updated_at: 1,
    ...overrides,
  }
}

const TRIGGERED_ROW_ID = 10

describe('syncTerminalStatus', () => {
  test('reports success only for the triggered task', () => {
    const current = lastSync({ task_id: 'task-new', status: 'succeeded' })

    expect(syncTerminalStatus(current, 'task-new', TRIGGERED_ROW_ID)).toBe(
      'succeeded'
    )
  })

  test('reports failure for the triggered task', () => {
    const current = lastSync({ task_id: 'task-new', status: 'failed' })

    expect(syncTerminalStatus(current, 'task-new', TRIGGERED_ROW_ID)).toBe('failed')
  })

  test('keeps polling while the triggered task is still active', () => {
    const running = lastSync({ task_id: 'task-new', status: 'running' })

    expect(syncTerminalStatus(running, 'task-new', TRIGGERED_ROW_ID)).toBeNull()
  })

  test('treats metadata from before the trigger as stale', () => {
    const stale = lastSync({
      id: TRIGGERED_ROW_ID - 1,
      task_id: 'task-old',
      status: 'succeeded',
      updated_at: TRIGGERED_ROW_ID,
    })

    expect(syncTerminalStatus(stale, 'task-new', TRIGGERED_ROW_ID)).toBeNull()
  })

  test('reports a newer row as replaced even in the same second', () => {
    const other = lastSync({
      id: TRIGGERED_ROW_ID + 1,
      task_id: 'task-other',
      status: 'running',
      // Same updated_at second as the trigger: the row id still separates them.
      updated_at: TRIGGERED_ROW_ID,
    })

    expect(syncTerminalStatus(other, 'task-new', TRIGGERED_ROW_ID)).toBe('replaced')
  })

  test('reports replacement even when the tracked task was never observed', () => {
    const other = lastSync({
      id: TRIGGERED_ROW_ID + 5,
      task_id: 'task-later',
      status: 'succeeded',
      updated_at: TRIGGERED_ROW_ID + 5,
    })

    expect(syncTerminalStatus(other, 'task-new', TRIGGERED_ROW_ID)).toBe('replaced')
  })

  test('does nothing without a triggered task id', () => {
    expect(syncTerminalStatus(lastSync({}), '', TRIGGERED_ROW_ID)).toBeNull()
  })
})
