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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { updatePriceSheetSettings } from '../../api'
import { PriceSheetSettingsDialog } from '../price-sheet-settings-dialog'

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return {
    ...actual,
    updatePriceSheetSettings: vi.fn(),
  }
})

const configuredSettings = {
  astraflow_public_api_key: 'pub-1',
  astraflow_private_api_key_set: true,
}

beforeEach(() => {
  vi.mocked(updatePriceSheetSettings).mockResolvedValue({
    success: true,
    message: '',
    data: configuredSettings,
  })
})

describe('PriceSheetSettingsDialog', () => {
  test('shows the keep-unchanged placeholder when a private key is configured', () => {
    render(
      <PriceSheetSettingsDialog
        open
        onOpenChange={vi.fn()}
        settings={configuredSettings}
        onSaved={vi.fn()}
      />
    )

    expect(
      screen.getByPlaceholderText(/leave blank to keep unchanged/i)
    ).toBeInTheDocument()
  })

  test('saving with a blank private key omits it from the payload', async () => {
    const onSaved = vi.fn()
    render(
      <PriceSheetSettingsDialog
        open
        onOpenChange={vi.fn()}
        settings={configuredSettings}
        onSaved={onSaved}
      />
    )

    await userEvent.click(screen.getByRole('button', { name: /Save/ }))

    await waitFor(() => {
      expect(updatePriceSheetSettings).toHaveBeenCalledWith({
        astraflow_public_api_key: 'pub-1',
      })
    })
    expect(onSaved).toHaveBeenCalled()
  })
})
