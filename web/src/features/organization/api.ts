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
import type { SelfUsageExportEnvelope } from '@/features/usage/types'
import { api } from '@/lib/api'
import {
  ACCOUNT_CONTEXT_ID_HEADER,
  ACCOUNT_CONTEXT_TYPE,
  ACCOUNT_CONTEXT_TYPE_HEADER,
} from '@/stores/account-context-store'

import { withOrganizationIdempotencyKey } from './lib/organization-idempotency'
import type { PagedResult } from './lib/organization-pagination'
import {
  organizationResourceBase,
  type OrganizationSurface,
} from './lib/organization-surface'
import type {
  MemberModelAccess,
  MemberQuota,
  MemberRestrictionOptions,
  OrganizationApiResponse,
  OrganizationAssetLibrary,
  OrganizationAssetLibraryInput,
  OrganizationAuditLogRow,
  OrganizationBillingMonthlySummaryResponse,
  OrganizationBillingRecord,
  OrganizationBillingSummary,
  OrganizationBillingUserSummaryResponse,
  OrganizationDetailResponse,
  OrganizationExchangeRateView,
  OrganizationGroupsResponse,
  OrganizationInviteCreateResult,
  OrganizationInviteLink,
  OrganizationInvitePublicView,
  OrganizationInviteRow,
  OrganizationListResponse,
  OrganizationLogRow,
  OrganizationLogStats,
  OrganizationManagementView,
  OrganizationMemberAssetLibraries,
  OrganizationMemberBillingSummary,
  OrganizationMemberRow,
  OrganizationMidjourneyTaskRow,
  OrganizationQuotaAdjustment,
  OrganizationQuotaDataRow,
  OrganizationResponse,
  OrganizationTaskRow,
  OrganizationTokenBatchCreateResult,
  OrganizationTokenRow,
  OrganizationUsageData,
  UserModelDiscounts,
} from './types'

interface ApiEnvelope {
  success: boolean
  message?: string
  data?: null
}

// ============================================================================
// Organization Center
// ============================================================================

export async function getOrganizations(): Promise<OrganizationListResponse> {
  const res = await api.get('/api/organizations')
  return res.data
}

/**
 * Creating an organization is a platform action: only an administrator may call
 * this. Errors are left to the caller (`skipErrorHandler`) because the failure
 * modes — the name is taken, the creator is at their organization limit — are
 * distinguished by code and the dialog renders them in place, next to the field
 * that caused them. Letting the interceptor toast as well would report the same
 * rejection twice.
 */
export async function createOrganization(
  data: { name: string; description?: string },
  options: { skipErrorHandler?: boolean } = {}
): Promise<OrganizationResponse> {
  const res = await api.post('/api/organizations', data, {
    skipErrorHandler: options.skipErrorHandler,
  })
  return res.data
}

/**
 * `silent` keeps the API error interceptor from toasting: the caller is probing
 * whether the organization is readable in the current account context and
 * handles the failure itself.
 */
export async function getOrganization(
  surface: OrganizationSurface,
  organizationId: number,
  options: { silent?: boolean } = {}
): Promise<OrganizationDetailResponse> {
  const res = await api.get(organizationResourceBase(surface, organizationId), {
    skipErrorHandler: options.silent,
  })
  return res.data
}

export async function updateOrganization(
  surface: OrganizationSurface,
  organizationId: number,
  data: {
    name: string
    description?: string
    group?: string
    reason?: string
    /** Quota for member-created keys; 0 clears the default (unlimited). */
    default_member_token_quota?: number
  }
): Promise<OrganizationResponse> {
  const res = await api.patch(
    organizationResourceBase(surface, organizationId),
    data
  )
  return res.data
}

/**
 * Enable or disable the organization. `confirm_name` has to repeat the
 * organization name exactly; the backend rejects the request otherwise, which is
 * what keeps a mis-clicked dialog from taking an organization offline.
 */
export async function updateOrganizationStatus(
  surface: OrganizationSurface,
  organizationId: number,
  data: { status: 'active' | 'disabled'; confirm_name: string; reason?: string }
): Promise<ApiEnvelope> {
  const res = await api.patch(
    `${organizationResourceBase(surface, organizationId)}/status`,
    data
  )
  return res.data
}

/**
 * Dissolve the organization. Irreversible, so the caller must supply an
 * `Idempotency-Key` that it reuses when retrying the same intent.
 */
export async function dissolveOrganization(
  surface: OrganizationSurface,
  organizationId: number,
  data: { confirm_name: string; reason?: string },
  idempotencyKey: string
): Promise<ApiEnvelope> {
  const res = await api.delete(
    organizationResourceBase(surface, organizationId),
    {
      data,
      headers: { 'Idempotency-Key': idempotencyKey },
    }
  )
  return res.data
}

