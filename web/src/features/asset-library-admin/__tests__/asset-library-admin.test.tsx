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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { getChannels } from '@/features/channels/api'
import type { GetChannelsResponse } from '@/features/channels/types'

import {
  getAssetLibraryConfig,
  updateAssetLibraryConfig,
  validateAssetLibraryConfig,
  type AssetLibraryConfigResponse,
} from '../api'
import { AssetLibraryAdminPage } from '../index'

vi.mock('../api', () => ({
  getAssetLibraryConfig: vi.fn(),
  updateAssetLibraryConfig: vi.fn(),
  validateAssetLibraryConfig: vi.fn(),
}))

vi.mock('@/features/channels/api', () => ({
  getChannels: vi.fn(),
}))

function channelsResponse(
  items: Record<string, unknown>[],
  total: number,
  page = 1
): GetChannelsResponse {
  return {
    success: true,
    data: { items, total, page, page_size: 100 },
  } as unknown as GetChannelsResponse
}

const configuredRaw = JSON.stringify({
  yiguang: {
    channel_id: 4,
    project_name: 'sf',
    endpoint: 'https://ark.cn-beijing.volcengineapi.com',
    region: 'cn-beijing',
    qps: 8,
    groups: ['yiguang'],
  },
  supplier_b: {
    channel_id: 9,
    project_name: 'other',
    endpoint: 'https://ark.cn-beijing.volcengineapi.com',
    region: 'cn-beijing',
    qps: 8,
    groups: ['supplier_b'],
  },
})

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <AssetLibraryAdminPage />
    </QueryClientProvider>
  )
}

