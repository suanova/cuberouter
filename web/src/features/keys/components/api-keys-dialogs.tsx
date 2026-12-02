/*
Copyright (C) 2023-2026 QuantumNous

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
import { ApiKeyDetailSheet } from './api-keys-detail-sheet'
import { ApiKeysDeleteDialog } from './api-keys-delete-dialog'
import { ApiKeysMutateDrawer } from './api-keys-mutate-drawer'
import { useApiKeys } from './api-keys-provider'
import { OrganizationKeyDeleteDialog } from './organization-key-delete-dialog'
import { OrganizationKeyEditDialog } from './organization-key-edit-dialog'

export function ApiKeysDialogs() {
  const { open, setOpen, currentRow, triggerRefresh } = useApiKeys()
  const isOrganizationEdit =
    open === 'update' && currentRow?.scope_type === 'organization'
  const isOrganizationDelete =
    open === 'delete' && currentRow?.scope_type === 'organization'

  return (
    <>
      <ApiKeysMutateDrawer
        open={open === 'create' || (open === 'update' && !isOrganizationEdit)}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={
          open === 'update' && !isOrganizationEdit
            ? currentRow || undefined
            : undefined
        }
      />
      <OrganizationKeyEditDialog
        apiKey={isOrganizationEdit ? currentRow : null}
        open={isOrganizationEdit}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        onSaved={triggerRefresh}
      />
      <ApiKeyDetailSheet
        open={open === 'view'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        apiKey={currentRow}
      />
      {isOrganizationDelete ? (
        <OrganizationKeyDeleteDialog
          apiKey={currentRow}
          onOpenChange={(isOpen) => !isOpen && setOpen(null)}
          onDeleted={triggerRefresh}
        />
      ) : (
        <ApiKeysDeleteDialog />
      )}
    </>
  )
}
