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

function personalLog(other: Record<string, unknown> = {}): UsageLog {
  return {
    id: 3,
    user_id: 42,
    created_at: 1_700_000_000,
    type: 2,
    content: '',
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
      billing_mode: 'token',
      model_ratio: 1,
      group_ratio: 1,
      ...other,
    }),
    request_id: 'request-2',
    upstream_request_id: '',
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
  }
}

function renderPersonalLog(other: Record<string, unknown> = {}) {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <DetailsDialog
        log={personalLog(other)}
        isAdmin={false}
        isRoot={false}
        open
        onOpenChange={() => undefined}
      />
    </QueryClientProvider>
  )
}

function renderLoginLog() {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <DetailsDialog
        log={{
          ...personalLog({
            login_method: 'password',
            user_agent: 'Mozilla/5.0',
          }),
          type: 7,
        }}
        isAdmin={false}
        isRoot={false}
        open
        onOpenChange={() => undefined}
      />
    </QueryClientProvider>
  )
}

describe('personal log detail client metadata', () => {
  test('shows IP and raw User-Agent for a consume log', () => {
    renderPersonalLog({ user_agent: 'OpenAI/Python 1.99.0' })

    expect(screen.getByText('203.0.113.20')).toBeInTheDocument()
    expect(screen.getByText('OpenAI/Python 1.99.0')).toBeInTheDocument()
  })

  test('omits the User Agent row when the log has none', () => {
    renderPersonalLog()

    expect(screen.queryByText('User Agent')).not.toBeInTheDocument()
  })

  test('renders a login User-Agent only once in the Login Info section', () => {
    renderLoginLog()

    expect(screen.getByText('Login Info')).toBeInTheDocument()
    expect(screen.getAllByText('Mozilla/5.0')).toHaveLength(1)
  })
})
