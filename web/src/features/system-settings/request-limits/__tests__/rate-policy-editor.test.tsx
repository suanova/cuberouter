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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, vi } from 'vitest'

import { RateLimitSection } from '../rate-limit-section'
import { RatePolicyEditor } from '../rate-policy-editor'

const query = vi.hoisted(() => vi.fn())
vi.mock('../../hooks/use-system-options', () => ({ useSystemOptions: query }))
vi.mock('../../hooks/use-update-option', () => ({
  useUpdateOption: () => ({ isPending: false }),
}))

describe('RatePolicyEditor', () => {
  it('keeps the policy unavailable on loading and option query errors', () => {
    const section = (
      <RateLimitSection
        defaultValues={{
          ModelRequestRateLimitEnabled: false,
          ModelRequestRateLimitDurationMinutes: 1,
          ModelRequestRateLimitCount: 10,
          ModelRequestRateLimitSuccessCount: 1,
        }}
      />
    )
    query.mockReturnValue({ isPending: true })
    const { rerender } = render(section)
    expect(screen.getByRole('status')).toBeVisible()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    query.mockReturnValue({ isSuccess: false })
    rerender(<RateLimitSection {...section.props} />)
    expect(screen.getByRole('alert')).toBeVisible()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    query.mockReturnValue({ isSuccess: true, data: { success: false } })
    rerender(<RateLimitSection {...section.props} />)
    expect(screen.getByRole('alert')).toBeVisible()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })
  it('submits the legacy form independently of the policy form', async () => {
    const user = userEvent.setup()
    const save = vi.fn()
    const legacy = vi.fn()
    render(
      <RatePolicyEditor pending={false} save={save}>
        <form
          onSubmit={(event) => {
            event.preventDefault()
            legacy()
          }}
        >
          <button type='submit'>Save legacy limits</button>
        </form>
      </RatePolicyEditor>
    )
    const button = screen.getByRole('button', { name: 'Save legacy limits' })
    expect(button.closest('form')?.parentElement?.closest('form')).toBeNull()
    await user.click(button)
    expect(legacy).toHaveBeenCalledOnce()
    expect(save).not.toHaveBeenCalled()
  })

  it('keeps legacy settings until switching modes and rejects a global rule', async () => {
    const user = userEvent.setup()
    const save = vi.fn().mockResolvedValue(undefined)
    render(
      <RatePolicyEditor pending={false} save={save}>
        Legacy controls
      </RatePolicyEditor>
    )
    expect(screen.getByText('Legacy controls')).toBeVisible()
    await user.click(
      screen.getByRole('switch', { name: 'Use user and model limits' })
    )
    expect(screen.queryByText('Legacy controls')).not.toBeInTheDocument()
    expect(
      screen.getByText(/generation requests without a supported output limit/)
    ).toBeVisible()
    await user.click(
      screen.getByRole('button', { name: 'Add rate limit rule' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    )
    expect(await screen.findByRole('alert')).toBeVisible()
    expect(save).not.toHaveBeenCalled()
    await user.type(screen.getByLabelText('Public model name'), 'chat')
    await user.selectOptions(screen.getByLabelText('Metric'), 'tokens')
    await user.click(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    )
    expect(save).not.toHaveBeenCalled()
    await user.clear(
      screen.getByLabelText(
        'Default output limit for TPM (tokens per candidate)'
      )
    )
    await user.type(
      screen.getByLabelText(
        'Default output limit for TPM (tokens per candidate)'
      ),
      '100'
    )
    await user.click(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    )
    await waitFor(() => expect(save).toHaveBeenCalledOnce())
    expect(JSON.parse(save.mock.calls[0][0])).toMatchObject({
      mode: 'rules',
      output_budget: 100,
      rules: [{ model: 'chat', metric: 'tokens', user_id: 0 }],
    })
  })
  it('checks the public model name against the 255-byte UTF-8 limit', async () => {
    const user = userEvent.setup()
    const save = vi.fn()
    render(
      <RatePolicyEditor pending={false} save={save}>
        Legacy controls
      </RatePolicyEditor>
    )
    await user.click(
      screen.getByRole('switch', { name: 'Use user and model limits' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Add rate limit rule' })
    )
    const model = screen.getByLabelText('Public model name')
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    const name = '模'.repeat(85)
    await user.click(model)
    await user.paste(name + '1')
    await user.click(submit)
    expect(await screen.findByRole('alert')).toBeVisible()
    expect(save).not.toHaveBeenCalled()
    await user.clear(model)
    await user.paste(name)
    await user.click(submit)
    await waitFor(() => expect(save).toHaveBeenCalledOnce())
    expect(JSON.parse(save.mock.calls[0][0]).rules[0].model).toBe(name)
  })

  it('shows all matching scopes, then updates the preview on disable and deletion', async () => {
    const user = userEvent.setup()
    const raw = JSON.stringify({
      mode: 'rules',
      output_budget: 100,
      rules: [
        { id: 1, user_id: 7, model: '' },
        { id: 2, user_id: 0, model: 'chat' },
        { id: 3, user_id: 7, model: 'chat' },
        { id: 4, user_id: 8, model: 'other' },
      ].map((rule) => ({
        ...rule,
        metric: 'requests',
        window_seconds: 60,
        limit: 10,
        enabled: true,
      })),
    })
    render(
      <RatePolicyEditor raw={raw} pending={false} save={vi.fn()}>
        Legacy controls
      </RatePolicyEditor>
    )
    await user.type(screen.getByLabelText('Filter by user ID'), '7')
    await user.type(screen.getByLabelText('Filter by public model'), 'chat')
    const preview = within(screen.getByRole('status'))
    expect(preview.getAllByRole('listitem')).toHaveLength(3)
    await user.click(screen.getAllByRole('switch', { name: 'Enabled' })[0])
    expect(preview.getAllByRole('listitem')).toHaveLength(2)
    await user.click(screen.getAllByRole('button', { name: 'Delete' })[1])
    expect(preview.getAllByRole('listitem')).toHaveLength(1)
    expect(preview.getByText(/#3/)).toBeVisible()
  })
  it('asks before disabling all limits and respects cancellation', async () => {
    const user = userEvent.setup()
    const save = vi.fn()
    const confirm = vi
      .spyOn(window, 'confirm')
      .mockReturnValueOnce(false)
      .mockReturnValueOnce(true)
    try {
      render(
        <RatePolicyEditor pending={false} save={save}>
          Legacy controls
        </RatePolicyEditor>
      )
      await user.click(
        screen.getByRole('switch', { name: 'Use user and model limits' })
      )
      const button = screen.getByRole('button', {
        name: 'Save rate limit policy',
      })
      await user.click(button)
      await waitFor(() => expect(confirm).toHaveBeenCalledOnce())
      expect(save).not.toHaveBeenCalled()
      await user.click(button)
      await waitFor(() => expect(save).toHaveBeenCalledOnce())
    } finally {
      confirm.mockRestore()
    }
  })
  it('prevents overwriting unreadable policy data', () => {
    render(
      <RatePolicyEditor raw='{' pending={false} save={vi.fn()}>
        Legacy controls
      </RatePolicyEditor>
    )
    expect(screen.getByRole('alert')).toBeVisible()
    expect(screen.getByText('Legacy controls')).toBeVisible()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })
})
