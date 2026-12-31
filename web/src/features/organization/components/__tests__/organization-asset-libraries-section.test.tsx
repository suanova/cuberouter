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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, test, vi } from 'vitest'

import {
  createOrganizationAssetLibrary,
  deleteOrganizationAssetLibrary,
  listOrganizationAssetLibraries,
  updateOrganizationAssetLibrary,
} from '../../api'
import type { OrganizationSurface } from '../../lib/organization-surface'
import type { OrganizationAssetLibrary } from '../../types'
import { OrganizationAssetLibrariesSection } from '../organization-asset-libraries-section'
import { OrganizationPageProvider } from '../organization-page-provider'

const toastMocks = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))

vi.mock('sonner', () => ({ toast: toastMocks }))

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../api')>()),
  listOrganizationAssetLibraries: vi.fn(),
  createOrganizationAssetLibrary: vi.fn(),
  updateOrganizationAssetLibrary: vi.fn(),
  deleteOrganizationAssetLibrary: vi.fn(),
}))

const listMock = vi.mocked(listOrganizationAssetLibraries)
const createMock = vi.mocked(createOrganizationAssetLibrary)
const updateMock = vi.mocked(updateOrganizationAssetLibrary)
const deleteMock = vi.mocked(deleteOrganizationAssetLibrary)

const ORGANIZATION_ID = 7
const DEFAULT_ENDPOINT = 'https://ark.cn-beijing.volcengineapi.com'
const MASKED_ACCESS_KEY = 'AKLT****9f2c'
const MASKED_SECRET_KEY = 'SKLT****7abc'
const RAW_ACCESS_KEY = 'AKLTPLAIN123456'
const RAW_SECRET_KEY = 'SKLTPLAIN123456'

function assetLibrary(
  overrides: Partial<OrganizationAssetLibrary> = {}
): OrganizationAssetLibrary {
  return {
    id: 11,
    library_id: 'wumi-ark',
    provider: 'ark',
    access_key_masked: MASKED_ACCESS_KEY,
    secret_key_masked: MASKED_SECRET_KEY,
    project_name: 'default',
    endpoint: DEFAULT_ENDPOINT,
    region: 'cn-beijing',
    qps: 8,
    created_at: 1_799_000_000,
    updated_at: 1_799_000_500,
    ...overrides,
  }
}

/**
 * The view the backend sends carries masked credentials only. This fixture adds
 * hypothetical plaintext fields to prove the table renders the masked columns
 * and never surfaces anything else, even if a response ever carried more.
 */
function libraryWithPlaintextFields(): OrganizationAssetLibrary {
  return {
    ...assetLibrary(),
    access_key: RAW_ACCESS_KEY,
    secret_key: RAW_SECRET_KEY,
  } as OrganizationAssetLibrary
}

function renderSection(
  props: {
    canManage?: boolean
    readOnly?: boolean
    surface?: OrganizationSurface
  } = {}
) {
  const onUpdated = vi.fn()
  const onForbidden = vi.fn()
  const view = render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <OrganizationPageProvider
        surface={props.surface ?? 'member'}
        search={{}}
        navigate={() => undefined}
      >
        <OrganizationAssetLibrariesSection
          organizationId={ORGANIZATION_ID}
          canManage={props.canManage ?? true}
          readOnly={props.readOnly ?? false}
          onUpdated={onUpdated}
          onForbidden={onForbidden}
        />
      </OrganizationPageProvider>
    </QueryClientProvider>
  )
  return { ...view, onUpdated, onForbidden }
}

beforeEach(() => {
  listMock.mockReset()
  createMock.mockReset()
  updateMock.mockReset()
  deleteMock.mockReset()
  toastMocks.success.mockReset()
  toastMocks.error.mockReset()
  listMock.mockResolvedValue({ success: true, data: { items: [] } })
})

test('renders each library with masked credentials and its configuration', async () => {
  listMock.mockResolvedValue({
    success: true,
    data: { items: [libraryWithPlaintextFields()] },
  })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  expect(within(row).getByText('wumi-ark')).toBeInTheDocument()
  expect(within(row).getByText('default')).toBeInTheDocument()
  expect(within(row).getByText(DEFAULT_ENDPOINT)).toBeInTheDocument()
  expect(within(row).getByText('cn-beijing')).toBeInTheDocument()
  expect(within(row).getByText('8')).toBeInTheDocument()
  expect(within(row).getByText(MASKED_ACCESS_KEY)).toBeInTheDocument()
  expect(within(row).getByText(MASKED_SECRET_KEY)).toBeInTheDocument()

  expect(screen.queryByText(RAW_ACCESS_KEY)).not.toBeInTheDocument()
  expect(screen.queryByText(RAW_SECRET_KEY)).not.toBeInTheDocument()
})