export async function transferOrganizationOwner(
  surface: OrganizationSurface,
  organizationId: number,
  data: { owner_user_id: number; reason?: string },
  idempotencyKey: string
): Promise<ApiEnvelope> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/owner`,
    data,
    {
      headers: { 'Idempotency-Key': idempotencyKey },
    }
  )
  return res.data
}

export async function getOrganizationGroups(
  organizationId: number,
  options: { accountContextId?: number } = {}
): Promise<OrganizationGroupsResponse> {
  const res = await api.get(
    `/api/organizations/${organizationId}/groups`,
    organizationAccountContextRequest(options.accountContextId)
  )
  return res.data
}

/**
 * The platform's group names.
 *
 * `GET /api/group/` is the platform's own list — every group that exists,
 * without the per-organization narrowing the member surface applies and without
 * the descriptions it carries. It is the group source for anything that is not
 * asking about one organization.
 */
export async function listPlatformGroups(): Promise<
  OrganizationApiResponse<string[]>
> {
  const res = await api.get('/api/group/')
  return res.data
}

/**
 * The groups a key in this organization may be assigned to, whichever page is
 * asking.
 *
 * The member surface answers from the organization itself: a member may use the
 * groups the organization was granted, and the endpoint carries each one's
 * description. The admin surface has no such endpoint — an outside
 * administrator is not a member, so there is no organization-relative set to
 * resolve — and reads the platform's group list instead, which is the same set
 * of names without the descriptions. The shape is normalized here so the
 * pickers upstream cannot tell the two apart.
 */
export async function getOrganizationGroupSource(
  surface: OrganizationSurface,
  organizationId: number,
  options: { accountContextId?: number } = {}
): Promise<OrganizationGroupsResponse> {
  if (surface !== 'admin') return getOrganizationGroups(organizationId, options)

  const res = await listPlatformGroups()
  const names = res.data ?? []
  return {
    success: res.success,
    message: res.message,
    data: Object.fromEntries(
      names.map((name) => [name, { desc: '', ratio: '' }])
    ),
  }
}

// ============================================================================
// Platform Administration
// ============================================================================

/**
 * Every organization on the platform, filtered and paged by the server.
 *
 * This is the one organization read that is neither the caller's own list nor a
 * single organization, so it has no `surface`: the member surface's list is
 * `GET /api/organizations` (the caller's memberships), and the platform list is
 * a different question with a different answer. Paging is the server's — the
 * platform holds far more organizations than one page, and the backend orders
 * them by id descending before slicing.
 *
 * `status` is the comma-joined selection the backend parses. An empty string is
 * every status, so a caller with no filter sends nothing.
 */
export async function listPlatformOrganizations(params: {
  p: number
  page_size: number
  keyword?: string
  status?: string
  group?: string
}): Promise<OrganizationApiResponse<PagedResult<OrganizationManagementView>>> {
  const res = await api.get('/api/admin/organizations', { params })
  return res.data
}

/**
 * Grants or reclaims organization quota. The delta is signed: a negative value
 * takes quota back, and the ledger records both directions.
 *
 * The adjustment is a second request behind the edit, not part of it — an
 * administrator may change the quota without touching anything else — so it
 * carries its own `Idempotency-Key` and its own audit reason.
 */
export async function adjustOrganizationQuota(
  organizationId: number,
  data: { quota_delta: number; reason: string }
): Promise<OrganizationApiResponse<OrganizationQuotaAdjustment>> {
  return withOrganizationIdempotencyKey(
    'quota-adjustment',
    organizationId,
    data,
    async (idempotencyKey) => {
      const res = await api.post(
        `/api/admin/organizations/${organizationId}/quota-adjustments`,
        data,
        { headers: { 'Idempotency-Key': idempotencyKey } }
      )
      return res.data
    }
  )
}

// ============================================================================
// Settlement Exchange Rate
// ============================================================================

/**
 * The organization's settlement rate and its change history.
 *
 * The rate converts USD-anchored prices for the organization's members; it is a
 * display/settlement view and never changes what the platform charges. The
 * history is answered in ascending effective-time order so the card can render
 * it as a timeline.
 */
export async function getOrganizationExchangeRate(
  surface: OrganizationSurface,
  organizationId: number
): Promise<OrganizationApiResponse<OrganizationExchangeRateView>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/exchange-rate`
  )
  return res.data
}

/**
 * Writes one effective-time entry into the organization's rate history.
 *
 * `rate: null` starts following the site rate from `effective_at` onward;
 * omitting `effective_at` takes effect immediately, which is also the only way
 * an organization administrator may choose "now" — they cannot backdate the
 * entry, while a platform administrator can (the correction path).
 */
export async function updateOrganizationExchangeRate(
  surface: OrganizationSurface,
  organizationId: number,
  data: { rate: number | null; effective_at?: number }
): Promise<ApiEnvelope> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/exchange-rate`,
    data
  )
  return res.data
}

// ============================================================================
// Organization Asset Libraries
// ============================================================================

/**
 * The organization's asset libraries. The view carries masked credentials
 * only; the full keys are write-only.
 */
export async function listOrganizationAssetLibraries(
  surface: OrganizationSurface,
  organizationId: number
): Promise<OrganizationApiResponse<{ items: OrganizationAssetLibrary[] }>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/asset-libraries`
  )
  return res.data
}

/**
 * Creates an asset library. The dialog renders the refusal next to the fields,
 * so the request skips the interceptor's toast and lets the caller show it in
 * place.
 */
