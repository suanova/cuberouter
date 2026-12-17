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
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import dayjs from '@/lib/dayjs'

import {
  getOrganizationExchangeRate,
  updateOrganizationExchangeRate,
} from '../../api'
import type { OrganizationExchangeRateView } from '../../types'
import { OrganizationExchangeRateCard } from '../organization-exchange-rate-card'
import { OrganizationPageProvider } from '../organization-page-provider'

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  getOrganizationExchangeRate: vi.fn(),
  updateOrganizationExchangeRate: vi.fn(),
}))

const getRateMock = vi.mocked(getOrganizationExchangeRate)
const updateRateMock = vi.mocked(updateOrganizationExchangeRate)

const EFFECTIVE_AT = 1_760_000_000

function rateView(
  overrides: Partial<OrganizationExchangeRateView> = {}
): OrganizationExchangeRateView {
  return {
    site_exchange_rate: 7.3,
    configured_rate: 8.1,
    effective_rate: 8.1,
    effective_at: EFFECTIVE_AT,
    history: [
      {
        effective_at: EFFECTIVE_AT - 1_000,
        rate: 7.8,
        created_by: 1,
        created_at: EFFECTIVE_AT - 2_000,
        scheduled: false,
      },
      {
        effective_at: EFFECTIVE_AT,
        rate: 8.1,
        created_by: 1,
        created_at: EFFECTIVE_AT - 500,
        scheduled: false,
      },
    ],
    ...overrides,
  }
}

function renderCard(
  props: {
    view?: OrganizationExchangeRateView
    views?: OrganizationExchangeRateView[]
    canManage?: boolean
    canBackdate?: boolean
    queryClient?: QueryClient
  } = {}
) {
  const views = props.views ?? [props.view ?? rateView()]
  let call = 0
  getRateMock.mockImplementation(async () => {
    const data = views[Math.min(call, views.length - 1)]
    call += 1
    return { success: true, message: '', data }
  })
  return render(
    <QueryClientProvider
      client={
        props.queryClient ??
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <OrganizationPageProvider
        surface='member'
        search={{}}
        navigate={() => undefined}
      >
        <OrganizationExchangeRateCard
          organizationId={7}
          canManage={props.canManage ?? true}
          canBackdate={props.canBackdate ?? false}
        />
      </OrganizationPageProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  getRateMock.mockReset()
  updateRateMock.mockReset()
  updateRateMock.mockResolvedValue({ success: true })
})

afterEach(() => {
  vi.useRealTimers()
})

test('shows the site rate, the configured rate and the effective rate', async () => {
  renderCard()

  expect(await screen.findByText('Site rate')).toBeInTheDocument()
  expect(screen.getByText('7.3')).toBeInTheDocument()
  expect(screen.getAllByText('8.1').length).toBeGreaterThan(0)
})

test('shows the follow-site state when no custom rate is configured', async () => {
  renderCard({
    view: rateView({
      configured_rate: null,
      effective_rate: 7.3,
      history: [
        {
          effective_at: EFFECTIVE_AT,
          rate: null,
          created_by: 1,
          created_at: EFFECTIVE_AT - 500,
          scheduled: false,
        },
      ],
    }),
  })

  expect(await screen.findByText('Following site rate')).toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Follow site rate' })
  ).toBeInTheDocument()
  expect(
    within(screen.getByRole('list')).getByText('Follow site rate')
  ).toBeInTheDocument()
})

test('an owner can save a rate that takes effect immediately', async () => {
  const user = userEvent.setup()
  renderCard()

  const rateInput = await screen.findByLabelText('Rate')
  await user.type(rateInput, '8.5')
  await user.click(screen.getByRole('button', { name: 'Save rate' }))

  await waitFor(() =>
    expect(updateRateMock).toHaveBeenCalledWith('member', 7, { rate: 8.5 })
  )
})

test('the follow-site action clears the custom rate', async () => {
  const user = userEvent.setup()
  renderCard()

  await screen.findByText('Site rate')
  await user.click(screen.getByRole('button', { name: 'Follow site rate' }))

  await waitFor(() =>
    expect(updateRateMock).toHaveBeenCalledWith('member', 7, { rate: null })
  )
})

test('saving a rate invalidates the cached pricing snapshot', async () => {
  const user = userEvent.setup()
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  queryClient.setQueryData(['pricing'], { success: true })
  renderCard({ queryClient })

  const rateInput = await screen.findByLabelText('Rate')
  await user.type(rateInput, '8.5')
  await user.click(screen.getByRole('button', { name: 'Save rate' }))

  await waitFor(() =>
    expect(queryClient.getQueryState(['pricing'])?.isInvalidated).toBe(true)
  )
})

test('a future effective time is sent as unix seconds', async () => {
  const user = userEvent.setup()
  const future = dayjs().add(7, 'day').startOf('minute')
  const futureInput = future.format('YYYY-MM-DDTHH:mm')
  renderCard()

  const rateInput = await screen.findByLabelText('Rate')
  await user.type(rateInput, '8.5')
  fireEvent.change(screen.getByLabelText('Effective time'), {
    target: { value: futureInput },
  })
  await user.click(screen.getByRole('button', { name: 'Save rate' }))

  await waitFor(() =>
    expect(updateRateMock).toHaveBeenCalledWith('member', 7, {
      rate: 8.5,
      effective_at: future.unix(),
    })
  )
})

