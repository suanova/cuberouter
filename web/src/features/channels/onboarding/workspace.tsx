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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Boxes, Pencil, Power, Server } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useModelMetadataSync } from '@/features/models/hooks/use-model-metadata-sync'
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'
import {
  ADMIN_PERMISSION_ACTIONS as actions,
  ADMIN_PERMISSION_RESOURCES as resources,
  hasPermission,
} from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  createChannel,
  getChannel,
  updateChannel,
  updateChannelStatus,
} from '../api'
import { ChannelMutateDrawer } from '../components/drawers/channel-mutate-drawer'
import { CHANNEL_STATUS } from '../constants'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelsQueryKeys,
  getChannelTypeLabel,
  parseModelsString,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  type ChannelFormValues,
} from '../lib'
import type { Channel } from '../types'
import {
  channelChanges,
  channelConfigurationMatches,
  parseMapping,
  upstreamName,
} from './draft'
import {
  ModelConfiguration,
  type EditorStatus,
  type SectionHandle,
} from './model-configuration'
import { ModelList, MappingFields } from './model-list'

const emptyChannel = {
  ...CHANNEL_FORM_DEFAULT_VALUES,
  status: CHANNEL_STATUS.MANUAL_DISABLED,
}

type ConfirmAction = 'save' | 'toggle'
type Editors = Partial<Record<'price' | 'metadata', SectionHandle>>
type PendingRefresh = { id: number; status?: number; changed?: boolean }
type Job = {
  label: string
  preview: string[]
  run: () => Promise<void | PendingRefresh>
}