export async function createOrganizationAssetLibrary(
  surface: OrganizationSurface,
  organizationId: number,
  data: OrganizationAssetLibraryInput
): Promise<OrganizationApiResponse<OrganizationAssetLibrary>> {
  const res = await api.post(
    `${organizationResourceBase(surface, organizationId)}/asset-libraries`,
    data,
    { skipErrorHandler: true, skipBusinessError: true }
  )
  return res.data
}

/**
 * Updates an asset library by its immutable id. Omitting both credentials
 * keeps the stored pair; supplying both replaces it.
 */
export async function updateOrganizationAssetLibrary(
  surface: OrganizationSurface,
  organizationId: number,
  libraryId: string,
  data: OrganizationAssetLibraryInput
): Promise<OrganizationApiResponse<OrganizationAssetLibrary>> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/asset-libraries/${encodeURIComponent(libraryId)}`,
    data,
    { skipErrorHandler: true, skipBusinessError: true }
  )
  return res.data
}

/**
 * Deletes an asset library. A library that still has assets is answered 409
 * unless `force` is set; the caller resolves that refusal with a second
 * confirmation before retrying.
 */
export async function deleteOrganizationAssetLibrary(
  surface: OrganizationSurface,
  organizationId: number,
  libraryId: string,
  force = false
): Promise<ApiEnvelope> {
  const res = await api.delete(
    `${organizationResourceBase(surface, organizationId)}/asset-libraries/${encodeURIComponent(libraryId)}`,
    {
      params: force ? { force: 'true' } : undefined,
      skipErrorHandler: true,
      skipBusinessError: true,
    }
  )
  return res.data
}

/**
 * The asset libraries assigned to one member, with the organization's live
 * libraries to choose from.
 *
 * A refusal (member no longer active, no longer readable) is answered as HTTP
 * 200 with `success: false`, which must throw: defaulting on that envelope
 * would present the member as having no assignment, and the full replacement
 * this dialog saves would then clear the libraries they were never shown.
 */
export async function getOrganizationMemberAssetLibraries(
  surface: OrganizationSurface,
  organizationId: number,
  userId: number
): Promise<OrganizationMemberAssetLibraries> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/asset-libraries`
  )
  const payload = res.data as
    | OrganizationApiResponse<OrganizationMemberAssetLibraries>
    | undefined
  if (payload?.success === false) {
    throw new Error(payload.message || 'Request failed')
  }
  return {
    library_ids: Array.isArray(payload?.data?.library_ids)
      ? payload.data.library_ids
      : [],
    available: Array.isArray(payload?.data?.available)
      ? payload.data.available
      : [],
  }
}

/**
 * Replaces a member's asset library assignment; an empty list revokes access
 * to every organization asset library.
 *
 * The backend stores what it is given rather than merging, so the caller sends
 * its complete selection. Refusals are left to the caller (`skipErrorHandler`
 * and `skipBusinessError`) so the dialog can report them in place and stay
 * open on the edit instead of toasting and closing as if it had been saved.
 */
export async function updateOrganizationMemberAssetLibraries(
  surface: OrganizationSurface,
  organizationId: number,
  userId: number,
  libraryIds: string[]
): Promise<ApiEnvelope> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/asset-libraries`,
    { library_ids: libraryIds },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  return res.data
}

// ============================================================================
// Members
// ============================================================================

export async function listOrganizationMembers(
  surface: OrganizationSurface,
  organizationId: number,
  params: { p: number; page_size: number }
): Promise<OrganizationApiResponse<PagedResult<OrganizationMemberRow>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/members`,
    {
      params,
    }
  )
  return res.data
}

/**
 * Adds a user directly, without an invitation. Only a platform administrator
 * may do this, and only through the admin surface — the organization-scoped
 * group has no create-member route.
 */
export async function addOrganizationMember(
  organizationId: number,
  data: { user_id: number; role?: string; reason?: string }
): Promise<OrganizationApiResponse<OrganizationMemberRow>> {
  const res = await api.post(
    `/api/admin/organizations/${organizationId}/members`,
    data
  )
  return res.data
}

/**
 * Changes a member's role or status.
 *
 * Disabling goes through an idempotency key because a retry that lands twice
 * would record a second disable — and, more importantly, a second audit entry
 * for one action.
 */
export async function updateOrganizationMember(
  surface: OrganizationSurface,
  organizationId: number,
  userId: number,
  data: {
    role?: string
    status?: string
    transfer_to_user_id?: number
    reason?: string
  }
): Promise<ApiEnvelope> {
  const path = `${organizationResourceBase(surface, organizationId)}/members/${userId}`
  const requiresIdempotency = data.status === 'disabled'
  if (!requiresIdempotency) {
    const res = await api.patch(path, data)
    return res.data
  }

  return withOrganizationIdempotencyKey(
    'disable-member',
    `${organizationId}:${userId}`,
    data,
    async (idempotencyKey) => {
      const res = await api.patch(path, data, {
        headers: { 'Idempotency-Key': idempotencyKey },
      })
      return res.data
    }
  )
}

