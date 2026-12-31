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
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { beforeEach, expect, test, vi } from 'vitest'

import { protocolLabel } from '@/features/models/lib/endpoints'
import { api } from '@/lib/api'

import { ModelMutateDrawer } from '../model-mutate-drawer'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn() },
}))
vi.mock('@/features/system-settings/models/model-pricing-sheet', () => ({
  ModelPricingSheet: () => null,
}))

function renderDrawer(
  endpoints?: string,
  detail?: (allowFresh: boolean) => Promise<unknown>,
  nameRule = 0
) {
  const model = {
    id: 42,
    version: 'current',
    model_name: 'chat-mini',
    name_rule: nameRule,
    status: 1,
    sync_official: 1,
    created_time: 0,
    updated_time: 0,
    endpoints,
  }
  vi.mocked(api.get).mockImplementation(async (url: string, config) => {
    if (detail && url === '/api/models/42') {
      const data = await detail(Boolean(config?.disableDuplicate))
      return { data: { success: true, data } }
    }
    const results: Record<string, unknown> = {
      '/api/models/42': model,
      '/api/vendors/': { items: [] },
    }
    const data = results[url] ?? []
    return { data: { success: true, data } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelMutateDrawer
        open
        onOpenChange={vi.fn()}
        currentRow={endpoints === undefined ? null : model}
      />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.put).mockResolvedValue({ data: { success: true } })
  vi.mocked(api.post).mockResolvedValue({ data: { success: true } })
})

test('remote tags update while editing another field and never overwrite conflicting tag edits', async () => {
  const user = renderDrawer('{"gemini":"/gemini"}')
  await screen.findByRole('button', { name: 'Remove Gemini' })
  const field = await screen.findByRole('textbox', { name: 'Description' })
  fireEvent.change(field, { target: { value: 'Draft' } })
  function remoteUpdate(endpoints: string) {
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 42,
          version: 'current',
          model_name: 'chat-mini',
          status: 1,
          sync_official: 1,
          endpoints,
        },
      },
    })
    window.dispatchEvent(
      new StorageEvent('storage', {
        key: 'cuberouter:model-metadata-saved',
        newValue: 'chat-mini',
      })
    )
  }
  remoteUpdate('{"openai":"/chat"}')
  const remove = await screen.findByRole('button', {
    name: 'Remove Chat Completions',
  })
  expect(field).toHaveValue('Draft')
  expect(screen.queryByRole('button', { name: 'Remove Gemini' })).toBeNull()
  await user.click(remove)
  remoteUpdate('{"anthropic":"/messages"}')
  const discard = await screen.findByRole('button', {
    name: 'Discard draft and reload',
  })
  expect(screen.getByRole('button', { name: 'Update Model' })).toBeDisabled()
  expect(
    screen.queryByRole('button', { name: 'Remove Anthropic Messages' })
  ).toBeNull()
  await user.click(discard)
  expect(
    await screen.findByRole('button', { name: 'Remove Anthropic Messages' })
  ).toBeVisible()
  expect(field).toHaveValue('Draft')
  expect(api.put).not.toHaveBeenCalled()
})

