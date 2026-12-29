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
import {
  QueryCache,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import type { OrganizationMemberBillingSummary } from '@/features/organization/types'
import { api } from '@/lib/api'
import {
  ACCOUNT_CONTEXT_ID_HEADER,
  ACCOUNT_CONTEXT_TYPE_HEADER,
  useAccountContextStore,
} from '@/stores/account-context-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { OrganizationStatsCard } from '../components/organization-stats-card'
import type { WalletOrganization } from '../types'

// Only the axios boundary is mocked: the card, its hook and the request
// function are the real code under test.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    api: {
      ...actual.api,
      get: vi.fn(),
    },
  }
})

const apiGetMock = vi.mocked(api.get)

const research: WalletOrganization = {
  id: 7,
  name: 'Research',
  quota: 5_000_000,
  member_quota_limit: 3_000_000,
  member_used_quota: 1_000_000,
}

const platform: WalletOrganization = {
  id: 9,
  name: 'Platform',
  quota: 1_000_000,
  member_quota_limit: 0,
  member_used_quota: 500_000,
}

function memberBilling(
  overrides: Partial<OrganizationMemberBillingSummary> = {}
): OrganizationMemberBillingSummary {
  return {
    responsible_user_id: 1,
    responsible_key_count: 2,
    current_month_quota: 1_000_000,
    request_count: 12,
    site_exchange_rate: 7.3,
    exchange_rates: [],
    platform_amount: 14.6,
    settlement_amount: 16,
    ...overrides,
  }
}

function billingUrl(organizationId: number): string {
  return `/api/organizations/${organizationId}/billing/members/me`
}

function renderCard(
  organizations: WalletOrganization[],
  options?: { onError?: (error: unknown) => void }
) {
  const queryClient = new QueryClient({
    ...(options?.onError
      ? { queryCache: new QueryCache({ onError: options.onError }) }
      : {}),
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <OrganizationStatsCard organizations={organizations} />
    </QueryClientProvider>
  )
  return queryClient
}

function setCnyDisplay() {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
      },
    },
  }))
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
  useAccountContextStore.getState().accountContext.reset()
  apiGetMock.mockReset()
  apiGetMock.mockResolvedValue({
    data: { success: true, data: memberBilling() },
  } as never)
})