export async function removeOrganizationMember(
  surface: OrganizationSurface,
  organizationId: number,
  userId: number,
  data: { transfer_to_user_id?: number; reason?: string } = {}
): Promise<ApiEnvelope> {
  return withOrganizationIdempotencyKey(
    'remove-member',
    `${organizationId}:${userId}`,
    data,
    async (idempotencyKey) => {
      const res = await api.delete(
        `${organizationResourceBase(surface, organizationId)}/members/${userId}`,
        {
          data,
          headers: { 'Idempotency-Key': idempotencyKey },
        }
      )
      return res.data
    }
  )
}

/**
 * A member's per-model billing discounts, read through the organization.
 *
 * The record is stored on the user rather than on the membership, so this is
 * the same table the platform administration edits from the users page; the
 * organization's own endpoint is what limits the reach to the caller's active
 * members and records the visit in the organization audit trail.
 */
export async function getOrganizationMemberModelDiscounts(
  organizationId: number,
  userId: number,
  surface: OrganizationSurface
): Promise<UserModelDiscounts> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/model-discounts`
  )
  const payload = res.data as
    | OrganizationApiResponse<{ discounts?: UserModelDiscounts }>
    | undefined
  // A refusal (member no longer active, no longer readable) is answered as
  // HTTP 200 with `success: false`. Falling through to the empty record would
  // present it as "this member has no discounts", and saving that shape would
  // clear the record the caller never read.
  if (payload?.success === false) {
    throw new Error(payload.message || 'Request failed')
  }
  return payload?.data?.discounts ?? {}
}

/**
 * Replaces a member's per-model billing discounts; an empty record clears every
 * discount of that member.
 *
 * A discount follows the member rather than the membership, so it applies to
 * all of their calls — including those paid from their personal wallet, and
 * including calls made with an organization key, which are attributed to the
 * member responsible for it.
 *
 * A business-level refusal — a malformed model name, an out-of-range factor —
 * is answered HTTP 200 with `success: false` and reported by the API client's
 * interceptor, which is the same mechanism the platform administration's write
 * uses; throwing here is what keeps the dialog from treating it as saved.
 */
export async function updateOrganizationMemberModelDiscounts(
  organizationId: number,
  userId: number,
  discounts: UserModelDiscounts,
  surface: OrganizationSurface
): Promise<void> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/model-discounts`,
    { discounts }
  )
  if (res.data?.success === false) {
    throw new Error(res.data.message || 'Request failed')
  }
}

/**
 * The models one member is allowed to use, as the organization's administrators
 * see them.
 *
 * The answer carries both the member's own list and the site's candidate
 * universe, so the caller never has to assemble the picker from two sources.
 * An empty `access` means the member is unrestricted — it is not an empty
 * allow-list — so an absent list is defaulted rather than required.
 *
 * A refusal (member no longer active, no longer readable) is answered as HTTP
 * 200 with `success: false`, which must throw: defaulting on that envelope
 * would present the member as unrestricted, and the full replacement this
 * dialog saves would then clear the record the caller never read.
 *
 * The member's own record is read here through the organization, which is what
 * limits the reach to the caller's active members and records the visit in the
 * organization audit trail.
 */
export async function getOrganizationMemberModelAccess(
  organizationId: number,
  userId: number,
  surface: OrganizationSurface
): Promise<MemberModelAccess> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/model-access`
  )
  const payload = res.data as
    | OrganizationApiResponse<MemberModelAccess>
    | undefined
  if (payload?.success === false) {
    throw new Error(payload.message || 'Request failed')
  }
  return {
    access: payload?.data?.access ?? [],
    models: payload?.data?.models ?? [],
  }
}

/**
 * Replaces a member's model allow-list; an empty list removes the restriction
 * and leaves every model available again.
 *
 * The list has to be the caller's complete answer for that member — the backend
 * stores what it is given, not a merge — so the caller sends the whole
 * selection rather than a delta.
 *
 * A business-level refusal — a malformed name, an out-of-range list — is
 * answered HTTP 200 with `success: false`, which must throw: otherwise the
 * dialog would close as if the rejected selection had been stored.
 */
export async function updateOrganizationMemberModelAccess(
  organizationId: number,
  userId: number,
  models: string[],
  surface: OrganizationSurface
): Promise<void> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/model-access`,
    { models }
  )
  if (res.data?.success === false) {
    throw new Error(res.data.message || 'Request failed')
  }
}

/**
 * A member's quota ceiling inside the organization, and the pool it draws from.
 *
 * Every field is in quota units; the dollar conversion belongs to the dialog
 * that displays them. `limit` of `0` means unlimited, so a missing payload is
 * defaulted to that safe reading — an absent number must not surface as `NaN`
 * in the conversion or as a ceiling the member does not have.
 *
 * A refusal (member no longer active, no longer readable) is answered as HTTP
 * 200 with `success: false`, which must throw: defaulting on that envelope
 * would present a member the caller may not read as unrestricted.
 */
