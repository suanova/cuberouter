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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Toaster, toast } from 'sonner'
import { afterEach, describe, it, expect, vi } from 'vitest'

import { RateLimitSection } from '../rate-limit-section'
import { RatePolicyEditor } from '../rate-policy-editor'

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/lib/api', () => ({ api: http }))

const original = {
  mode: 'rules',
  output_budget: 40,
  rules: [
    {
      id: 1,
      user_id: 0,
      model: 'chat',
      metric: 'requests',
      window_seconds: 60,
      limit: 10,
      enabled: true,
    },
  ],
}
const rawPolicy = JSON.stringify(original)
function options(raw?: string, supported = true) {
  return {
    data: {
      success: true,
      ...(supported && { supports_model_rate_limit_policy: true }),
      data: raw ? [{ key: 'ModelRateLimitPolicy', value: raw }] : [],
    },
  }
}
function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  render(
    <QueryClientProvider client={client}>
      <RateLimitSection
        defaultValues={{
          ModelRequestRateLimitEnabled: false,
          ModelRequestRateLimitDurationMinutes: 1,
          ModelRequestRateLimitCount: 10,
          ModelRequestRateLimitSuccessCount: 1,
        }}
      />
    </QueryClientProvider>
  )
  return client
}

afterEach(() => {
  toast.dismiss()
  vi.resetAllMocks()
  vi.restoreAllMocks()
})

