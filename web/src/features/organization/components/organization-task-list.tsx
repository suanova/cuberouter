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
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { useTaskLogsColumns } from '@/features/usage-logs/components/columns/task-logs-columns'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import {
  LogsFilterField,
  LogsFilterToolbar,
} from '@/features/usage-logs/components/logs-filter-toolbar'
import { UsageLogsMobileList } from '@/features/usage-logs/components/usage-logs-mobile-card'
import { getDefaultTimeRange } from '@/features/usage-logs/lib/utils'
import { useTableUrlState } from '@/hooks/use-table-url-state'

import { listOrganizationTasks } from '../api'
import { useOrganizationPagedSection } from '../hooks/use-organization-paged-query'
import {
  insertColumnsAfter,
  organizationColumnFilterValue,
  organizationLogTimeWindow,
  organizationTaskTimeRangeParams,
  organizationTaskToLog,
  ORGANIZATION_TASK_ACTION_OPTIONS,
  ORGANIZATION_TASK_STATUS_OPTIONS,
  setOrganizationTextFilter,
  type OrganizationTaskLog,
} from '../lib'
import { ORGANIZATION_DEFAULT_PAGE_SIZE } from '../lib/organization-pagination'
import type { OrganizationTaskRow } from '../types'
import {
  OrganizationSelectFilter,
  OrganizationTextFilter,
} from './organization-filter-fields'
import {
  useOrganizationSectionRoute,
  useOrganizationSurface,
} from './organization-page-provider'
import { buildOrganizationTaskColumns } from './organization-task-columns'

const TASK_COLUMN_VISIBILITY_STORAGE_KEY = 'organization-task-column-visibility'

type OrganizationTaskListProps = {
  organizationId: number
  /** The caller reads every member's tasks, not just their own. */
  canViewWideData: boolean
  /** Leaves the page when the backend refuses the read. */
  onForbidden: () => void
}

/**
 * The organization's async tasks.
 *
 * The table itself is the personal task table's, down to the dialog behind each
 * row: an organization task record *is* a task record, and the endpoint returns
 * the same rows with columns added to say whose work it was. Sharing the columns
 * is what keeps the two tables from drifting apart.
 *
 * Only the filters are the organization's own, because only the filters are the
 * endpoint's own. It takes a task id, a status and an action, and it pins the
 * list to the caller unless they may read everyone's — so there is no member
 * filter here: a member whose rows the caller cannot see is not something they
 * can search for, and offering the box would only make the request look more
 * specific than the answer is.
 */
