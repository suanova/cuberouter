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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { MetadataSection, type MetadataSectionHandle } from '../metadata'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), put: vi.fn() } }))

const exact = {
  id: 5,
  model_name: 'chat-mini',
  name_rule: 0,
  status: 1,
  sync_official: 1,
  description: 'Current description',
}
const inherited = { ...exact, model_name: 'chat-', name_rule: 1 }
const read = vi.mocked(api.get)
const write = vi.mocked(api.put)
function response(
  model: typeof exact & { endpoints?: string } = exact,
  version = 'first'
) {
  return { data: { success: true, data: { model, version, shared_count: 3 } } }
}
function renderSection(
  detected?: string[],
  readOnly = false,
  name = 'chat-mini',
  initialChannelId = 7
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const ref = createRef<MetadataSectionHandle>()
  const onDirty = vi.fn()
  const onSaved = vi.fn()
  const onShared = vi.fn()
  const section = (channelId: number) => (
    <QueryClientProvider client={client}>
      <MetadataSection
        ref={ref}
        readOnly={readOnly}
        channelId={channelId}
        modelName={name}
        detected={detected}
        onDirty={onDirty}
        onState={vi.fn()}
        onShared={onShared}
        onSaved={onSaved}
      />
    </QueryClientProvider>
  )
  const { rerender } = render(section(initialChannelId))
  return {
    client,
    ref,
    onDirty,
    onSaved,
    onShared,
    user: userEvent.setup(),
    setChannel: (id: number) => rerender(section(id)),
  }
}
beforeEach(() => {
  read.mockReset()
  write.mockReset()
  read.mockImplementation(async (url: string) => {
    if (url === '/api/vendors/') {
      return { data: { success: true, data: { items: [], total: 0 } } }
    }
    if (url === '/api/models/resolve') return response()
    throw new Error(url)
  })
})

