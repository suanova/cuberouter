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
import { describe, expect, test } from 'vitest'

import { Checkbox } from '../checkbox'

describe('Checkbox state appearance', () => {
  test('renders a dash mark distinct from the tick when indeterminate', () => {
    render(<Checkbox indeterminate aria-label='Select all' />)

    const checkbox = screen.getByRole('checkbox', { name: 'Select all' })
    expect(checkbox).toHaveAttribute('aria-checked', 'mixed')
    expect(checkbox.className).toContain('data-indeterminate:bg-primary')
    expect(checkbox.className).toContain('data-indeterminate:border-primary')

    const indicator = checkbox.querySelector("[data-slot='checkbox-indicator']")
    expect(indicator).not.toBeNull()
    expect(
      indicator?.querySelector("[data-slot='checkbox-indicator-indeterminate']")
    ).not.toBeNull()
    expect(indicator?.querySelector('svg')).toBeNull()
  })

  test('renders the tick mark when checked', () => {
    render(<Checkbox checked aria-label='Select all' />)

    const checkbox = screen.getByRole('checkbox', { name: 'Select all' })
    expect(checkbox).toHaveAttribute('aria-checked', 'true')
    expect(checkbox.className).toContain('data-checked:bg-primary')

    const indicator = checkbox.querySelector("[data-slot='checkbox-indicator']")
    expect(indicator?.querySelector('svg')).not.toBeNull()
    expect(
      indicator?.querySelector("[data-slot='checkbox-indicator-indeterminate']")
    ).toBeNull()
  })

  test('hides the indicator when unchecked', () => {
    render(<Checkbox aria-label='Select all' />)

    const checkbox = screen.getByRole('checkbox', { name: 'Select all' })
    expect(checkbox).toHaveAttribute('aria-checked', 'false')
    expect(
      checkbox.querySelector("[data-slot='checkbox-indicator']")
    ).toBeNull()
  })
})
