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

import { useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'

import { modelsQueryKeys } from '../lib/query-keys'

const metadataKey = 'cuberouter:model-metadata-saved'

// A storage event reaches other same-origin tabs only. Always read the actual
// configuration with that tab's own credentials, never from browser storage.
export function notifyModelMetadataSaved(name: string) {
  try {
    localStorage.setItem(metadataKey, name)
    localStorage.removeItem(metadataKey)
  } catch {
    // Blocked storage must not turn a successful API write into a failed save.
  }
}

export function useModelMetadataSync() {
  const client = useQueryClient()
  useEffect(() => {
    function handleSave(event: StorageEvent) {
      if (event.key !== metadataKey || event.newValue === null) return
      const name = event.newValue
      // Renames and matching rules can affect more than one public name.
      const metadataQueryKey = name
        ? ['channel-model-metadata', name]
        : ['channel-model-metadata']
      // Invalidation reuses an in-flight initial read when no data exists
      // yet. Cancel it first, even if the transport cannot abort the GET.
      for (const queryKey of [
        [...modelsQueryKeys.all, 'detail'],
        metadataQueryKey,
      ]) {
        void client.cancelQueries({
          queryKey,
          predicate: (query) => query.state.data === undefined,
        })
      }
      void client.invalidateQueries({ queryKey: modelsQueryKeys.all })
      void client.invalidateQueries({ queryKey: metadataQueryKey })
    }
    window.addEventListener('storage', handleSave)
    return () => window.removeEventListener('storage', handleSave)
  }, [client])
}