describe('Onboarding metadata', () => {
  test('detection on an inherited rule stages an exact override after the lookup arrives', async () => {
    read.mockResolvedValueOnce(response(inherited))
    const { ref } = renderSection(['jina-rerank', 'jina-rerank'])
    const field = await screen.findByRole('group', {
      name: 'Endpoint Configuration',
    })
    const endpoints = JSON.stringify(
      { 'jina-rerank': { path: '/v1/rerank', method: 'POST' } },
      null,
      2
    )
    await waitFor(() => expect(field).toHaveTextContent('Rerank'))
    expect(screen.getByRole('button', { name: 'Remove Rerank' })).toBeEnabled()
    expect(ref.current?.preview().join(' ')).toContain('Create exact metadata')
    expect(write).not.toHaveBeenCalled()
    write.mockResolvedValue(response(exact, 'second'))
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      expect.objectContaining({
        model_name: 'chat-mini',
        changes: { endpoints },
      }),
      expect.anything()
    )
  })
  test('an invalid stored configuration is preserved on detection', async () => {
    read.mockResolvedValueOnce(
      response({ ...exact, endpoints: 'invalid-json' })
    )
    const { ref } = renderSection(['openai'])
    expect(screen.queryByText('invalid-json')).toBeNull()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Invalid endpoint configuration'
    )
    expect(ref.current?.preview()).toEqual([])
  })
  test('an invalid endpoint can be reset to channel inference only on confirmed save', async () => {
    read.mockResolvedValueOnce(
      response({ ...exact, endpoints: 'broken-config' })
    )
    const { user, ref } = renderSection(['openai'])
    await user.click(
      await screen.findByRole('button', { name: 'Reset endpoints' })
    )
    await user.click(await screen.findByRole('button', { name: 'Cancel' }))
    expect(ref.current?.preview()).toEqual([])
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Invalid endpoint configuration'
    )
    await user.click(screen.getByRole('button', { name: 'Reset endpoints' }))
    await user.click(await screen.findByRole('button', { name: 'Confirm' }))
    expect(
      await screen.findByRole('button', { name: 'Add protocol' })
    ).toBeEnabled()
    expect(ref.current?.preview().join(' ')).toContain('Endpoint Configuration')
    expect(write).not.toHaveBeenCalled()
    write.mockResolvedValue(response(exact, 'second'))
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      expect.objectContaining({ changes: { endpoints: '' } }),
      expect.anything()
    )
  })

  test('read-only users can see inferred custom names but cannot modify them', async () => {
    read.mockResolvedValueOnce(response({ ...exact, endpoints: '["unknown"]' }))
    renderSection(undefined, true)
    const tags = await screen.findByRole('group', {
      name: 'Endpoint Configuration',
    })
    expect(tags).toHaveTextContent('unknown')
    expect(tags.querySelector('button')).toBeNull()
    expect(write).not.toHaveBeenCalled()
  })

  test('read-only users cannot reset a malformed endpoint list', async () => {
    read.mockResolvedValueOnce(response({ ...exact, endpoints: '[null]' }))
    renderSection(undefined, true)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Invalid endpoint configuration'
    )
    expect(screen.queryByRole('button', { name: 'Reset endpoints' })).toBeNull()
    expect(write).not.toHaveBeenCalled()
  })

  test('detection leaves an inferred custom protocol intact and asks for its missing path', async () => {
    read.mockResolvedValueOnce(
      response({ ...exact, endpoints: '["custom-name"]' })
    )
    const { ref } = renderSection(['gemini'])
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /Enter a path or remove it/
    )
    expect(
      screen.getByRole('button', { name: 'Edit custom-name' })
    ).toBeEnabled()
    expect(ref.current?.preview()).toEqual([])
    expect(write).not.toHaveBeenCalled()
  })

  test('only submits changed fields for the public name, including explicit zero', async () => {
    write.mockResolvedValue(response({ ...exact, sync_official: 0 }, 'second'))
    const { ref, onDirty, onSaved, onShared, user } = renderSection()
    const sync = await screen.findByRole('switch', { name: 'Official Sync' })
    expect(sync).toBeChecked()
    expect(onShared).toHaveBeenCalledWith(3)
    expect(screen.getByRole('button', { name: 'Add protocol' })).toBeEnabled()
    expect(ref.current?.preview()).toEqual([])
    await user.click(sync)
    expect(onDirty).toHaveBeenLastCalledWith(true)
    expect(ref.current?.preview().join(' ')).toContain('chat-mini')
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      {
        model_name: 'chat-mini',
        channel_id: 7,
        version: 'first',
        changes: { sync_official: 0 },
      },
      expect.anything()
    )
    expect(sync).not.toBeChecked()
    expect(onSaved).toHaveBeenCalledTimes(1)
    expect(onDirty).toHaveBeenLastCalledWith(false)
  })

  test('inherited fields stay read-only until an explicit exact override', async () => {
    read.mockResolvedValueOnce(response(inherited))
    write.mockResolvedValue(
      response({ ...exact, description: 'Individual' }, 'second')
    )
    const { ref, user } = renderSection()
    const field = await screen.findByRole('textbox', { name: 'Description' })
    expect(field).toBeDisabled()
    expect(screen.getByText(/Prefix Match/)).toHaveTextContent('chat-')
    await user.click(
      screen.getByRole('button', { name: 'Create exact metadata' })
    )
    expect(field).toBeEnabled()
    await user.clear(field)
    await user.type(field, 'Individual')
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      expect.objectContaining({
        model_name: 'chat-mini',
        changes: { description: 'Individual' },
      }),
      expect.anything()
    )
    expect(await screen.findByText('Exact Match')).toBeVisible()
  })

  test('removing and restoring a saved custom endpoint preserves its original definition', async () => {
    const stored = JSON.stringify({
      openai: '/company/chat',
      extra: { path: '/status', method: 'GET' },
    })
    read.mockResolvedValueOnce(response({ ...exact, endpoints: stored }))
    const { user, ref } = renderSection()
    await user.click(
      await screen.findByRole('button', { name: 'Remove Chat Completions' })
    )
    expect(ref.current?.preview().join(' ')).toContain('Endpoint Configuration')
    await user.click(screen.getByRole('button', { name: 'Add protocol' }))
    expect(screen.queryByRole('menuitem', { name: 'extra' })).toBeNull()
    await user.click(
      await screen.findByRole('menuitem', { name: 'Chat Completions' })
    )
    expect(screen.getByTitle('POST /company/chat')).toHaveTextContent(
      'Chat Completions'
    )
    expect(screen.getByTitle('GET /status')).toHaveTextContent('extra')
    expect(ref.current?.preview()).toEqual([])
    expect(write).not.toHaveBeenCalled()
  })

  test('a custom protocol is staged without exposing a JSON input', async () => {
    const { user, ref } = renderSection()
    await user.click(
      await screen.findByRole('button', { name: 'Add protocol' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Custom protocol' })
    )
    await user.type(
      await screen.findByRole('textbox', { name: 'Protocol name' }),
      'status-api'
    )
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Request method' }),
      'GET'
    )
    await user.type(screen.getByRole('textbox', { name: 'Path' }), 'status')
    const add = screen.getByRole('button', { name: 'Add' })
    expect(add).toBeDisabled()
    await user.clear(screen.getByRole('textbox', { name: 'Path' }))
    await user.type(screen.getByRole('textbox', { name: 'Path' }), '/status')
    await user.click(add)
    expect(await screen.findByTitle('GET /status')).toHaveTextContent(
      'status-api'
    )
    expect(
      screen.queryByRole('textbox', { name: 'Endpoint Configuration' })
    ).toBeNull()
    write.mockResolvedValue(response(exact, 'second'))
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      expect.objectContaining({
        changes: {
          endpoints: JSON.stringify(
            { 'status-api': { path: '/status', method: 'GET' } },
            null,
            2
          ),
        },
      }),
      expect.anything()
    )
  })

  test('removing the last saved tag clears explicit endpoints', async () => {
    read.mockResolvedValueOnce(
      response({ ...exact, endpoints: '{"gemini":"/custom"}' })
    )
    const { user, ref } = renderSection()
    await user.click(
      await screen.findByRole('button', { name: 'Remove Gemini' })
    )
    expect(screen.getByText(/With no protocols selected/)).toBeVisible()
    write.mockResolvedValue(response(exact, 'second'))
    await act(async () => {
      await ref.current?.save()
    })
    expect(write).toHaveBeenCalledWith(
      '/api/models/resolve',
      expect.objectContaining({ changes: { endpoints: '' } }),
      expect.anything()
    )
  })

  test('a stale draft remains visible until explicitly discarded and reloaded', async () => {
    write.mockRejectedValue({
      isAxiosError: true,
      response: { status: 409 },
    })
    const { ref, user, onSaved } = renderSection()
    const field = await screen.findByRole('textbox', { name: 'Description' })
    await user.clear(field)
    await user.type(field, 'Draft')
    await act(async () => {
      await expect(ref.current?.save()).rejects.toThrow(/Reload/)
    })
    expect(field).toHaveValue('Draft')
    expect(onSaved).not.toHaveBeenCalled()
    read.mockResolvedValueOnce(
      response({ ...exact, description: 'Other administrator' }, 'second')
    )
    await user.click(
      screen.getByRole('button', { name: 'Discard draft and reload' })
    )
    await waitFor(() => expect(field).toHaveValue('Other administrator'))
    expect(ref.current?.preview()).toEqual([])
  })

  test('conflicting exact records require resolution before editing', async () => {
    read.mockRejectedValueOnce({
      isAxiosError: true,
      response: { status: 409, data: { code: 'duplicate_model_metadata' } },
    })
    renderSection()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /Multiple exact metadata entries/
    )
    expect(screen.queryByRole('textbox', { name: 'Description' })).toBeNull()
  })

  test('a failed lookup offers retry without exposing an empty form', async () => {
    read.mockRejectedValueOnce(new Error('Offline'))
    const { user } = renderSection()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Failed to load model metadata'
    )
    expect(screen.queryByRole('textbox', { name: 'Description' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(
      await screen.findByRole('textbox', { name: 'Description' })
    ).toHaveValue('Current description')
  })
})

