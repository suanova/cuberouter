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
import { zodResolver } from '@hookform/resolvers/zod'
import { useState, type ReactNode } from 'react'
import { useFieldArray, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import { SettingsSection } from '../components/settings-section'

const schema = z
  .object({
    mode: z.enum(['rules', 'legacy']),
    output_budget: z.number().int().min(0).max(1073741823).default(0),
    rules: z.array(
      z
        .object({
          id: z.number().int().positive(),
          user_id: z.number().int().nonnegative().default(0),
          model: z
            .string()
            .trim()
            .refine((name) => new TextEncoder().encode(name).length <= 255)
            .default(''),
          metric: z.enum(['requests', 'tokens']),
          window_seconds: z.number().int().min(1).max(86400),
          limit: z.number().int().min(1).max(1099511627776),
          enabled: z.boolean(),
        })
        .strict()
        .refine((r) => r.user_id > 0 || r.model.length > 0)
    ),
  })
  .refine(
    (v) => v.output_budget > 0 || !v.rules.some((r) => r.metric === 'tokens')
  )

type Policy = z.output<typeof schema>

type Props = {
  raw?: string
  pending: boolean
  save: (raw: string) => void
  children: ReactNode
}

function readPolicy(raw?: string): Policy | null {
  if (!raw) return { mode: 'legacy', output_budget: 0, rules: [] }
  try {
    const result = schema.safeParse(JSON.parse(raw))
    return result.success ? result.data : null
  } catch {
    return null
  }
}

export function RatePolicyEditor(props: Props) {
  const { t } = useTranslation()
  const saved = readPolicy(props.raw)
  const form = useForm<z.input<typeof schema>, unknown, Policy>({
    resolver: zodResolver(schema),
    defaultValues: saved ?? undefined,
  })
  const rows = useFieldArray({
    control: form.control,
    name: 'rules',
    keyName: 'rowKey',
  })
  const mode = useWatch({ control: form.control, name: 'mode' })
  const rules = useWatch({ control: form.control, name: 'rules' }) ?? []
  const [user, setUser] = useState('')
  const [model, setModel] = useState('')
  if (!saved) {
    return (
      <SettingsSection title={t('Rate Limiting')}>
        <p role='alert'>
          {t(
            'Cannot read the rate limit policy. Check the saved configuration.'
          )}
        </p>
        {props.children}
      </SettingsSection>
    )
  }
  const preview = Boolean(user && model.trim())
  const saving = props.pending || form.formState.isSubmitting
  const matches = rules.filter(
    (r) =>
      r.enabled &&
      (!r.user_id || r.user_id === Number(user)) &&
      (!r.model?.trim() || r.model.trim() === model.trim())
  )
  return (
    <SettingsSection title={t('Rate Limiting')}>
      <form
        className='space-y-4'
        onSubmit={form.handleSubmit((value) => {
          if (
            value.mode === 'rules' &&
            !value.rules.some((rule) => rule.enabled) &&
            !window.confirm(
              t(
                'No rules are enabled. Save without user, model or group limits?'
              )
            )
          ) {
            return
          }
          props.save(JSON.stringify(value))
        })}
      >
        <fieldset disabled={saving} className='space-y-4'>
          <label className='flex items-center gap-3 font-medium'>
            <Switch
              checked={mode === 'rules'}
              onCheckedChange={(active) =>
                form.setValue('mode', active ? 'rules' : 'legacy', {
                  shouldDirty: true,
                })
              }
            />
            {t('Use user and model limits')}
          </label>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Rule mode replaces group limits. All matching limits apply. Requests with no matching rule are unlimited.'
            )}
          </p>
          {mode === 'rules' && (
            <>
              <div className='grid gap-3 sm:grid-cols-3'>
                <label>
                  {t('Default output limit for TPM (tokens per candidate)')}
                  <Input
                    type='number'
                    min={0}
                    {...form.register('output_budget', { valueAsNumber: true })}
                  />
                </label>
                <label>
                  {t('Filter by user ID')}
                  <Input
                    type='number'
                    min={1}
                    value={user}
                    onChange={(e) => setUser(e.target.value)}
                  />
                </label>
                <label>
                  {t('Filter by public model')}
                  <Input
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                  />
                </label>
              </div>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'When a request matches a TPM rule and omits the output limit, the gateway sends this limit upstream. Long replies may be cut short.'
                )}
              </p>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'When TPM applies, generation requests without a supported output limit are rejected before dispatch. This includes realtime audio, Responses compaction and asynchronous generation.'
                )}
              </p>
              {preview && (
                <div role='status' className='rounded-md border p-3 text-sm'>
                  <strong>{t('Effective limits after saving')}</strong>
                  {matches.length === 0 ? (
                    <p>{t('Unlimited')}</p>
                  ) : (
                    <ul>
                      {matches.map((r) => (
                        <li key={r.id}>
                          #{r.id} ·{' '}
                          {r.metric === 'tokens' ? t('Tokens') : t('Requests')}{' '}
                          · {r.limit} / {r.window_seconds} {t('seconds')}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              )}
              {rows.fields.map((row, index) => {
                const rule = rules[index] ?? row
                const visible =
                  (!user || !rule.user_id || rule.user_id === Number(user)) &&
                  (!model.trim() ||
                    !rule.model ||
                    rule.model.includes(model.trim()))
                return (
                  <fieldset
                    key={row.rowKey}
                    hidden={!visible}
                    className='rounded-md border p-3'
                  >
                    <legend className='px-1 text-sm'>
                      {t('Rate limit rule')} #{row.id}
                    </legend>
                    <div className='grid items-end gap-3 text-sm sm:grid-cols-2 xl:grid-cols-5'>
                      <label>
                        {t('User ID')}
                        <Input
                          type='number'
                          min={1}
                          value={rule.user_id || ''}
                          onChange={(e) =>
                            form.setValue(
                              `rules.${index}.user_id`,
                              Number(e.target.value),
                              { shouldDirty: true }
                            )
                          }
                        />
                      </label>
                      <label>
                        {t('Public model name')}
                        <Input
                          maxLength={255}
                          {...form.register(`rules.${index}.model`)}
                        />
                      </label>
                      <label>
                        {t('Metric')}
                        <select
                          className='bg-background h-9 w-full rounded-md border px-2'
                          {...form.register(`rules.${index}.metric`)}
                        >
                          <option value='requests'>RPM</option>
                          <option value='tokens'>TPM</option>
                        </select>
                      </label>
                      <label>
                        {t('Window (seconds)')}
                        <Input
                          type='number'
                          min={1}
                          max={86400}
                          {...form.register(`rules.${index}.window_seconds`, {
                            valueAsNumber: true,
                          })}
                        />
                      </label>
                      <label>
                        {t('Limit')}
                        <Input
                          type='number'
                          min={1}
                          {...form.register(`rules.${index}.limit`, {
                            valueAsNumber: true,
                          })}
                        />
                      </label>
                    </div>
                    <div className='mt-3 flex items-center justify-between'>
                      <label className='flex items-center gap-2'>
                        <Switch
                          checked={rule.enabled}
                          onCheckedChange={(v) =>
                            form.setValue(`rules.${index}.enabled`, v, {
                              shouldDirty: true,
                            })
                          }
                        />
                        {t('Enabled')}
                      </label>
                      <Button
                        variant='outline'
                        type='button'
                        onClick={() => rows.remove(index)}
                      >
                        {t('Delete')}
                      </Button>
                    </div>
                  </fieldset>
                )
              })}
              <Button
                type='button'
                variant='outline'
                onClick={() => {
                  rows.append({
                    id: Math.max(Date.now(), ...rules.map((r) => r.id + 1)),
                    user_id: Number(user),
                    model: model.trim(),
                    metric: 'requests',
                    window_seconds: 60,
                    limit: 1,
                    enabled: true,
                  })
                }}
              >
                {t('Add rate limit rule')}
              </Button>
            </>
          )}
          {Object.keys(form.formState.errors).length > 0 && (
            <p role='alert' className='text-destructive text-sm'>
              {t(
                'Set a user or model, a positive limit and window, and a default output limit for TPM.'
              )}
            </p>
          )}
          <div>
            <Button type='submit' disabled={saving || !form.formState.isDirty}>
              {t('Save rate limit policy')}
            </Button>
          </div>
        </fieldset>
      </form>
      {saved.mode === 'legacy' && mode === 'legacy' && props.children}
    </SettingsSection>
  )
}
