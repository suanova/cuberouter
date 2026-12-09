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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  exportPriceSheetQuote,
  generatePriceSheetQuote,
  getPriceSheetMeta,
  triggerPriceSheetSync,
  uploadPriceSheetDiscounts,
} from '../api'
import { PriceSheet } from '../index'
import type { PriceSheetMeta, PriceSheetRow } from '../types'

vi.mock('../api', () => ({
  exportPriceSheetQuote: vi.fn(),
  generatePriceSheetQuote: vi.fn(),
  getPriceSheetMeta: vi.fn(),
  triggerPriceSheetSync: vi.fn(),
  uploadPriceSheetDiscounts: vi.fn(),
}))

const metaMock = vi.mocked(getPriceSheetMeta)
const quoteMock = vi.mocked(generatePriceSheetQuote)
const exportMock = vi.mocked(exportPriceSheetQuote)
const triggerMock = vi.mocked(triggerPriceSheetSync)
const uploadMock = vi.mocked(uploadPriceSheetDiscounts)

function quoteRows(count: number): PriceSheetRow[] {
  return Array.from({ length: count }, (_, index) => ({
    row_key: `astraflow|m${index}`,
    model_name: `m${index}`,
    source: '星图',
    status: 'ok' as const,
    discount_allowed: true,
    price_in: 1,
    price_out: 2,
  }))
}

function metaWithSync(
  lastSync: NonNullable<PriceSheetMeta['last_sync']>
): PriceSheetMeta {
  return { ...metaFor(['2026-12-09']), last_sync: lastSync }
}

function metaFor(dates: string[]): PriceSheetMeta {
  return {
    today: dates.at(-1) ?? '',
    snapshot_dates: { astraflow: dates, local: dates },
    discount_columns: [],
    sources: [{ key: 'astraflow', label: '星图', enabled: true }],
    configured: true,
    last_sync: null,
  }
}

function renderPage(): void {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <PriceSheet />
    </QueryClientProvider>
  )
}

const scrollToMock = vi.fn()

