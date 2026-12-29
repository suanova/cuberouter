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
import { act, renderHook } from '@testing-library/react'
import i18next from 'i18next'
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { getSelf } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import { redeemTopupCode } from '../api'
import { useRedemption } from '../hooks/use-redemption'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    getSelf: vi.fn(),
  }
})

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    redeemTopupCode: vi.fn(),
  }
})

function setDisplay(type: CurrencyDisplayType): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: type },
    },
  }))
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
  vi.mocked(getSelf).mockResolvedValue({ success: true, data: {} as never })
  vi.mocked(redeemTopupCode).mockResolvedValue({
    success: true,
    data: 500_000,
  })
  vi.mocked(toast.success).mockClear()
})

describe('useRedemption', () => {
  test('reports the added quota with fixed two decimals', async () => {
    const { result } = renderHook(() => useRedemption())

    await act(async () => {
      expect(await result.current.redeemCode('CODE')).toBe(true)
    })

    expect(toast.success).toHaveBeenCalledWith(
      i18next.t('Redemption successful! Added: {{quota}}', {
        quota: '$1.00',
      })
    )
  })

  test('keeps the quota format in token display mode', async () => {
    setDisplay('TOKENS')
    const { result } = renderHook(() => useRedemption())

    await act(async () => {
      expect(await result.current.redeemCode('CODE')).toBe(true)
    })

    expect(toast.success).toHaveBeenCalledWith(
      i18next.t('Redemption successful! Added: {{quota}}', {
        quota: '500k',
      })
    )
  })
})
