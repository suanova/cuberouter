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

import { expect, test } from 'vitest'

import {
  normalizeAdminPermissions,
  updateAdminPermission,
  type PermissionCatalog,
} from '../admin-permissions'

const catalog: PermissionCatalog = {
  resources: ['channel', 'model_metadata'].map((resource) => ({
    resource,
    label_key: resource,
    actions: [
      { action: 'write', label_key: 'Write', description_key: 'Write' },
    ],
  })),
  roles: [
    {
      key: 'admin',
      name: 'Admin',
      built_in: true,
      superuser: false,
      grants: { channel: { write: true }, model_metadata: { write: true } },
    },
  ],
}

test('normalizing a legacy read-only account never grants metadata write', () => {
  const legacy = { channel: { write: false } }
  expect(normalizeAdminPermissions(legacy, catalog).model_metadata.write).toBe(
    false
  )
  expect(
    normalizeAdminPermissions(
      { ...legacy, model_metadata: { write: true } },
      catalog
    ).model_metadata.write
  ).toBe(true)
  expect(
    normalizeAdminPermissions(undefined, catalog).model_metadata.write
  ).toBe(true)
})

test('switching a channel editor to read-only clears global writes until explicitly granted', () => {
  const baseline = normalizeAdminPermissions(undefined, catalog)
  const reader = updateAdminPermission(baseline, 'channel', 'write', false)
  expect(reader.model_metadata.write).toBe(false)
  const editor = updateAdminPermission(reader, 'model_metadata', 'write', true)
  expect(editor.channel.write).toBe(false)
  expect(editor.model_metadata.write).toBe(true)
  expect(baseline.channel.write).toBe(true)
})