test('editing inferred protocols saves only the final selection as explicit routes', async () => {
  const user = renderDrawer('["openai","gemini"]')
  await user.click(await screen.findByRole('button', { name: 'Remove Gemini' }))
  await user.click(screen.getByRole('button', { name: 'Add protocol' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Responses' }))
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
  expect(
    JSON.parse(
      (vi.mocked(api.put).mock.calls[0][1] as { endpoints: string }).endpoints
    )
  ).toEqual({
    openai: { path: '/v1/chat/completions', method: 'POST' },
    'openai-response': { path: '/v1/responses', method: 'POST' },
  })
})

test('restoring inferred tags keeps channel inference on save', async () => {
  const user = renderDrawer('["openai"]')
  await user.click(
    await screen.findByRole('button', { name: 'Remove Chat Completions' })
  )
  await user.click(screen.getByRole('button', { name: 'Add protocol' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Chat Completions' })
  )
  expect(await screen.findByText('Inferred')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({ id: 42, endpoints: '' }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('adding a custom protocol does not submit the new model until Save', async () => {
  const user = renderDrawer()
  await user.type(
    await screen.findByPlaceholderText('gpt-4, claude-3-opus, etc.'),
    'chat-new'
  )
  await user.click(screen.getByRole('button', { name: 'Add protocol' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Custom protocol' })
  )
  await user.type(
    await screen.findByRole('textbox', { name: 'Protocol name' }),
    'extra'
  )
  await user.type(screen.getByRole('textbox', { name: 'Path' }), '/custom')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByTitle('POST /custom')).toHaveTextContent('extra')
  expect(api.post).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
  expect(
    JSON.parse(
      (vi.mocked(api.post).mock.calls[0][1] as { endpoints: string }).endpoints
    )
  ).toEqual({
    extra: { path: '/custom', method: 'POST' },
  })
})

test('recovering unsupported endpoints lets the user choose tags before saving the model', async () => {
  const user = renderDrawer('{"legacy":true}')
  await user.click(
    await screen.findByRole('button', { name: 'Reset endpoints' })
  )
  expect(await screen.findByRole('alertdialog')).toHaveAccessibleName(
    'Reset endpoint configuration?'
  )
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await user.click(await screen.findByRole('button', { name: 'Add protocol' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Responses' }))
  expect(api.put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() => expect(api.put).toHaveBeenCalledOnce())
  expect(
    JSON.parse(
      (vi.mocked(api.put).mock.calls[0][1] as { endpoints: string }).endpoints
    )
  ).toEqual({ 'openai-response': { path: '/v1/responses', method: 'POST' } })
})

test('a failed cross-tab detail refresh blocks full updates until retry merges the latest endpoints', async () => {
  const user = renderDrawer('{"gemini":"/gemini"}')
  await screen.findByRole('button', { name: 'Remove Gemini' })
  const description = screen.getByRole('textbox', { name: 'Description' })
  const submit = screen.getByRole('button', { name: 'Update Model' })
  fireEvent.change(description, { target: { value: 'Local note' } })
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  vi.mocked(api.get).mockImplementationOnce(async () => {
    await pending
    throw new Error('offline')
  })
  window.dispatchEvent(
    new StorageEvent('storage', {
      key: 'cuberouter:model-metadata-saved',
      newValue: 'chat-mini',
    })
  )
  // A click queued before React shows the loading state must also be safe.
  fireEvent.click(submit)
  await waitFor(() => expect(submit).toBeDisabled())
  expect(api.put).not.toHaveBeenCalled()
  expect(description).toHaveValue('Local note')
  release()
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(submit).toBeDisabled()
  expect(description).toHaveValue('Local note')
  await user.click(submit)
  expect(api.put).not.toHaveBeenCalled()
  const endpoints = '{"openai":"/chat"}'
  vi.mocked(api.get).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        id: 42,
        version: 'current',
        model_name: 'chat-mini',
        name_rule: 0,
        status: 1,
        sync_official: 1,
        endpoints,
      },
    },
  })
  await user.click(retry)
  await screen.findByRole('button', { name: 'Remove Chat Completions' })
  expect(description).toHaveValue('Local note')
  expect(submit).toBeEnabled()
  await user.click(submit)
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({ id: 42, description: 'Local note', endpoints }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('overlapping description updates require resolution without discarding independent icon edits', async () => {
  const user = renderDrawer('{}')
  const description = await screen.findByRole('textbox', {
    name: 'Description',
  })
  await screen.findByDisplayValue('chat-mini')
  const icon = screen.getByRole('textbox', { name: 'Icon' })
  fireEvent.change(description, { target: { value: 'draft' } })
  fireEvent.change(icon, { target: { value: 'my-icon' } })
  vi.mocked(api.get).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        id: 42,
        version: 'current',
        model_name: 'chat-mini',
        description: 'remote',
        name_rule: 0,
        status: 1,
        sync_official: 1,
        endpoints: '{}',
      },
    },
  })
  window.dispatchEvent(
    new StorageEvent('storage', {
      key: 'cuberouter:model-metadata-saved',
      newValue: 'chat-mini',
    })
  )
  const discard = await screen.findByRole('button', {
    name: 'Discard draft and reload',
  })
  expect(screen.getByRole('button', { name: 'Update Model' })).toBeDisabled()
  expect(description).toHaveValue('draft')
  await user.click(discard)
  expect(description).toHaveValue('remote')
  expect(icon).toHaveValue('my-icon')
  expect(screen.getByRole('button', { name: 'Update Model' })).toBeEnabled()
})

test('switching a refreshed rule back to exact match notifies all model names', async () => {
  const user = renderDrawer('{}')
  await screen.findByDisplayValue('chat-mini')
  const storage = vi.spyOn(Storage.prototype, 'setItem')
  try {
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 42,
          version: 'current',
          model_name: 'chat-mini',
          name_rule: 1,
          status: 1,
          sync_official: 1,
          endpoints: '{}',
        },
      },
    })
    window.dispatchEvent(
      new StorageEvent('storage', {
        key: 'cuberouter:model-metadata-saved',
        newValue: 'chat-mini',
      })
    )
    await waitFor(() =>
      expect(screen.getByRole('radio', { name: 'Prefix Match' })).toBeChecked()
    )
    await user.click(screen.getByRole('radio', { name: 'Exact Match' }))
    await user.click(screen.getByRole('button', { name: 'Update Model' }))
    await waitFor(() =>
      expect(storage).toHaveBeenCalledWith(
        'cuberouter:model-metadata-saved',
        ''
      )
    )
  } finally {
    storage.mockRestore()
  }
})

test('a duplicate custom protocol identifies the invalid control and clears its error when renamed', async () => {
  const user = renderDrawer('{"extra":"/custom"}')
  await screen.findByTitle('POST /custom')
  await user.click(screen.getByRole('button', { name: 'Add protocol' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Custom protocol' })
  )
  const input = await screen.findByRole('textbox', { name: 'Protocol name' })
  fireEvent.change(screen.getByRole('textbox', { name: 'Path' }), {
    target: { value: '/other' },
  })
  fireEvent.change(input, { target: { value: 'extra' } })
  expect(input).toBeInvalid()
  expect(input).toHaveAccessibleDescription(
    'This protocol is already selected.'
  )
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  fireEvent.change(input, { target: { value: 'different' } })
  expect(input).toBeValid()
  expect(input).not.toHaveAttribute('aria-describedby')
  expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled()
})

test('only built-in protocol labels use translations', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'zh',
    resources: { zh: { translation: { Images: '图片', custom: 'unchanged' } } },
  })
  expect(protocolLabel('image-generation', i18n.t)).toBe('图片')
  expect(protocolLabel('custom', i18n.t)).toBe('custom')
})

function announceMetadataSave() {
  window.dispatchEvent(
    new StorageEvent('storage', {
      key: 'cuberouter:model-metadata-saved',
      newValue: 'chat-mini',
    })
  )
}

test('a remote update matching the draft clears its dirty flag before a later change', async () => {
  const remote = {
    id: 42,
    version: 'current',
    model_name: 'chat-mini',
    description: 'original',
    status: 1,
    sync_official: 1,
    endpoints: '{}',
  }
  renderDrawer('{}', async () => ({ ...remote }))
  const description = await screen.findByDisplayValue('original')
  const icon = screen.getByRole('textbox', { name: 'Icon' })
  fireEvent.change(description, { target: { value: 'shared' } })
  fireEvent.change(icon, { target: { value: 'local-icon' } })
  remote.description = 'shared'
  remote.endpoints = '{"gemini":"/gemini"}'
  announceMetadataSave()
  await screen.findByRole('button', { name: 'Remove Gemini' })
  remote.description = 'newer'
  remote.endpoints = '{"openai":"/chat"}'
  announceMetadataSave()
  await screen.findByRole('button', { name: 'Remove Chat Completions' })
  expect(description).toHaveValue('newer')
  expect(icon).toHaveValue('local-icon')
  expect(screen.getByRole('button', { name: 'Update Model' })).toBeEnabled()
})

test('an initial detail read cannot replace tags saved by another tab while loading', async () => {
  const remote = {
    id: 42,
    version: 'current',
    model_name: 'chat-mini',
    status: 1,
    sync_official: 1,
    endpoints: '{"openai":"/chat"}',
  }
  let release!: () => void
  const stale = new Promise<void>((resolve) => {
    release = resolve
  }).then(() => ({ ...remote, endpoints: '{"gemini":"/old"}' }))
  let started = false
  const user = renderDrawer('{}', async (allowFresh) => {
    // Model a delayed first response, including the HTTP client's URL deduplication.
    if (started && allowFresh) return remote
    started = true
    return stale
  })
  await waitFor(() => expect(started).toBe(true))
  announceMetadataSave()
  await act(async () => {
    release()
    await stale
  })
  await screen.findByRole('button', { name: 'Remove Chat Completions' })
  expect(screen.queryByRole('button', { name: 'Remove Gemini' })).toBeNull()
  const description = screen.getByRole('textbox', { name: 'Description' })
  fireEvent.change(description, { target: { value: 'local note' } })
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({
        endpoints: remote.endpoints,
        description: 'local note',
      }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('editing a prefix rule description preserves custom endpoint inference', async () => {
  const user = renderDrawer('["openai","custom-x"]', undefined, 1)
  await screen.findByDisplayValue('chat-mini')
  const description = screen.getByRole('textbox', { name: 'Description' })
  fireEvent.change(description, { target: { value: 'note' } })
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/models/',
      expect.objectContaining({
        name_rule: 1,
        endpoints: '',
        description: 'note',
      }),
      expect.objectContaining({ skipErrorHandler: true })
    )
  )
})

test('editing inferred custom tags requires a path or explicit removal for each unknown protocol', async () => {
  const user = renderDrawer('["openai","custom-x","custom-y"]', undefined, 1)
  await screen.findByRole('button', { name: 'Remove custom-x' })
  expect(screen.getByText('Inferred')).toBeVisible()
  expect(screen.getByText('custom-x')).toBeVisible()
  expect(screen.getByText('custom-y')).toBeVisible()
  await user.click(
    screen.getByRole('button', { name: 'Remove Chat Completions' })
  )
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(screen.getByText('custom-x')).toBeVisible()
  await user.click(
    screen.getByRole('button', { name: 'Remove Chat Completions' })
  )
  const path = await screen.findByRole('textbox', { name: 'Path' })
  expect(path).toHaveValue('')
  await user.type(path, '/real-x')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await user.click(
    await screen.findByRole('button', { name: 'Remove custom-y' })
  )
  expect(await screen.findByTitle('POST /real-x')).toHaveTextContent('custom-x')
  expect(api.put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() => expect(api.put).toHaveBeenCalledOnce())
  expect(
    JSON.parse(
      (vi.mocked(api.put).mock.calls[0][1] as { endpoints: string }).endpoints
    )
  ).toEqual({
    'custom-x': { path: '/real-x', method: 'POST' },
  })
})

test('clicking a custom inferred tag opens the selected path without replacing its name', async () => {
  const user = renderDrawer('["openai","my-path"]', undefined, 3)
  await user.click(await screen.findByRole('button', { name: 'Edit my-path' }))
  const name = screen.getByRole('textbox', { name: 'Protocol name' })
  expect(name).toHaveValue('my-path')
  expect(name).toHaveAttribute('readonly')
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  await user.type(screen.getByRole('textbox', { name: 'Path' }), '/specific')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await user.click(screen.getByRole('button', { name: 'Update Model' }))
  await waitFor(() => expect(api.put).toHaveBeenCalledOnce())
  expect(
    JSON.parse(
      (vi.mocked(api.put).mock.calls[0][1] as { endpoints: string }).endpoints
    )
  ).toEqual({
    openai: { path: '/v1/chat/completions', method: 'POST' },
    'my-path': { path: '/specific', method: 'POST' },
  })
})
