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
import { OrganizationTokenDeleteDialog } from '@/features/organization/components/organization-token-delete-dialogs'

import { toOrganizationTokenRow } from '../lib'
import type { ApiKey } from '../types'

type OrganizationKeyDeleteDialogProps = {
  /** The organization key to remove, or null to keep the dialog closed. */
  apiKey: ApiKey | null
  onOpenChange: (open: boolean) => void
  onDeleted: () => Promise<unknown> | unknown
}

/**
 * Removes an organization key from the personal API Keys page.
 *
 * The organization center is offered only to owners and administrators, so a
 * plain member removes their own private keys here. The organization delete
 * dialog is reused as-is; the write is named against the key's organization
 * because this page's account context is personal.
 */
export function OrganizationKeyDeleteDialog(
  props: OrganizationKeyDeleteDialogProps
) {
  const organizationId = props.apiKey?.organization_id ?? 0

  if (props.apiKey === null || organizationId <= 0) {
    return null
  }

  return (
    <OrganizationTokenDeleteDialog
      organizationId={organizationId}
      token={toOrganizationTokenRow(props.apiKey)}
      accountContextId={organizationId}
      onOpenChange={props.onOpenChange}
      onDeleted={props.onDeleted}
    />
  )
}
