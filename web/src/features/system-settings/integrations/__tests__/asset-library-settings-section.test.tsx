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
import { useState } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { validateAssetProviderConfig } from '../../api'
import { SettingsPageProvider } from '../../components/settings-page-context'
import { AssetLibrarySettingsSection } from '../asset-library-settings-section'

const { updateOptionMock } = vi.hoisted(() => ({
  updateOptionMock: vi.fn(),
}))

vi.mock('../../hooks/use-update-option', () => ({
  useUpdateOption: () => ({
    mutateAsync: updateOptionMock,
    isPending: false,
  }),
}))

vi.mock('../../api', () => ({
  validateAssetProviderConfig: vi.fn(),
}))

vi.mock('@/features/channels/api', () => ({
  getChannels: vi.fn(async ({ type }: { type?: number }) => ({
    success: true,
    data: {
      items:
        type === 45 ? [{ id: 54, name: 'ark-asset', type: 45, status: 1 }] : [],
      total: type === 45 ? 1 : 0,
      page: 1,
      page_size: 100,
    },
  })),
}))

const configuredRaw = JSON.stringify({
  ark: {
    channel_id: 54,
    project_name: 'default',
    endpoint: 'https://ark.cn-beijing.volcengineapi.com',
    region: 'cn-beijing',
    qps: 8,
    groups: ['yiguang'],
  },
})

function renderSection(raw = configuredRaw) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  function Harness() {
    const [actionsContainer, setActionsContainer] =
      useState<HTMLDivElement | null>(null)
    return (
      <SettingsPageProvider actionsContainer={actionsContainer}>
        <div ref={setActionsContainer} />
        <AssetLibrarySettingsSection
          defaultValues={{ AssetProviderChannels: raw }}
        />
      </SettingsPageProvider>
    )
  }
  render(
    <QueryClientProvider client={queryClient}>
      <Harness />
    </QueryClientProvider>
  )
}

describe('AssetLibrarySettingsSection', () => {
  beforeEach(() => {
    updateOptionMock.mockReset()
    updateOptionMock.mockResolvedValue({ success: true, message: '' })
    vi.mocked(validateAssetProviderConfig).mockReset()
    vi.mocked(validateAssetProviderConfig).mockResolvedValue({
      success: true,
      data: { warnings: [] },
    })
  })

  test('shows configured channel and validation warnings from the backend', async () => {
    vi.mocked(validateAssetProviderConfig).mockResolvedValue({
      success: true,
      data: { warnings: ['asset provider channel #54 is disabled (status=2)'] },
    })
    renderSection()

    expect(
      await screen.findByText('#54 ark-asset (VolcEngine)')
    ).toBeInTheDocument()
    expect(
      await screen.findByText(
        'asset provider channel #54 is disabled (status=2)'
      )
    ).toBeInTheDocument()
    expect(screen.getByLabelText('Project name')).toHaveValue('default')
    expect(screen.getByLabelText('Allowed groups')).toHaveValue('yiguang')
  })

  test('saves the serialized ark configuration through the option API', async () => {
    renderSection()

    fireEvent.change(screen.getByLabelText('Project name'), {
      target: { value: 'plant' },
    })
    fireEvent.change(screen.getByLabelText('Allowed groups'), {
      target: { value: 'yiguang, default, yiguang' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: 'Save Asset Library settings' })
    )

    await waitFor(() => {
      expect(updateOptionMock).toHaveBeenCalledWith({
        key: 'AssetProviderChannels',
        value: expect.any(String),
      })
    })
    const saved = JSON.parse(updateOptionMock.mock.calls[0][0].value)
    expect(saved).toEqual({
      ark: {
        channel_id: 54,
        project_name: 'plant',
        endpoint: 'https://ark.cn-beijing.volcengineapi.com',
        region: 'cn-beijing',
        qps: 8,
        groups: ['yiguang', 'default'],
      },
    })
  })
})
