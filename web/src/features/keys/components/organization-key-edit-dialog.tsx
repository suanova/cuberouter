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
import { useQuery } from '@tanstack/react-query'

import { getOrganizationGroupSource } from '@/features/organization/api'
import { OrganizationTokenFormDialog } from '@/features/organization/components/organization-token-form-dialog'
import { buildOrganizationGroupOptions } from '@/features/organization/lib'
import { useAuthStore } from '@/stores/auth-store'

import { toOrganizationTokenRow } from '../lib'
import type { ApiKey } from '../types'

type OrganizationKeyEditDialogProps = {
  /** The organization key to edit, or null to keep the dialog closed. */
  apiKey: ApiKey | null
  open: boolean
  onOpenChange: (open: boolean) => void
  onSaved: () => Promise<unknown> | unknown
}

/**
 * Edits an organization key from the personal API Keys page.
 *
 * The organization center is offered only to owners and administrators, so a
 * plain member manages their keys here. The organization edit form is reused
 * as-is: the caller is not a manager, which is what makes it the holder-only
 * field set. The group list and the write are named against the key's
 * organization because this page's account context is personal.
 */
export function OrganizationKeyEditDialog(
  props: OrganizationKeyEditDialogProps
) {
  const currentUserId = useAuthStore((state) => state.auth.user?.id ?? 0)
  const organizationId = props.apiKey?.organization_id ?? 0

  const { data: groupsData } = useQuery({
    queryKey: [
      'organization-groups',
      'member',
      organizationId,
      'personal-keys',
    ],
    queryFn: () =>
      getOrganizationGroupSource('member', organizationId, {
        accountContextId: organizationId,
      }),
    enabled: props.open && organizationId > 0,
    staleTime: 5 * 60 * 1000,
  })

  if (props.apiKey === null || organizationId <= 0) {
    return null
  }

  return (
    <OrganizationTokenFormDialog
      organizationId={organizationId}
      open={props.open}
      onOpenChange={props.onOpenChange}
      editing={toOrganizationTokenRow(props.apiKey)}
      canManageAllTokens={false}
      currentUserId={currentUserId}
      isOrganizationMember
      groupOptions={buildOrganizationGroupOptions(groupsData?.data)}
      accountContextId={organizationId}
      onSaved={props.onSaved}
    />
  )
}
