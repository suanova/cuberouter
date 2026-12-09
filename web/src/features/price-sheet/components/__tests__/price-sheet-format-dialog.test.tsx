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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { PriceSheetFormatDialog } from '../price-sheet-format-dialog'

const writeText = vi.fn()

beforeEach(() => {
  writeText.mockReset()
  writeText.mockResolvedValue(undefined)
  Object.assign(navigator, { clipboard: { writeText } })
})

describe('PriceSheetFormatDialog', () => {
  test('shows the format requirements and the upload error', () => {
    render(
      <PriceSheetFormatDialog
        open
        onOpenChange={vi.fn()}
        error='file name must be UC<MMDD>.xlsx, e.g. UC1201.xlsx'
      />
    )

    expect(screen.getByText('Discount sheet format')).toBeInTheDocument()
    expect(
      screen.getByText('file name must be UC<MMDD>.xlsx, e.g. UC1201.xlsx')
    ).toBeInTheDocument()
    expect(screen.getAllByText(/UC<MMDD>\.xlsx/).length).toBeGreaterThan(0)
    expect(screen.getByText(/Qwen\/Qwen3-Coder/)).toBeInTheDocument()
  })

  test('copies a plain-text description of the format', async () => {
    render(<PriceSheetFormatDialog open onOpenChange={vi.fn()} error={null} />)

    await userEvent.click(
      screen.getByRole('button', { name: 'Copy format description' })
    )

    expect(writeText).toHaveBeenCalledTimes(1)
    const text = writeText.mock.calls[0][0] as string
    expect(text).toContain('UC<MMDD>.xlsx')
    expect(text).toContain('A1 = id, B1 = 折扣')
    expect(text).toContain('Qwen/Qwen3-Coder\t0.85')
  })
})

test('keeps the content scrollable within the viewport', () => {
  render(<PriceSheetFormatDialog open onOpenChange={vi.fn()} error={null} />)

  const dialog = screen.getByRole('dialog')
  expect(dialog).toHaveClass('max-h-[85vh]')
  expect(dialog).toHaveClass('overflow-y-auto')
})