describe('AssetLibraryAdminPage', () => {
  beforeEach(() => {
    vi.mocked(getChannels).mockReset()
    vi.mocked(getChannels).mockImplementation(async ({ type } = {}) =>
      channelsResponse(
        type === 45
          ? [{ id: 4, name: 'volces-yg-asset', type: 45, status: 1 }]
          : [],
        type === 45 ? 1 : 0
      )
    )
    vi.mocked(getAssetLibraryConfig).mockReset()
    vi.mocked(getAssetLibraryConfig).mockResolvedValue({
      success: true,
      data: { AssetProviderChannels: configuredRaw },
    })
    vi.mocked(updateAssetLibraryConfig).mockReset()
    vi.mocked(updateAssetLibraryConfig).mockResolvedValue({
      success: true,
      data: { AssetProviderChannels: configuredRaw },
    })
    vi.mocked(validateAssetLibraryConfig).mockReset()
    vi.mocked(validateAssetLibraryConfig).mockResolvedValue({
      success: true,
      data: { warnings: [] },
    })
  })

  test('renders multiple libraries and backend validation warnings', async () => {
    vi.mocked(validateAssetLibraryConfig).mockResolvedValue({
      success: true,
      data: {
        warnings: [
          'asset library group "yiguang" is allowed by multiple libraries (a, b); callers must specify library_id',
        ],
      },
    })
    renderPage()

    const libraryIds = await screen.findAllByLabelText('Library ID')
    expect(
      libraryIds.map((input) => (input as HTMLInputElement).value)
    ).toEqual(['yiguang', 'supplier_b'])
    expect(await screen.findByDisplayValue('sf')).toBeInTheDocument()
    expect(await screen.findByDisplayValue('other')).toBeInTheDocument()
    expect(
      await screen.findByText(/is allowed by multiple libraries/)
    ).toBeInTheDocument()
  })

  test('adds and removes library rows', async () => {
    renderPage()
    await screen.findAllByLabelText('Library ID')

    fireEvent.click(screen.getByRole('button', { name: 'Add library' }))
    expect(screen.getAllByLabelText('Library ID')).toHaveLength(3)

    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[2])
    expect(screen.getAllByLabelText('Library ID')).toHaveLength(2)
  })

  test('saves the serialized config for multiple libraries', async () => {
    renderPage()
    await screen.findAllByLabelText('Library ID')

    fireEvent.change(screen.getAllByLabelText('Project name')[1], {
      target: { value: 'other2' },
    })
    fireEvent.change(screen.getAllByLabelText('Allowed groups')[1], {
      target: { value: 'supplier_b, default, supplier_b' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: 'Save Asset Library settings' })
    )

    await waitFor(() => {
      expect(updateAssetLibraryConfig).toHaveBeenCalledTimes(1)
    })
    const saved = JSON.parse(
      vi.mocked(updateAssetLibraryConfig).mock.calls[0][0]
    )
    expect(Object.keys(saved)).toEqual(['yiguang', 'supplier_b'])
    expect(saved.supplier_b.project_name).toBe('other2')
    expect(saved.supplier_b.groups).toEqual(['supplier_b', 'default'])
  })

  test('loads later channel pages so their channels can be selected', async () => {
    vi.mocked(getChannels).mockImplementation(async ({ type, p } = {}) => {
      if (type !== 45) return channelsResponse([], 0)
      if ((p ?? 1) === 1) {
        return channelsResponse(
          [{ id: 4, name: 'volces-yg-asset', type: 45, status: 1 }],
          2
        )
      }
      return channelsResponse(
        [{ id: 5, name: 'late-ark-channel', type: 45, status: 1 }],
        2,
        2
      )
    })
    renderPage()
    await screen.findAllByLabelText('Library ID')

    await waitFor(() => {
      expect(getChannels).toHaveBeenCalledWith({
        p: 2,
        page_size: 100,
        type: 45,
      })
    })

    fireEvent.click(screen.getAllByRole('combobox', { name: 'Ark channel' })[0])
    const option = await screen.findByRole('option', {
      name: /late-ark-channel/,
    })
    fireEvent.pointerDown(option)
    fireEvent.click(option)
    fireEvent.click(
      screen.getByRole('button', { name: 'Save Asset Library settings' })
    )

    await waitFor(() => {
      expect(updateAssetLibraryConfig).toHaveBeenCalledTimes(1)
    })
    const saved = JSON.parse(
      vi.mocked(updateAssetLibraryConfig).mock.calls[0][0]
    )
    expect(saved.yiguang.channel_id).toBe(5)
  })

  test('shows pending validation instead of a stale result during debounce', async () => {
    renderPage()
    await screen.findAllByLabelText('Library ID')
    expect(await screen.findByText('Configuration valid')).toBeInTheDocument()

    fireEvent.change(screen.getAllByLabelText('Project name')[0], {
      target: { value: 'sf-next' },
    })

    expect(screen.queryByText('Configuration valid')).not.toBeInTheDocument()
    expect(screen.getByText('Validating configuration...')).toBeInTheDocument()

    await waitFor(() => {
      expect(validateAssetLibraryConfig).toHaveBeenCalledWith(
        expect.stringContaining('"project_name":"sf-next"')
      )
    })
    expect(await screen.findByText('Configuration valid')).toBeInTheDocument()
  })

  test('shows an error when trimmed library IDs are duplicated', async () => {
    renderPage()
    const libraryIds = await screen.findAllByLabelText('Library ID')
    fireEvent.change(libraryIds[1], { target: { value: ' yiguang ' } })
    fireEvent.click(
      screen.getByRole('button', { name: 'Save Asset Library settings' })
    )

    expect(
      await screen.findAllByText('Library IDs must be unique')
    ).toHaveLength(2)
    expect(updateAssetLibraryConfig).not.toHaveBeenCalled()
  })

  test('disables library controls while a save is in flight', async () => {
    let resolveUpdate: ((value: AssetLibraryConfigResponse) => void) | undefined
    const pendingUpdate = new Promise<AssetLibraryConfigResponse>((resolve) => {
      resolveUpdate = resolve
    })
    vi.mocked(updateAssetLibraryConfig).mockImplementation(() => pendingUpdate)

    renderPage()
    await screen.findAllByLabelText('Library ID')
    fireEvent.change(screen.getAllByLabelText('Project name')[0], {
      target: { value: 'sf-saved' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: 'Save Asset Library settings' })
    )

    await waitFor(() => {
      expect(updateAssetLibraryConfig).toHaveBeenCalledTimes(1)
    })
    expect(screen.getAllByLabelText('Project name')[0]).toBeDisabled()
    expect(screen.getAllByLabelText('Library ID')[0]).toBeDisabled()
    expect(screen.getAllByRole('button', { name: 'Remove' })[0]).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Add library' })).toBeDisabled()

    resolveUpdate?.({
      success: true,
      data: {
        AssetProviderChannels: vi.mocked(updateAssetLibraryConfig).mock
          .calls[0][0],
      },
    })
    await waitFor(() => {
      expect(screen.getAllByLabelText('Project name')[0]).not.toBeDisabled()
    })
    expect(screen.getAllByLabelText('Library ID')[0]).not.toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Add library' })
    ).not.toBeDisabled()
  })

  test('keeps every library row inside the page scroll container', async () => {
    renderPage()
    const projectInputs = await screen.findAllByLabelText('Project name')
    const addButton = screen.getByRole('button', { name: 'Add library' })
    const scrollContainer = addButton.closest('.overflow-auto')

    expect(scrollContainer).not.toBeNull()
    expect(scrollContainer).toContainElement(projectInputs[1])
  })
})