test('a past effective time is rejected for an organization administrator', async () => {
  const user = userEvent.setup()
  const pastInput = dayjs().subtract(1, 'day').format('YYYY-MM-DDTHH:mm')
  renderCard()

  const rateInput = await screen.findByLabelText('Rate')
  await user.type(rateInput, '8.5')
  fireEvent.change(screen.getByLabelText('Effective time'), {
    target: { value: pastInput },
  })
  await user.click(screen.getByRole('button', { name: 'Save rate' }))

  expect(
    await screen.findByText('The effective time cannot be in the past.')
  ).toBeInTheDocument()
  expect(updateRateMock).not.toHaveBeenCalled()
})

test('a platform administrator can set a past effective time', async () => {
  const user = userEvent.setup()
  const past = dayjs().subtract(1, 'day').startOf('minute')
  const pastInput = past.format('YYYY-MM-DDTHH:mm')
  renderCard({ canBackdate: true })

  const rateInput = await screen.findByLabelText('Rate')
  await user.type(rateInput, '8.5')
  fireEvent.change(screen.getByLabelText('Effective time'), {
    target: { value: pastInput },
  })
  await user.click(screen.getByRole('button', { name: 'Save rate' }))

  await waitFor(() =>
    expect(updateRateMock).toHaveBeenCalledWith('member', 7, {
      rate: 8.5,
      effective_at: past.unix(),
    })
  )
})

test('a read-only viewer sees the values without the editor', async () => {
  renderCard({ canManage: false })

  expect(await screen.findByText('Site rate')).toBeInTheDocument()
  expect(screen.getByText('7.3')).toBeInTheDocument()
  expect(screen.queryByLabelText('Rate')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Follow site rate' })
  ).not.toBeInTheDocument()
})

test('history rows mark scheduled entries', async () => {
  const scheduledAt = dayjs().add(30, 'day').startOf('minute')
  renderCard({
    view: rateView({
      history: [
        {
          effective_at: EFFECTIVE_AT,
          rate: 8.1,
          created_by: 1,
          created_at: EFFECTIVE_AT - 500,
          scheduled: false,
        },
        {
          effective_at: scheduledAt.unix(),
          rate: 9.2,
          created_by: 1,
          created_at: EFFECTIVE_AT,
          scheduled: true,
        },
      ],
    }),
  })

  expect(await screen.findByText('Scheduled')).toBeInTheDocument()
  const history = within(screen.getByRole('list'))
  expect(history.getByText('9.2')).toBeInTheDocument()
  expect(
    history.getByText(scheduledAt.format('YYYY-MM-DD HH:mm'))
  ).toBeInTheDocument()
  expect(history.getByText('8.1')).toBeInTheDocument()
})

test('small positive rates stay visible instead of rounding to zero', async () => {
  renderCard({
    view: rateView({
      configured_rate: 0.00001,
      effective_rate: 0.00001,
      history: [
        {
          effective_at: EFFECTIVE_AT,
          rate: 0.00001,
          created_by: 1,
          created_at: EFFECTIVE_AT - 500,
          scheduled: false,
        },
      ],
    }),
  })

  expect(await screen.findByText('Site rate')).toBeInTheDocument()
  expect(screen.getAllByText('0.00001')).toHaveLength(3)
  expect(screen.queryByText('0')).not.toBeInTheDocument()
})

test('refreshes the snapshot once a scheduled rate takes effect', async () => {
  vi.useFakeTimers()
  const nowMs = (EFFECTIVE_AT + 5) * 1000
  vi.setSystemTime(nowMs)
  const activationAt = Math.floor(nowMs / 1000) + 60
  const view = renderCard({
    views: [
      rateView({
        effective_rate: 8.1,
        history: [
          {
            effective_at: EFFECTIVE_AT,
            rate: 8.1,
            created_by: 1,
            created_at: EFFECTIVE_AT - 500,
            scheduled: false,
          },
          {
            effective_at: activationAt,
            rate: 9.2,
            created_by: 1,
            created_at: EFFECTIVE_AT,
            scheduled: true,
          },
        ],
      }),
      rateView({
        configured_rate: 9.2,
        effective_rate: 9.2,
        effective_at: activationAt,
        history: [
          {
            effective_at: EFFECTIVE_AT,
            rate: 8.1,
            created_by: 1,
            created_at: EFFECTIVE_AT - 500,
            scheduled: false,
          },
          {
            effective_at: activationAt,
            rate: 9.2,
            created_by: 1,
            created_at: EFFECTIVE_AT,
            scheduled: false,
          },
        ],
      }),
    ],
  })

  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(screen.getByText('Scheduled')).toBeInTheDocument()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(62_000)
  })

  expect(getRateMock).toHaveBeenCalledTimes(2)
  expect(screen.queryByText('Scheduled')).not.toBeInTheDocument()
  expect(within(screen.getByRole('list')).getByText('9.2')).toBeInTheDocument()
  view.unmount()
})
