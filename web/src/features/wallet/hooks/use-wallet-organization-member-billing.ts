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

import { getMyOrganizationMemberBilling } from '@/features/organization/api'
import type { OrganizationMemberBillingSummary } from '@/features/organization/types'

/**
 * The signed-in member's current-month settlement figures inside one
 * organization.
 *
 * `null` is every "no block to show" case — no selected organization, a
 * refused or failed read, an empty payload — so the card can treat them the
 * same way and never let this supplementary read take the quota figures down
 * with it. The read is silent: a failure is expected to leave no trace in the
 * UI, not toast next to the wallet.
 *
 * The key carries the organization id so switching organizations reads its
 * own figures instead of reusing another organization's cached ones.
 */
export function useWalletOrganizationMemberBilling(organizationId?: number) {
  return useQuery({
    queryKey: [
      'wallet-organization-member-billing',
      organizationId ?? null,
    ] as const,
    queryFn: async (): Promise<OrganizationMemberBillingSummary | null> => {
      if (!organizationId) return null
      try {
        const result = await getMyOrganizationMemberBilling(organizationId, {
          silent: true,
        })
        if (!result.success || !result.data) return null
        return result.data
      } catch {
        return null
      }
    },
    enabled: Boolean(organizationId),
  })
}