export function OrganizationTaskList(props: OrganizationTaskListProps) {
  const { t } = useTranslation()
  const { search, navigate } = useOrganizationSectionRoute()
  const surface = useOrganizationSurface()

  const {
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search,
    navigate,
    pagination: {
      defaultPage: 1,
      defaultPageSize: ORGANIZATION_DEFAULT_PAGE_SIZE,
    },
    globalFilter: { enabled: false },
    columnFilters: [
      { columnId: 'task_id', searchKey: 'taskId', type: 'string' },
      { columnId: 'status', searchKey: 'taskStatus', type: 'string' },
      { columnId: 'action', searchKey: 'taskAction', type: 'string' },
    ],
  })

  const window = organizationLogTimeWindow(search, getDefaultTimeRange())
  // Seconds: this table stores `submit_time` in whole seconds
  // (`model.Task.SubmitTime` is `time.Now().Unix()`), and the endpoint compares
  // the parameter against the stored column without converting it, so a
  // millisecond window would quietly match nothing.
  const timeRange = organizationTaskTimeRangeParams(
    window.start,
    window.end,
    'seconds'
  )

  const filters = {
    task_id: organizationColumnFilterValue(columnFilters, 'task_id'),
    status: organizationColumnFilterValue(columnFilters, 'status'),
    action: organizationColumnFilterValue(columnFilters, 'action'),
  }

  const listParams = {
    p: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
    ...filters,
    ...timeRange,
  }

  const tasks = useOrganizationPagedSection<OrganizationTaskRow>({
    surface,
    organizationId: props.organizationId,
    resource: 'tasks',
    params: listParams,
    query: () =>
      listOrganizationTasks(surface, props.organizationId, listParams),
    onForbidden: props.onForbidden,
  })

  // The personal task table's columns, minus the ones the organization view
  // does not show: the task id and type are re-added by the organization
  // columns in a more useful form, progress is usually empty for asynchronous
  // upstreams, and artifacts are not part of this page.
  const sharedColumns = useTaskLogsColumns(false, false).filter((column) => {
    const { id, accessorKey } = column as { id?: string; accessorKey?: string }
    const columnId = id ?? accessorKey
    return (
      columnId !== 'task_id' &&
      columnId !== 'progress' &&
      columnId !== 'artifacts' &&
      columnId !== 'token_name' &&
      columnId !== 'quota' &&
      columnId !== 'billing_account'
    )
  })
  const organizationColumns = buildOrganizationTaskColumns<OrganizationTaskLog>(
    {
      showMember: props.canViewWideData,
      showTaskId: true,
      showType: true,
      translate: t,
    }
  )
  const columns = insertColumnsAfter(
    sharedColumns,
    'submit_time',
    organizationColumns
  )

  const rows = tasks.items.map(organizationTaskToLog)

  const { table } = useDataTable({
    data: rows,
    columns,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: tasks.total,
    ensurePageInRange,
    columnVisibilityStorageKey: TASK_COLUMN_VISIBILITY_STORAGE_KEY,
  })

  const resetFilters = () => {
    onColumnFiltersChange([])
    navigate({
      search: (previous) => ({
        ...previous,
        startTime: undefined,
        endTime: undefined,
      }),
    })
    onPaginationChange((previous) => ({ ...previous, pageIndex: 0 }))
  }

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={tasks.isLoading}
      isFetching={tasks.isFetching}
      emptyTitle={t('No tasks in this range')}
      emptyDescription={t(
        'Adjust the time range or the filters to find what the organization submitted.'
      )}
      skeletonKeyPrefix='organization-task-skeleton'
      applyHeaderSize
      toolbar={
        <LogsFilterToolbar
          showTextSearchHint
          table={table}
          hasActiveFilters={columnFilters.length > 0 || window.fromUrl}
          searchLoading={tasks.isFetching}
          onReset={resetFilters}
          onSearch={tasks.refetch}
          primaryFilters={
            <>
              <LogsFilterField className='sm:col-span-2'>
                <CompactDateTimeRangePicker
                  start={window.start}
                  end={window.end}
                  onChange={({ start, end }) =>
                    navigate({
                      search: (previous) => ({
                        ...previous,
                        startTime: start?.getTime(),
                        endTime: end?.getTime(),
                      }),
                    })
                  }
                />
              </LogsFilterField>
              <LogsFilterField>
                <OrganizationSelectFilter
                  value={filters.status}
                  placeholder={t('Status')}
                  allLabel={t('All statuses')}
                  options={ORGANIZATION_TASK_STATUS_OPTIONS}
                  onChange={(value) =>
                    setOrganizationTextFilter(
                      onColumnFiltersChange,
                      columnFilters,
                      'status',
                      value
                    )
                  }
                />
              </LogsFilterField>
              <LogsFilterField>
                <OrganizationSelectFilter
                  value={filters.action}
                  placeholder={t('Type')}
                  allLabel={t('All Types')}
                  options={ORGANIZATION_TASK_ACTION_OPTIONS}
                  onChange={(value) =>
                    setOrganizationTextFilter(
                      onColumnFiltersChange,
                      columnFilters,
                      'action',
                      value
                    )
                  }
                />
              </LogsFilterField>
              <OrganizationTextFilter
                value={filters.task_id}
                placeholder={t('Task ID')}
                onChange={(value) =>
                  setOrganizationTextFilter(
                    onColumnFiltersChange,
                    columnFilters,
                    'task_id',
                    value
                  )
                }
              />
            </>
          }
        />
      }
      mobile={
        <UsageLogsMobileList
          table={table}
          isLoading={tasks.isLoading}
          logCategory='task'
          emptyTitle={t('No tasks in this range')}
          emptyDescription={t(
            'Adjust the time range or the filters to find what the organization submitted.'
          )}
        />
      }
    />
  )
}