test('a 129-character name explains the metadata limit before editing or probing the resolver', async () => {
  renderSection(undefined, false, '界'.repeat(129))
  expect(await screen.findByRole('alert')).toHaveTextContent(/128/)
  expect(screen.queryByRole('textbox', { name: 'Description' })).toBeNull()
  expect(read).not.toHaveBeenCalled()
})

test('the 128-character metadata limit counts Unicode code points', async () => {
  renderSection(undefined, false, '🌿'.repeat(128))
  expect(
    await screen.findByRole('textbox', { name: 'Description' })
  ).toBeEnabled()
})

test('a matching remote description becomes clean while an unrelated local edit survives subsequent updates', async () => {
  const { client, ref, user } = renderSection()
  const field = await screen.findByRole('textbox', { name: 'Description' })
  const icon = screen.getByRole('textbox', { name: 'Icon' })
  await user.clear(field)
  await user.type(field, 'Shared')
  await user.type(icon, 'OpenAI')
  const queryKey = ['channel-model-metadata', 'chat-mini', 7]
  for (const value of ['Shared', 'Newer']) {
    read.mockResolvedValueOnce(
      response({ ...exact, description: value }, value)
    )
    await act(async () => {
      await client.invalidateQueries({ queryKey })
    })
    await waitFor(() => expect(field).toHaveValue(value))
    expect(icon).toHaveValue('OpenAI')
    expect(
      screen.queryByRole('button', { name: 'Discard draft and reload' })
    ).toBeNull()
  }
  write.mockResolvedValue(response({ ...exact, description: 'Newer' }, 'saved'))
  await act(async () => {
    await ref.current?.save()
  })
  expect(write).toHaveBeenCalledWith(
    '/api/models/resolve',
    expect.objectContaining({ version: 'Newer', changes: { icon: 'OpenAI' } }),
    expect.anything()
  )
})

