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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, test, vi } from 'vitest'

import type { UsageLog } from '../../data/schema'
import { useCommonLogsColumns } from '../columns/common-logs-columns'
import { DetailsDialog } from '../dialogs/details-dialog'

vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

function consumeLog(overrides: Partial<UsageLog> = {}): UsageLog {
  return {
    id: 1,
    user_id: 42,
    created_at: 1_700_000_000,
    type: 2,
    content: '上游没有返回计费信息，无法扣费（可能是上游超时）',
    username: 'alice',
    token_name: 'key-1',
    model_name: 'gpt-4o',
    quota: 1_000,
    prompt_tokens: 10,
    completion_tokens: 5,
    use_time: 1,
    is_stream: false,
    channel: 1,
    channel_name: '',
    token_id: 1,
    group: 'default',
    ip: '203.0.113.20',
    other: JSON.stringify({
      request_path: '/v1/chat/completions',
      billing_mode: 'token',
      model_ratio: 1,
      completion_ratio: 2,
      group_ratio: 1,
    }),
    request_id: 'request-1',
    upstream_request_id: 'upstream-1',
    scope_type: 'personal',
    scope_id: 42,
    billing_account_type: 'personal',
    billing_account_id: 42,
    organization_id: 0,
    organization_name: '',
    actor_user_id: 42,
    creator_user_id: 42,
    creator_name: 'alice',
    responsible_user_id: 42,
    responsible_name: 'alice',
    responsible_username: 'alice',
    responsible_display_name: '',
    ...overrides,
  }
}

function renderInQueryClient(node: ReactNode) {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {node}
    </QueryClientProvider>
  )
}

function PersonalDetailsCell(props: { log: UsageLog }) {
  const columns = useCommonLogsColumns(false, false)
  const detailsColumn = columns.find(
    (column) => (column as { accessorKey?: string }).accessorKey === 'content'
  )
  if (!detailsColumn || typeof detailsColumn.cell !== 'function') return null
  const renderCell = detailsColumn.cell as unknown as (context: {
    row: { original: UsageLog }
  }) => ReactNode
  return <>{renderCell({ row: { original: props.log } })}</>
}

describe('usage log detail consistency', () => {
  test('personal consume log details show request path, model, time and stream', () => {
    renderInQueryClient(<PersonalDetailsCell log={consumeLog()} />)

    fireEvent.click(screen.getByTitle('Click to view full details'))

    expect(screen.getByText('Path')).toBeInTheDocument()
    expect(screen.getByText('/v1/chat/completions')).toBeInTheDocument()
    expect(screen.getByText('Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(screen.getByText('Time')).toBeInTheDocument()
    expect(screen.getByText('Stream')).toBeInTheDocument()
    expect(screen.getByText('No')).toBeInTheDocument()
  })

  test('organization consume log details show the log content like a personal log', () => {
    renderInQueryClient(
      <DetailsDialog
        log={consumeLog({
          scope_type: 'organization',
          billing_account_type: 'organization',
          organization_id: 9,
          organization_name: 'Acme',
        })}
        isAdmin={false}
        isRoot={false}
        showResponsible
        showRequestDetails
        showGroup={false}
        open
        onOpenChange={() => undefined}
      />
    )

    expect(screen.getByText('Content')).toBeInTheDocument()
    expect(
      screen.getByText('上游没有返回计费信息，无法扣费（可能是上游超时）')
    ).toBeInTheDocument()
  })
})
