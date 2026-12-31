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
import { act, fireEvent, render, screen } from '@testing-library/react'
import { createRef } from 'react'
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

test('saving a free alias in pricing settings overrides inherited billing without affecting other models', async () => {
  const editor = createRef<ModelRatioVisualEditorHandle>()
  const changes: Record<string, unknown> = {}
  const originalPrice = '{"alias":3}'
  const modes = '{"peer":"tiered_expr"}'
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ModelRatioVisualEditor
        ref={editor}
        savedModelPrice={originalPrice}
        modelPrice={originalPrice}
        savedBillingMode={modes}
        billingMode={modes}
        savedModelRatio='{}'
        modelRatio='{}'
        savedCacheRatio='{}'
        cacheRatio='{}'
        savedCreateCacheRatio='{}'
        createCacheRatio='{}'
        savedCompletionRatio='{}'
        completionRatio='{}'
        savedImageRatio='{}'
        imageRatio='{}'
        savedAudioRatio='{}'
        audioRatio='{}'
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
