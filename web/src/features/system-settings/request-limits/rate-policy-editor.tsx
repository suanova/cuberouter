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
import { useEffect, useMemo, useState, type ReactNode } from 'react'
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
        .refine((r) => r.user_id > 0 || r.model.length > 0, {
          path: ['user_id'],
        })
    ),
  })
  .strict()
  .refine(
    ({ rules }) => new Set(rules.map((rule) => rule.id)).size === rules.length,
    { path: ['rules'], params: { duplicateRuleId: true } }
  )
  .refine(
    (v) => v.output_budget > 0 || !v.rules.some((r) => r.metric === 'tokens'),
    { path: ['output_budget'] }
  )

type Policy = z.output<typeof schema>

type Props = {
  raw?: string
  supported?: boolean
  refreshing?: boolean
  refreshFailed?: boolean
  retry?: () => void
  pending: boolean
  save: (raw: string, onSaved?: () => void) => void
  children: ReactNode
}

function readPolicy(raw?: string) {
  try {
    return schema.safeParse(
      raw ? JSON.parse(raw) : { mode: 'legacy', rules: [] }
    )
  } catch {
    return null
  }
}

export function RatePolicyEditor(props: Props) {
  const { t } = useTranslation()
  const result = useMemo(() => readPolicy(props.raw), [props.raw])
  const saved = result?.data
  const [baseline, setBaseline] = useState(props.raw)
  const [activeRow, setActiveRow] = useState<string>()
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
  const { isDirty, errors } = form.formState
  const changed = baseline !== props.raw
  const conflict = changed && isDirty
  const { reset, getValues } = form
  useEffect(() => {
    if (!changed || !saved) return
    // A successful PUT invalidates the query. A matching snapshot confirms
    // our own draft, while a different policy needs an explicit choice.
    const draft = schema.safeParse(getValues())
    if (
      isDirty &&
      (!draft.success || JSON.stringify(draft.data) !== JSON.stringify(saved))
    ) {
      return
    }
    reset(saved)
    setBaseline(props.raw)
  }, [changed, saved, props.raw, isDirty, reset, getValues])
  if (props.supported === false) {
    return (
      <SettingsSection title={t('Rate Limiting')}>
        <p role='alert'>
          {t(
            'Upgrade the server to enable user and model limits. Only group settings are available.'
          )}
        </p>
        {props.children}
      </SettingsSection>
    )
  }
  const retryButton = props.retry && (
    <Button
      type='button'
      variant='outline'
      disabled={props.refreshing}
      onClick={props.retry}
    >
      {t('Retry')}
    </Button>
  )
  if (!saved) {
    const issues = result?.error?.issues ?? []
    let message = t(
      'Cannot read the rate limit policy. Check the saved configuration.'
    )
    if (issues.some((issue) => issue.code === 'unrecognized_keys')) {
      message = t(
        'This rate limit policy contains unsupported fields. Upgrade the admin interface before editing it.'
      )
    } else if (
      issues.some(
        (issue) => issue.code === 'custom' && issue.params?.duplicateRuleId
      )
    ) {
      message = t('Rate limit rule IDs must be unique.')
    }
    return (
      <SettingsSection title={t('Rate Limiting')}>
        <div role='alert' className='flex flex-wrap items-center gap-2'>
          {message}
          {retryButton}
        </div>
        {props.children}
      </SettingsSection>
    )
  }
  const preview = Boolean(user || model.trim())
  const complete = Boolean(user && model.trim())
  const saving = props.pending || form.formState.isSubmitting
  const blocked = saving || conflict || props.refreshing || props.refreshFailed
  const matches = rules.filter((r) => {
    if (!r.enabled) return false
    const name = r.model?.trim()
    if (!r.user_id && !name) return false
    return (
      (!user || !r.user_id || r.user_id === Number(user)) &&
      (!model.trim() || !name || name === model.trim())
    )
  })
  return (
    <SettingsSection title={t('Rate Limiting')}>
      {props.refreshFailed && (
        <div role='alert' className='flex flex-wrap items-center gap-2'>
          {t('Refresh failed. Retry before saving your draft.')}
          {retryButton}
        </div>
      )}
      {conflict && !props.refreshFailed && (
        <div role='alert' className='flex flex-wrap items-center gap-2'>
          {t(
            'The saved policy changed. Keeping your draft lets you overwrite the newer policy on your next save.'
          )}
          <Button
            type='button'
            variant='outline'
            disabled={saving}
            onClick={() => {
              reset(saved)
              setBaseline(props.raw)
            }}
          >
            {t('Load saved policy')}
          </Button>
          <Button
            type='button'
            variant='outline'
            disabled={saving}
            onClick={() => {
              const draft = getValues()
              reset(saved)
              reset(draft, { keepDefaultValues: true })
              setBaseline(props.raw)
            }}
          >
            {t('Keep my draft')}
          </Button>
        </div>
      )}
      <form
        noValidate
        className='space-y-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (blocked || !isDirty) return
          if (mode === 'legacy') {
            const draft = getValues()
            const edited =
              draft.output_budget !== saved.output_budget ||
              JSON.stringify(draft.rules) !== JSON.stringify(saved.rules)
            if (
              edited &&
              !window.confirm(
                t('Discard unsaved rule changes and switch to group limits?')
              )
            ) {
              return
            }
            const legacy = { ...saved, mode: 'legacy' } as const
            props.save(JSON.stringify(legacy), () => {
              if (edited) reset(legacy, { keepDefaultValues: true })
            })
            return
          }
          void form.handleSubmit((value) => {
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
            const raw = JSON.stringify(value)
            // Normalization can leave the saved snapshot unchanged, so no
            // query change will reset the form after this successful PUT.
            props.save(raw, () => {
              if (raw === JSON.stringify(saved)) reset(saved)
            })
          })()
        }}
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
                <div>
                  <label>
                    {t('Default output limit for TPM (tokens per candidate)')}
                    <Input
                      aria-invalid={!!errors.output_budget}
                      aria-describedby={
                        errors.output_budget ? 'policy-output-error' : undefined
                      }
                      type='number'
                      min={0}
                      {...form.register('output_budget', {
                        valueAsNumber: true,
                      })}
                    />
                  </label>
                  {errors.output_budget && (
                    <span
                      role='alert'
                      id='policy-output-error'
                      className='text-destructive block text-sm'
                    >
                      {t(
                        'Set an output limit from 1 to 1073741823 for TPM, or 0 to 1073741823 without TPM.'
                      )}
                    </span>
                  )}
                </div>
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
                  <strong>
                    {complete
                      ? t('Effective limits after saving')
                      : t('Related rules')}
                  </strong>
                  {matches.length === 0 ? (
                    <p>{complete ? t('Unlimited') : t('No related rules')}</p>
                  ) : (
                    <ul>
                      {matches.map((r) => (
                        <li key={r.id} className='break-words'>
                          #{r.id} ·{' '}
                          {!complete &&
                            !!r.user_id &&
                            `${t('User ID')} ${r.user_id} · `}
                          {!complete &&
                            r.model?.trim() &&
                            `${t('Public model name')} ${r.model.trim()} · `}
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
                const error = errors.rules?.[index]
                const visible =
                  (!user || !rule.user_id || rule.user_id === Number(user)) &&
                  (!model.trim() ||
                    !rule.model ||
                    rule.model.includes(model.trim()))
                return (
                  <fieldset
                    key={row.rowKey}
                    hidden={!visible && !error && activeRow !== row.rowKey}
                    tabIndex={-1}
                    className='rounded-md border p-3'
                    onFocus={() => setActiveRow(row.rowKey)}
                    onBlur={({ currentTarget, relatedTarget }) => {
                      if (
                        relatedTarget instanceof Node &&
                        currentTarget.contains(relatedTarget)
                      ) {
                        return
                      }
                      setActiveRow(undefined)
                    }}
                  >
                    <legend className='px-1 text-sm'>
                      {t('Rate limit rule')} #{row.id}
                    </legend>
                    <div className='grid items-end gap-3 text-sm sm:grid-cols-2 xl:grid-cols-5'>
                      <div>
                        <label>
                          {t('User ID')}
                          <Input
                            aria-invalid={!!error?.user_id}
                            aria-describedby={
                              error?.user_id
                                ? `policy-${row.id}-user_id-error`
                                : undefined
                            }
                            type='number'
                            min={1}
                            value={rule.user_id || ''}
                            onChange={(e) =>
                              form.setValue(
                                `rules.${index}.user_id`,
                                Number(e.target.value),
                                {
                                  shouldDirty: true,
                                  shouldValidate: !!error?.user_id,
                                }
                              )
                            }
                          />
                        </label>
                        {error?.user_id && (
                          <span
                            role='alert'
                            id={`policy-${row.id}-user_id-error`}
                            className='text-destructive block text-sm'
                          >
                            {t(
                              'Enter a positive integer user ID or specify a model.'
                            )}
                          </span>
                        )}
                      </div>
                      <div>
                        <label>
                          {t('Public model name')}
                          <Input
                            aria-invalid={!!error?.model}
                            aria-describedby={
                              error?.model
                                ? `policy-${row.id}-model-error`
                                : undefined
                            }
                            maxLength={255}
                            {...form.register(`rules.${index}.model`, {
                              deps: [`rules.${index}.user_id`],
                            })}
                          />
                        </label>
                        {error?.model && (
                          <span
                            role='alert'
                            id={`policy-${row.id}-model-error`}
                            className='text-destructive block text-sm'
                          >
                            {t('Model names cannot exceed 255 UTF-8 bytes.')}
                          </span>
                        )}
                      </div>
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
                      <div>
                        <label>
                          {t('Window (seconds)')}
                          <Input
                            aria-invalid={!!error?.window_seconds}
                            aria-describedby={
                              error?.window_seconds
                                ? `policy-${row.id}-window_seconds-error`
                                : undefined
                            }
                            type='number'
                            min={1}
                            max={86400}
                            {...form.register(`rules.${index}.window_seconds`, {
                              valueAsNumber: true,
                            })}
                          />
                        </label>
                        {error?.window_seconds && (
                          <span
                            role='alert'
                            id={`policy-${row.id}-window_seconds-error`}
                            className='text-destructive block text-sm'
                          >
                            {t('Enter a whole number from 1 to 86400 seconds.')}
                          </span>
                        )}
                      </div>
                      <div>
                        <label>
                          {t('Limit')}
                          <Input
                            aria-invalid={!!error?.limit}
                            aria-describedby={
                              error?.limit
                                ? `policy-${row.id}-limit-error`
                                : undefined
                            }
                            type='number'
                            min={1}
                            {...form.register(`rules.${index}.limit`, {
                              valueAsNumber: true,
                            })}
                          />
                        </label>
                        {error?.limit && (
                          <span
                            role='alert'
                            id={`policy-${row.id}-limit-error`}
                            className='text-destructive block text-sm'
                          >
                            {t('Enter a whole number from 1 to 1099511627776.')}
                          </span>
                        )}
                      </div>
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

          <div>
            <Button type='submit' disabled={blocked || !isDirty}>
              {t('Save rate limit policy')}
            </Button>
          </div>
        </fieldset>
      </form>
      {saved.mode === 'legacy' && mode === 'legacy' && props.children}
    </SettingsSection>
  )
}
