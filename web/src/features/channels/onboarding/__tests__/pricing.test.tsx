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
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { PricingSection, type PricingSectionHandle } from '../pricing'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/lib/api', () => ({ api }))
const loadModelPrice = vi.fn()

beforeEach(() => {
  api.get.mockImplementation((url: string) => {
    if (url === '/api/pricing') {
      return Promise.resolve({
        data: { success: true, data: { pricings: [] }, vendors: [] },
      })
    }
    if (url === '/api/status') {
      return Promise.resolve({ data: { success: true, data: {} } })
    }
    if (url === '/api/option/model-pricing') return loadModelPrice()
    throw new Error(`Unexpected pricing endpoint ${url}`)
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.resetAllMocks()
})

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
  test.each([
    ['public-name', true],
    ['shared-*', false],
  ] as const)(
    'a media price preview lists only prices removed for billing key %s',
    async (key, removeShared) => {
      const prior = snapshot({
        VideoPrice: {
          rows: [
            { resolution: '1080p', normal_price: 0.75, off_peak_price: 0.375 },
          ],
        },
        ImagePrice: { rows: [{ tier: 'fast', price: 0.25 }] },
        ModelRatio: 2,
        CacheRatio: 0,
        CompletionRatio: 1.5,
      })
      prior.data.data.billingKey = key
      loadModelPrice.mockResolvedValue(prior)
      const { ref } = openSection()
      fireEvent.change(await screen.findByDisplayValue('0.75'), {
        target: { value: '1.5' },
      })
      await apply()
      const warning = ref.current
        ?.preview()
        .find((line) => line.includes('Saving will remove'))
      expect(warning).toContain('public-name')
      expect(warning).toContain('Price per image')
      expect(warning).toContain('Cache read price')
      expect(warning).not.toContain('Video pricing')
      expect(warning?.includes('Input price')).toBe(removeShared)
      expect(warning?.includes('Completion price')).toBe(removeShared)
      expect(api.put).not.toHaveBeenCalled()
    }
  )

  test('editing a video table alone does not warn that the table will be removed', async () => {
    loadModelPrice.mockResolvedValue(
      snapshot({
        VideoPrice: {
          rows: [
            { resolution: '1080p', normal_price: 0.75, off_peak_price: 0.375 },
          ],
        },
      })
    )
    const { ref } = openSection()
    fireEvent.change(await screen.findByDisplayValue('0.75'), {
      target: { value: '1.5' },
    })
    await apply()
    const preview = ref.current?.preview().join(' ')
    expect(preview).toContain('1.5')
    expect(preview).not.toContain('Saving will remove')
  })

  test('a price load failure allows retry and does not create an editable blank price', async () => {
    loadModelPrice
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(snapshot({}))
    const { ref } = openSection()
    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByDisplayValue('public-name')).toBeDisabled()
    await act(async () => ref.current?.save())
    expect(api.put).not.toHaveBeenCalled()
  })

  test('switching from a token rate to a free fixed price sends only the new mode and original version', async () => {
    loadModelPrice.mockResolvedValue(snapshot({ ModelRatio: 1, CacheRatio: 0 }))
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

  test.each([
    'tier("base",p*1+c*5)',
    'tier("base", p * 1 + c * 5 + cr * 0.1 + cc * 1.25)',
  ])(
    'applying an unchanged token expression twice never stages ratio pricing: %s',
    async (expression) => {
      loadModelPrice.mockResolvedValue(
        snapshot({
          'billing_setting.billing_expr': expression,
          'billing_setting.billing_mode': 'tiered_expr',
        })
      )
      const { ref, onDirty } = openSection()
      await screen.findByDisplayValue('public-name')
      expect(screen.queryByRole('tab', { name: 'Expression' })).toBeNull()
      expect(screen.queryByText(/tier\(/)).toBeNull()
      await apply()
      await apply()
      expect(onDirty).toHaveBeenLastCalledWith(false)
      expect(ref.current?.preview()).toEqual([])
      await act(async () => ref.current?.save())
      expect(api.put).not.toHaveBeenCalled()
    }
  )

  test('changing the output price preserves token expression billing and omitted cache rates', async () => {
    const values = {
      'billing_setting.billing_mode': 'tiered_expr',
      'billing_setting.billing_expr': 'tier("base", p * 1 + c * 5)',
    }
    loadModelPrice.mockResolvedValue(snapshot(values))
    const updated = {
      ...values,
      'billing_setting.billing_expr': 'tier("base", p * 1 + c * 6)',
    }
    api.put.mockResolvedValue(snapshot(updated, 'saved'))
    const { ref } = openSection()
    fireEvent.change(await screen.findByDisplayValue('5'), {
      target: { value: '6' },
    })
    await apply()
    await apply()
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values: updated },
      expect.anything()
    )
    await apply()
    expect(ref.current?.preview()).toEqual([])
  })

  test('structured cache price changes never expose the generated rule in review', async () => {
    const values = {
      'billing_setting.billing_expr':
        'tier("base", p * 1 + c * 2 + cr * 0.1 + cc * 0.2 + cc1h * 0.3)',
      'billing_setting.billing_mode': 'tiered_expr',
    }
    loadModelPrice.mockResolvedValue(snapshot(values))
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
    loadModelPrice.mockResolvedValue(snapshot({ ModelPrice: 2 }))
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
    loadModelPrice.mockResolvedValue(snapshot({ ModelPrice: 2 }))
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

  test('keeps nonzero completion pricing when the prompt becomes free', async () => {
    loadModelPrice.mockResolvedValue(
      snapshot({ ModelRatio: 1, CompletionRatio: 3 })
    )
    const values = {
      'billing_setting.billing_mode': 'tiered_expr',
      'billing_setting.billing_expr': 'tier("base", p * 0 + c * 6)',
    }
    api.put.mockResolvedValue(snapshot(values, 'saved'))
    const { ref } = openSection()
    fireEvent.change(await screen.findByDisplayValue('2'), {
      target: { value: '0' },
    })
    await apply()
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values },
      expect.anything()
    )
  })

  test('an unset token price, an explicit zero and clearing input are distinct in the summary', async () => {
    loadModelPrice.mockResolvedValue(snapshot({}))
    api.put.mockResolvedValue(snapshot({ ModelRatio: 0 }, 'saved'))
    const error = vi.spyOn(toast, 'error')
    const { ref, onState, onDirty } = openSection()
    const input = await screen.findByPlaceholderText('3')
    expect(onState).toHaveBeenLastCalledWith('Unset price')
    fireEvent.change(input, { target: { value: '0' } })
    await apply()
    expect(onState).toHaveBeenLastCalledWith(expect.stringContaining('0'))
    expect(onDirty).toHaveBeenLastCalledWith(true)
    const zeroPreview = ref.current?.preview()
    expect(zeroPreview?.join(' ')).toContain('public-name')
    onDirty.mockClear()
    fireEvent.change(input, { target: { value: '' } })
    await apply()
    expect(error).toHaveBeenCalledWith('Invalid model pricing')
    expect(onDirty).not.toHaveBeenCalled()
    expect(ref.current?.preview()).toEqual(zeroPreview)
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values: { ModelRatio: 0 } },
      expect.anything()
    )
  })

  test.each([0, 3])(
    'a draft that removed a completion ratio of %s cannot silently restore it',
    async (previous) => {
      const initial = snapshot({ ModelRatio: 1, CompletionRatio: previous })
      loadModelPrice.mockResolvedValue({
        data: {
          success: true,
          data: { ...initial.data.data, effectiveCompletionRatio: previous },
        },
      })
      const { ref } = openSection()
      const output = { name: 'Completion price' }
      fireEvent.click(await screen.findByRole('switch', output))
      await apply()
      expect(ref.current?.preview()).not.toEqual([])

      const hourly = { name: '1h cache write price' }
      fireEvent.click(screen.getByRole('switch', hourly))
      fireEvent.change(screen.getByRole('textbox', hourly), {
        target: { value: '3' },
      })
      await apply()
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Enter a completion price. Use 0 for free output.'
      )
      expect(api.put).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('switch', output))
      fireEvent.change(screen.getByRole('textbox', output), {
        target: { value: '4' },
      })
      const values = {
        'billing_setting.billing_mode': 'tiered_expr',
        'billing_setting.billing_expr':
          'tier("base", p * 2 + c * 4 + cc1h * 3)',
      }
      api.put.mockResolvedValue(snapshot(values, 'saved'))
      await apply()
      await act(async () => ref.current?.save())
      expect(api.put).toHaveBeenCalledWith(
        '/api/option/model-pricing',
        { name: 'public-name', version: 'original', values },
        expect.anything()
      )
    }
  )

  test('a pending input edit reuses the server rate only when converted', async () => {
    const initial = snapshot({ ModelRatio: 1 })
    loadModelPrice.mockResolvedValue({
      data: {
        success: true,
        data: { ...initial.data.data, effectiveCompletionRatio: 4 },
      },
    })
    const values = {
      'billing_setting.billing_mode': 'tiered_expr',
      'billing_setting.billing_expr': 'tier("base", p * 3 + c * 12 + cc1h * 5)',
    }
    api.put.mockResolvedValue(snapshot(values, 'saved'))
    const { ref } = openSection()
    fireEvent.change(await screen.findByDisplayValue('2'), {
      target: { value: '3' },
    })
    await apply()
    expect(api.put).not.toHaveBeenCalled()
    fireEvent.click(
      screen.getByRole('switch', { name: '1h cache write price' })
    )
    fireEvent.change(
      screen.getByRole('textbox', { name: '1h cache write price' }),
      {
        target: { value: '5' },
      }
    )
    await apply()
    await act(async () => ref.current?.save())
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/model-pricing',
      { name: 'public-name', version: 'original', values },
      expect.anything()
    )
  })

  test('a fixed completion multiplier stays locked and follows the edited input price', async () => {
    const current = snapshot({ ModelRatio: 1, CompletionRatio: 2 })
    loadModelPrice.mockResolvedValue({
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
    loadModelPrice.mockResolvedValue(snapshot({ ModelPrice: 2 }))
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
    loadModelPrice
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