describe('RateLimitSection', () => {
  it('blocks saves during a refresh and checks the returned policy for conflicts', async () => {
    const user = userEvent.setup()
    const refresh = Promise.withResolvers<unknown>()
    http.get
      .mockResolvedValueOnce(options(rawPolicy))
      .mockReturnValueOnce(refresh.promise)
    const client = renderSection()
    const model = await screen.findByLabelText('Public model name')
    await user.type(model, '-draft')
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    expect(submit).toBeEnabled()

    await act(async () => {
      void client.invalidateQueries({ queryKey: ['system-options'] })
    })
    await waitFor(() => expect(submit).toBeDisabled())
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await user.type(model, '-2{Enter}')
    expect(model).toHaveValue('chat-draft-2')
    expect(http.put).not.toHaveBeenCalled()

    refresh.resolve(options(rawPolicy.replace('chat', 'new-model')))
    await user.click(
      await screen.findByRole('button', { name: 'Load saved policy' })
    )
    expect(screen.getByLabelText('Public model name')).toHaveValue('new-model')
    expect(submit).toBeDisabled()
    expect(http.put).not.toHaveBeenCalled()
  })

  it('does not overwrite a newer policy received while confirming a save', async () => {
    const user = userEvent.setup()
    http.get.mockResolvedValueOnce(options(rawPolicy))
    const client = renderSection()
    await user.click(await screen.findByRole('switch', { name: 'Enabled' }))
    vi.spyOn(window, 'confirm').mockImplementationOnce(() => {
      client.setQueryData(
        ['system-options'],
        options(rawPolicy.replace('chat', 'new-model')).data
      )
      return true
    })
    await user.click(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    )
    expect(
      await screen.findByRole('button', { name: 'Load saved policy' })
    ).toBeVisible()
    expect(http.put).not.toHaveBeenCalled()
  })

  it('rejects duplicate rule IDs even when one of the rules is disabled', async () => {
    const duplicate = { ...original.rules[0], model: 'other', enabled: false }
    http.get.mockResolvedValue(
      options(
        JSON.stringify({ ...original, rules: [...original.rules, duplicate] })
      )
    )
    renderSection()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /rule IDs must be unique/i
    )
    expect(screen.queryByLabelText('Public model name')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Save rate limit policy' })
    ).not.toBeInTheDocument()
    expect(http.put).not.toHaveBeenCalled()
  })

  it('retries a temporarily unreadable policy without losing the draft', async () => {
    const user = userEvent.setup()
    const retry = Promise.withResolvers<unknown>()
    http.get
      .mockResolvedValueOnce(options(rawPolicy))
      .mockResolvedValueOnce(options('null'))
      .mockReturnValueOnce(retry.promise)
    const client = renderSection()
    await user.type(await screen.findByLabelText('Public model name'), '-draft')
    await act(() => client.invalidateQueries({ queryKey: ['system-options'] }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(/Cannot read/)
    const button = within(alert).getByRole('button', { name: 'Retry' })
    await user.click(button)
    await waitFor(() => expect(button).toBeDisabled())
    expect(
      screen.queryByRole('button', { name: 'Save rate limit policy' })
    ).not.toBeInTheDocument()
    retry.resolve(options(rawPolicy))
    expect(await screen.findByLabelText('Public model name')).toHaveValue(
      'chat-draft'
    )
    expect(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    ).toBeEnabled()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(http.put).not.toHaveBeenCalled()
  })

  it.each(['initial load', 'refresh with a draft'])(
    'blocks policy writes when an unknown field appears on %s',
    async (scenario) => {
      const user = userEvent.setup()
      const editing = scenario === 'refresh with a draft'
      if (editing) http.get.mockResolvedValueOnce(options(rawPolicy))
      http.get.mockResolvedValueOnce(
        options(JSON.stringify({ ...original, future_option: true }))
      )
      const client = renderSection()
      if (editing) {
        await user.type(
          await screen.findByLabelText('Public model name'),
          '-draft'
        )
        await act(() =>
          client.invalidateQueries({ queryKey: ['system-options'] })
        )
      }
      expect(await screen.findByRole('alert')).toHaveTextContent(
        /Upgrade the admin interface/
      )
      expect(
        screen.queryByRole('button', { name: 'Save rate limit policy' })
      ).not.toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: 'Keep my draft' })
      ).not.toBeInTheDocument()
      expect(http.put).not.toHaveBeenCalled()

      http.get.mockResolvedValueOnce(options(rawPolicy))
      await act(() =>
        client.invalidateQueries({ queryKey: ['system-options'] })
      )
      expect(await screen.findByLabelText('Public model name')).toHaveValue(
        editing ? 'chat-draft' : 'chat'
      )
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    }
  )

  it.each(['network error', 'unsuccessful response'])(
    'lets administrators retry an initial %s before editing the saved policy',
    async (failure) => {
      const user = userEvent.setup()
      const pending = Promise.withResolvers<unknown>()
      const retry = Promise.withResolvers<unknown>()
      http.get
        .mockReturnValueOnce(pending.promise)
        .mockReturnValueOnce(retry.promise)
      renderSection()
      expect(screen.getByRole('status')).toBeVisible()
      expect(screen.queryByRole('switch')).not.toBeInTheDocument()
      if (failure === 'network error') {
        pending.reject(new Error('Offline'))
      } else {
        pending.resolve({ data: { success: false } })
      }
      expect(await screen.findByRole('alert')).toBeVisible()
      expect(screen.queryByRole('switch')).not.toBeInTheDocument()
      await user.click(screen.getByRole('button', { name: 'Retry' }))
      expect(await screen.findByRole('status')).toBeVisible()
      expect(screen.queryByRole('switch')).not.toBeInTheDocument()
      retry.resolve(options(rawPolicy))
      expect(await screen.findByLabelText('Public model name')).toHaveValue(
        'chat'
      )
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
      expect(http.get).toHaveBeenCalledTimes(2)
      expect(http.put).not.toHaveBeenCalled()
    }
  )

  it('offers only legacy settings on a server that stores a policy but cannot enforce it', async () => {
    http.get.mockResolvedValue(options(rawPolicy, false))
    renderSection()
    expect(await screen.findByText(/Upgrade the server/)).toBeVisible()
    expect(
      screen.queryByRole('switch', { name: 'Use user and model limits' })
    ).not.toBeInTheDocument()
    expect(screen.getByText('Enable rate limiting')).toBeVisible()
  })

  it('writes a first policy via the option API, locks pending edits, and reloads it', async () => {
    const user = userEvent.setup()
    const pending = Promise.withResolvers<unknown>()
    http.get.mockResolvedValueOnce(options())
    http.put.mockReturnValueOnce(pending.promise)
    renderSection()
    await user.click(
      await screen.findByRole('switch', { name: 'Use user and model limits' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Add rate limit rule' })
    )
    const input = screen.getByLabelText('Public model name')
    await user.type(input, 'chat')
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    await user.click(submit)
    await waitFor(() =>
      expect(http.put).toHaveBeenCalledWith('/api/option/', {
        key: 'ModelRateLimitPolicy',
        value: expect.any(String),
      })
    )
    const raw = http.put.mock.calls[0][1].value
    expect(JSON.parse(raw)).toMatchObject({
      mode: 'rules',
      rules: [{ model: 'chat', enabled: true, limit: 1 }],
    })
    expect(submit).toBeDisabled()
    expect(input).toBeDisabled()
    http.get.mockResolvedValue(options(raw))
    pending.resolve({ data: { success: true } })
    await waitFor(() => expect(http.get).toHaveBeenCalledTimes(2))
    await waitFor(() =>
      expect(screen.getByLabelText('Public model name')).toBeEnabled()
    )
    expect(screen.getByLabelText('Public model name')).toHaveValue('chat')
    expect(
      screen.getByRole('button', { name: 'Save rate limit policy' })
    ).toBeDisabled()
  })

  it('clears a whitespace-only edit after a confirmed save with unchanged JSON', async () => {
    const user = userEvent.setup()
    http.get.mockResolvedValue(options(rawPolicy))
    http.put.mockResolvedValue({ data: { success: true } })
    renderSection()
    await user.type(await screen.findByLabelText('Public model name'), ' ')
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    expect(submit).toBeEnabled()
    await user.click(submit)
    await waitFor(() => expect(http.get).toHaveBeenCalledTimes(2))
    expect(http.put).toHaveBeenCalledWith('/api/option/', {
      key: 'ModelRateLimitPolicy',
      value: rawPolicy,
    })
    await waitFor(() =>
      expect(screen.getByLabelText('Public model name')).toHaveValue('chat')
    )
    expect(submit).toBeDisabled()
  })

  it('keeps edited values available for retry after a rejected save', async () => {
    const user = userEvent.setup()
    http.get.mockResolvedValue(options(rawPolicy))
    http.put.mockResolvedValue({
      data: { success: false, message: 'Rejected' },
    })
    renderSection()
    await user.type(await screen.findByLabelText('Public model name'), '-draft')
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    await user.click(submit)
    await waitFor(() => expect(http.put).toHaveBeenCalledOnce())
    await waitFor(() => expect(submit).toBeEnabled())
    expect(screen.getByLabelText('Public model name')).toHaveValue('chat-draft')
  })

  it.each(['rejected save', 'network error', 'refresh during confirmation'])(
    'keeps the rule draft when switching to legacy limits fails due to a %s',
    async (failure) => {
      const user = userEvent.setup()
      const pending = Promise.withResolvers<unknown>()
      http.get.mockResolvedValueOnce(options(rawPolicy))
      const client = renderSection()
      await user.type(
        await screen.findByLabelText('Public model name'),
        '-draft'
      )
      const toggle = screen.getByRole('switch', {
        name: 'Use user and model limits',
      })
      await user.click(toggle)
      const submit = screen.getByRole('button', {
        name: 'Save rate limit policy',
      })
      const refreshing = failure === 'refresh during confirmation'
      if (refreshing) {
        render(<Toaster />)
        http.get.mockReturnValueOnce(pending.promise)
      } else {
        http.put.mockReturnValueOnce(pending.promise)
      }
      vi.spyOn(window, 'confirm').mockImplementationOnce(() => {
        if (refreshing) {
          void client.invalidateQueries({ queryKey: ['system-options'] })
        }
        return true
      })
      await user.click(submit)
      await waitFor(() => expect(submit).toBeDisabled())
      if (refreshing) {
        expect(http.put).not.toHaveBeenCalled()
        pending.resolve(options(rawPolicy))
      } else {
        expect(http.put).toHaveBeenCalledOnce()
        if (failure === 'network error') pending.reject(new Error('Offline'))
        else pending.resolve({ data: { success: false, message: 'Rejected' } })
      }
      await waitFor(() => expect(submit).toBeEnabled())
      if (refreshing) {
        expect(
          await screen.findByText(/policy was not saved.*try again/i)
        ).toBeVisible()
        expect(http.put).not.toHaveBeenCalled()
      }
      await user.click(toggle)
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        'chat-draft'
      )
      expect(submit).toBeEnabled()
    }
  )

  it.each(['Load saved policy', 'Keep my draft'])(
    'locks both conflict actions during a save and allows %s after rejection',
    async (choice) => {
      const user = userEvent.setup()
      const pending = Promise.withResolvers<unknown>()
      http.get.mockResolvedValueOnce(options(rawPolicy))
      http.put.mockReturnValueOnce(pending.promise)
      vi.spyOn(window, 'confirm').mockReturnValueOnce(true)
      const client = renderSection()
      await user.type(
        await screen.findByLabelText('Public model name'),
        '-draft'
      )
      const toggle = screen.getByRole('switch', {
        name: 'Use user and model limits',
      })
      await user.click(toggle)
      await user.click(
        screen.getByRole('button', { name: 'Save rate limit policy' })
      )
      await waitFor(() => expect(http.put).toHaveBeenCalledOnce())
      act(() => {
        client.setQueryData(
          ['system-options'],
          options(rawPolicy.replace('chat', 'new-model')).data
        )
      })
      const load = await screen.findByRole('button', {
        name: 'Load saved policy',
      })
      const keep = screen.getByRole('button', { name: 'Keep my draft' })
      expect(load).toBeDisabled()
      expect(keep).toBeDisabled()
      pending.resolve({ data: { success: false, message: 'Rejected' } })
      await waitFor(() => expect(load).toBeEnabled())
      expect(keep).toBeEnabled()
      await user.click(screen.getByRole('button', { name: choice }))
      const kept = choice === 'Keep my draft'
      if (kept) await user.click(toggle)
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        kept ? 'chat-draft' : 'new-model'
      )
      expect(http.put).toHaveBeenCalledOnce()
    }
  )

  it('discards the rule draft after a successful switch to legacy limits', async () => {
    const user = userEvent.setup()
    const legacy = JSON.stringify({ ...original, mode: 'legacy' })
    http.get
      .mockResolvedValueOnce(options(rawPolicy))
      .mockResolvedValueOnce(options(legacy))
    http.put.mockResolvedValueOnce({ data: { success: true } })
    vi.spyOn(window, 'confirm').mockReturnValueOnce(true)
    renderSection()
    await user.type(await screen.findByLabelText('Public model name'), '-draft')
    const toggle = screen.getByRole('switch', {
      name: 'Use user and model limits',
    })
    await user.click(toggle)
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    await user.click(submit)
    expect(await screen.findByText('Enable rate limiting')).toBeVisible()
    expect(http.put).toHaveBeenCalledWith('/api/option/', {
      key: 'ModelRateLimitPolicy',
      value: legacy,
    })
    await waitFor(() =>
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    )
    expect(submit).toBeDisabled()
    await user.click(toggle)
    expect(screen.getByLabelText('Public model name')).toHaveValue('chat')
  })

  it.each(['offline', 'invalid response'])(
    'retains a dirty draft during %s refresh and recovery',
    async (failure) => {
      const user = userEvent.setup()
      http.get.mockResolvedValueOnce(options(rawPolicy))
      if (failure === 'offline') {
        http.get.mockRejectedValueOnce(new Error('Offline'))
      } else http.get.mockResolvedValueOnce({ data: { success: false } })
      http.get.mockResolvedValue(options(rawPolicy))
      const client = renderSection()
      await user.type(
        await screen.findByLabelText('Public model name'),
        '-draft'
      )
      await act(() =>
        client.invalidateQueries({ queryKey: ['system-options'] })
      )
      expect(await screen.findByRole('alert')).toHaveTextContent(
        /Refresh failed/
      )
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        'chat-draft'
      )
      const submit = screen.getByRole('button', {
        name: 'Save rate limit policy',
      })
      expect(submit).toBeDisabled()
      await user.click(screen.getByRole('button', { name: 'Retry' }))
      await waitFor(() => expect(submit).toBeEnabled())
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        'chat-draft'
      )
    }
  )
})

