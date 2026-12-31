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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import {
  forwardRef,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useState,
  type Ref,
} from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  ENDPOINT_TEMPLATES,
  getNameRuleOptions,
} from '@/features/models/constants'
import { notifyModelMetadataSaved } from '@/features/models/hooks/use-model-metadata-sync'
import {
  parseEndpoints,
  protocolLabel,
  serializeEndpoints,
} from '@/features/models/lib/endpoints'
import { modelsQueryKeys } from '@/features/models/lib/query-keys'
import type { Model } from '@/features/models/types'
import { api } from '@/lib/api'

import { MetadataFields } from './metadata-fields'

type MetadataSectionProps = {
  readOnly?: boolean
  modelName: string
  channelId: number
  detected?: string[]
  onDetectionHandled?: (result: 'added' | 'unchanged' | 'blocked') => void
  onDirty: (dirty: boolean) => void
  onState: (label: string) => void
  onShared: (count: number) => void
  onSaved: () => void
}

export type MetadataSectionHandle = {
  channelId: number
  loading: boolean
  save: () => Promise<void>
  preview: () => string[]
}

type MetadataSnapshot = {
  model: Model
  inferred_vendor?: string
  shared_count: number
  name_in_use?: boolean
  version: string
}

type MetadataResponse = {
  success: boolean
  data?: MetadataSnapshot
  message?: string
}
const endpoint = '/api/models/resolve'
const metadataSchema = z.object({
  description: z.string(),
  icon: z.string(),
  tags: z.string(),
  vendor_id: z.number(),
  endpoints: z.string(),
  status: z.boolean(),
  sync_official: z.boolean(),
})
export type MetadataValues = z.infer<typeof metadataSchema>

function metadataValues(model: Model): MetadataValues {
  return {
    description: model.description ?? '',
    icon: model.icon ?? '',
    tags: model.tags ?? '',
    vendor_id: model.vendor_id ?? 0,
    endpoints: model.endpoints ?? '',
    status: model.status === 1,
    sync_official: model.sync_official === 1,
  }
}

export const MetadataSection = forwardRef<
  MetadataSectionHandle,
  MetadataSectionProps
>(function MetadataSection(props, ref) {
  const { t } = useTranslation()
  const client = useQueryClient()
  // The metadata table allows 128 Unicode code points, shorter than channel aliases.
  const tooLong = [...props.modelName.trim()].length > 128
  const queryKey = ['channel-model-metadata', props.modelName, props.channelId]
  const result = useQuery({
    queryKey,
    enabled: !tooLong && Boolean(props.modelName),
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    gcTime: 0,
    // When creation assigns an ID, keep the mounted draft through a failed
    // first read. The channel-specific snapshot still needs to be fetched.
    initialData: () =>
      props.channelId
        ? client.getQueryData<MetadataSnapshot>([
            'channel-model-metadata',
            props.modelName,
            0,
          ])
        : undefined,
    initialDataUpdatedAt: 0,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<MetadataResponse>(endpoint, {
        signal,
        disableDuplicate: true,
        skipErrorHandler: true,
        params: { model_name: props.modelName, channel_id: props.channelId },
      })
      if (!data.success || !data.data) {
        throw new Error(data.message || t('Failed to load model metadata'))
      }
      return data.data
    },
  })
  const reportLoad = useEffectEvent((label: string) => props.onState(label))
  const blockDetection = useEffectEvent(() =>
    props.onDetectionHandled?.('blocked')
  )
  useEffect(() => {
    if (tooLong) {
      reportLoad(t('Name too long'))
      if (props.detected) blockDetection()
    } else if (!result.data) {
      reportLoad(result.isError ? t('Load failed') : t('Loading...'))
    }
  }, [result.data, result.isError, t, tooLong, props.detected])
  if (tooLong) {
    return (
      <p role='alert' className='text-muted-foreground text-sm'>
        {t(
          'Model metadata supports names up to 128 characters. Shorten the channel alias to edit metadata.'
        )}
      </p>
    )
  }
  const loadError = result.isError && (
    <div role='alert' className='flex flex-wrap items-center gap-2 text-sm'>
      {isAxiosError(result.error) &&
      result.error.response?.data?.code === 'duplicate_model_metadata'
        ? t(
            'Multiple exact metadata entries use this name. Resolve duplicates in Models before editing.'
          )
        : t('Failed to load model metadata')}
      <Button
        type='button'
        variant='outline'
        size='sm'
        onClick={() => void result.refetch()}
      >
        {t('Retry')}
      </Button>
    </div>
  )
  if (!result.data) return loadError || <p role='status'>{t('Loading...')}</p>
  return (
    <>
      {loadError}
      <MetadataEditor
        key={props.modelName}
        {...props}
        editorRef={ref}
        source={result.data}
        loading={result.isFetching}
        unavailable={result.isError || result.fetchStatus !== 'idle'}
        queryKey={queryKey}
        reload={async () => {
          const response = await result.refetch()
          return response.isError ? undefined : response.data
        }}
      />
    </>
  )
})