export function OnboardingWorkspace({
  initial,
  initialModel,
}: {
  initial?: Channel
  initialModel?: string
}) {
  const { t } = useTranslation()
  const user = useAuthStore((s) => s.auth.user)
  const navigate = useNavigate()
  const client = useQueryClient()
  useModelMetadataSync()
  const [saved, setSaved] = useState(initial)
  const [draft, setDraft] = useState(() =>
    initial ? transformChannelToFormDefaults(initial) : emptyChannel
  )
  const [editing, setEditing] = useState(false)
  const [selected, setSelected] = useState(initialModel ?? '')
  const createdId = useRef<number | undefined>(undefined)
  const [statuses, setStatuses] = useState(
    () => new Map<string, EditorStatus>()
  )
  const handles = useRef(new Map<string, Editors>())
  // The save plan runs one job at a time. Channel creation can finish before
  // React has even mounted the query keyed by the assigned channel ID.
  const metadataWait = useRef<{
    check: () => void
    cancel: () => void
  } | null>(null)
  useEffect(() => () => metadataWait.current?.cancel(), [])
  const [confirm, setConfirm] = useState<ConfirmAction>()
  const [report, setReport] = useState<string[]>([])
  const [failed, setFailed] = useState(false)
  const [uncertain, setUncertain] = useState(false)
  const [pendingRefresh, setPendingRefresh] = useState<PendingRefresh>()
  const canWrite = hasPermission(
    user,
    resources.CHANNEL,
    saved ? actions.WRITE : actions.SENSITIVE_WRITE
  )
  const canOperate = hasPermission(user, resources.CHANNEL, actions.OPERATE)
  const canEditMetadata = hasPermission(
    user,
    resources.MODEL_METADATA,
    actions.WRITE
  )
  const canPrice = user?.role === ROLE.SUPER_ADMIN
  const names = [...new Set(parseModelsString(draft.models))]
  const active = names.includes(selected) ? selected : names[0]
  const mapping = parseMapping(draft.model_mapping)
  const invalid = !mapping || names.some((name) => !upstreamName(mapping, name))
  const patch = saved ? channelChanges(saved, draft) : {}
  const changed = saved ? Object.keys(patch).length > 0 : draft !== emptyChannel
  const enabled = saved?.status === CHANNEL_STATUS.ENABLED
  const editorDirty = [...statuses.values()].some(
    (s) => s.priceDirty || s.metadataDirty
  )
  const unsaved = changed || editorDirty
  const connectionChanged = [
    'type',
    'base_url',
    'key',
    'setting',
    'settings',
    'header_override',
    'other',
    'openai_organization',
  ].some((field) => Object.hasOwn(patch, field))

  function updateStatus(name: string, update: EditorStatus) {
    setStatuses((prev) => {
      const value = prev.get(name)
      if (
        value &&
        Object.entries(update).every(
          ([k, v]) => value[k as keyof EditorStatus] === v
        )
      ) {
        return prev
      }
      return new Map(prev).set(name, { ...value, ...update })
    })
  }

  function applyDraft(values: ChannelFormValues) {
    const nextNames = parseModelsString(values.models)
    for (const name of names) {
      if (nextNames.includes(name)) continue
      const state = statuses.get(name)
      if (state?.priceDirty || state?.metadataDirty) {
        toast.error(
          t('Save or discard edits to {{name}} before removing it.', { name })
        )
        return
      }
    }
    setStatuses(
      (prev) => new Map([...prev].filter(([name]) => nextNames.includes(name)))
    )
    setDraft(values)
    setEditing(false)
    if (!nextNames.includes(active)) setSelected(nextNames[0] ?? '')
  }

  async function refresh(id: number) {
    const response = await getChannel(id)
    if (!response.success || !response.data) {
      throw new Error(response.message || t('Loading failed'))
    }
    client.setQueryData(channelsQueryKeys.detail(id), response)
    void client.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    return response.data
  }

  async function checkChannelVersion(channel: Channel) {
    if (!channelConfigurationMatches(channel, await refresh(channel.id))) {
      throw new Error(t('Channel changed elsewhere. Reload before saving.'))
    }
  }

  function acceptChannel(live: Channel) {
    setSaved(live)
    setDraft(transformChannelToFormDefaults(live))
  }

  // The write has already succeeded. A failed read must only retry the GET,
  // especially when the write created a channel or appended credentials.
  async function reloadSavedChannel(write: PendingRefresh) {
    let live: Channel
    try {
      live = await refresh(write.id)
    } catch {
      return write
    }
    // A second administrator may have removed a model since our write.
    // Do not unmount the only copy of its pending price or metadata draft.
    const liveModels = parseModelsString(live.models)
    for (const [name, state] of statuses) {
      if (
        (state.priceDirty || state.metadataDirty) &&
        !liveModels.includes(name)
      ) {
        setPendingRefresh(write)
        throw new Error(t('Channel changed elsewhere. Reload before saving.'))
      }
    }
    setPendingRefresh(undefined)
    acceptChannel(live)
    if (write.status !== undefined && live.status !== write.status) {
      throw new Error(t('Failed to update channel'))
    }
  }

  async function saveChannel() {
    let id = saved?.id
    if (saved) {
      await checkChannelVersion(saved)
      const response = await updateChannel(saved.id, patch)
      if (!response.success) {
        throw new Error(response.message || t('Failed to update channel'))
      }
      // The PUT may already reflect a concurrent model removal. Only the
      // guarded reload below may replace the draft and unmount its editors.
    } else {
      setUncertain(true)
      const response = await createChannel(
        transformFormDataToCreatePayload({
          ...draft,
          status: CHANNEL_STATUS.MANUAL_DISABLED,
        })
      )
      if (!response.success) {
        setUncertain(false)
        throw new Error(response.message || t('Failed to create channel'))
      }
      id = response.data?.ids?.[0]
      createdId.current = id
    }
    if (!id) throw new Error(t('Check the channel list before retrying.'))
    setUncertain(false)
    return reloadSavedChannel({ id })
  }

  function waitForMetadata(name: string, id: number) {
    return new Promise<void>((resolve, reject) => {
      const cancel = () => {
        window.clearTimeout(timer)
        metadataWait.current = null
        reject(new Error(t('Failed to load model metadata')))
      }
      const timer = window.setTimeout(cancel, 30_000)
      const check = () => {
        const editor = handles.current.get(name)?.metadata
        if (
          !editor ||
          !('channelId' in editor) ||
          editor.channelId !== id ||
          editor.loading
        ) {
          return
        }
        window.clearTimeout(timer)
        metadataWait.current = null
        resolve()
      }
      metadataWait.current = { check, cancel }
      check()
    })
  }

  function jobs(): Job[] {
    const list: Job[] = []
    if (changed) {
      const preview = [
        `${draft.name} · ${draft.group.join(', ')}`,
        ...names.map(
          (name) => `${name} → ${mapping && upstreamName(mapping, name)}`
        ),
      ]
      if (saved) {
        const patchFields = Object.keys(patch)
        preview.push(`${t('Changed fields')} · ${patchFields.join(', ')}`)
        for (const name of parseModelsString(saved.models)) {
          if (!names.includes(name)) preview.push(`${t('Remove')} · ${name}`)
        }
      }
      list.push({ label: t('Channel'), preview, run: saveChannel })
    }
    for (const name of names) {
      const state = statuses.get(name)
      for (const key of ['price', 'metadata'] as const) {
        const dirty = key === 'price' ? state?.priceDirty : state?.metadataDirty
        if (!dirty) continue
        const editor = handles.current.get(name)?.[key]
        const label = `${name} · ${
          key === 'price' ? t('Model pricing') : t('Model metadata')
        }`
        if (!editor) throw new Error(`${label} · ${t('Loading failed')}`)
        const preview = editor.preview()
        if (state?.shared) {
          preview.push(
            t('This model is also used by {{count}} other channels.', {
              count: state.shared,
            })
          )
        }
        list.push({
          label,
          preview,
          run: async () => {
            // A different tab can rebase a draft or flag a conflict while
            // the confirmation dialog is open. Use the current editor.
            if (key === 'metadata' && createdId.current) {
              await waitForMetadata(name, createdId.current)
            }
            const current = handles.current.get(name)?.[key]
            if (!current) throw new Error(t('Loading failed'))
            await current.save()
          },
        })
      }
    }
    // Publish modifications to a live channel only after its global edits succeed.
    if (enabled && changed && list.length > 1) {
      return [...list.slice(1), list[0]]
    }
    return list
  }

  const [plan, setPlan] = useState<Job[]>([])
  const submit = useMutation({
    mutationFn: async (action: ConfirmAction | 'reload') => {
      if (action === 'reload') {
        if (pendingRefresh) return reloadSavedChannel(pendingRefresh)
        return
      }
      if (action === 'toggle' && saved) {
        await checkChannelVersion(saved)
        const status = enabled
          ? CHANNEL_STATUS.MANUAL_DISABLED
          : CHANNEL_STATUS.ENABLED
        const response = await updateChannelStatus(saved.id, status)
        if (!response.success) {
          throw new Error(response.message || t('Failed to update channel'))
        }
        // This endpoint reports whether a status change was persisted separately.
        if (response.data) acceptChannel({ ...saved, status })
        return reloadSavedChannel({
          id: saved.id,
          status,
          changed: response.data,
        })
      }
      // Recheck before the first shared write and again before publication.
      if (saved && enabled && changed && plan.length > 1) {
        await checkChannelVersion(saved)
      }
      const results: string[] = []
      for (const job of plan) {
        try {
          const pending = await job.run()
          results.push(`${job.label} · ${t('Saved')}`)
          if (pending) {
            setReport(results)
            return pending
          }
        } catch (error) {
          setReport(results)
          throw new Error(
            `${job.label} · ${
              error instanceof Error ? error.message : t('Save failed')
            }`
          )
        }
      }
      setReport(results)
    },
    onSuccess: (pending, action) => {
      setFailed(false)
      setConfirm(undefined)
      if (pending) {
        setPendingRefresh(pending)
        return
      }
      toast.success(t('Saved'))
      if (createdId.current && !(action === 'reload' && editorDirty)) {
        void navigate({
          to: '/channels/onboarding',
          search: { channelId: createdId.current, model: active },
          replace: true,
          ignoreBlocker: true,
        })
      }
    },
    onError: (error) => {
      setConfirm(undefined)
      setFailed(true)
      setReport((current) => [...current, error.message])
    },
    onSettled: () => setPlan([]),
  })
  const busy = submit.isPending
  const channelLocked = busy || !!pendingRefresh
  const toggle = confirm === 'toggle'
  const toggleLabel = enabled ? t('Disable Channel') : t('Enable Channel')
  function review(action: ConfirmAction) {
    try {
      setPlan(action === 'save' ? jobs() : [])
      setReport([])
      setFailed(false)
      setConfirm(action)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Save failed'))
    }
  }

  return (
    <div className='bg-background overflow-clip rounded-xl border'>
      <FormNavigationGuard when={unsaved || busy} />
      <div className='flex flex-wrap items-center justify-between gap-3 border-b p-4'>
        <div className='flex min-w-0 flex-wrap items-center gap-2'>
          <Server className='text-muted-foreground size-4' />
          <strong className='break-all'>
            {draft.name || t('Create Channel')}
          </strong>
          <Badge variant='outline'>
            {enabled ? t('Enabled') : t('Disabled')}
          </Badge>
          <span className='text-muted-foreground text-xs'>
            {getChannelTypeLabel(draft.type)} · {draft.group.join(', ')}
          </span>
        </div>
        <div className='flex flex-wrap gap-2'>
          <Button
            variant={saved || draft.name ? 'outline' : 'default'}
            size='sm'
            disabled={!canWrite || channelLocked}
            onClick={() => setEditing(true)}
          >
            <Pencil />
            {t('Configure channel')}
          </Button>
          {saved && canOperate && (
            <Button
              size='sm'
              variant='outline'
              disabled={channelLocked || unsaved}
              onClick={() => review('toggle')}
            >
              <Power />
              {toggleLabel}
            </Button>
          )}
        </div>
      </div>
      {!saved && (
        <p className='bg-muted/40 text-muted-foreground px-4 py-2 text-sm'>
          {t('New channels stay disabled until you enable them after testing.')}
        </p>
      )}
      {editing && (
        <ChannelMutateDrawer
          open
          currentRow={saved}
          draft={draft}
          onOpenChange={setEditing}
          onApplyDraft={applyDraft}
        />
      )}
      <div className='grid min-w-0 md:grid-cols-[minmax(12rem,23%)_minmax(0,1fr)]'>
        <ModelList
          draft={draft}
          names={names}
          active={active}
          onSelect={setSelected}
          onDraft={applyDraft}
          statuses={statuses}
          canWrite={canWrite && !channelLocked}
          connectionChanged={connectionChanged}
          channelId={saved?.id}
          canOperate={canOperate}
        />
        <div className='min-w-0'>
          {!active && (
            <div className='text-muted-foreground flex min-h-52 flex-col items-center justify-center gap-3 p-6 text-center text-sm'>
              <Boxes className='size-7' />
              {t('Configure a channel or add a model to start.')}
            </div>
          )}
          {active && (
            <MappingFields
              name={active}
              draft={draft}
              onDraft={applyDraft}
              canWrite={canWrite && !channelLocked}
            />
          )}
          {invalid && (
            <p role='alert' className='text-destructive px-4 pb-3'>
              {t('Invalid or circular model mapping')}
            </p>
          )}
          {names
            .filter((name) => name === active || statuses.has(name))
            .map((name) => (
              <div key={name} hidden={active !== name}>
                <ModelConfiguration
                  name={name}
                  upstreamModel={
                    mapping
                      ? (upstreamName(mapping, name) ?? undefined)
                      : undefined
                  }
                  id={saved?.id ?? 0}
                  type={draft.type}
                  canPrice={canPrice}
                  canEditMetadata={canEditMetadata}
                  canOperate={canOperate}
                  disabled={changed || invalid || channelLocked}
                  status={statuses.get(name) ?? {}}
                  onChange={(patch) => updateStatus(name, patch)}
                  register={(key, handle) => {
                    const refs = handles.current.get(name) ?? {}
                    if (handle) refs[key] = handle
                    else delete refs[key]
                    if (refs.price || refs.metadata) {
                      handles.current.set(name, refs)
                    } else handles.current.delete(name)
                    if (key === 'metadata' && handle) {
                      metadataWait.current?.check()
                    }
                  }}
                  changed={changed}
                />
              </div>
            ))}
        </div>
      </div>
      <div className='bg-background sticky bottom-0 z-10 flex flex-wrap items-center justify-between gap-3 border-t p-3'>
        <div className='min-w-0 flex-1 text-xs break-all'>
          {report.length > 0 && (
            <div
              role={failed ? 'alert' : 'status'}
              className={failed ? 'text-destructive' : 'text-muted-foreground'}
            >
              {report.join(' / ')}
            </div>
          )}
          {uncertain && (
            <Button
              variant='link'
              onClick={() => void navigate({ to: '/channels' })}
            >
              {t('Check the channel list before retrying.')}
            </Button>
          )}
          {pendingRefresh && (
            <div role='alert'>
              {pendingRefresh.changed === false
                ? t('Loading failed')
                : t(
                    'Channel saved. Reload the channel to continue without resubmitting it.'
                  )}
              <Button
                variant='link'
                disabled={busy}
                onClick={() => submit.mutate('reload')}
              >
                {t('Retry')}
              </Button>
            </div>
          )}
          {!pendingRefresh && !uncertain && unsaved && (
            <span>{t('Unsaved changes')}</span>
          )}
          {saved && !pendingRefresh && !unsaved && (
            <span className='text-muted-foreground'>
              #{saved.id} · {saved.name}
            </span>
          )}
        </div>
        <Button
          disabled={
            channelLocked ||
            !unsaved ||
            uncertain ||
            !active ||
            invalid ||
            !draft.name ||
            (!saved && !draft.key.trim())
          }
          onClick={() => review('save')}
        >
          {t('Review changes')}
        </Button>
      </div>
      <ConfirmDialog
        open={!!confirm}
        onOpenChange={(open) => {
          if (!open && !busy) {
            setConfirm(undefined)
            setPlan([])
          }
        }}
        title={toggle ? toggleLabel : t('Review changes')}
        isLoading={busy}
        disabled={busy}
        confirmText={toggle ? toggleLabel : t('Save changes')}
        handleConfirm={() => {
          if (confirm) submit.mutate(confirm)
        }}
        desc={
          <div className='max-h-[55vh] space-y-3 overflow-auto break-all'>
            {toggle && (
              <>
                <strong>
                  {draft.name} · {draft.group.join(', ')}
                </strong>
                <p>{t('This changes the status of the entire channel.')}</p>
                {names.map((name) => (
                  <p key={name}>
                    {name} · {statuses.get(name)?.test || t('Not tested')}
                  </p>
                ))}
              </>
            )}
            {!toggle && (
              <>
                {enabled && changed && (
                  <p>
                    {t(
                      'Changes to an enabled channel take effect immediately.'
                    )}
                  </p>
                )}
                {plan.some((job) => job.label !== t('Channel')) && (
                  <p>
                    {t(
                      'Global changes also affect other channels using this model.'
                    )}
                  </p>
                )}
                {plan.map((job) => (
                  <div key={job.label}>
                    <strong>{job.label}</strong>
                    {job.preview.map((line) => (
                      <p key={line}>{line}</p>
                    ))}
                  </div>
                ))}
              </>
            )}
          </div>
        }
      />
    </div>
  )
}
