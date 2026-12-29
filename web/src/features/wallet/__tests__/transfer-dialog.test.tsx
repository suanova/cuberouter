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
import { beforeEach, describe, expect, test } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import { TransferDialog } from '../components/dialogs/transfer-dialog'

function setDisplay(type: CurrencyDisplayType): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: type },
    },
  }))
}

function renderDialog(availableQuota: number) {
  render(
    <TransferDialog
      open
      onOpenChange={() => undefined}
      onConfirm={() => Promise.resolve(true)}
      availableQuota={availableQuota}
      transferring={false}
    />
  )
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

describe('transfer dialog amounts', () => {
  test('formats available rewards and minimum transfer with fixed two decimals', () => {
    renderDialog(2_000_000)

    expect(screen.getByText('Available Rewards')).toBeInTheDocument()
    expect(screen.getByText('$4.00')).toBeInTheDocument()
    expect(screen.getByText('$1.00')).toBeInTheDocument()
    expect(
      screen.queryByText(
        'Available rewards are below the minimum transfer amount'
      )
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Transfer' })).toBeEnabled()
  })

  test('explains why a balance that rounds to the minimum cannot be transferred', () => {
    renderDialog(499_500)

    expect(screen.getAllByText('$1.00')).toHaveLength(2)
    expect(
      screen.getByText(
        'Available rewards are below the minimum transfer amount'
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Transfer' })).toBeDisabled()
  })

  test('keeps the quota format in token display mode', () => {
    setDisplay('TOKENS')

    renderDialog(2_000_000)

    expect(screen.getByText('2000k')).toBeInTheDocument()
    expect(screen.getByText('500k')).toBeInTheDocument()
    expect(screen.queryByText('$4.00')).not.toBeInTheDocument()
  })
})