type MetadataEditorProps = MetadataSectionProps & {
  editorRef: Ref<MetadataSectionHandle>
  loading: boolean
  unavailable: boolean
  source: MetadataSnapshot
  queryKey: (string | number)[]
  reload: () => Promise<MetadataSnapshot | undefined>
}

function MetadataEditor(props: MetadataEditorProps) {
  const { t } = useTranslation()
  const client = useQueryClient()
  // The draft and its version move together when a remote change is accepted.
  const [base, setBase] = useState(props.source)
  const [override, setOverride] = useState(false)
  const [conflict, setConflict] = useState(false)
  const model = base.model
  const inherited = model.name_rule !== 0
  const rule = getNameRuleOptions(t).find(
    (option) => option.value === model.name_rule
  )
  let source = t('Exact Match')
  if (inherited) source = `${rule?.label} · ${model.model_name}`
  if (!model.id) {
    source = base.inferred_vendor ? t('Inferred') : t('Not configured')
  }
  const form = useForm<MetadataValues>({
    resolver: zodResolver(
      metadataSchema.refine(
        (values) =>
          values.endpoints === model.endpoints ||
          parseEndpoints(values.endpoints) !== null,
        {
          path: ['endpoints'],
          message: t('Invalid endpoint configuration'),
        }
      )
    ),
    defaultValues: metadataValues(model),
  })
  const { isDirty, dirtyFields } = form.formState
  const dirty = override || isDirty
  const report = useEffectEvent(() => {
    props.onState(source)
    props.onDirty(dirty)
    props.onShared(base.shared_count)
  })
  useEffect(() => {
    report()
  }, [source, dirty, base.shared_count])

  // A single channel cannot disprove a route used by another channel.
  // Consume each test run once, even if the metadata loads after it finishes.
  const applyDetected = useEffectEvent((protocols: string[]) => {
    const entries = parseEndpoints(form.getValues('endpoints'))
    if (props.readOnly || base.name_in_use || conflict || !entries) {
      // EndpointTags explains malformed and pathless entries without changing them.
      props.onDetectionHandled?.('blocked')
      return
    }
    let added = false
    for (const protocol of protocols) {
      if (
        Object.hasOwn(entries, protocol) ||
        !Object.hasOwn(ENDPOINT_TEMPLATES, protocol)
      ) {
        continue
      }
      entries[protocol] = ENDPOINT_TEMPLATES[protocol]
      added = true
    }
    if (added) {
      form.setValue(
        'endpoints',
        serializeEndpoints(entries, model.endpoints ?? ''),
        {
          shouldDirty: true,
          shouldValidate: true,
        }
      )
    }
    props.onDetectionHandled?.(added ? 'added' : 'unchanged')
  })
  useEffect(() => {
    if (props.detected) applyDetected(props.detected)
  }, [props.detected])

  function reset(snapshot: MetadataSnapshot) {
    setBase(snapshot)
    setConflict(false)
    setOverride(false)
    form.reset(metadataValues(snapshot.model))
  }
  const syncSnapshot = useEffectEvent((snapshot: MetadataSnapshot) => {
    if (snapshot.version === base.version || conflict) return
    if (!dirty) {
      reset(snapshot)
      return
    }

    // Advance the version only when the local and remote edits do not overlap.
    const before = metadataValues(base.model)
    const next = metadataValues(snapshot.model)
    const draft = form.getValues()
    const touched = Object.keys(dirtyFields) as (keyof MetadataValues)[]
    const overlaps = touched.some(
      (key) => before[key] !== next[key] && draft[key] !== next[key]
    )
    if (
      override ||
      overlaps ||
      snapshot.model.id !== base.model.id ||
      snapshot.model.name_rule !== base.model.name_rule
    ) {
      setConflict(true)
      return
    }
    form.reset(next, { keepDirtyValues: true })
    for (const key of touched) {
      if (draft[key] === next[key]) form.resetField(key)
    }
    setBase(snapshot)
  })
  useEffect(() => {
    syncSnapshot(props.source)
  }, [props.source])

  const save = useMutation({
    mutationFn: async (values: MetadataValues) => {
      const changes = Object.fromEntries(
        Object.entries(values)
          .filter(([name]) => dirtyFields[name as keyof MetadataValues])
          .map(([name, value]) => [
            name,
            typeof value === 'boolean' ? Number(value) : value,
          ])
      )
      const { data } = await api.put<MetadataResponse>(
        endpoint,
        {
          model_name: props.modelName,
          channel_id: props.channelId,
          version: base.version,
          changes,
        },
        { skipBusinessError: true, skipErrorHandler: true }
      )
      if (!data.success || !data.data) {
        throw new Error(data.message || t('Failed to save model metadata'))
      }
      return {
        saved: data.data,
        submittedVersion: base.version,
        queryKey: props.queryKey,
      }
    },
    onSuccess: () => {
      notifyModelMetadataSaved(props.modelName)
      void client.invalidateQueries({ queryKey: modelsQueryKeys.all })
      void client.invalidateQueries({ queryKey: ['pricing'] })
    },
  })

  useImperativeHandle(props.editorRef, () => ({
    channelId: props.channelId,
    // Wait for syncSnapshot to rebase the form or surface a conflict as well.
    loading:
      props.loading || (!conflict && props.source.version !== base.version),
    preview: () => {
      if (!dirty) return []
      const labels = {
        vendor_id: t('Vendor'),
        description: t('Description'),
        icon: t('Icon'),
        tags: t('Tags'),
        endpoints: t('Endpoint Configuration'),
        status: t('Show in price list'),
        sync_official: t('Official Sync'),
      }
      const fields = Object.keys(dirtyFields).map(
        (key) => labels[key as keyof MetadataValues]
      )
      const action =
        model.id && !inherited
          ? t('Update model metadata')
          : t('Create exact metadata')
      const preview = [[props.modelName, action, ...fields].join(' · ')]
      if (dirtyFields.endpoints) {
        const endpoints = parseEndpoints(form.getValues('endpoints'))
        if (!endpoints) throw new Error(t('Invalid endpoint configuration'))
        const protocols = Object.keys(endpoints).map((key) =>
          protocolLabel(key, t)
        )
        preview.push(
          protocols.length
            ? protocols.join(' · ')
            : t(
                'With no protocols selected, endpoints are inferred from channels.'
              )
        )
      }
      return preview
    },
    save: async () => {
      if (!dirty) return
      if (props.unavailable) throw new Error(t('Failed to load model metadata'))
      if (props.readOnly) {
        throw new Error(t('No permission to perform this action'))
      }
      if (conflict) {
        throw new Error(t('Model metadata changed. Reload before saving.'))
      }
      if (!(await form.trigger(undefined, { shouldFocus: true }))) {
        throw new Error(t('Invalid endpoint configuration'))
      }
      try {
        const { saved, submittedVersion, queryKey } = await save.mutateAsync(
          form.getValues()
        )
        // A cross-tab GET started during the PUT may still hold the previous
        // snapshot. Cancel that read, then repeat it against the committed data
        // so a notification for a newer write is not lost.
        const query = { queryKey, exact: true }
        const status = client.getQueryState(queryKey)?.fetchStatus
        const refreshing = status === 'fetching' || status === 'paused'
        if (refreshing) await client.cancelQueries(query)
        // If another tab already observed a newer version, keep its cache
        // and stop the save plan before it publishes a channel.
        const latest = client.getQueryData<MetadataSnapshot>(queryKey)
        const changedElsewhere =
          latest &&
          latest.version !== submittedVersion &&
          latest.version !== saved.version
        if (!changedElsewhere) {
          reset(saved)
          client.setQueryData(queryKey, saved)
        }
        if (refreshing) void client.invalidateQueries(query)
        if (changedElsewhere) {
          setConflict(true)
          throw new Error(t('Model metadata changed. Reload before saving.'))
        }
        props.onSaved()
      } catch (error) {
        if (isAxiosError(error) && error.response?.status === 409) {
          setConflict(true)
          if (error.response.data?.code === 'duplicate_model_metadata') {
            throw new Error(
              t(
                'Multiple exact metadata entries use this name. Resolve duplicates in Models before editing.'
              )
            )
          }
          throw new Error(t('Model metadata changed. Reload before saving.'))
        }
        throw error
      }
    },
  }))

  return (
    <div className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-center gap-2 text-sm'>
        <span className='text-muted-foreground break-all'>
          {source}
          {base.inferred_vendor && ` · ${base.inferred_vendor}`}
        </span>
        {props.readOnly && (
          <span className='text-muted-foreground'>
            {t('Read-only metadata')}
          </span>
        )}
        {!props.readOnly &&
          (!model.id || inherited) &&
          !dirty &&
          !base.name_in_use && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setOverride(true)}
            >
              {t('Create exact metadata')}
            </Button>
          )}
        {dirty && !conflict && (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            disabled={save.isPending}
            onClick={() => reset(base)}
          >
            {t('Discard changes')}
          </Button>
        )}
      </div>
      {inherited && (
        <p className='text-muted-foreground text-xs'>
          {t(
            'An exact entry overrides the shared rule for this model name across all channels.'
          )}
        </p>
      )}
      {base.name_in_use && (
        <p role='alert' className='text-destructive text-sm'>
          {t('This name is already used by another metadata entry.')}
        </p>
      )}
      <MetadataFields
        form={form}
        disabled={Boolean(
          props.readOnly ||
          base.name_in_use ||
          conflict ||
          save.isPending ||
          (inherited && !dirty)
        )}
      />
      {conflict && (
        <div role='alert' className='flex flex-wrap items-center gap-2 text-sm'>
          {t('Model metadata changed. Reload before saving.')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={async () => {
              const snapshot = await props.reload()
              if (snapshot) reset(snapshot)
            }}
          >
            {t('Discard draft and reload')}
          </Button>
        </div>
      )}
    </div>
  )
}
