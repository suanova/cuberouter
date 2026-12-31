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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { CompatibilitySection } from '../compatibility'

function mount(
  overrides: Partial<React.ComponentProps<typeof CompatibilitySection>> = {}
) {
  const user = userEvent.setup()
  const props = {
    channelId: 18,
    channelType: 59,
    modelName: 'public-alias',
    disabled: false,
    onState: vi.fn(),
    onEditPricing: vi.fn(),
    onDetected: vi.fn(),
    ...overrides,
  }
  const post = vi.spyOn(api, 'post')
  const client = new QueryClient()
  const view = render(
    <QueryClientProvider client={client}>
      <CompatibilitySection {...props} />
    </QueryClientProvider>
  )
  return { user, props, post, view }
}

const start = () => screen.getByRole('button', { name: 'Test compatibility' })
const success = {
  data: { success: true, data: { shape_ok: true, end_event: 'done' } },
}
const failed = { data: { success: false, data: { reason: 'not_found' } } }

test('one action probes text endpoints and shows only verified protocols once', async () => {
  const { user, post } = mount()
  post
    .mockResolvedValue(failed)
    .mockResolvedValueOnce(success)
    .mockResolvedValueOnce(success)
    .mockResolvedValueOnce(failed)
    .mockResolvedValueOnce(failed)
    .mockResolvedValueOnce({
      data: { success: true, data: { shape_ok: true, converted_to: 'openai' } },
    })
  expect(screen.queryByRole('checkbox')).toBeNull()
  expect(screen.queryByText('Chat Completions')).toBeNull()
  await user.click(start())
  const result = await screen.findByRole('status')
  await waitFor(() => expect(result).toHaveTextContent('Chat Completions'))
  expect(screen.getAllByText('Chat Completions')).toHaveLength(1)
  expect(result).toHaveTextContent('Anthropic Messages')
  expect(result).toHaveTextContent('Non-streaming')
  expect(result).not.toHaveTextContent('Responses')
  expect(result).not.toHaveTextContent('Gemini')
  expect(post).toHaveBeenCalledTimes(9)
  expect(post).toHaveBeenCalledWith(
    '/api/channel/test/18',
    { model: 'public-alias', endpoint_type: 'gemini', stream: true },
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(
    post.mock.calls.some(
      ([, body]) =>
        (body as { endpoint_type: string }).endpoint_type === 'image-generation'
    )
  ).toBe(false)
  await user.click(screen.getByRole('button', { name: 'Retest' }))
  await screen.findByRole('alert')
  expect(screen.queryByText('Chat Completions')).toBeNull()
})

test('unsaved and specialized channels cannot start the general test', () => {
  const { post, view } = mount({ disabled: true })
  expect(start()).toBeDisabled()
  view.unmount()
  mount({ channelType: 2 })
  expect(
    screen.queryByRole('button', { name: 'Test compatibility' })
  ).toBeNull()
  expect(post).not.toHaveBeenCalled()
})

test.each([
  ['bge-large', 'embeddings'],
  ['rerank-v2', 'jina-rerank'],
  ['gpt-image-1', 'image-generation'],
])(
  'only checks the applicable endpoint for %s',
  async (modelName, endpoint_type) => {
    const { user, post } = mount({ modelName })
    post.mockResolvedValue(success)
    await user.click(start())
    await screen.findByText('Protocols supported through this gateway')
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/channel/test/18',
      { model: modelName, endpoint_type, stream: false },
      expect.anything()
    )
  }
)

test('an upstream embedding name selects the probe while the request uses the public alias', async () => {
  const { user, post } = mount({
    upstreamModel: 'jina-embeddings-v3',
    channelType: 38,
  })
  post.mockResolvedValue(success)
  await user.click(start())
  await screen.findByText('Embeddings')
  expect(post).toHaveBeenCalledOnce()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/test/18',
    { model: 'public-alias', endpoint_type: 'embeddings', stream: false },
    expect.anything()
  )
})

test('pricing failure halts probes and offers repair', async () => {
  const { user, post, props } = mount()
  post.mockResolvedValue({
    data: { success: false, data: { reason: 'pricing' } },
  })
  await user.click(start())
  await user.click(await screen.findByRole('button', { name: 'Edit pricing' }))
  expect(post).toHaveBeenCalledOnce()
  expect(props.onEditPricing).toHaveBeenCalledOnce()
})

test('a missing stream terminator or malformed success is never advertised', async () => {
  const { user, post, props } = mount()
  post
    .mockResolvedValue(failed)
    .mockResolvedValueOnce({
      data: { success: true, data: { shape_ok: false } },
    })
    .mockResolvedValueOnce({
      data: { success: true, data: { shape_ok: true } },
    })
  await user.click(start())
  await screen.findByRole('alert')
  expect(screen.queryByText('Chat Completions')).toBeNull()
  expect(props.onDetected).not.toHaveBeenCalled()
})

test('stopping cancels the current request and never starts queued probes', async () => {
  const { user, post, props } = mount()
  post.mockImplementation(
    (_url, _body, config) =>
      new Promise((_resolve, reject) =>
        config?.signal?.addEventListener?.('abort', () =>
          reject(new Error('aborted'))
        )
      )
  )
  await user.click(start())
  await user.click(await screen.findByRole('button', { name: 'Stop testing' }))
  await waitFor(() => expect(start()).toBeEnabled())
  expect(post).toHaveBeenCalledOnce()
  expect(props.onDetected).not.toHaveBeenCalled()
  expect(screen.queryByRole('alert')).toBeNull()
})

test('a rate limited request stops immediately and is not counted as success', async () => {
  const { user, post } = mount()
  post.mockRejectedValue({ isAxiosError: true, response: { status: 429 } })
  await user.click(start())
  expect(await screen.findByRole('alert')).toHaveTextContent('rate limit')
  expect(post).toHaveBeenCalledOnce()
})

test.each([
  ['sora-2', undefined],
  ['alias', 'SORA-2'],
  ['sora-2', 'alias'],
])(
  'video model %s → %s never starts protocol probes',
  (modelName, upstreamModel) => {
    const { post } = mount({ channelType: 64, modelName, upstreamModel })
    expect(
      screen.getByText('Video models require a task-specific test.')
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Test compatibility' })
    ).toBeNull()
    expect(post).not.toHaveBeenCalled()
  }
)

test('CubeStack text models continue after an unsupported endpoint', async () => {
  const { user, post } = mount({
    channelType: 64,
    modelName: 'minimax-h3-context-ir',
  })
  post.mockResolvedValue(success).mockResolvedValueOnce({
    data: { success: false, data: { reason: 'unsupported' } },
  })
  await user.click(start())
  expect(
    await screen.findByText('Protocols supported through this gateway')
  ).toBeVisible()
  expect(screen.getByText('Responses')).toBeVisible()
  expect(post).toHaveBeenCalledTimes(9)
})

test('a video mapping detected on the server stops further probes', async () => {
  const { user, post, props } = mount({ channelType: 64 })
  post.mockResolvedValue({
    data: { success: false, data: { reason: 'video_model' } },
  })
  await user.click(start())
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Video models require a task-specific test.'
  )
  expect(post).toHaveBeenCalledOnce()
  expect(props.onDetected).not.toHaveBeenCalled()
})
