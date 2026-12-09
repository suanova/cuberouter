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
 * latest task counts as "replaced" only when it was updated after this page
 * triggered its sync: metadata produced before the trigger can still carry
 * the previous task and must not stop the poll. This also covers a newer task
 * that finished before the page ever observed the tracked one — the poll ends
 * instead of running forever, and the other task's result is never reported
 * as ours.
 */
export function syncTerminalStatus(
  lastSync: PriceSheetLastSync | null | undefined,
  taskId: string,
  triggeredAt: number
): SyncTrackingResult {
  if (taskId === '' || !lastSync) return null
  if (lastSync.task_id === taskId) {
    if (lastSync.status === 'succeeded') return 'succeeded'
    if (lastSync.status === 'failed') return 'failed'
    return null
  }
  if (lastSync.updated_at >= triggeredAt) return 'replaced'
  return null
}
