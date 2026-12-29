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
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import { AffiliateRewardsCard } from '../components/affiliate-rewards-card'
import type { UserWalletData } from '../types'

const user: UserWalletData = {
  id: 1,
  username: 'alice',
  quota: 0,
  used_quota: 0,
  request_count: 0,
  aff_quota: 500_000,
  aff_history_quota: 1_000_000,
  aff_count: 3,
  group: 'default',
}

function setDisplay(type: CurrencyDisplayType): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: type },
    },
  }))
}

function renderCard() {
  render(
    <AffiliateRewardsCard
      user={user}
      affiliateLink='https://example.com/sign-up?aff=AFF1'
      onTransfer={vi.fn()}
    />
  )
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

describe('affiliate reward amounts', () => {
  test('formats pending and total earned rewards with fixed two decimals', () => {
    renderCard()

    expect(screen.getByText('$1.00')).toBeInTheDocument()
    expect(screen.getByText('$2.00')).toBeInTheDocument()
  })

  test('keeps the quota format in token display mode', () => {
    setDisplay('TOKENS')

    renderCard()

    expect(screen.getByText('500k')).toBeInTheDocument()
    expect(screen.getByText('1000k')).toBeInTheDocument()
    expect(screen.queryByText('$1.00')).not.toBeInTheDocument()
  })
})
