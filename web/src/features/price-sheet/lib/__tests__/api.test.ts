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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  exportPriceSheetQuote,
  generatePriceSheetQuote,
  triggerPriceSheetSync,
  uploadPriceSheetDiscounts,
} from '../../api'

vi.mock('@/lib/api', () => ({
  api: { post: vi.fn() },
}))

describe('price sheet api', () => {
  beforeEach(() => {
    vi.mocked(api.post).mockReset()
  })

  test('export returns the xlsx blob and the filename header', async () => {
    const blob = new Blob(['xlsx-bytes'], {
      type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    })
    vi.mocked(api.post).mockResolvedValue({
      data: blob,
      headers: { 'content-disposition': 'attachment; filename=quote.xlsx' },
    })

    const result = await exportPriceSheetQuote({ date: '2026-12-01' })

    expect(result.blob).toBe(blob)
    expect(result.filename).toBe('quote.xlsx')
    const [url, payload, config] = vi.mocked(api.post).mock.calls[0]
    expect(url).toBe('/api/price_sheet/export')
    expect(payload).toEqual({ date: '2026-12-01' })
    expect(config).toMatchObject({
      responseType: 'blob',
      skipErrorHandler: true,
    })
  })

  test('export rejects with the backend message for a JSON error envelope', async () => {
    const blob = new Blob([
      JSON.stringify({ success: false, message: 'snapshot missing' }),
    ])
    vi.mocked(api.post).mockResolvedValue({ data: blob, headers: {} })

    await expect(exportPriceSheetQuote({ date: '2026-12-01' })).rejects.toThrow(
      'snapshot missing'
    )
  })

  test('upload sends the file under the file field', async () => {
    const envelope = { success: true, message: '' }
    vi.mocked(api.post).mockResolvedValue({ data: envelope })
    const file = new File(['xlsx'], 'UC1201.xlsx')

    await uploadPriceSheetDiscounts(file)

    const [url, form] = vi.mocked(api.post).mock.calls[0]
    expect(url).toBe('/api/price_sheet/discounts')
    expect(form).toBeInstanceOf(FormData)
    expect((form as FormData).get('file')).toBe(file)
  })
})

test('quote posts the requested date', async () => {
  vi.mocked(api.post).mockResolvedValue({
    data: { success: true, message: '', data: { date: '2026-12-01' } },
  })

  const result = await generatePriceSheetQuote('2026-12-01')

  const [url, payload] = vi.mocked(api.post).mock.calls[0]
  expect(url).toBe('/api/price_sheet/quote')
  expect(payload).toEqual({ date: '2026-12-01' })
  expect(result.data?.date).toBe('2026-12-01')
})

test('sync trigger posts to the sync endpoint', async () => {
  vi.mocked(api.post).mockResolvedValue({
    data: {
      success: true,
      message: '',
      data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
    },
  })

  await triggerPriceSheetSync()

  expect(vi.mocked(api.post).mock.calls[0][0]).toBe('/api/price_sheet/sync')
})