test('explains the credential and project requirements up front', async () => {
  renderSection()

  expect(await screen.findByText(/same Volcengine account/)).toBeInTheDocument()
  expect(screen.getByText(/upstream API key/)).toBeInTheDocument()
  expect(screen.getByText(/not verified automatically/)).toBeInTheDocument()
})

test('creates an asset library with the full payload and refreshes the list', async () => {
  const user = userEvent.setup()
  const created = assetLibrary()
  listMock
    .mockResolvedValueOnce({ success: true, data: { items: [] } })
    .mockResolvedValueOnce({ success: true, data: { items: [created] } })
  createMock.mockResolvedValue({ success: true, data: created })
  renderSection()

  expect(
    await screen.findByText('No asset libraries configured.')
  ).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Add asset library' }))
  await user.type(screen.getByLabelText('Library ID'), 'wumi-ark')
  await user.type(screen.getByLabelText('Access Key'), 'AKLTRawAccess')
  await user.type(screen.getByLabelText('Secret Key'), 'SKLTRawSecret')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(createMock).toHaveBeenCalledWith('member', ORGANIZATION_ID, {
      library_id: 'wumi-ark',
      access_key: 'AKLTRawAccess',
      secret_key: 'SKLTRawSecret',
      project_name: 'default',
      endpoint: DEFAULT_ENDPOINT,
      region: 'cn-beijing',
      qps: 8,
    })
  )
  await waitFor(() => expect(listMock).toHaveBeenCalledTimes(2))
  expect(
    await screen.findByRole('row', { name: /wumi-ark/ })
  ).toBeInTheDocument()
  expect(toastMocks.success).toHaveBeenCalledWith('Asset library created')
})

test('edits a library with a readonly id and keeps blank credentials unchanged', async () => {
  const user = userEvent.setup()
  const existing = assetLibrary()
  listMock.mockResolvedValue({
    success: true,
    data: { items: [existing] },
  })
  updateMock.mockResolvedValue({ success: true, data: existing })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  await user.click(within(row).getByRole('button', { name: 'Edit' }))

  const idInput = screen.getByLabelText('Library ID')
  expect(idInput).toBeDisabled()
  expect(idInput).toHaveValue('wumi-ark')
  expect(screen.getByLabelText('Access Key')).toHaveValue('')
  expect(screen.getByLabelText('Secret Key')).toHaveValue('')
  expect(
    screen.getByText(/Changing the endpoint requires re-entering both credentials/)
  ).toBeInTheDocument()

  const projectInput = screen.getByLabelText('Project Name')
  await user.clear(projectInput)
  await user.type(projectInput, 'production')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(updateMock).toHaveBeenCalledWith(
      'member',
      ORGANIZATION_ID,
      'wumi-ark',
      {
        project_name: 'production',
        endpoint: DEFAULT_ENDPOINT,
        region: 'cn-beijing',
        qps: 8,
      }
    )
  )
})

test('replaces both credentials when an edit supplies them', async () => {
  const user = userEvent.setup()
  const existing = assetLibrary()
  listMock.mockResolvedValue({
    success: true,
    data: { items: [existing] },
  })
  updateMock.mockResolvedValue({ success: true, data: existing })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  await user.click(within(row).getByRole('button', { name: 'Edit' }))
  await user.type(screen.getByLabelText('Access Key'), 'AKLTNewAccess')
  await user.type(screen.getByLabelText('Secret Key'), 'SKLTNewSecret')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(updateMock).toHaveBeenCalledWith(
      'member',
      ORGANIZATION_ID,
      'wumi-ark',
      {
        access_key: 'AKLTNewAccess',
        secret_key: 'SKLTNewSecret',
        project_name: 'default',
        endpoint: DEFAULT_ENDPOINT,
        region: 'cn-beijing',
        qps: 8,
      }
    )
  )
})

test('rejects an edit that supplies only one of the two credentials', async () => {
  const user = userEvent.setup()
  listMock.mockResolvedValue({
    success: true,
    data: { items: [assetLibrary()] },
  })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  await user.click(within(row).getByRole('button', { name: 'Edit' }))
  await user.type(screen.getByLabelText('Access Key'), 'AKOnly')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  expect(
    await screen.findByText(
      'Provide both Access Key and Secret Key, or leave both blank.'
    )
  ).toBeInTheDocument()
  expect(updateMock).not.toHaveBeenCalled()
})