export async function getOrganizationMemberQuota(
  organizationId: number,
  userId: number,
  surface: OrganizationSurface
): Promise<MemberQuota> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/quota`
  )
  const payload = res.data as OrganizationApiResponse<MemberQuota> | undefined
  if (payload?.success === false) {
    throw new Error(payload.message || 'Request failed')
  }
  return {
    limit: payload?.data?.limit ?? 0,
    used: payload?.data?.used ?? 0,
    organization_quota: payload?.data?.organization_quota ?? 0,
    allocated: payload?.data?.allocated ?? 0,
    over_allocated: payload?.data?.over_allocated ?? false,
  }
}

/**
 * The model universe and member quota budget an invite dialog needs.
 *
 * A refused read (no access to organization-wide data) is answered as HTTP 200
 * with `success: false`, which must throw: defaulting it would present the
 * dialog with an empty universe and a zero budget as if that were the truth.
 */
export async function getOrganizationMemberRestrictionOptions(
  organizationId: number
): Promise<MemberRestrictionOptions> {
  const res = await api.get(
    `/api/organizations/${organizationId}/member-restriction-options`
  )
  const payload = res.data as
    | OrganizationApiResponse<MemberRestrictionOptions>
    | undefined
  if (payload?.success === false) {
    throw new Error(payload.message || 'Request failed')
  }
  return {
    models: Array.isArray(payload?.data?.models) ? payload.data.models : [],
    organization_quota: payload?.data?.organization_quota ?? 0,
    allocated: payload?.data?.allocated ?? 0,
    over_allocated: payload?.data?.over_allocated ?? false,
  }
}

/**
 * Sets a member's quota ceiling inside the organization.
 *
 * The value is in quota units, not dollars — the dialog converts what the
 * operator typed before calling this. `0` removes the ceiling; the backend
 * rejects a negative limit.
 *
 * A business-level refusal — a negative limit, an owner's row — is answered
 * HTTP 200 with `success: false`, which must throw: otherwise the dialog would
 * close as if the rejected limit had been stored.
 */
export async function updateOrganizationMemberQuota(
  organizationId: number,
  userId: number,
  limit: number,
  surface: OrganizationSurface
): Promise<void> {
  const res = await api.put(
    `${organizationResourceBase(surface, organizationId)}/members/${userId}/quota`,
    { limit }
  )
  if (res.data?.success === false) {
    throw new Error(res.data.message || 'Request failed')
  }
}

/**
 * Leaves the organization. The transfer target is a query parameter here, not a
 * body field, because the endpoint is a `DELETE` the backend reads from the URL.
 */
export async function exitOrganization(
  organizationId: number,
  params: { transfer_to_user_id?: number; reason?: string } = {}
): Promise<ApiEnvelope> {
  return withOrganizationIdempotencyKey(
    'exit-member',
    organizationId,
    params,
    async (idempotencyKey) => {
      const res = await api.delete(
        `/api/organizations/${organizationId}/members/me`,
        {
          params,
          headers: { 'Idempotency-Key': idempotencyKey },
        }
      )
      return res.data
    }
  )
}

// ============================================================================
// Invitations
// ============================================================================

export async function listOrganizationInvites(
  organizationId: number,
  params: { p: number; page_size: number }
): Promise<OrganizationApiResponse<PagedResult<OrganizationInviteRow>>> {
  const res = await api.get(
    `/api/organizations/${organizationId}/invitations`,
    { params }
  )
  return res.data
}

/**
 * Sends an invitation.
 *
 * `force_rotate` replaces a still-pending invitation for the same address. It
 * is retry-sensitive — re-sending mails the recipient again — so it carries an
 * idempotency key; a plain first send does not need one.
 *
 * Errors are left to the caller (`skipErrorHandler`): the failure modes are
 * distinguished by code, and each one needs a different action, not just a
 * different message.
 */
export async function createOrganizationInvite(
  organizationId: number,
  data: {
    email: string
    role?: string
    force_rotate?: boolean
    models?: string[]
    quota_limit?: number
    send_email?: boolean
  }
): Promise<OrganizationApiResponse<OrganizationInviteCreateResult>> {
  if (data.force_rotate !== true) {
    const res = await api.post(
      `/api/organizations/${organizationId}/invitations`,
      data,
      { skipErrorHandler: true }
    )
    return res.data
  }

  return withOrganizationIdempotencyKey(
    'rotate-invite',
    organizationId,
    data,
    async (idempotencyKey) => {
      const res = await api.post(
        `/api/organizations/${organizationId}/invitations`,
        data,
        {
          skipErrorHandler: true,
          headers: { 'Idempotency-Key': idempotencyKey },
        }
      )
      return res.data
    }
  )
}

export async function regenerateOrganizationInviteLink(
  organizationId: number,
  inviteId: number
): Promise<OrganizationApiResponse<OrganizationInviteLink>> {
  const res = await api.post(
    `/api/organizations/${organizationId}/invitations/${inviteId}/regenerate-link`,
    {},
    { skipErrorHandler: true }
  )
  return res.data
}

export async function revokeOrganizationInvite(
  organizationId: number,
  inviteId: number,
  params: { reason?: string } = {}
): Promise<ApiEnvelope> {
  const res = await api.delete(
    `/api/organizations/${organizationId}/invitations/${inviteId}`,
    { params }
  )
  return res.data
}

// ============================================================================
// Join Rules
// ============================================================================

/**
 * One automatic-join rule: a pattern that decides who becomes a member of this
 * organization when they register.
 *
 * `pattern_normalized` is the server's canonical form of `pattern` — the one
 * the uniqueness check actually compares — so it is what a reader should be
 * shown when the two differ in ways the author did not intend.
 */
export interface OrganizationJoinRule {
  id: number
  organization_id: number
  match_type: 'domain' | 'email'
  pattern: string
  pattern_normalized: string
  created_by: number
  creator_username?: string
  creator_display_name?: string
  created_at: number
  updated_at: number
}

/**
 * Why one line of a submitted batch was rejected. The whole batch is refused
 * when any line is bad, so the caller renders these next to the lines they
 * name, keyed by `kind`.
 */
export interface OrganizationJoinRuleLineError {
  line: number
  pattern: string
  kind: string
  message: string
  /** Set when the line clashes with another organization's rule. */
  organization_name?: string
  /**
   * Set when the line clashes with an earlier line of the same batch: the two
   * are the same user's mistake on one screen, so no organization is named.
   */
  conflict_pattern?: string
}

/**
 * A line that was accepted but did something worth telling the author about —
 * for instance matching an address that already belongs to another
 * organization. Not a failure: the rule was written.
 */
export interface OrganizationJoinRuleNotice {
  pattern: string
  kind: string
  organization_name: string
  pattern_conflict: string
}

export async function listOrganizationJoinRules(
  organizationId: number
): Promise<OrganizationApiResponse<OrganizationJoinRule[]>> {
  const res = await api.get(
    `/api/admin/organizations/${organizationId}/join-rules`
  )
  return res.data
}

/**
 * 整批写入。后端在任何一行非法时整批拒绝，逐行原因在 400 的
 * `line_errors` 里，因此调用方要带着 `skipErrorHandler` 发请求，自己渲染
 * 行级错误，而不是让拦截器弹一个笼统的 toast。
 */
export async function createOrganizationJoinRules(
  organizationId: number,
  data: { patterns: string[]; reason: string }
): Promise<
  OrganizationApiResponse<{
    rules: OrganizationJoinRule[]
    notices: OrganizationJoinRuleNotice[]
  }>
> {
  const res = await api.post(
    `/api/admin/organizations/${organizationId}/join-rules`,
    data,
    { skipErrorHandler: true }
  )
  return res.data
}

export async function deleteOrganizationJoinRule(
  organizationId: number,
  ruleId: number,
  reason: string
): Promise<ApiEnvelope> {
  const res = await api.delete(
    `/api/admin/organizations/${organizationId}/join-rules/${ruleId}`,
    { data: { reason } }
  )
  return res.data
}

// ============================================================================
// Invitation Landing
// ============================================================================

/**
 * The invitation behind an emailed link.
 *
 * The endpoint itself needs no session — it answers with `email_matched: false`
 * for a viewer it cannot identify — but the landing page does, because accepting
 * belongs to an account.
 *
 * `silent` keeps the interceptors from reporting the failure: the landing page
 * renders the refusal where the recipient is looking, on the card that names the
 * invitation it is about, rather than in a toast that does not say which link.
 */
export async function getOrganizationInvite(
  token: string,
  options: { silent?: boolean } = {}
): Promise<OrganizationApiResponse<OrganizationInvitePublicView>> {
  const res = await api.get(`/api/organization-invitations/${token}`, {
    skipErrorHandler: options.silent,
    skipBusinessError: options.silent,
  })
  return res.data
}

/**
 * Joins the organization the invitation is for.
 *
 * `silent` for the same reason as above: several of the refusals — a mismatched
 * address, an account that is already a member — carry no code of their own, so
 * they are turned into a message by the page rather than by the interceptor,
 * which only knows the coded ones.
 */
export async function acceptOrganizationInvite(
  token: string,
  options: { silent?: boolean } = {}
): Promise<ApiEnvelope> {
  const res = await api.patch(
    `/api/organization-invitations/${token}`,
    undefined,
    {
      skipErrorHandler: options.silent,
      skipBusinessError: options.silent,
    }
  )
  return res.data
}

// ============================================================================
// Organization API Keys
// ============================================================================

export interface OrganizationTokenPayload {
  name: string
  status?: number
  expired_time?: number
  remain_quota?: number
  /** The quota the edit form loaded; lets the backend keep the live value when unchanged. */
  original_remain_quota?: number
  unlimited_quota?: boolean
  model_limits_enabled?: boolean
  model_limits?: string
  allow_ips?: string
  group?: string
  cross_group_retry?: boolean
  visibility?: string
  responsible_user_id?: number
}

export interface OrganizationTokenListParams {
  p: number
  page_size: number
  keyword?: string
  status?: number
  visibility?: string
  group?: string
  responsible_user_id?: number
}

export async function listOrganizationTokens(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationTokenListParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationTokenRow>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/tokens`,
    { params }
  )
  return res.data
}