describe('RatePolicyEditor', () => {
  it.each(['Keep my draft', 'Load saved policy'])(
    'waits for %s when the server policy changes during editing',
    async (choice) => {
      const user = userEvent.setup()
      const save = vi.fn()
      const editor = (raw: string) => (
        <RatePolicyEditor raw={raw} save={save} pending={false}>
          Legacy controls
        </RatePolicyEditor>
      )
      const view = render(editor(rawPolicy))
      await user.type(screen.getByLabelText('Public model name'), '-draft')
      view.rerender(editor(rawPolicy.replace('chat', 'new-model')))
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        'chat-draft'
      )
      const submit = screen.getByRole('button', {
        name: 'Save rate limit policy',
      })
      expect(submit).toBeDisabled()
      await user.click(screen.getByRole('button', { name: choice }))
      const keep = choice === 'Keep my draft'
      expect(screen.getByLabelText('Public model name')).toHaveValue(
        keep ? 'chat-draft' : 'new-model'
      )
      if (keep) expect(submit).toBeEnabled()
      else expect(submit).toBeDisabled()
      expect(save).not.toHaveBeenCalled()
    }
  )

  it('keeps a filtered rule visible while tabbing from the model to the metric', async () => {
    const user = userEvent.setup()
    render(
      <RatePolicyEditor raw={rawPolicy} save={vi.fn()} pending={false}>
        Legacy controls
      </RatePolicyEditor>
    )
    const filter = screen.getByLabelText('Filter by public model')
    await user.type(filter, 'chat')
    const input = screen.getByLabelText('Public model name')
    const metric = screen.getByLabelText('Metric')
    await user.clear(input)
    await user.type(input, 'other')
    expect(input).toHaveFocus()
    expect(input).toBeVisible()
    expect(input).toHaveValue('other')
    await user.tab()
    expect(metric).toHaveFocus()
    expect(metric).toBeVisible()
    await user.selectOptions(metric, 'tokens')
    await user.click(filter)
    expect(input).not.toBeVisible()
    await user.clear(filter)
    expect(input).toBeVisible()
    expect(input).toHaveValue('other')
    expect(metric).toHaveValue('tokens')
  })

  it('keeps a nonmatching user rule visible until a click outside the row', async () => {
    const user = userEvent.setup()
    render(
      <RatePolicyEditor raw={rawPolicy} save={vi.fn()} pending={false}>
        Legacy controls
      </RatePolicyEditor>
    )
    await user.type(screen.getByLabelText('Filter by user ID'), '7')
    const input = screen.getByLabelText('User ID')
    await user.type(input, '8')
    const limit = screen.getByLabelText('Limit')
    await user.click(limit)
    expect(limit).toHaveFocus()
    expect(limit).toBeVisible()
    const windowInput = screen.getByLabelText('Window (seconds)')
    await user.pointer({
      target: screen.getByText('Window (seconds)'),
      keys: '[MouseLeft>]',
    })
    expect(windowInput).toBeVisible()
    await user.pointer('[/MouseLeft]')
    expect(windowInput).toHaveFocus()
    await user.click(document.body)
    expect(input).not.toBeVisible()
  })

  it('discards invalid edits only after confirming a return to saved legacy limits', async () => {
    const user = userEvent.setup()
    const save = vi.fn()
    vi.spyOn(window, 'confirm')
      .mockReturnValueOnce(false)
      .mockReturnValueOnce(true)
    render(
      <RatePolicyEditor raw={rawPolicy} save={save} pending={false}>
        Legacy controls
      </RatePolicyEditor>
    )
    await user.click(
      screen.getByRole('button', { name: 'Add rate limit rule' })
    )
    await user.click(
      screen.getByRole('switch', { name: 'Use user and model limits' })
    )
    const submit = screen.getByRole('button', {
      name: 'Save rate limit policy',
    })
    await user.click(submit)
    expect(save).not.toHaveBeenCalled()
    await user.click(submit)
    await waitFor(() => expect(save).toHaveBeenCalledOnce())
    expect(JSON.parse(save.mock.calls[0][0])).toEqual({
      ...original,
      mode: 'legacy',
    })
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
    expect(await screen.findByRole('alert')).toHaveTextContent(/output limit/i)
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
    await user.paste(`${name}1`)
    await user.click(submit)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /255 UTF-8 bytes/
    )
    expect(model).toHaveAttribute('aria-invalid', 'true')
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
    const userFilter = screen.getByLabelText('Filter by user ID')
    await user.type(userFilter, '7')
    const partial = within(screen.getByRole('status'))
    expect(partial.getByText('Related rules')).toBeVisible()
    expect(partial.getAllByRole('listitem')).toHaveLength(3)
    expect(partial.getByText(/#2/)).toHaveTextContent('Public model name chat')
    expect(partial.queryByText(/#4/)).not.toBeInTheDocument()
    await user.clear(userFilter)
    await user.type(screen.getByLabelText('Filter by public model'), 'chat')
    const modelPreview = within(screen.getByRole('status'))
    expect(modelPreview.getAllByRole('listitem')).toHaveLength(3)
    expect(modelPreview.getByText(/#1/)).toHaveTextContent('User ID 7')
    expect(modelPreview.queryByText(/#4/)).not.toBeInTheDocument()
    await user.type(userFilter, '7')
    expect(screen.getByText('Effective limits after saving')).toBeVisible()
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