test('shows the server refusal inside the create dialog and keeps it open', async () => {
  const user = userEvent.setup()
  listMock.mockResolvedValue({ success: true, data: { items: [] } })
  createMock.mockRejectedValueOnce({
    response: {
      status: 400,
      data: {
        success: false,
        message: 'asset library id "wumi-ark" already exists',
      },
    },
  })
  renderSection()

  await screen.findByText('No asset libraries configured.')
  await user.click(screen.getByRole('button', { name: 'Add asset library' }))
  await user.type(screen.getByLabelText('Library ID'), 'wumi-ark')
  await user.type(screen.getByLabelText('Access Key'), 'AKLTRawAccess')
  await user.type(screen.getByLabelText('Secret Key'), 'SKLTRawSecret')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  expect(
    await screen.findByText('asset library id "wumi-ark" already exists')
  ).toBeInTheDocument()
  expect(screen.getByLabelText('Library ID')).toHaveValue('wumi-ark')
})

test('deletes a library without force when it has no assets', async () => {
  const user = userEvent.setup()
  listMock
    .mockResolvedValueOnce({
      success: true,
      data: { items: [assetLibrary()] },
    })
    .mockResolvedValueOnce({ success: true, data: { items: [] } })
  deleteMock.mockResolvedValue({ success: true })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  await user.click(within(row).getByRole('button', { name: 'Delete' }))
  const confirm = await screen.findByRole('alertdialog')
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

  await waitFor(() =>
    expect(deleteMock).toHaveBeenCalledWith(
      'member',
      ORGANIZATION_ID,
      'wumi-ark',
      false
    )
  )
  await waitFor(() => expect(listMock).toHaveBeenCalledTimes(2))
  expect(
    await screen.findByText('No asset libraries configured.')
  ).toBeInTheDocument()
})

test('offers a force delete confirmation when the library still has assets', async () => {
  const user = userEvent.setup()
  listMock
    .mockResolvedValueOnce({
      success: true,
      data: { items: [assetLibrary()] },
    })
    .mockResolvedValueOnce({ success: true, data: { items: [] } })
  deleteMock
    .mockRejectedValueOnce({
      response: {
        status: 409,
        data: { success: false, message: 'asset library still has assets' },
      },
    })
    .mockResolvedValueOnce({ success: true })
  renderSection()

  const row = await screen.findByRole('row', { name: /wumi-ark/ })
  await user.click(within(row).getByRole('button', { name: 'Delete' }))
  const confirm = await screen.findByRole('alertdialog')
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

  expect(
    await screen.findByRole('button', { name: 'Force delete' })
  ).toBeInTheDocument()
  expect(screen.getByText(/still has assets/)).toBeInTheDocument()
  expect(deleteMock).toHaveBeenNthCalledWith(
    1,
    'member',
    ORGANIZATION_ID,
    'wumi-ark',
    false
  )

  await user.click(screen.getByRole('button', { name: 'Force delete' }))

  await waitFor(() =>
    expect(deleteMock).toHaveBeenNthCalledWith(
      2,
      'member',
      ORGANIZATION_ID,
      'wumi-ark',
      true
    )
  )
  await waitFor(() => expect(listMock).toHaveBeenCalledTimes(2))
  expect(toastMocks.success).toHaveBeenCalledWith('Asset library deleted')
})

test('hides write actions when the caller cannot manage asset libraries', async () => {
  listMock.mockResolvedValue({
    success: true,
    data: { items: [assetLibrary()] },
  })
  renderSection({ canManage: false })

  await screen.findByRole('row', { name: /wumi-ark/ })
  expect(
    screen.queryByRole('button', { name: 'Add asset library' })
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Delete' })
  ).not.toBeInTheDocument()
})

test('hides write actions when the organization is read-only', async () => {
  listMock.mockResolvedValue({
    success: true,
    data: { items: [assetLibrary()] },
  })
  renderSection({ canManage: true, readOnly: true })

  await screen.findByRole('row', { name: /wumi-ark/ })
  expect(
    screen.queryByRole('button', { name: 'Add asset library' })
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Delete' })
  ).not.toBeInTheDocument()
})

test('reads through the admin surface on the platform page', async () => {
  listMock.mockResolvedValue({ success: true, data: { items: [] } })
  renderSection({ surface: 'admin' })

  await waitFor(() =>
    expect(listMock).toHaveBeenCalledWith('admin', ORGANIZATION_ID)
  )
})
