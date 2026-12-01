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

/**
 * Returns the terminal status of the sync task this page just triggered.
 * A previously finished task never counts: only a matching task_id can end
 * polling, otherwise an old "succeeded" would stop the poll immediately.
 */
export function syncTerminalStatus(
  lastSync: PriceSheetLastSync | null | undefined,
  taskId: string
): 'succeeded' | 'failed' | null {
  if (taskId === '' || !lastSync || lastSync.task_id !== taskId) return null
  if (lastSync.status === 'succeeded') return 'succeeded'
  if (lastSync.status === 'failed') return 'failed'
  return null
}
