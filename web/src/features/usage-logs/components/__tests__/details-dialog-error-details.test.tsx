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
import { render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import type { UsageLog } from '../../data/schema'
import { DetailsDialog } from '../dialogs/details-dialog'

vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

function errorLog(
  overrides: Partial<UsageLog> = {},
  otherOverrides: Record<string, unknown> = {}
): UsageLog {
  return {
    id: 9,
    user_id: 42,
    created_at: 1_700_000_000,
    type: 5,
    content: 'status_code=400, 模型服务调用失败',
    username: 'alice',
    token_name: 'key-1',
    model_name: 'gpt-4o',
    quota: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    use_time: 1,
    is_stream: false,
    channel: 1,
    channel_name: '',
    token_id: 1,
    group: 'default',
    ip: '203.0.113.30',
    other: JSON.stringify({
      request_path: '/v1/chat/completions',
      error_type: 'openai_error',
      error_code: 'decimal_above_max_value',
      error_source: 'upstream',
      error_category: 'http',
      status_code: 400,
      error_detail: {
        type: 'invalid_request_error',
        code: 'decimal_above_max_value',
        param: 'temperature',
        message: "Invalid 'temperature': decimal above maximum value",
      },
      upstream_error: {
        status_code: 400,
        request_id: 'upstream-req-1',
        body_preview:
          '{"error":{"message":"Invalid temperature","param":"temperature"}}',
        headers: { 'Retry-After': '5' },
        endpoint: 'https://internal-upstream.example',
        requested_model: 'gpt-4o',
        upstream_model: 'gpt-4o-2024-11-20',
      },
      ...otherOverrides,
    }),
    request_id: 'request-9',
    upstream_request_id: 'upstream-req-1',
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

function renderErrorLog(
  log: UsageLog,
  props: { isAdmin?: boolean; organization?: boolean } = {}
) {
  const { container } = render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <DetailsDialog
        log={log}
        isAdmin={props.isAdmin ?? false}
        isRoot={false}
        showResponsible={props.organization}
        showRequestDetails={props.organization}
        showGroup={!props.organization}
        open
        onOpenChange={() => undefined}
      />
    </QueryClientProvider>
  )
  return container
}

function expectRow(label: string, value: string) {
  expect(screen.getByText(label).parentElement).toHaveTextContent(value)
}

describe('error log details', () => {
  test('shows the structured error and upstream response to a personal user', () => {
    renderErrorLog(errorLog())

    expect(screen.getByText('Error Details')).toBeInTheDocument()
    expectRow('Error Source', 'Upstream')
    expectRow('Error Category', 'HTTP error')
    expectRow('Status Code', '400')
    expectRow('Error Type', 'invalid_request_error')
    expectRow('Error Code', 'decimal_above_max_value')
    expectRow('Parameter', 'temperature')
    expectRow(
      'Error Message',
      "Invalid 'temperature': decimal above maximum value"
    )
    expectRow('Upstream Status Code', '400')
    expectRow('Request Model', 'gpt-4o')
    expectRow('Actual Model', 'gpt-4o-2024-11-20')
    expect(screen.getByText('Upstream Response')).toBeInTheDocument()
    expect(screen.getByText(/"param": "temperature"/)).toBeInTheDocument()
    expect(screen.queryByText('Endpoint')).not.toBeInTheDocument()
    expect(screen.queryByText('Response Headers')).not.toBeInTheDocument()
  })

  test('shows endpoint and response headers to an admin', () => {
    renderErrorLog(errorLog(), { isAdmin: true })

    expectRow('Endpoint', 'https://internal-upstream.example')
    expectRow('Response Headers', 'Retry-After: 5')
  })

  test('shows only safe structured error fields to an organization viewer', () => {
    renderErrorLog(
      errorLog(
        {
          scope_type: 'organization',
          billing_account_type: 'organization',
          billing_account_id: 9,
          organization_id: 9,
          organization_name: 'Acme',
          responsible_user_id: 7,
          responsible_name: 'bob',
        },
        {
          error_detail: {
            type: 'invalid_request_error',
            code: 'decimal_above_max_value',
            param: 'temperature',
          },
          upstream_error: {
            status_code: 400,
            request_id: 'upstream-req-1',
            requested_model: 'gpt-4o',
            upstream_model: 'gpt-4o-2024-11-20',
          },
        }
      ),
      { organization: true }
    )

    expect(screen.getByText('Error Details')).toBeInTheDocument()
    expectRow('Error Type', 'invalid_request_error')
    expectRow('Error Code', 'decimal_above_max_value')
    expectRow('Parameter', 'temperature')
    expectRow('Upstream Status Code', '400')
    expect(screen.queryByText('Error Message')).not.toBeInTheDocument()
    expect(screen.queryByText('Upstream Response')).not.toBeInTheDocument()
    expect(screen.queryByText('Endpoint')).not.toBeInTheDocument()
  })

  test('renders historical error logs without structured detail gracefully', () => {
    const historical = {
      ...errorLog(),
      other: JSON.stringify({
        request_path: '/v1/chat/completions',
        error_type: 'new_api_error',
        error_code: 'invalid_request',
        error_source: 'client',
        error_category: 'request',
        status_code: 400,
      }),
    }
    renderErrorLog(historical)

    expect(screen.getByText('Error Details')).toBeInTheDocument()
    expectRow('Error Source', 'Client')
    expectRow('Error Code', 'invalid_request')
    expect(screen.queryByText('Parameter')).not.toBeInTheDocument()
    expect(screen.queryByText('Upstream Response')).not.toBeInTheDocument()
  })
})