export async function getOrganizationToken(
  surface: OrganizationSurface,
  organizationId: number,
  tokenId: number
): Promise<OrganizationApiResponse<OrganizationTokenRow>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/tokens/${tokenId}`
  )
  return res.data
}

/**
 * Names the organization's account context on a write made outside its
 * workspace (the personal API Keys page). The write endpoint compares the
 * request context with the id in the path; setting the header per request keeps
 * the global context — and every query cached under it — untouched.
 */
function organizationAccountContextRequest(accountContextId?: number) {
  if (!accountContextId) return undefined
  return {
    skipAccountContext: true,
    headers: {
      [ACCOUNT_CONTEXT_TYPE_HEADER]: ACCOUNT_CONTEXT_TYPE.ORGANIZATION,
      [ACCOUNT_CONTEXT_ID_HEADER]: String(accountContextId),
    },
  }
}

export async function createOrganizationToken(
  organizationId: number,
  data: OrganizationTokenPayload,
  options: { accountContextId?: number } = {}
): Promise<OrganizationApiResponse<OrganizationTokenRow>> {
  const res = await api.post(
    `/api/organizations/${organizationId}/tokens`,
    data,
    organizationAccountContextRequest(options.accountContextId)
  )
  return res.data
}

/**
 * Creates several keys at once. Idempotent: a retry returns the batch the first
 * call created rather than creating a second one, which is why the plaintext
 * keys stay retrievable.
 */
export async function batchCreateOrganizationTokens(
  organizationId: number,
  data: OrganizationTokenPayload & { token_count: number }
): Promise<OrganizationApiResponse<OrganizationTokenBatchCreateResult>> {
  return withOrganizationIdempotencyKey(
    'batch-create-token',
    organizationId,
    data,
    async (idempotencyKey) => {
      const res = await api.post(
        `/api/organizations/${organizationId}/token-batches`,
        data,
        { headers: { 'Idempotency-Key': idempotencyKey } }
      )
      return res.data
    }
  )
}

export async function updateOrganizationToken(
  surface: OrganizationSurface,
  organizationId: number,
  tokenId: number,
  data: OrganizationTokenPayload,
  options: { accountContextId?: number } = {}
): Promise<OrganizationApiResponse<OrganizationTokenRow>> {
  const res = await api.patch(
    `${organizationResourceBase(surface, organizationId)}/tokens/${tokenId}`,
    data,
    organizationAccountContextRequest(options.accountContextId)
  )
  return res.data
}

export async function deleteOrganizationToken(
  surface: OrganizationSurface,
  organizationId: number,
  tokenId: number,
  options: { accountContextId?: number } = {}
): Promise<ApiEnvelope> {
  const res = await api.delete(
    `${organizationResourceBase(surface, organizationId)}/tokens/${tokenId}`,
    organizationAccountContextRequest(options.accountContextId)
  )
  return res.data
}

/** Returns the number of keys actually deleted. */
export async function batchDeleteOrganizationTokens(
  surface: OrganizationSurface,
  organizationId: number,
  ids: number[]
): Promise<OrganizationApiResponse<number>> {
  const data = { ids }
  return withOrganizationIdempotencyKey(
    'batch-delete-token',
    organizationId,
    data,
    async (idempotencyKey) => {
      const res = await api.post(
        `${organizationResourceBase(surface, organizationId)}/token-deletions`,
        data,
        { headers: { 'Idempotency-Key': idempotencyKey } }
      )
      return res.data
    }
  )
}

export async function updateOrganizationTokenResponsibility(
  surface: OrganizationSurface,
  organizationId: number,
  tokenId: number,
  data: { responsible_user_id: number; reason?: string },
  options: { accountContextId?: number } = {}
): Promise<OrganizationApiResponse<OrganizationTokenRow>> {
  const res = await api.patch(
    `${organizationResourceBase(surface, organizationId)}/tokens/${tokenId}/responsible-user`,
    data,
    organizationAccountContextRequest(options.accountContextId)
  )
  return res.data
}

// ============================================================================
// Usage, Logs and Tasks
// ============================================================================

/**
 * Per-model usage rows for the dashboard. The backend rejects a window wider
 * than 30 days with `success: false`, so the caller picks the granularity.
 */
export async function getOrganizationQuotaData(
  surface: OrganizationSurface,
  organizationId: number,
  params: { start_timestamp?: number; end_timestamp?: number } = {}
): Promise<OrganizationApiResponse<OrganizationQuotaDataRow[]>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/quota-data`,
    { params }
  )
  return res.data
}

