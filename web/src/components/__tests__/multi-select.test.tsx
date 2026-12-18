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
import { useState } from 'react'
import { expect, test } from 'vitest'

import { MultiSelect } from '../multi-select'

const OPTIONS = ['gpt-4o', 'gpt-4o-mini', 'claude-3', 'deepseek-v4'].map(
  (model) => ({ label: model, value: model })
)

function ControlledMultiSelect() {
  const [selected, setSelected] = useState<string[]>([])
  return (
    <MultiSelect
      options={OPTIONS}
      selected={selected}
      onChange={setSelected}
      placeholder='Select models'
    />
  )
}

function chips(): string[] {
  return [
    ...document.querySelectorAll(
      '[data-slot="combobox-chips"] [data-slot="combobox-chip"]'
    ),
  ].map((chip) => chip.textContent?.trim() ?? '')
}

test('keeps the list open after picking from a search so more matches can be picked', async () => {
  const user = userEvent.setup()
  render(<ControlledMultiSelect />)

  const input = screen.getByRole('combobox', { name: 'Select models' })
  await user.click(input)
  await user.type(input, 'gpt')
  await user.click(await screen.findByRole('option', { name: 'gpt-4o' }))

  // The pick itself clears the query, and the list must stay open; otherwise
  // picking several matches of one search needs the list reopened per pick.
  expect(input).toHaveAttribute('aria-expanded', 'true')
  await user.click(await screen.findByRole('option', { name: 'gpt-4o-mini' }))

  expect(chips()).toEqual(['gpt-4o', 'gpt-4o-mini'])
})

test('keeps the search query and filtered matches after a pick', async () => {
  const user = userEvent.setup()
  render(<ControlledMultiSelect />)

  const input = screen.getByRole('combobox', { name: 'Select models' })
  await user.click(input)
  await user.type(input, 'gpt')
  await user.click(await screen.findByRole('option', { name: 'gpt-4o' }))

  expect(input).toHaveValue('gpt')
  expect(
    screen.queryByRole('option', { name: 'claude-3' })
  ).not.toBeInTheDocument()
  await user.click(await screen.findByRole('option', { name: 'gpt-4o-mini' }))
  expect(chips()).toEqual(['gpt-4o', 'gpt-4o-mini'])
})

test('closes the list only on an outside click while a search is active', async () => {
  const user = userEvent.setup()
  render(<ControlledMultiSelect />)

  const input = screen.getByRole('combobox', { name: 'Select models' })
  await user.click(input)
  await user.type(input, 'gpt')
  await user.click(await screen.findByRole('option', { name: 'gpt-4o' }))
  expect(input).toHaveAttribute('aria-expanded', 'true')

  await user.click(document.body)
  expect(input).toHaveAttribute('aria-expanded', 'false')
  expect(input).toHaveValue('')
  expect(chips()).toEqual(['gpt-4o'])
})

test('still closes the list on Escape after a search', async () => {
  const user = userEvent.setup()
  render(<ControlledMultiSelect />)

  const input = screen.getByRole('combobox', { name: 'Select models' })
  await user.click(input)
  await user.type(input, 'gpt')
  await user.keyboard('{Escape}')

  expect(input).toHaveAttribute('aria-expanded', 'false')
})

test('keeps the list open when a filtered match is picked with the keyboard', async () => {
  const user = userEvent.setup()
  render(<ControlledMultiSelect />)

  const input = screen.getByRole('combobox', { name: 'Select models' })
  await user.click(input)
  await user.type(input, 'claude')
  await user.keyboard('{ArrowDown}{Enter}')

  expect(chips()).toEqual(['claude-3'])
  expect(input).toHaveAttribute('aria-expanded', 'true')
})
