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
import type { OrganizationTokenRow } from '@/features/organization/types'

import type { ApiKey } from '../types'

/**
 * The organization token shape the organization dialogs read.
 *
 * The personal list row carries the same fields under the same names; only
 * `user_id` is missing (the personal schema never needed it) and it is the
 * responsible member for an organization key.
 */
export function toOrganizationTokenRow(apiKey: ApiKey): OrganizationTokenRow {
  return {
    id: apiKey.id,
    user_id: apiKey.responsible_user_id ?? 0,
    key: apiKey.key,
    key_preview: apiKey.key_preview,
    status: apiKey.status,
    name: apiKey.name,
    created_time: apiKey.created_time,
    accessed_time: apiKey.accessed_time,
    expired_time: apiKey.expired_time,
    remain_quota: apiKey.remain_quota,
    unlimited_quota: apiKey.unlimited_quota,
    model_limits_enabled: apiKey.model_limits_enabled,
    model_limits: apiKey.model_limits ?? '',
    allow_ips: apiKey.allow_ips ?? '',
    used_quota: apiKey.used_quota,
    group: apiKey.group ?? '',
    cross_group_retry: Boolean(apiKey.cross_group_retry),
    scope_type: apiKey.scope_type,
    organization_id: apiKey.organization_id,
    organization_name: apiKey.organization_name,
    visibility: apiKey.visibility ?? 'private',
    creator_user_id: apiKey.creator_user_id,
    responsible_user_id: apiKey.responsible_user_id,
  }
}
