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
import z from 'zod'

/**
 * A multi-select filter that arrives as `?x=a` for a single choice and as
 * `?x=a&x=b` for several. Both spellings resolve to an array so the table
 * filters do not have to care which one a hand-edited URL used.
 *
 * Enumerated where the backend's value set is closed, free-form where the set
 * comes from data the deployment defines — a group name is as open-ended as the
 * task platforms an installation has configured, and narrowing those in the
 * schema would turn an unlisted value into an empty table.
 */
function enumArrayParam(values: readonly [string, ...string[]]) {
  return z
    .preprocess((value) => {
      if (value == null || value === '') return undefined
      return Array.isArray(value) ? value : [value]
    }, z.array(z.enum(values)).optional())
    .catch([])
}

function freeArrayParam() {
  return z
    .preprocess((value) => {
      if (value == null || value === '') return undefined
      return Array.isArray(value) ? value : [value]
    }, z.array(z.string()).optional())
    .catch([])
}

export const ORGANIZATION_MEMBER_STATUS_VALUES = [
  'active',
  'disabled',
  'exited',
  'removed',
] as const

export const ORGANIZATION_INVITE_STATUS_VALUES = [
  'pending',
  'accepted',
  'expired',
  'revoked',
] as const

/**
 * `model.Token.Status`: the four values the backend can store. They stay
 * strings here because that is what a URL carries and what the filter compares.
 */
export const ORGANIZATION_TOKEN_STATUS_VALUES = ['1', '2', '3', '4'] as const

export const ORGANIZATION_TOKEN_VISIBILITY_VALUES = [
  'private',
  'public',
] as const

/**
 * Every search parameter the organization detail page reads.
 *
 * One schema covers all nine sections rather than one each: the route owns the
 * schema, and a section that stopped declaring its parameters would silently
 * drop them from the URL. Keys are prefixed per section so two sections can
 * never read each other's filter, and the two timestamp keys are shared because
 * the logs, tasks, usage and audit sections all want the same time window.
 *
 * Each field is `.optional().catch(...)`: a hand-edited or truncated link must
 * narrow the filter, never blank the page.
 *
 * A field is declared here only when the backend it feeds actually accepts it.
 * The members and invitations endpoints take paging and nothing else
 * (`OrganizationMemberListRequest` / `OrganizationInviteListRequest` in
 * service/organization_member.go and service/organization_invite.go are offset
 * and limit only), so those two sections have no filter keys — offering one
 * would put a parameter in the URL that changes nothing.
 */
export const organizationDetailSearchSchema = z.object({
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(undefined),

  // API keys — keyword, status, visibility, group and responsible user;
  // see controller/organization_token.go.
  tokenFilter: z.string().optional().catch(''),
  tokenStatus: enumArrayParam(ORGANIZATION_TOKEN_STATUS_VALUES).optional(),
  tokenVisibility: enumArrayParam(
    ORGANIZATION_TOKEN_VISIBILITY_VALUES
  ).optional(),
  tokenGroup: freeArrayParam().optional(),
  tokenResponsible: freeArrayParam().optional(),

  // Logs — every field the log endpoint filters on
  // (OrganizationLogListRequest in service/organization_log.go). All of them are
  // single-valued, and a single-valued filter that is offered as a multi-select
  // would put a spelling in the URL the endpoint cannot read.
  logType: z.string().optional().catch(''),
  logModel: z.string().optional().catch(''),
  logToken: z.string().optional().catch(''),
  logRequest: z.string().optional().catch(''),
  logUpstreamRequest: z.string().optional().catch(''),
  logResponsible: z.string().optional().catch(''),

  // Tasks — the panel, then the async task filters the endpoint accepts
  // (OrganizationTaskListRequest in service/organization_task.go). Platform is
  // not offered while the section serves one upstream family; `taskTab` stays
  // for links written before the Midjourney tab was disabled.
  taskTab: z.enum(['tasks', 'midjourney']).optional().catch('tasks'),
  taskId: z.string().optional().catch(''),
  taskStatus: z.string().optional().catch(''),
  taskAction: z.string().optional().catch(''),

  // Midjourney tasks — a different record with its own two filters
  // (OrganizationMidjourneyTaskListRequest). `mj_id` and `task_id` are not the
  // same key, so they are not the same parameter.
  mjId: z.string().optional().catch(''),
  mjChannel: z.string().optional().catch(''),

  // Audit trail — exact matches, no keyword search
  // (service/organization_audit_query.go compares with `=`).
  auditAction: freeArrayParam().optional(),
  auditTargetType: freeArrayParam().optional(),

  // Usage — the daily table reads the organization usage endpoint
  // (OrganizationUsageQuery in service/organization_usage.go). Model is the
  // name from the organization's model dropdown; the key and member are ids.
  //
  // The old per-request usage page also accepted usageToken/usageResponsible
  // as free-text filters. The aggregated table filters those dimensions by id,
  // so those legacy text values are not mapped; the date range below still
  // carries over when the old link used startTime/endTime.
  usageStart: z.string().optional().catch(''),
  usageEnd: z.string().optional().catch(''),
  usageModel: z.string().optional().catch(''),
  usageTokenId: z.string().optional().catch(''),
  usageUserId: z.string().optional().catch(''),
  // The usage page has two views: the request-level detail table and the
  // member settlement report (organization ledger aggregates). The settlement
  // range is `YYYY-MM` months; an invalid or absent value falls back to the
  // current month in the component, the same way the other month selects do.
  usageView: z.enum(['detail', 'settlement']).optional().catch('detail'),
  usageSettlementStart: z.string().optional().catch(''),
  usageSettlementEnd: z.string().optional().catch(''),

  // Time window shared by logs, tasks and audit
  startTime: z.number().optional().catch(undefined),
  endTime: z.number().optional().catch(undefined),
})

export type OrganizationDetailSearch = z.infer<
  typeof organizationDetailSearchSchema
>
