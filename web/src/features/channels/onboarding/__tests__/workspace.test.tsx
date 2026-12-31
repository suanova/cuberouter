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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ChannelsProvider } from '../../components/channels-provider'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../lib/advanced-custom'
import { channelSchema, type Channel } from '../../types'
import { OnboardingWorkspace } from '../workspace'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('@/lib/lobe-icon', () => ({ getLobeIcon: () => null }))
vi.mock('@/lib/api', () => ({
  api,
  getStatus: async () => null,
  get2FAStatus: async () => null,
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
  useBlocker: () => ({ status: 'idle' }),
}))

const pricingPath = '/api/option/model-pricing'
const metadataPath = '/api/models/resolve'
const channelPath = '/api/channel/'
const initialUser = useAuthStore.getState().auth.user

function workspace(
  access: 'write' | 'read' | 'root' | 'operator' = 'write',
  endpoints = '',
  overrides: Partial<Channel> = {},
  create = false
) {
  useAuthStore.getState().auth.setUser({
    id: 15,
    username: 'operator',
    role: access === 'root' ? ROLE.SUPER_ADMIN : ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        model_metadata: { write: access === 'write' },
        channel: {
          read: true,
          write: access !== 'read',
          operate: access !== 'read',
        },
      },
    },
  })
  const channel = channelSchema.parse({
    id: 42,
    type: 1,
    status: 1,
    name: 'Live channel',
    models: 'chat-one,chat-two',
    model_mapping: '{"chat-one":"vendor-old","chat-two":"vendor-two"}',
    group: 'default',
    key: '',
    created_time: 1,
    test_time: 1,
    response_time: 10,
    balance_updated_time: 1,
    setting: '{"force_format":true}',
    settings: '{"allow_service_tier":true}',
    ...overrides,
  })
  let metadataVersion = 'original'
  let live = channel
  let failReadAfterWrite = false
  let concurrentMapping: string | undefined
  api.get.mockImplementation(
    async (
      path: string,
      config?: { params?: { model_name?: string; model?: string } }
    ) => {
      if (path === channelPath + channel.id) {
        return { data: { success: true, data: live } }
      }
      if (path === '/api/user/passkey') {
        return { data: { success: true, data: { enabled: false } } }
      }
      if (path === '/api/group/') {
        return { data: { success: true, data: ['default'] } }
      }
      if (path === '/api/channel/models' || path === '/api/prefill_group') {
        return { data: { success: true, data: [] } }
      }
      if (path === '/api/vendors/') {
        return { data: { success: true, data: { total: 0, items: [] } } }
      }
      if (path === metadataPath) {
        const name = config?.params?.model_name
        return {
          data: {
            success: true,
            data: {
              version: metadataVersion,
              shared_count: 2,
              model: {
                id: name === 'chat-one' ? 1 : 2,
                model_name: name,
                name_rule: 0,
                status: 1,
                sync_official: 1,
                description: `About ${name}`,
                endpoints,
              },
            },
          },
        }
      }
      if (path === pricingPath) {
        const name = config?.params?.model
        return {
          data: {
            success: true,
            data: {
              name,
              billingKey: name,
              values: { ModelPrice: 2 },
              version: 'price-version',
            },
          },
        }
      }
      if (path === '/api/pricing') {
        return { data: { success: true, data: { pricings: [], vendors: [] } } }
      }
      throw new Error(path)
    }
  )
  api.put.mockImplementation(
    async (path: string, payload: Record<string, unknown>) => {
      if (path === channelPath) {
        live = channelSchema.parse({ ...live, ...payload })
        if (failReadAfterWrite) {
          api.get.mockRejectedValueOnce(new Error('read failed'))
        }
        return { data: { success: true, data: live } }
      }
      if (path === pricingPath) {
        return {
          data: {
            success: true,
            data: {
              name: payload.name,
              billingKey: payload.name,
              values: payload.values,
              version: 'updated-price',
            },
          },
        }
      }
      if (path === metadataPath) {
        if (concurrentMapping) {
          live = { ...live, model_mapping: concurrentMapping }
        }
        return {
          data: {
            success: true,
            data: {
              version: 'committed',
              shared_count: 2,
              model: {
                id: 1,
                model_name: 'chat-one',
                name_rule: 0,
                status: 1,
                sync_official: 1,
                description: 'Revised',
                endpoints:
                  (payload.changes as { endpoints?: string }).endpoints ??
                  endpoints,
              },
            },
          },
        }
      }
      throw new Error(path)
    }
  )
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OnboardingWorkspace initial={create ? undefined : channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  return {
    user: userEvent.setup(),
    saveEndpointsElsewhere(value: string) {
      metadataVersion = 'updated'
      endpoints = value
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'cuberouter:model-metadata-saved',
          newValue: 'chat-one',
        })
      )
    },
    failChannelReadAfterWrite() {
      failReadAfterWrite = true
    },
    removeFirstModelElsewhere() {
      live = {
        ...live,
        models: 'chat-two',
        model_mapping: '{"chat-two":"vendor-two"}',
      }
      return live
    },
    disableChannelElsewhere() {
      live = { ...live, status: 2 }
    },
    changeMappingDuringMetadataSave(mapping: string) {
      concurrentMapping = mapping
    },
    restoreChannel() {
      concurrentMapping = undefined
      live = channel
    },
  }
}