describe('wallet organization statistics', () => {
  test('renders nothing when the user belongs to no organization', () => {
    renderCard([])

    expect(screen.queryByText('Organization')).not.toBeInTheDocument()
    expect(apiGetMock).not.toHaveBeenCalled()
  })

  test("shows the signed-in member's quota limit and usage", () => {
    renderCard([research])

    expect(screen.getByText('Organization')).toBeInTheDocument()
    expect(screen.getByText('Organization Quota')).toBeInTheDocument()
    expect(screen.getByText('$6.00')).toBeInTheDocument()
    expect(screen.getByText('Used')).toBeInTheDocument()
    expect(screen.getByText('$2.00')).toBeInTheDocument()
    expect(screen.queryByText('$10.00')).not.toBeInTheDocument()
    expect(screen.queryByText('$4.00')).not.toBeInTheDocument()
    expect(
      screen.getByRole('combobox', { name: 'Select organization' })
    ).toBeInTheDocument()
  })

  test("falls back to the organization's total quota when the member has no limit", () => {
    renderCard([platform])

    expect(screen.getByText('$2.00')).toBeInTheDocument()
    expect(screen.getByText('$1.00')).toBeInTheDocument()
    expect(screen.queryByText('$1.50')).not.toBeInTheDocument()
  })

  test('defaults to the organization in the active account context', () => {
    useAccountContextStore.getState().accountContext.setCurrent({
      type: 'organization',
      id: platform.id,
      name: platform.name,
      group: 'default',
    })

    renderCard([research, platform])

    expect(screen.getByText('$2.00')).toBeInTheDocument()
    expect(screen.getByText('$1.00')).toBeInTheDocument()
    expect(screen.queryByText('$6.00')).not.toBeInTheDocument()
  })

  test('switching the organization updates both figures', async () => {
    renderCard([research, platform])

    expect(screen.getByText('$6.00')).toBeInTheDocument()

    await userEvent.click(
      screen.getByRole('combobox', { name: 'Select organization' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Platform' })
    )

    expect(screen.getByText('$2.00')).toBeInTheDocument()
    expect(screen.getByText('$1.00')).toBeInTheDocument()
    expect(screen.queryByText('$6.00')).not.toBeInTheDocument()
  })

  test('shows the current month settlement amounts for the selected organization', async () => {
    setCnyDisplay()

    renderCard([research])

    const settlement = await screen.findByRole('region', {
      name: 'Current month settlement',
    })
    expect(within(settlement).getByText('Platform amount')).toBeInTheDocument()
    expect(within(settlement).getByText('¥14.60')).toBeInTheDocument()
    expect(
      within(settlement).getByText('Settlement amount')
    ).toBeInTheDocument()
    expect(within(settlement).getByText('¥16.00')).toBeInTheDocument()
    // The organization in the path authorizes the read and drives the query
    // key, whatever context the wallet is currently viewed in.
    expect(apiGetMock).toHaveBeenCalledWith(billingUrl(research.id), {
      skipErrorHandler: true,
      skipBusinessError: true,
      skipAccountContext: true,
      headers: {
        [ACCOUNT_CONTEXT_TYPE_HEADER]: 'organization',
        [ACCOUNT_CONTEXT_ID_HEADER]: String(research.id),
      },
    })
  })

  test('hides the settlement block when the member billing read fails', async () => {
    const onError = vi.fn()
    apiGetMock.mockRejectedValue(new Error('unavailable'))
    const queryClient = renderCard([research], { onError })

    expect(screen.getByText('Organization Quota')).toBeInTheDocument()
    expect(screen.getByText('$6.00')).toBeInTheDocument()
    await waitFor(() => {
      expect(apiGetMock).toHaveBeenCalledTimes(1)
    })
    await waitFor(() => {
      expect(queryClient.isFetching()).toBe(0)
    })
    expect(
      screen.queryByRole('region', { name: 'Current month settlement' })
    ).not.toBeInTheDocument()
    // A failed supplementary read must not reach the global query error
    // handler (which would toast and navigate away from the wallet).
    expect(onError).not.toHaveBeenCalled()
    expect(
      queryClient.getQueryState([
        'wallet-organization-member-billing',
        research.id,
      ])?.status
    ).toBe('success')
  })

  test('shows settlement amounts in CNY when the display currency is USD', async () => {
    renderCard([research])

    const settlement = await screen.findByRole('region', {
      name: 'Current month settlement',
    })
    expect(within(settlement).getByText('¥14.60')).toBeInTheDocument()
    expect(within(settlement).getByText('¥16.00')).toBeInTheDocument()
    expect(within(settlement).queryByText('$14.60')).not.toBeInTheDocument()
  })

  test('hides the settlement block when the member billing payload is empty', async () => {
    apiGetMock.mockResolvedValue({ data: { success: true } } as never)
    const queryClient = renderCard([research])

    expect(screen.getByText('Organization Quota')).toBeInTheDocument()
    expect(screen.getByText('$6.00')).toBeInTheDocument()
    await waitFor(() => {
      expect(queryClient.isFetching()).toBe(0)
    })
    expect(
      screen.queryByRole('region', { name: 'Current month settlement' })
    ).not.toBeInTheDocument()
  })

  test("switching the organization loads that organization's settlement", async () => {
    setCnyDisplay()
    apiGetMock.mockImplementation(async (url: string) => {
      const organizationId =
        String(url) === billingUrl(platform.id) ? platform.id : research.id
      return {
        data: {
          success: true,
          data:
            organizationId === platform.id
              ? memberBilling({ platform_amount: 1.46, settlement_amount: 1.6 })
              : memberBilling(),
        },
      } as never
    })

    renderCard([research, platform])

    const researchSettlement = await screen.findByRole('region', {
      name: 'Current month settlement',
    })
    expect(within(researchSettlement).getByText('¥14.60')).toBeInTheDocument()

    await userEvent.click(
      screen.getByRole('combobox', { name: 'Select organization' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Platform' })
    )

    await waitFor(() => {
      expect(
        within(
          screen.getByRole('region', { name: 'Current month settlement' })
        ).getByText('¥1.46')
      ).toBeInTheDocument()
    })
    const platformSettlement = screen.getByRole('region', {
      name: 'Current month settlement',
    })
    expect(within(platformSettlement).getByText('¥1.60')).toBeInTheDocument()
    expect(
      within(platformSettlement).queryByText('¥14.60')
    ).not.toBeInTheDocument()
    expect(apiGetMock).toHaveBeenLastCalledWith(
      billingUrl(platform.id),
      expect.objectContaining({
        headers: expect.objectContaining({
          [ACCOUNT_CONTEXT_ID_HEADER]: String(platform.id),
        }),
      })
    )
  })
})