test.each(['mine', 'newer'])(
  'an older cross-tab read cannot roll back a successful write, latest value %s',
  async (latest) => {
    const { client, ref, user, onSaved } = renderSection()
    const field = await screen.findByRole('textbox', { name: 'Description' })
    await user.clear(field)
    await user.type(field, 'mine')
    const queryKey = ['channel-model-metadata', 'chat-mini', 7]
    let finishWrite!: () => void
    const pendingWrite = new Promise<void>((resolve) => {
      finishWrite = resolve
    })
    write.mockImplementationOnce(async () => {
      await pendingWrite
      return response({ ...exact, description: 'mine' }, 'mine')
    })
    let save: Promise<void> | undefined
    act(() => {
      save = ref.current?.save()
    })
    await waitFor(() => expect(write).toHaveBeenCalledTimes(1))
    let finishRead!: () => void
    const pendingRead = new Promise<void>((resolve) => {
      finishRead = resolve
    })
    read.mockImplementationOnce(async () => {
      await pendingRead
      return response()
    })
    read.mockResolvedValue(response({ ...exact, description: latest }, latest))
    const refresh = client.invalidateQueries({ queryKey })
    await waitFor(() => expect(client.isFetching({ queryKey })).toBe(1))
    await act(async () => {
      finishWrite()
      await save
    })
    expect(onSaved).toHaveBeenCalledTimes(1)
    await act(async () => {
      finishRead()
      await refresh
    })
    await waitFor(() => expect(client.isFetching({ queryKey })).toBe(0))
    await waitFor(() => expect(field).toHaveValue(latest))
    expect(client.getQueryData(queryKey)).toMatchObject({ version: latest })
    expect(ref.current?.preview()).toEqual([])
  }
)

test('a delayed write acknowledgement never restores the older snapshot after another tab saves', async () => {
  const { client, ref, user, onSaved } = renderSection()
  const field = await screen.findByRole('textbox', { name: 'Description' })
  await user.clear(field)
  await user.type(field, 'mine')
  const key = ['channel-model-metadata', 'chat-mini', 7]
  const newer = response({ ...exact, description: 'other' }, 'remote')
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  write.mockImplementationOnce(async () => {
    await pending
    return response({ ...exact, description: 'mine' }, 'my-save')
  })
  let save: Promise<void> | undefined
  act(() => {
    save = ref.current?.save()
  })
  await waitFor(() => expect(write).toHaveBeenCalledTimes(1))
  read.mockResolvedValue(newer)
  await act(async () => {
    await client.invalidateQueries({ queryKey: key })
  })
  expect(
    await screen.findByRole('button', { name: 'Discard draft and reload' })
  ).toBeVisible()
  await act(async () => {
    release()
    await expect(save).rejects.toThrow(/Reload/)
  })
  expect(onSaved).not.toHaveBeenCalled()
  expect(client.getQueryData(key)).toMatchObject({ version: 'remote' })
  expect(field).toHaveValue('mine')
  await user.click(
    screen.getByRole('button', { name: 'Discard draft and reload' })
  )
  await waitFor(() => expect(field).toHaveValue('other'))
})

test('assigning a newly created channel ID keeps the draft when metadata refresh fails', async () => {
  const { ref, setChannel, user } = renderSection(
    undefined,
    false,
    'chat-mini',
    0
  )
  const field = await screen.findByRole('textbox', { name: 'Description' })
  await user.clear(field)
  await user.type(field, 'Draft')
  read.mockRejectedValueOnce(new Error('Offline'))
  setChannel(18)
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Failed to load model metadata'
  )
  expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
    'Draft'
  )
  await act(async () => {
    await expect(ref.current?.save()).rejects.toThrow()
  })
  expect(write).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
  expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
    'Draft'
  )
  write.mockResolvedValue(response({ ...exact, description: 'Draft' }, 'saved'))
  await act(async () => {
    await ref.current?.save()
  })
  expect(write).toHaveBeenCalledWith(
    '/api/models/resolve',
    expect.objectContaining({
      channel_id: 18,
      changes: { description: 'Draft' },
    }),
    expect.anything()
  )
})
