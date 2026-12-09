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
import type { PriceSheetLastSync } from '../types'

export type SyncTrackingResult = 'succeeded' | 'failed' | 'replaced' | null

/**
 * Returns the tracking outcome of the sync task this page just triggered.
 *
 * Only a matching task_id can report that task's own status. A different
 * latest task counts as "replaced" only when its auto-increment row id is
 * greater than the triggered task's: rows with smaller ids were created
 * before the trigger (metadata that still carries the previous task must not
 * stop the poll), and ids order tasks strictly even when two of them share
 * the same second-level updated_at. This also ends the poll when a newer task
 * finished before the page ever observed the tracked one, without ever
 * reporting the other task's result as ours.
 */
export function syncTerminalStatus(
  lastSync: PriceSheetLastSync | null | undefined,
  taskId: string,
  triggerTaskRowID: number
): SyncTrackingResult {
  if (taskId === '' || !lastSync) return null
  if (lastSync.task_id === taskId) {
    if (lastSync.status === 'succeeded') return 'succeeded'
    if (lastSync.status === 'failed') return 'failed'
    return null
  }
  if (lastSync.id > triggerTaskRowID) return 'replaced'
  return null
}