beforeEach(() => {
  // jsdom does not implement Element#scrollTo; the page scrolls its root on
  // filter/page changes.
  scrollToMock.mockReset()
  Object.defineProperty(Element.prototype, 'scrollTo', {
    configurable: true,
    value: scrollToMock,
  })

  metaMock.mockReset()
  quoteMock.mockReset()
  exportMock.mockReset()
  triggerMock.mockReset()
  uploadMock.mockReset()

  metaMock.mockResolvedValue({
    success: true,
    message: '',
    data: metaFor(['2026-12-09']),
  })
  quoteMock.mockImplementation(async (date: string) => ({
    success: true,
    message: '',
    data: {
      date,
      snapshot_dates: { local: date, astraflow: date },
      discount_mmdd: '',
      rows: quoteRows(25),
    },
  }))
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('PriceSheet page', () => {
  test('changing the status filter resets pagination to the first page', async () => {
    renderPage()

    expect(await screen.findByText('m0')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Next page' }))
    expect(screen.getByText('m20')).toBeInTheDocument()
    expect(screen.queryByText('m0')).not.toBeInTheDocument()

    scrollToMock.mockClear()
    await userEvent.click(screen.getByRole('button', { name: /No warnings/ }))

    expect(await screen.findByText('m0')).toBeInTheDocument()
    expect(screen.queryByText('m20')).not.toBeInTheDocument()
    expect(screen.getByText('Page 1 of 2')).toBeInTheDocument()
    expect(scrollToMock).toHaveBeenCalledWith({ top: 0 })
  })

  test('changing the quote date clears the selection', async () => {
    metaMock.mockResolvedValue({
      success: true,
      message: '',
      data: metaFor(['2026-12-08', '2026-12-09']),
    })
    renderPage()

    await userEvent.click(
      await screen.findByRole('checkbox', { name: 'Select row m0 (星图)' })
    )
    expect(
      screen.getByRole('button', { name: 'Export Excel (1 selected)' })
    ).toBeInTheDocument()

    await userEvent.selectOptions(
      screen.getByLabelText('Quote date'),
      '2026-12-08'
    )

    expect(
      await screen.findByRole('button', {
        name: 'Export Excel (current filter)',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('checkbox', { name: 'Select row m0 (星图)' })
    ).not.toBeChecked()
  })

  test('exporting selected rows sends their row keys', async () => {
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => 'blob:mock'),
      revokeObjectURL: vi.fn(),
    })
    exportMock.mockResolvedValue({
      blob: new Blob(['xlsx']),
      filename: 'quote.xlsx',
    })
    renderPage()

    await userEvent.click(
      await screen.findByRole('checkbox', { name: 'Select row m0 (星图)' })
    )
    await userEvent.click(
      screen.getByRole('checkbox', { name: 'Select row m1 (星图)' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Export Excel (2 selected)' })
    )

    expect(exportMock).toHaveBeenCalledWith({
      date: '2026-12-09',
      row_keys: ['astraflow|m0', 'astraflow|m1'],
      discounts: {},
    })
  })

  test('an upload failure opens the format dialog with the error', async () => {
    uploadMock.mockRejectedValue(new Error('file name must be UC<MMDD>.xlsx'))
    renderPage()

    const input = await screen.findByLabelText('Upload discount sheet')
    fireEvent.change(input, {
      target: { files: [new File(['x'], 'bad.xlsx')] },
    })

    expect(await screen.findByText('Discount sheet format')).toBeInTheDocument()
    expect(
      screen.getAllByText(/file name must be UC<MMDD>\.xlsx/).length
    ).toBeGreaterThan(0)
  })

  test('triggering a sync disables the sync button while polling', async () => {
    triggerMock.mockResolvedValue({
      success: true,
      message: '',
      data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
    })
    renderPage()

    await userEvent.click(
      await screen.findByRole('button', { name: 'Sync now' })
    )

    const syncing = await screen.findByRole('button', { name: 'Syncing…' })
    expect(syncing).toBeDisabled()
  })
})

test('a finished sync refreshes the quote and clears the polling state', async () => {
  metaMock
    .mockResolvedValueOnce({
      success: true,
      message: '',
      data: metaFor(['2026-12-09']),
    })
    .mockResolvedValue({
      success: true,
      message: '',
      data: metaWithSync({
        id: 11,
        task_id: 'task-1',
        status: 'succeeded',
        updated_at: 1000,
      }),
    })
  triggerMock.mockResolvedValue({
    success: true,
    message: '',
    data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
  })
  renderPage()

  await userEvent.click(await screen.findByRole('button', { name: 'Sync now' }))

  expect(
    await screen.findByRole('button', { name: 'Sync now' })
  ).toBeInTheDocument()
  await waitFor(() => expect(quoteMock).toHaveBeenCalledTimes(2))
})

test('a failed sync stops polling without refreshing the quote', async () => {
  metaMock
    .mockResolvedValueOnce({
      success: true,
      message: '',
      data: metaFor(['2026-12-09']),
    })
    .mockResolvedValue({
      success: true,
      message: '',
      data: metaWithSync({
        id: 11,
        task_id: 'task-1',
        status: 'failed',
        updated_at: 1000,
        error: 'upstream down',
      }),
    })
  triggerMock.mockResolvedValue({
    success: true,
    message: '',
    data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
  })
  renderPage()

  await userEvent.click(await screen.findByRole('button', { name: 'Sync now' }))

  expect(
    await screen.findByRole('button', { name: 'Sync now' })
  ).toBeInTheDocument()
  expect(quoteMock).toHaveBeenCalledTimes(1)
})

test('a newer sync task ends polling even when the tracked one was never observed', async () => {
  metaMock
    .mockResolvedValueOnce({
      success: true,
      message: '',
      data: metaFor(['2026-12-09']),
    })
    .mockResolvedValue({
      success: true,
      message: '',
      data: metaWithSync({
        id: 12,
        task_id: 'task-2',
        status: 'succeeded',
        updated_at: 1005,
      }),
    })
  triggerMock.mockResolvedValue({
    success: true,
    message: '',
    data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
  })
  renderPage()

  await userEvent.click(await screen.findByRole('button', { name: 'Sync now' }))

  expect(
    await screen.findByRole('button', { name: 'Sync now' })
  ).toBeInTheDocument()
  // The replaced path refreshes the quote once so the newer snapshot shows.
  await waitFor(() => expect(quoteMock).toHaveBeenCalledTimes(2))
})

test('a cached previous task in the same second does not stop polling', async () => {
  metaMock
    .mockResolvedValueOnce({
      success: true,
      message: '',
      data: metaWithSync({
        id: 9,
        task_id: 'task-old',
        status: 'succeeded',
        updated_at: 1000,
      }),
    })
    .mockResolvedValue({
      success: true,
      message: '',
      data: metaWithSync({
        id: 9,
        task_id: 'task-old',
        status: 'succeeded',
        updated_at: 1000,
      }),
    })
  triggerMock.mockResolvedValue({
    success: true,
    message: '',
    data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
  })
  renderPage()

  await userEvent.click(
    await screen.findByRole('button', { name: 'Sync now' })
  )

  // Meta still reports the older row (smaller id); the page must keep polling
  // instead of treating it as a replacement.
  await waitFor(() => expect(metaMock).toHaveBeenCalledTimes(2))
  expect(
    screen.getByRole('button', { name: 'Syncing…' })
  ).toBeDisabled()
})

test('loads the quote after the first sync publishes its snapshot dates', async () => {
  const emptyMeta = (): PriceSheetMeta => ({
    ...metaFor([]),
    today: '2026-12-09',
  })
  metaMock
    .mockResolvedValueOnce({ success: true, message: '', data: emptyMeta() })
    .mockResolvedValueOnce({
      success: true,
      message: '',
      data: {
        ...metaWithSync({
          id: 11,
          task_id: 'task-1',
          status: 'succeeded',
          updated_at: 1000,
        }),
        snapshot_dates: { astraflow: [], local: [] },
        today: '2026-12-09',
      },
    })
    .mockResolvedValue({
      success: true,
      message: '',
      data: metaWithSync({
        id: 11,
        task_id: 'task-1',
        status: 'succeeded',
        updated_at: 1000,
      }),
    })
  triggerMock.mockResolvedValue({
    success: true,
    message: '',
    data: { id: 11, task_id: 'task-1', created: true, updated_at: 1000 },
  })
  renderPage()

  expect(
    await screen.findByText('No price snapshot yet. Run a sync first.')
  ).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Sync now' }))

  await waitFor(() => expect(metaMock).toHaveBeenCalledTimes(3), {
    timeout: 5000,
  })
  await waitFor(() => expect(quoteMock).toHaveBeenCalled(), { timeout: 5000 })
  expect(await screen.findByText('m0')).toBeInTheDocument()
})
