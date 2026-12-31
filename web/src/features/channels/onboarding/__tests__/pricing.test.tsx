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
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createRef } from 'react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { PricingSection, type PricingSectionHandle } from '../pricing'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/lib/api', () => ({ api }))
vi.mock('@/features/pricing/hooks/use-pricing-data', () => ({
  usePricingData: () => ({ models: [] }),
}))

afterEach(() => vi.resetAllMocks())

function snapshot(values: Record<string, unknown>, version = 'original') {
  return {
    data: {
      success: true,
      data: {
        name: 'public-name',
        billingKey: 'public-name',
        values,
        version,
      },
    },
  }
}

function openSection() {
  const onDirty = vi.fn()
  const onSaved = vi.fn()
  const onState = vi.fn()
  const ref = createRef<PricingSectionHandle>()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PricingSection
        ref={ref}
        open
        onOpenChange={vi.fn()}
        modelName='public-name'
        onDirty={onDirty}
        onState={onState}
        onSaved={onSaved}
      />
    </QueryClientProvider>
  )
  return { ref, onDirty, onSaved, onState }
}

async function apply() {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }))
  })
}

describe('single-model pricing', () => {
  test('a price load failure allows retry and does not create an editable blank price', async () => {
    api.get
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(snapshot({}))
    const { ref } = openSection()
    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByDisplayValue('public-name')).toBeDisabled()
    await act(async () => ref.current?.save())
    expect(api.put).not.toHaveBeenCalled()
  })

  test('switching from a token rate to a free fixed price sends only the new mode and original version', async () => {
    api.get.mockResolvedValue(snapshot({ ModelRatio: 1, CacheRatio: 0 }))
    api.put.mockResolvedValue(snapshot({ ModelPrice: 0 }, 'saved'))
    const { ref, onDirty, onSaved } = openSection()
    expect(await screen.findByDisplayValue('public-name')).toBeDisabled()
    expect(screen.getAllByRole('tab')).toHaveLength(4)
    expect(onDirty).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('tab', { name: 'Per-request' }))
    fireEvent.change(screen.getByPlaceholderText('0.01'), {
      target: { value: '0' },
    })
    await apply()
    expect(onDirty).toHaveBeenLastCalledWith(true)
    expect(ref.current?.preview().join(' ')).toContain('public-name')
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values: { ModelPrice: 0 } },
      expect.anything()
    )
    expect(onSaved).toHaveBeenCalledOnce()
    expect(onDirty).toHaveBeenLastCalledWith(false)
    expect(ref.current?.preview()).toEqual([])
  })

  test('displaying an expression with noncanonical whitespace never stages a price change', async () => {
    api.get.mockResolvedValue(
      snapshot({
        'billing_setting.billing_expr': 'tier("base",p*3+c*12)',
        'billing_setting.billing_mode': 'tiered_expr',
      })
    )
    const { ref, onDirty } = openSection()
    await screen.findByDisplayValue('public-name')
    expect(screen.queryByRole('tab', { name: 'Expression' })).toBeNull()
    expect(screen.queryByText(/tier\(/)).toBeNull()
    await act(async () => ref.current?.save())
    expect(onDirty).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
  })

  test('structured cache price changes never expose the generated rule in review', async () => {
    const values = {
      'billing_setting.billing_expr':
        'tier("base", p * 1 + c * 2 + cr * 0.1 + cc * 0.2 + cc1h * 0.3)',
      'billing_setting.billing_mode': 'tiered_expr',
    }
    api.get.mockResolvedValue(snapshot(values))
    const { ref } = openSection()
    fireEvent.change(await screen.findByDisplayValue('0.3'), {
      target: { value: '0.5' },
    })
    await apply()
    const preview = ref.current?.preview().join(' ')
    expect(preview).toContain('public-name')
    expect(preview).not.toMatch(/expression|tier\(|cc1h/i)
    expect(api.put).not.toHaveBeenCalled()
  })

  test('a fixed price can be replaced with token pricing without retaining its higher priority', async () => {
    api.get.mockResolvedValue(snapshot({ ModelPrice: 2 }))
    api.put.mockResolvedValue(snapshot({ ModelRatio: 1.5 }, 'tokens'))
    const { ref } = openSection()
    fireEvent.click(await screen.findByRole('tab', { name: 'Per-token' }))
    fireEvent.change(screen.getByPlaceholderText('3'), {
      target: { value: '3' },
    })
    await apply()
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values: { ModelRatio: 1.5 } },
      expect.anything()
    )
  })

  test('discarding a pricing draft restores the last saved price without a write', async () => {
    api.get.mockResolvedValue(snapshot({ ModelPrice: 2 }))
    const { ref, onDirty } = openSection()
    fireEvent.change(await screen.findByDisplayValue('2'), {
      target: { value: '3' },
    })
    await apply()
    fireEvent.click(
      screen.getByRole('button', { name: 'Discard changes', hidden: true })
    )
    expect(await screen.findByDisplayValue('2')).toBeInTheDocument()
    expect(onDirty).toHaveBeenLastCalledWith(false)
    await act(async () => ref.current?.save())
    expect(api.put).not.toHaveBeenCalled()
  })

  test('an unset token price, an explicit zero and clearing input are distinct in the summary', async () => {
    api.get.mockResolvedValue(snapshot({}))
    const { onState, onDirty } = openSection()
    const input = await screen.findByPlaceholderText('3')
    expect(onState).toHaveBeenLastCalledWith('Unset price')
    fireEvent.change(input, { target: { value: '0' } })
    await apply()
    expect(onState).toHaveBeenLastCalledWith(expect.stringContaining('0'))
    expect(onDirty).toHaveBeenLastCalledWith(true)
    fireEvent.change(input, { target: { value: '' } })
    await apply()
    expect(onDirty).toHaveBeenLastCalledWith(true)
  })

  test('a fixed completion multiplier stays locked and follows the edited input price', async () => {
    const current = snapshot({ ModelRatio: 1, CompletionRatio: 2 })
    api.get.mockResolvedValue({
      ...current,
      data: {
        ...current.data,
        data: { ...current.data.data, lockedCompletionRatio: 8 },
      },
    })
    openSection()
    const input = await screen.findByDisplayValue('2')
    expect(screen.getByDisplayValue('16')).toBeDisabled()
    fireEvent.change(input, { target: { value: '3' } })
    expect(screen.getByDisplayValue('24')).toBeDisabled()
    fireEvent.change(input, { target: { value: '' } })
    expect(screen.getByPlaceholderText('15')).toHaveValue('')
  })
  test('clearing an existing price cannot delete it or publish other fields', async () => {
    api.get.mockResolvedValue(snapshot({ ModelPrice: 2 }))
    const { ref, onSaved } = openSection()
    fireEvent.change(await screen.findByDisplayValue('2'), {
      target: { value: '' },
    })
    await apply()
    await act(async () => ref.current?.save())
    expect(api.put).not.toHaveBeenCalled()
    expect(onSaved).not.toHaveBeenCalled()
  })

  test('a concurrent edit keeps the unsaved value until the operator discards it', async () => {
    api.get
      .mockResolvedValueOnce(snapshot({ ModelPrice: 2 }))
      .mockResolvedValueOnce(snapshot({ ModelPrice: 4 }, 'concurrent'))
    api.put.mockRejectedValueOnce({
      isAxiosError: true,
      response: { status: 409 },
    })
    const { ref, onSaved, onDirty } = openSection()
    fireEvent.change(await screen.findByDisplayValue('2'), {
      target: { value: '3' },
    })
    await apply()
    await act(async () => {
      await expect(ref.current?.save()).rejects.toThrow()
    })
    expect(screen.getByDisplayValue('3')).toBeInTheDocument()
    expect(onSaved).not.toHaveBeenCalled()
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Discard pricing draft and reload',
        hidden: true,
      })
    )
    expect(await screen.findByDisplayValue('4')).toBeInTheDocument()
    await waitFor(() => expect(onDirty).toHaveBeenLastCalledWith(false))
  })
})