export interface OrganizationLogListParams {
  p: number
  page_size: number
  type?: number
  token_id?: number
  token_name?: string
  model_name?: string
  group?: string
  request_id?: string
  upstream_request_id?: string
  responsible_user_id?: number
  responsible_name?: string
  start_timestamp?: number
  end_timestamp?: number
}

export async function listOrganizationLogs(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationLogListParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationLogRow>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/logs`,
    { params }
  )
  return res.data
}

export async function getOrganizationLogStats(
  surface: OrganizationSurface,
  organizationId: number,
  params: Omit<OrganizationLogListParams, 'p' | 'page_size'> = {}
): Promise<OrganizationApiResponse<OrganizationLogStats>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/logs/stats`,
    { params }
  )
  return res.data
}

export interface OrganizationUsageListParams {
  p: number
  page_size: number
  start: string
  end: string
  model_name?: string
  token_id?: number
  token_name?: string
  responsible_user_id?: number
}

export async function getOrganizationUsage(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationUsageListParams
): Promise<OrganizationApiResponse<OrganizationUsageData>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/usage`,
    { params }
  )
  return res.data
}

export interface OrganizationUsageExportParams extends Omit<
  OrganizationUsageListParams,
  'p' | 'page_size'
> {
  granularity: 'day' | 'hour'
}

export async function exportOrganizationUsage(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationUsageExportParams
): Promise<SelfUsageExportEnvelope> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/usage/export`,
    { params }
  )
  return res.data
}

