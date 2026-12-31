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
import { createRef } from 'react'
import { toast } from 'sonner'
import { expect, test, vi } from 'vitest'

import {
  ModelRatioVisualEditor,
  type ModelRatioVisualEditorHandle,
} from '../model-ratio-visual-editor'

vi.mock('@/lib/api', () => ({
  api: {
    get: async (url: string) => {
      if (url === '/api/pricing') {
        return { data: { success: true, data: { pricings: [] }, vendors: [] } }
      }
      if (url === '/api/status') return { data: { success: true, data: {} } }
      throw new Error(`Unexpected request ${url}`)
    },
  },
}))

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

function renderEditor({
  price = '{}',
  ratio = '{}',
  completion = '{}',
  cache = '{}',
  audioInput = '{}',
} = {}) {
  vi.clearAllMocks()
  const editor = createRef<ModelRatioVisualEditorHandle>()
  const changes: Record<string, unknown> = {}
  const modes = '{"peer":"tiered_expr"}'
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ModelRatioVisualEditor
        ref={editor}
        savedModelPrice={price}
        modelPrice={price}
        savedBillingMode={modes}
        billingMode={modes}
        savedModelRatio={ratio}
        modelRatio={ratio}
        savedCacheRatio={cache}
        cacheRatio={cache}
        savedCreateCacheRatio='{}'
        createCacheRatio='{}'
        savedCompletionRatio={completion}
        completionRatio={completion}
        savedImageRatio='{}'
        imageRatio='{}'
        savedAudioRatio={audioInput}
        audioRatio={audioInput}
        savedAudioCompletionRatio='{}'
        audioCompletionRatio='{}'
        savedBillingExpr='{}'
        billingExpr='{}'
        savedVideoPrice='{}'
        videoPrice='{}'
        savedImagePrice='{}'
        imagePrice='{}'
        onChange={(field, value) => {
          changes[field] = JSON.parse(value)
        }}
        onSave={vi.fn()}
        isSaving={false}
      />
    </QueryClientProvider>
  )
  return { editor, changes }
}

test('saving a free alias in pricing settings overrides inherited billing without affecting other models', async () => {
  const { editor, changes } = renderEditor({ price: '{"alias":3}' })
  fireEvent.click(await screen.findByText('alias'))
  fireEvent.change(await screen.findByPlaceholderText('0.01'), {
    target: { value: '0' },
  })
  await act(async () => {
    expect(await editor.current?.commitOpenEditor()).toBe(true)
  })
  expect(changes.ModelPrice).toEqual({ alias: 0 })
  expect(changes['billing_setting.billing_mode']).toEqual({
    peer: 'tiered_expr',
    alias: 'ratio',
  })
})

test.each([
  { completion: '{"alias":2}' },
  { cache: '{"alias":0}' },
  { audioInput: '{"alias":3}' },
])(
  'does not save dependent-only prices or change inheritance for %o',
  async (initial) => {
    const { editor, changes } = renderEditor(initial)
    fireEvent.click(await screen.findByText('alias'))
    await act(async () => {
      expect(await editor.current?.commitOpenEditor()).toBe(false)
    })
    expect(toast.error).toHaveBeenCalledWith(
      'Input price is required before saving dependent prices.'
    )
    expect(changes).toEqual({})
  }
)

test('rejects dependent-only batch pricing without overwriting the target or dropping the selection', async () => {
  const { changes } = renderEditor({
    completion: '{"alias":2}',
    price: '{"target":5}',
  })
  const row = screen.getByRole('row', { name: /target/ })
  const checkbox = within(row).getByRole('checkbox', { name: 'Select row' })
  fireEvent.click(checkbox)
  fireEvent.click(await screen.findByText('alias'))
  const copy = await screen.findByRole('button', { name: /Copy .* pricing/ })
  fireEvent.click(copy)
  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith(
      'Input price is required before saving dependent prices.'
    )
  })
  expect(changes).toEqual({})
  // Fix the incomplete price and retry without reselecting the target.
  fireEvent.change(screen.getByRole('textbox', { name: 'Input price' }), {
    target: { value: '2' },
  })
  fireEvent.click(screen.getByRole('button', { name: /Copy .* pricing/ }))
  await waitFor(() => {
    expect(changes.ModelRatio).toEqual({ alias: 1, target: 1 })
  })
  expect(changes.ModelPrice).toEqual({})
  expect(changes['billing_setting.billing_mode']).toEqual({
    peer: 'tiered_expr',
    alias: 'ratio',
    target: 'ratio',
  })
})

test.each([0, 1])(
  'accepts an explicit base ratio of %i with a dependent price',
  async (ratio) => {
    const { editor, changes } = renderEditor({
      ratio: JSON.stringify({ alias: ratio }),
      completion: '{"alias":2}',
    })
    fireEvent.click(await screen.findByText('alias'))
    await act(async () => {
      expect(await editor.current?.commitOpenEditor()).toBe(true)
    })
    expect(changes.ModelRatio).toEqual({ alias: ratio })
    expect(changes.CompletionRatio).toEqual({ alias: 2 })
    expect(changes['billing_setting.billing_mode']).toEqual({
      peer: 'tiered_expr',
      alias: 'ratio',
    })
  }
)
