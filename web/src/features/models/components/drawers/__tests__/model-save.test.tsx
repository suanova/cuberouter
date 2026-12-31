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
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ModelMutateDrawer } from '../model-mutate-drawer'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), put: vi.fn() } }))
vi.mock('@/features/pricing/hooks/use-pricing-data', () => ({
  usePricingData: () => ({ models: [] }),
}))

const previousUser = useAuthStore.getState().auth.user
const model = {
  id: 12,
  version: 'loaded',
  model_name: 'sample',
  name_rule: 0,
  status: 1,
  sync_official: 1,
  created_time: 0,
  updated_time: 0,
}
const snapshot = {
  name: 'sample',
  version: 'v1',
  billingKey: 'sample',
  values: { ModelRatio: 1 },
}
const pricingPath = '/api/option/model-pricing'

function openDrawer({
  root = false,
  locked = false,
  fail = '',
  prices = snapshot.values as Record<string, unknown>,
} = {}) {
  useAuthStore.getState().auth.setUser({
    id: 5,
    username: 'editor',
    role: root ? ROLE.SUPER_ADMIN : ROLE.ADMIN,
  })
  let first = true
  vi.mocked(api.get).mockImplementation(async (url: string) => {
    if (url === '/api/models/12' && first && fail) {
      first = false
      if (fail === 'offline') throw new Error(fail)
      if (fail === 'unversioned') {
        return { data: { success: true, data: { ...model, version: '' } } }
      }
      return { data: { success: fail === 'missing' } }
    }
    const result =
      url === pricingPath
        ? { ...snapshot, values: prices }
        : { ...model, name_locked: locked }
    return {
      data: {
        success: true,
        data: url === '/api/vendors/' ? { items: [] } : result,
      },
    }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const close = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <ModelMutateDrawer open onOpenChange={close} currentRow={model} />
    </QueryClientProvider>
  )
  return close
}

afterEach(() => {
  useAuthStore.getState().auth.setUser(previousUser)
  vi.resetAllMocks()
})

test.each(['offline', 'business', 'missing', 'unversioned'])(
  'detail failure (%s) blocks saving and retry restores the model',
  async (fail) => {
    openDrawer({ fail })
    const retry = await screen.findByRole('button', { name: 'Retry' })
    expect(screen.getByRole('button', { name: 'Update Model' })).toBeDisabled()
    fireEvent.click(retry)
    expect(await screen.findByDisplayValue('sample')).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Update Model' })).toBeEnabled()
  }
)

test('a bound name and its match rule are protected while description edits remain available', async () => {
  openDrawer({ locked: true })
  expect(await screen.findByDisplayValue('sample')).toHaveAttribute('readonly')
  expect(
    screen
      .getAllByRole('radio')
      .every(
        (item) =>
          item.hasAttribute('disabled') ||
          item.getAttribute('aria-disabled') === 'true'
      )
  ).toBe(true)
  expect(screen.getByRole('textbox', { name: 'Description' })).toBeEnabled()
})

test('an unbound rename only submits metadata and never migrates pricing maps', async () => {
  vi.mocked(api.put).mockResolvedValue({ data: { success: true } })
  const close = openDrawer({ root: true })
  fireEvent.change(await screen.findByDisplayValue('sample'), {
    target: { value: 'renamed' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() => expect(close).toHaveBeenCalledWith(false))
  expect(api.put).toHaveBeenCalledTimes(1)
  expect(api.put).toHaveBeenCalledWith(
    '/api/models/',
    expect.objectContaining({ model_name: 'renamed' }),
    expect.objectContaining({ skipErrorHandler: true })
  )
})

test('a stale full save preserves the draft, reloads the latest model and uses its version only on explicit retry', async () => {
  const close = openDrawer()
  const description = await screen.findByRole('textbox', {
    name: 'Description',
  })
  await screen.findByDisplayValue('sample')
  fireEvent.change(description, { target: { value: 'my note' } })
  vi.mocked(api.put)
    .mockRejectedValueOnce({
      isAxiosError: true,
      response: { status: 409, data: { reason: 'model_metadata_conflict' } },
    })
    .mockResolvedValueOnce({ data: { success: true } })
  vi.mocked(api.get).mockResolvedValueOnce({
    data: {
      success: true,
      data: { ...model, version: 'after', endpoints: '{"gemini":"/new"}' },
    },
  })
  const submit = screen.getByRole('button', { name: 'Update Model' })
  fireEvent.click(submit)
  await screen.findByRole('button', { name: 'Remove Gemini' })
  expect(description).toHaveValue('my note')
  expect(api.put).toHaveBeenCalledTimes(1)
  expect(vi.mocked(api.put).mock.calls[0][1]).toMatchObject({
    version: 'loaded',
  })
  expect(close).not.toHaveBeenCalled()
  await waitFor(() => expect(submit).toBeEnabled())
  fireEvent.click(submit)
  await waitFor(() => expect(close).toHaveBeenCalledWith(false))
  expect(vi.mocked(api.put).mock.calls[1][1]).toMatchObject({
    description: 'my note',
    version: 'after',
    endpoints: '{"gemini":"/new"}',
  })
})

test('a concurrent binding rejects rename without closing or discarding edits', async () => {
  vi.mocked(api.put).mockRejectedValue({
    isAxiosError: true,
    response: { status: 409, data: { reason: 'model_name_in_use' } },
  })
  const close = openDrawer()
  fireEvent.change(await screen.findByDisplayValue('sample'), {
    target: { value: 'taken' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Update Model' }))
  expect(
    await screen.findByText(/A model with channels or pricing/)
  ).toBeVisible()
  expect(screen.getByDisplayValue('taken')).toBeVisible()
  expect(close).not.toHaveBeenCalled()
})

async function editPrice() {
  openDrawer({ root: true })
  fireEvent.click(await screen.findByRole('button', { name: 'Edit pricing' }))
  fireEvent.click(await screen.findByRole('tab', { name: 'Per-request' }))
  fireEvent.change(screen.getByPlaceholderText('0.01'), {
    target: { value: '0' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save model prices' }))
}

test('switching to a free request price submits one versioned model update, without global options', async () => {
  vi.mocked(api.put).mockResolvedValue({
    data: {
      success: true,
      data: { ...snapshot, version: 'v2', values: { ModelPrice: 0 } },
    },
  })
  await editPrice()
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      pricingPath,
      { name: 'sample', version: 'v1', values: { ModelPrice: 0 } },
      expect.anything()
    )
  )
  expect(api.put).toHaveBeenCalledTimes(1)
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).not.toContain(
    '/api/option/'
  )
})

test('a stale pricing version preserves the draft until the operator discards and reloads', async () => {
  vi.mocked(api.put).mockRejectedValue({
    isAxiosError: true,
    response: { status: 409 },
  })
  await editPrice()
  const reload = await screen.findByRole('button', {
    name: 'Discard pricing draft and reload',
  })
  expect(screen.getByPlaceholderText('0.01')).toHaveValue('0')
  fireEvent.click(reload)
  await waitFor(() =>
    expect(
      screen.queryByRole('button', { name: 'Discard pricing draft and reload' })
    ).toBeNull()
  )
  expect(api.put).toHaveBeenCalledTimes(1)
})

test('media price replacement needs confirmation and cancellation keeps the unsaved price', async () => {
  const incoming = { ModelPrice: 0 }
  vi.mocked(api.put).mockResolvedValue({
    data: {
      success: true,
      data: { ...snapshot, version: 'v2', values: incoming },
    },
  })
  openDrawer({
    root: true,
    prices: {
      VideoPrice: {
        rows: [
          { resolution: '1080p', normal_price: 0.75, off_peak_price: 0.375 },
        ],
      },
      ImagePrice: { rows: [{ tier: 'fast', price: 0.25 }] },
    },
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Edit pricing' }))
  fireEvent.click(await screen.findByRole('tab', { name: 'Per-request' }))
  fireEvent.change(screen.getByPlaceholderText('0.01'), {
    target: { value: '0' },
  })
  const save = () =>
    fireEvent.click(screen.getByRole('button', { name: 'Save model prices' }))
  save()
  const warning = await screen.findByRole('alertdialog')
  expect(warning).toHaveTextContent('Video pricing')
  expect(warning).toHaveTextContent('Price per image')
  expect(warning).toHaveTextContent('sample')
  expect(api.put).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(screen.getByPlaceholderText('0.01')).toHaveValue('0')
  expect(api.put).not.toHaveBeenCalled()
  save()
  fireEvent.click(await screen.findByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      pricingPath,
      { name: 'sample', version: 'v1', values: incoming },
      expect.anything()
    )
  )
  expect(api.put).toHaveBeenCalledTimes(1)
})
