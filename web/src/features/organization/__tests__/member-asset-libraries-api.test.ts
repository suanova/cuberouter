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
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  getOrganizationMemberAssetLibraries,
  updateOrganizationMemberAssetLibraries,
} from '../api'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn() },
}))

const ORGANIZATION_ID = 7
const MEMBER_USER_ID = 9

describe('organization member asset libraries api', () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset()
    vi.mocked(api.put).mockReset()
  })

  it('reads the assignment and the available libraries through the member-surface endpoint', async () => {
    const view = {
      library_ids: ['wumi-ark'],
      available: [{ library_id: 'wumi-ark', project_name: 'default' }],
    }
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: view },
    })

    await expect(
      getOrganizationMemberAssetLibraries(
        'member',
        ORGANIZATION_ID,
        MEMBER_USER_ID
      )
    ).resolves.toEqual(view)
    expect(api.get).toHaveBeenCalledWith(
      `/api/organizations/${ORGANIZATION_ID}/members/${MEMBER_USER_ID}/asset-libraries`
    )
  })

  it('throws when the read is refused as HTTP 200', async () => {
    // A refused read must not default to an empty assignment: saving the empty
    // record would clear libraries the operator never saw.
    vi.mocked(api.get).mockResolvedValue({
      data: { success: false, message: 'member not active' },
    })

    await expect(
      getOrganizationMemberAssetLibraries(
        'member',
        ORGANIZATION_ID,
        MEMBER_USER_ID
      )
    ).rejects.toThrow('member not active')
  })

  it('replaces the assignment with the full library id list', async () => {
    vi.mocked(api.put).mockResolvedValue({ data: { success: true } })

    await updateOrganizationMemberAssetLibraries(
      'member',
      ORGANIZATION_ID,
      MEMBER_USER_ID,
      ['wumi-ark', 'video-ark']
    )

    expect(api.put).toHaveBeenCalledWith(
      `/api/organizations/${ORGANIZATION_ID}/members/${MEMBER_USER_ID}/asset-libraries`,
      { library_ids: ['wumi-ark', 'video-ark'] },
      { skipErrorHandler: true, skipBusinessError: true }
    )
  })

  it('revokes every library with an empty list', async () => {
    vi.mocked(api.put).mockResolvedValue({ data: { success: true } })

    await updateOrganizationMemberAssetLibraries(
      'member',
      ORGANIZATION_ID,
      MEMBER_USER_ID,
      []
    )

    expect(api.put).toHaveBeenCalledWith(
      `/api/organizations/${ORGANIZATION_ID}/members/${MEMBER_USER_ID}/asset-libraries`,
      { library_ids: [] },
      { skipErrorHandler: true, skipBusinessError: true }
    )
  })
})