export interface OrganizationTaskListParams {
  p: number
  page_size: number
  platform?: string
  task_id?: string
  status?: string
  action?: string
  start_timestamp?: number
  end_timestamp?: number
}

export async function listOrganizationTasks(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationTaskListParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationTaskRow>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/tasks`,
    { params }
  )
  return res.data
}

export async function listOrganizationMidjourneyTasks(
  surface: OrganizationSurface,
  organizationId: number,
  params: { p: number; page_size: number; mj_id?: string; channel_id?: string }
): Promise<
  OrganizationApiResponse<PagedResult<OrganizationMidjourneyTaskRow>>
> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/midjourney-tasks`,
    { params }
  )
  return res.data
}

// ============================================================================
// Audit Logs
// ============================================================================

export interface OrganizationAuditLogParams {
  p: number
  page_size: number
  organization_id?: number
  organization_slug?: string
  operator_user_id?: number
  target_type?: string
  target_id?: number
  action_type?: string
  start_timestamp?: number
  end_timestamp?: number
}

export async function listOrganizationAuditLogs(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationAuditLogParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationAuditLogRow>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/audit-logs`,
    { params }
  )
  return res.data
}

/** Cross-organization audit trail, platform administrators only. */
export async function listAllOrganizationAuditLogs(
  params: OrganizationAuditLogParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationAuditLogRow>>> {
  const res = await api.get('/api/admin/organization-audit-logs/', { params })
  return res.data
}

// ============================================================================
// Billing
// ============================================================================

export async function getOrganizationBillingSummary(
  surface: OrganizationSurface,
  organizationId: number
): Promise<OrganizationApiResponse<OrganizationBillingSummary>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/billing/summary`
  )
  return res.data
}

/**
 * The caller's own numbers inside the organization.
 *
 * The read is pinned to the organization in the path: the wallet can be viewed
 * from the personal account context and may have another organization selected
 * globally, while the organization routes reject a request whose context does
 * not match the path. The figures are the caller's own, so naming the
 * organization here is enough to authorize them.
 *
 * `silent` keeps the API interceptors from toasting: the wallet's organization
 * card shows this as a supplementary block and omits it when the read is
 * unavailable, so a failure here must not surface as an error beside the
 * quota figures.
 */
export async function getMyOrganizationMemberBilling(
  organizationId: number,
  options: { silent?: boolean } = {}
): Promise<OrganizationApiResponse<OrganizationMemberBillingSummary>> {
  const res = await api.get(
    `/api/organizations/${organizationId}/billing/members/me`,
    {
      skipErrorHandler: options.silent,
      skipBusinessError: options.silent,
      ...organizationAccountContextRequest(organizationId),
    }
  )
  return res.data
}

/**
 * The member settlement report: one row per responsible member for a month or
 * month range.
 *
 * `include_inactive` widens the member set to everyone who was charged in the
 * window, including members who have since exited or been removed — the
 * settlement view must account for their consumption. The backend expects the
 * flag as `1`, so the boolean is translated here.
 */
export async function listOrganizationBillingUserSummaries(
  surface: OrganizationSurface,
  organizationId: number,
  params: {
    month?: string
    start_month?: string
    end_month?: string
    include_inactive?: boolean
  } = {}
): Promise<OrganizationApiResponse<OrganizationBillingUserSummaryResponse>> {
  const { include_inactive: includeInactive, ...monthParams } = params
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/billing/user-summaries`,
    {
      params: {
        ...monthParams,
        ...(includeInactive ? { include_inactive: 1 } : {}),
      },
    }
  )
  return res.data
}

export async function listOrganizationBillingMonthlySummaries(
  surface: OrganizationSurface,
  organizationId: number,
  params: { months?: number } = {}
): Promise<OrganizationApiResponse<OrganizationBillingMonthlySummaryResponse>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/billing/monthly-summaries`,
    { params }
  )
  return res.data
}

export interface OrganizationBillingDetailParams {
  p: number
  page_size: number
  month?: string
  token_name?: string
  responsible_name?: string
  model_name?: string
  group?: string
  request_id?: string
  start_timestamp?: number
  end_timestamp?: number
}

export async function listOrganizationBillingDetails(
  surface: OrganizationSurface,
  organizationId: number,
  params: OrganizationBillingDetailParams
): Promise<OrganizationApiResponse<PagedResult<OrganizationBillingRecord>>> {
  const res = await api.get(
    `${organizationResourceBase(surface, organizationId)}/billing/records`,
    { params }
  )
  return res.data
}