async function stagePrice() {
  const editPrice = screen.getByRole('button', { name: /^Model pricing/ })
  await waitFor(() => expect(editPrice).toBeEnabled())
  fireEvent.click(editPrice)
  fireEvent.change(await screen.findByDisplayValue('2'), {
    target: { value: '3' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}

async function editMappingAndDescription() {
  fireEvent.change(screen.getByRole('textbox', { name: 'Upstream model' }), {
    target: { value: 'vendor-new' },
  })
  fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
  const field = await screen.findByRole('textbox', { name: 'Description' })
  fireEvent.change(field, { target: { value: 'Revised' } })
  expect(
    screen.getByRole('button', { name: 'Test compatibility' })
  ).toBeDisabled()
}

async function confirmChanges() {
  fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
  const preview = await screen.findByRole('alertdialog')
  expect(preview).toHaveTextContent('chat-one → vendor-new')
  expect(preview).toHaveTextContent(
    'This model is also used by 2 other channels.'
  )
  expect(api.put).not.toHaveBeenCalled()
  fireEvent.click(within(preview).getByRole('button', { name: 'Save changes' }))
}

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.setUser(initialUser)
  vi.resetAllMocks()
})

describe('Model onboarding workspace', () => {
  test('draft mode restores edits, applies locally and discards only the cancelled edit', async () => {
    workspace('root', '', {
      type: CHANNEL_TYPE_ADVANCED_CUSTOM,
      base_url: 'https://old.example',
      settings: JSON.stringify({
        advanced_custom: {
          advanced_routes: [
            { incoming_path: '/v1/models', upstream_path: '/v1/models' },
            { incoming_path: '/v1/messages', upstream_path: '/v1/messages' },
          ],
        },
      }),
    })
    const fetch = () =>
      screen.getByRole('button', { name: 'Fetch from Upstream' })
    const configure = () =>
      fireEvent.click(screen.getByRole('button', { name: 'Configure channel' }))
    expect(fetch()).toBeEnabled()
    configure()
    const url = await screen.findByDisplayValue('https://old.example')
    fireEvent.change(url, { target: { value: 'https://draft.example' } })
    fireEvent.change(screen.getByDisplayValue('Live channel'), {
      target: { value: 'Draft channel' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }))
    await screen.findByText('Draft channel')
    configure()
    await screen.findByDisplayValue('https://draft.example')
    fireEvent.change(screen.getByDisplayValue('Draft channel'), {
      target: { value: 'Discarded channel' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await screen.findByText('Draft channel')
    expect(
      screen.queryByDisplayValue('Discarded channel')
    ).not.toBeInTheDocument()
    expect(api.put).not.toHaveBeenCalled()
    expect(api.post).not.toHaveBeenCalled()
    expect(fetch()).toBeDisabled()
    expect(
      screen.getByText('Save connection changes before fetching models.')
    ).toBeVisible()
  }, 20000)

  test.each(['metadata only', 'slow lookup', 'slow pricing', 'retry'])(
    'new channel waits for its own metadata before saving (%s)',
    async (scenario) => {
      workspace(
        'root',
        '',
        { status: 2, models: 'chat-one', model_mapping: '' },
        true
      )
      fireEvent.change(screen.getByPlaceholderText('Add model'), {
        target: { value: 'chat-one' },
      })
      fireEvent.click(screen.getByRole('button', { name: 'Add model' }))
      fireEvent.click(screen.getByRole('button', { name: 'Configure channel' }))
      fireEvent.change(await screen.findByLabelText('Name *'), {
        target: { value: 'Live channel' },
      })
      fireEvent.change(screen.getByLabelText('API Key *'), {
        target: { value: 'fixture-key' },
      })
      fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }))
      await screen.findByText('Live channel')
      const withPrice = scenario !== 'metadata only'
      if (withPrice) await stagePrice()
      fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
      fireEvent.change(
        await screen.findByRole('textbox', { name: 'Description' }),
        { target: { value: 'Revised' } }
      )

      let finishLookup!: () => void
      const lookup = new Promise<void>((resolve) => {
        finishLookup = resolve
      })
      let finishPricing!: () => void
      const pricing = new Promise<void>((resolve) => {
        finishPricing = resolve
      })
      const read = api.get.getMockImplementation()
      const write = api.put.getMockImplementation()
      if (!read || !write) throw new Error('Missing workspace mocks')
      let assignedReads = 0
      api.post.mockResolvedValue({
        data: { success: true, data: { ids: [42] } },
      })
      api.get.mockImplementation(async (path, config) => {
        const result = await read(path, config)
        if (path === metadataPath && config.params.channel_id === 42) {
          assignedReads++
          await lookup
          if (scenario === 'retry' && assignedReads === 1) {
            throw new Error('offline')
          }
          result.data.data.version = 'assigned'
          result.data.data.model.icon = 'OpenAI'
        }
        return result
      })
      api.put.mockImplementation(async (path, data) => {
        if (path === pricingPath) await pricing
        return write(path, data)
      })
      async function confirm() {
        fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
        const preview = await screen.findByRole('alertdialog')
        fireEvent.click(
          within(preview).getByRole('button', { name: 'Save changes' })
        )
      }
      await confirm()
      await waitFor(() => expect(assignedReads).toBe(1))
      if (scenario === 'slow pricing') {
        await act(async () => {
          finishLookup()
        })
        await screen.findByDisplayValue('OpenAI')
      }
      expect(api.put.mock.calls.map(([path]) => path)).toEqual(
        withPrice ? [pricingPath] : []
      )
      await act(async () => {
        finishPricing()
      })
      if (scenario !== 'slow pricing') {
        expect(api.put.mock.calls.map(([path]) => path)).not.toContain(
          metadataPath
        )
        await act(async () => {
          finishLookup()
        })
      }
      if (scenario === 'retry') {
        await screen.findByText(
          /Model metadata · Failed to load model metadata/
        )
        expect(
          screen.getByRole('textbox', { name: 'Description' })
        ).toHaveValue('Revised')
        fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
        await screen.findByDisplayValue('OpenAI')
        await confirm()
      }
      await screen.findByText(/Model metadata · Saved/)
      expect(api.post).toHaveBeenCalledTimes(1)
      expect(api.put.mock.calls.map(([path]) => path)).toEqual(
        withPrice ? [pricingPath, metadataPath] : [metadataPath]
      )
      expect(api.put).toHaveBeenCalledWith(
        metadataPath,
        expect.objectContaining({
          channel_id: 42,
          version: 'assigned',
          changes: { description: 'Revised' },
        }),
        expect.anything()
      )
    },
    15000
  )

  test('a committed channel is reloaded without resubmitting or dropping pending pricing and metadata', async () => {
    const { failChannelReadAfterWrite } = workspace('root', '', { status: 2 })
    failChannelReadAfterWrite()
    await stagePrice()
    await editMappingAndDescription()
    expect(
      screen.getByRole('button', { name: 'Fetch from Upstream' })
    ).toBeEnabled()
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent('Channel saved.')
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Configure channel' })
    ).toBeDisabled()
    expect(
      screen.getByRole('textbox', { name: 'Upstream model' })
    ).toBeDisabled()
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([channelPath])
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    const review = screen.getByRole('button', { name: 'Review changes' })
    await waitFor(() => expect(review).toBeEnabled())
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(screen.getByRole('textbox', { name: 'Upstream model' })).toHaveValue(
      'vendor-new'
    )
    fireEvent.click(review)
    const preview = await screen.findByRole('alertdialog')
    expect(preview).not.toHaveTextContent('Changed fields')
    fireEvent.click(
      within(preview).getByRole('button', { name: 'Save changes' })
    )
    await screen.findByText(/Model metadata · Saved/)
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([
      channelPath,
      pricingPath,
      metadataPath,
    ])
    expect(api.put.mock.calls[1][1]).toMatchObject({
      name: 'chat-one',
      values: { ModelPrice: 3 },
    })
    expect(api.put.mock.calls[2][1]).toMatchObject({
      model_name: 'chat-one',
      changes: { description: 'Revised' },
    })
  })

  test('a channel PUT response missing a model cannot discard pending edits before the guarded reload', async () => {
    const { removeFirstModelElsewhere } = workspace('root', '', { status: 2 })
    await stagePrice()
    await editMappingAndDescription()
    api.put.mockImplementationOnce(async () => {
      const removed = removeFirstModelElsewhere()
      api.get.mockRejectedValueOnce(new Error('read failed'))
      return { data: { success: true, data: removed } }
    })
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent('Channel saved.')
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(
      screen.getByRole('button', { name: /^Model pricing/ })
    ).toHaveTextContent('Unsaved changes')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(/Channel changed elsewhere/)).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([channelPath])
  })

  test('a retry cannot evict a local draft if the model was removed elsewhere', async () => {
    const { failChannelReadAfterWrite, removeFirstModelElsewhere } = workspace(
      'root',
      '',
      { status: 2 }
    )
    failChannelReadAfterWrite()
    await editMappingAndDescription()
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent('Channel saved.')
    removeFirstModelElsewhere()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(/Channel changed elsewhere/)).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  test('an acknowledged status toggle retries only the channel read', async () => {
    const { disableChannelElsewhere } = workspace()
    api.post.mockImplementationOnce(async () => {
      disableChannelElsewhere()
      api.get.mockRejectedValueOnce(new Error('read failed'))
      return { data: { success: true, data: true } }
    })
    fireEvent.click(screen.getByRole('button', { name: 'Disable Channel' }))
    const preview = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(preview).getByRole('button', { name: 'Disable Channel' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent('Channel saved.')
    expect(
      screen.getByRole('button', { name: 'Enable Channel' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Test compatibility' })
    ).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Enable Channel' })
      ).toBeEnabled()
    )
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.put).not.toHaveBeenCalled()
  })

  test('a status request that changed nothing is verified before reporting success', async () => {
    workspace()
    api.post.mockImplementationOnce(async () => {
      api.get.mockRejectedValueOnce(new Error('read failed'))
      return { data: { success: true, data: false } }
    })
    fireEvent.click(screen.getByRole('button', { name: 'Disable Channel' }))
    const preview = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(preview).getByRole('button', { name: 'Disable Channel' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent('Loading failed')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await screen.findByText('Failed to update channel')
    expect(
      screen.getByRole('button', { name: 'Disable Channel' })
    ).toBeEnabled()
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  test('a remote save updates tags and the version without discarding the local description', async () => {
    const { saveEndpointsElsewhere } = workspace(
      'write',
      '{"gemini":"/gemini"}'
    )
    fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
    const field = await screen.findByRole('textbox', { name: 'Description' })
    fireEvent.change(field, { target: { value: 'Draft' } })
    saveEndpointsElsewhere('{"anthropic":"/messages"}')
    expect(
      await screen.findByRole('button', { name: 'Remove Anthropic Messages' })
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Remove Gemini' })).toBeNull()
    expect(field).toHaveValue('Draft')
    fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Save changes' }))
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith(
        metadataPath,
        expect.objectContaining({
          version: 'updated',
          changes: { description: 'Draft' },
        }),
        expect.anything()
      )
    )
  })

  test('a separate endpoint change during review rebases the description and allows channel publication', async () => {
    const { saveEndpointsElsewhere } = workspace()
    await editMappingAndDescription()
    fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
    const dialog = await screen.findByRole('alertdialog')
    saveEndpointsElsewhere('{"anthropic":"/messages"}')
    await screen.findByText('Anthropic Messages')
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Save changes' })
    )
    await screen.findByText(/Channel · Saved/)
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([
      metadataPath,
      channelPath,
    ])
    expect(api.put.mock.calls[0][1]).toMatchObject({
      version: 'updated',
      changes: { description: 'Revised' },
    })
    expect(
      screen.getByRole('button', { name: 'Remove Anthropic Messages' })
    ).toBeVisible()
    expect(screen.queryByText(/Model metadata changed/)).toBeNull()
  })

  test('overlapping protocol updates during review block the stale plan before any write', async () => {
    const { saveEndpointsElsewhere } = workspace(
      'write',
      '{"gemini":"/gemini"}'
    )
    fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Remove Gemini' })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
    const dialog = await screen.findByRole('alertdialog')
    saveEndpointsElsewhere('{"anthropic":"/messages"}')
    await screen.findByText('Discard draft and reload')
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Save changes' })
    )
    expect(
      await screen.findByText(
        /chat-one · Model metadata · Model metadata changed/
      )
    ).toBeVisible()
    expect(api.put).not.toHaveBeenCalled()
  })

  test('a competing endpoint draft requires review before it can be replaced', async () => {
    const { saveEndpointsElsewhere } = workspace(
      'write',
      '{"gemini":"/gemini"}'
    )
    fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Remove Gemini' })
    )
    saveEndpointsElsewhere('{"anthropic":"/messages"}')
    const reload = await screen.findByRole('button', {
      name: 'Discard draft and reload',
    })
    expect(
      screen.queryByRole('button', { name: 'Remove Anthropic Messages' })
    ).toBeNull()
    fireEvent.click(reload)
    expect(
      await screen.findByRole('button', { name: 'Remove Anthropic Messages' })
    ).toBeVisible()
    expect(api.put).not.toHaveBeenCalled()
  })

  test('verified gateway routes fill the selected model only and save after review', async () => {
    const custom = {
      openai: '/custom/chat',
      other: { method: 'GET', path: '/custom/status' },
    }
    const { user } = workspace('write', JSON.stringify(custom))
    api.post.mockImplementation(
      async (
        _url: string,
        check: { endpoint_type: string; stream: boolean }
      ) => {
        const ok =
          check.endpoint_type !== 'openai-response' &&
          (check.endpoint_type !== 'gemini' || check.stream)
        return {
          data: {
            success: ok,
            data: ok
              ? { shape_ok: true, end_event: 'done' }
              : { reason: 'not_found' },
          },
        }
      }
    )
    await user.click(screen.getByRole('button', { name: 'Test compatibility' }))
    await screen.findByText('Protocols supported through this gateway')
    expect(api.put).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: /^Model metadata/ }))
    const field = screen.getByRole('group', { name: 'Endpoint Configuration' })
    const expected = {
      ...custom,
      anthropic: { path: '/v1/messages', method: 'POST' },
      gemini: {
        path: '/v1beta/models/{model}:generateContent',
        method: 'POST',
      },
      'openai-response-compact': {
        path: '/v1/responses/compact',
        method: 'POST',
      },
    }
    await waitFor(() => expect(field).toHaveTextContent('Anthropic Messages'))
    expect(field).toHaveTextContent('Gemini')
    expect(field).toHaveTextContent('Responses Compact')
    expect(within(field).getByTitle('POST /custom/chat')).toBeVisible()
    expect(within(field).getByTitle('GET /custom/status')).toBeVisible()
    await user.click(screen.getByRole('button', { name: /^chat-two/ }))
    await user.click(screen.getByRole('button', { name: /^Model metadata/ }))
    const second = await screen.findByRole('group', {
      name: 'Endpoint Configuration',
    })
    expect(second).not.toHaveTextContent('Gemini')
    expect(second).toHaveTextContent('Chat Completions')
    await user.click(screen.getByRole('button', { name: /^chat-one/ }))
    await user.click(screen.getByRole('button', { name: 'Review changes' }))
    const preview = await screen.findByRole('alertdialog')
    expect(preview).toHaveTextContent('Endpoint Configuration')
    expect(api.put).not.toHaveBeenCalled()
    await user.click(
      within(preview).getByRole('button', { name: 'Save changes' })
    )
    await screen.findByText(/Model metadata · Saved/)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.put).toHaveBeenCalledWith(
      metadataPath,
      {
        model_name: 'chat-one',
        channel_id: 42,
        version: 'original',
        changes: { endpoints: JSON.stringify(expected, null, 2) },
      },
      expect.anything()
    )
    await user.click(screen.getByRole('button', { name: 'Retest' }))
    await screen.findByText('Protocols supported through this gateway')
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
  })
  test('manual edits after testing save only the selected tags, without changing the test results', async () => {
    const { user } = workspace()
    api.post.mockImplementation(
      async (_path: string, check: { endpoint_type: string }) => {
        const ok = ['openai', 'anthropic'].includes(check.endpoint_type)
        return {
          data: {
            success: ok,
            data: ok
              ? { shape_ok: true, end_event: 'done' }
              : { reason: 'not_found' },
          },
        }
      }
    )
    await user.click(screen.getByRole('button', { name: 'Test compatibility' }))
    await screen.findByText('Protocols supported through this gateway')
    await user.click(screen.getByRole('button', { name: /^Model metadata/ }))
    await user.click(
      await screen.findByRole('button', { name: 'Remove Anthropic Messages' })
    )
    await user.click(screen.getByRole('button', { name: 'Add protocol' }))
    expect(
      screen.queryByRole('menuitem', { name: 'Chat Completions' })
    ).toBeNull()
    await user.click(await screen.findByRole('menuitem', { name: 'Responses' }))
    const tags = screen.getByRole('group', { name: 'Endpoint Configuration' })
    expect(tags).toHaveTextContent('Responses')
    expect(tags).not.toHaveTextContent('Anthropic Messages')
    expect(screen.getByText('Anthropic Messages')).toBeVisible()
    expect(api.put).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Review changes' }))
    const preview = await screen.findByRole('alertdialog')
    expect(preview).toHaveTextContent('Chat Completions · Responses')
    expect(preview).not.toHaveTextContent('Anthropic Messages')
    await user.click(
      await screen.findByRole('button', { name: 'Save changes' })
    )
    await screen.findByText(/Model metadata · Saved/)
    expect(JSON.parse(api.put.mock.calls[0][1].changes.endpoints)).toEqual({
      openai: { path: '/v1/chat/completions', method: 'POST' },
      'openai-response': { path: '/v1/responses', method: 'POST' },
    })
  })
  test('discarding detected endpoints does not reapply them or erase test results', async () => {
    const { user } = workspace()
    api.post.mockResolvedValue({
      data: { success: true, data: { shape_ok: true, end_event: 'done' } },
    })
    await user.click(screen.getByRole('button', { name: 'Test compatibility' }))
    await screen.findByText('Protocols supported through this gateway')
    await user.click(screen.getByRole('button', { name: /^Model metadata/ }))
    await user.click(
      await screen.findByRole('button', { name: 'Discard changes' })
    )
    expect(
      screen.getByRole('group', { name: 'Endpoint Configuration' })
    ).not.toHaveTextContent('Chat Completions')
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(screen.getByText('Chat Completions')).toBeVisible()
    expect(api.put).not.toHaveBeenCalled()
  })
  test('changing models with keyboard and the compact selector preserves independent drafts', async () => {
    const { user } = workspace()
    await editMappingAndDescription()
    const second = screen.getByRole('button', { name: /^chat-two/ })
    second.focus()
    await user.keyboard('{Enter}')
    expect(second).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('textbox', { name: 'Upstream model' })).toHaveValue(
      'vendor-two'
    )
    const section = screen.getByRole('button', { name: /^Model metadata/ })
    expect(section).toHaveAttribute('aria-expanded', 'false')
    section.focus()
    await user.keyboard(' ')
    expect(section).toHaveAttribute('aria-expanded', 'true')
    expect(
      await screen.findByRole('textbox', { name: 'Description' })
    ).toHaveValue('About chat-two')
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Channel models' }),
      'chat-one'
    )
    expect(screen.getByRole('button', { name: /^chat-one/ })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('textbox', { name: 'Upstream model' })).toHaveValue(
      'vendor-new'
    )
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(api.put).not.toHaveBeenCalled()
  })
  test('failed global metadata never publishes the pending mapping on a live channel', async () => {
    workspace()
    api.put.mockResolvedValueOnce({
      data: { success: false, message: 'Metadata rejected' },
    })
    await editMappingAndDescription()
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Metadata rejected'
    )
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([metadataPath])
    expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue(
      'Revised'
    )
    expect(screen.getByRole('button', { name: 'Review changes' })).toBeEnabled()
  })
  test('successful review saves a metadata patch before the mapping without rewriting credentials or other fields', async () => {
    workspace()
    await editMappingAndDescription()
    await confirmChanges()
    await screen.findByText(/Channel · Saved/)
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(
      api.put.mock.calls.map(([path, payload]) => [path, payload])
    ).toEqual([
      [
        metadataPath,
        {
          model_name: 'chat-one',
          channel_id: 42,
          version: 'original',
          changes: { description: 'Revised' },
        },
      ],
      [
        channelPath,
        {
          id: 42,
          model_mapping: '{"chat-one":"vendor-new","chat-two":"vendor-two"}',
        },
      ],
    ])
    expect(
      screen.getByRole('button', { name: 'Test compatibility' })
    ).toBeEnabled()
  })
  test('a channel changed before confirmation prevents shared writes', async () => {
    const { disableChannelElsewhere } = workspace()
    await editMappingAndDescription()
    disableChannelElsewhere()
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Channel changed elsewhere. Reload before saving.'
    )
    expect(api.put).not.toHaveBeenCalled()
  })
  test('a concurrent mapping change stops publication and retry skips previously saved metadata', async () => {
    const { changeMappingDuringMetadataSave, restoreChannel } = workspace()
    await editMappingAndDescription()
    changeMappingDuringMetadataSave('{"chat-one":"another-target"}')
    await confirmChanges()
    const report = await screen.findByRole('alert')
    expect(report).toHaveTextContent(
      'Channel changed elsewhere. Reload before saving.'
    )
    expect(report).toHaveTextContent('Model metadata · Saved')
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([metadataPath])
    expect(screen.getByRole('textbox', { name: 'Upstream model' })).toHaveValue(
      'vendor-new'
    )
    restoreChannel()
    fireEvent.click(screen.getByRole('button', { name: 'Review changes' }))
    const preview = await screen.findByRole('alertdialog')
    expect(preview).not.toHaveTextContent('Update model metadata')
    expect(preview).toHaveTextContent('chat-one → vendor-new')
    fireEvent.click(
      within(preview).getByRole('button', { name: 'Save changes' })
    )
    await screen.findByText(/Channel · Saved/)
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([
      metadataPath,
      channelPath,
    ])
  })
  test('read-only channel access hides operations and never requests root options', async () => {
    workspace('read')
    expect(
      screen.getByRole('textbox', { name: 'Upstream model' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Configure channel' })
    ).toBeDisabled()
    expect(
      screen.queryByRole('button', { name: 'Test compatibility' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Add model' })
    ).not.toBeInTheDocument()
    const price = screen.getByRole('button', { name: /^Model pricing/ })
    expect(price).toBeDisabled()
    expect(price).toHaveTextContent('Root only')
    fireEvent.click(screen.getByRole('button', { name: /^Model metadata/ }))
    expect(
      await screen.findByRole('textbox', { name: 'Description' })
    ).toHaveValue('About chat-one')
    expect(screen.getByRole('textbox', { name: 'Description' })).toBeDisabled()
    expect(
      screen.queryByRole('button', { name: 'Create Vendor' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Add protocol' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(api.get.mock.calls.map(([path]) => path)).not.toContain(pricingPath)
    expect(api.get.mock.calls.map(([path]) => path)).not.toContain(
      '/api/option/'
    )
  })
  test('testing a channel without metadata write access never stages endpoints', async () => {
    const { user } = workspace('operator')
    api.post.mockResolvedValue({
      data: { success: true, data: { shape_ok: true, end_event: 'done' } },
    })
    await user.click(screen.getByRole('button', { name: 'Test compatibility' }))
    await screen.findByText('Protocols supported through this gateway')
    await user.click(screen.getByRole('button', { name: /^Model metadata/ }))
    expect(
      await screen.findByRole('textbox', { name: 'Description' })
    ).toBeDisabled()
    expect(
      screen.getByRole('group', { name: 'Endpoint Configuration' })
    ).not.toHaveTextContent('Chat Completions')
    expect(
      screen.getByRole('button', { name: 'Review changes' })
    ).toBeDisabled()
    expect(api.put).not.toHaveBeenCalled()
  })
  test('a rejected root price change blocks the live channel update', async () => {
    workspace('root')
    api.put.mockResolvedValueOnce({
      data: { success: false, message: 'Price rejected' },
    })
    await stagePrice()
    fireEvent.change(screen.getByRole('textbox', { name: 'Upstream model' }), {
      target: { value: 'vendor-new' },
    })
    await confirmChanges()
    expect(await screen.findByRole('alert')).toHaveTextContent('Price rejected')
    expect(api.put.mock.calls.map(([path]) => path)).toEqual([pricingPath])
  })
})
