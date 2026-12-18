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

import {
  getAssetLibraryConfig,
  updateAssetLibraryConfig,
  validateAssetLibraryConfig,
} from '../api'
import { AssetLibraryAdminPage } from '../index'

vi.mock('../api', () => ({
  getAssetLibraryConfig: vi.fn(),
  updateAssetLibraryConfig: vi.fn(),
  validateAssetLibraryConfig: vi.fn(),
}))

vi.mock('@/features/channels/api', () => ({
  getChannels: vi.fn(async ({ type }: { type?: number }) => ({
    success: true,
    data: {
      items:
        type === 45
          ? [{ id: 4, name: 'volces-yg-asset', type: 45, status: 1 }]
          : [],
      total: type === 45 ? 1 : 0,
      page: 1,
      page_size: 100,
    },
  })),
}))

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
})
