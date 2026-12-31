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
import { Download, Plus, Trash2 } from 'lucide-react'
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

import { fetchModels, fetchUpstreamModels } from '../api'
import { FetchModelsDialog } from '../components/dialogs/fetch-models-dialog'
import {
  extractRedirectModels,
  formatModelsArray,
  parseModelsString,
  resolveModelFetchBlock,
  type ChannelFormValues,
} from '../lib'
import { parseMapping, upstreamName } from './draft'
import type { EditorStatus } from './model-configuration'

type DraftProps = {
  draft: ChannelFormValues
  canWrite: boolean
  onDraft: (draft: ChannelFormValues) => void
}
type ListProps = DraftProps & {
  names: string[]
  active?: string
  statuses: Map<string, EditorStatus>
  channelId?: number
  connectionChanged: boolean
  canOperate: boolean
  onSelect: (name: string) => void
}

export function ModelList(props: ListProps) {
  const { t } = useTranslation()
  const [next, setNext] = useState('')
  const [open, setOpen] = useState(false)
  const { draft, channelId } = props
  const fetcher = useCallback(async () => {
    const response = channelId
      ? await fetchUpstreamModels(channelId)
      : await fetchModels({
          type: draft.type,
          key: draft.key,
          base_url: draft.base_url ?? '',
          advanced_custom: draft.advanced_custom,
          header_override: draft.header_override,
          proxy: draft.proxy,
        })
    if (!response.success || !response.data) {
      throw new Error(response.message || t('No models fetched from upstream'))
    }
    return response.data
  }, [channelId, draft, t])
  const canFetch =
    props.canWrite &&
    (!channelId || props.canOperate) &&
    !resolveModelFetchBlock({
      type: draft.type,
      isEditing: !!channelId,
      canEditSensitive: props.canWrite,
      apiKey: draft.key,
    })

  function addModels(values: string[]) {
    const added = values.filter((value) => !props.names.includes(value))
    if (!added.length) {
      if (values.length) props.onSelect(values[0])
      return
    }
    if (added.some((name) => name.length > 255 || name.includes(','))) {
      toast.error(t('Invalid model name'))
      return
    }
    props.onDraft({
      ...draft,
      models: formatModelsArray([...props.names, ...added]),
    })
    props.onSelect(added[0])
    setNext('')
  }

  return (
    <aside className='bg-muted/25 min-w-0 space-y-3 border-b p-3 md:border-r md:border-b-0'>
      <div className='flex items-center justify-between gap-2 text-sm font-medium'>
        <span>{t('Channel models')}</span>
        <Badge variant='outline'>{props.names.length}</Badge>
      </div>
      {props.canWrite && (
        <form
          className='flex items-center gap-1'
          onSubmit={(e) => {
            e.preventDefault()
            addModels(parseModelsString(next))
          }}
        >
          <Input
            className='min-w-0'
            placeholder={t('Add model')}
            aria-label={t('Platform model')}
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
          <Button
            type='submit'
            variant='outline'
            size='icon'
            aria-label={t('Add model')}
            disabled={!next.trim()}
          >
            <Plus />
          </Button>
        </form>
      )}
      {canFetch && (
        <Button
          size='sm'
          variant='outline'
          className='w-full'
          disabled={props.connectionChanged}
          onClick={() => setOpen(true)}
        >
          <Download />
          {t('Fetch from Upstream')}
        </Button>
      )}
      {canFetch && props.connectionChanged && (
        <p className='text-muted-foreground text-xs'>
          {t('Save connection changes before fetching models.')}
        </p>
      )}
      {props.names.length > 0 && (
        <select
          aria-label={t('Channel models')}
          className='bg-background h-9 w-full rounded-md border px-2 text-sm md:hidden'
          value={props.active}
          onChange={(e) => props.onSelect(e.target.value)}
        >
          {props.names.map((name) => (
            <option key={name}>{name}</option>
          ))}
        </select>
      )}
      <div className='hidden max-h-[65vh] space-y-1 overflow-auto md:block'>
        {props.names.map((name) => {
          const status = props.statuses.get(name)
          const selected = props.active === name
          const dirty = status?.priceDirty || status?.metadataDirty
          return (
            <button
              key={name}
              type='button'
              aria-pressed={selected}
              onClick={() => props.onSelect(name)}
              className={cn(
                'hover:bg-muted flex w-full flex-col gap-1 rounded-lg border border-transparent p-3 text-left text-sm wrap-anywhere',
                selected && 'bg-background border-border shadow-xs'
              )}
            >
              <span className='font-semibold'>{name}</span>
              {dirty && (
                <span className='text-xs text-amber-700 dark:text-amber-300'>
                  {t('Unsaved changes')}
                </span>
              )}
              <span className='text-muted-foreground text-xs'>
                {[
                  status?.price,
                  status?.metadata,
                  status?.test || t('Not tested'),
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </span>
            </button>
          )
        })}
      </div>
      {open && (
        <FetchModelsDialog
          open
          onOpenChange={setOpen}
          channelName={draft.name}
          existingModelsOverride={[]}
          customFetcher={fetcher}
          onModelsSelected={addModels}
          redirectModels={extractRedirectModels(draft.model_mapping || '')}
        />
      )}
    </aside>
  )
}

export function MappingFields(props: DraftProps & { name: string }) {
  const { t } = useTranslation()
  const { draft, name } = props
  const mapping = parseMapping(draft.model_mapping)
  const target = mapping && upstreamName(mapping, name)
  const models = parseModelsString(draft.models)
  return (
    <section className='space-y-3 p-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <h3 className='text-sm font-semibold'>{t('Model Mapping')}</h3>
        <Badge variant='outline'>{t('This channel')}</Badge>
        {props.canWrite && (
          <Button
            className='ml-auto'
            size='sm'
            variant='ghost'
            onClick={() => {
              const next = models.filter((n) => n !== name)
              if (mapping && ![...mapping.values()].includes(name)) {
                mapping.delete(name)
              }
              props.onDraft({
                ...draft,
                models: formatModelsArray(next),
                model_mapping: mapping
                  ? JSON.stringify(Object.fromEntries(mapping))
                  : draft.model_mapping,
              })
            }}
          >
            <Trash2 />
            {t('Remove')}
          </Button>
        )}
      </div>
      <div className='grid min-w-0 gap-3 sm:grid-cols-2'>
        <label className='grid min-w-0 gap-1.5 text-xs'>
          {t('Platform model')}
          <Input readOnly value={name} />
        </label>
        <label className='grid min-w-0 gap-1.5 text-xs'>
          {t('Upstream model')}
          <Input
            disabled={!mapping || !props.canWrite}
            placeholder={name}
            value={mapping?.get(name) ?? ''}
            onChange={(e) => {
              if (!mapping) return
              if (e.target.value) mapping.set(name, e.target.value)
              else mapping.delete(name)
              props.onDraft({
                ...draft,
                model_mapping: mapping.size
                  ? JSON.stringify(Object.fromEntries(mapping))
                  : '',
              })
            }}
          />
        </label>
      </div>
      {target && (
        <p className='text-muted-foreground text-xs break-all'>
          {name} → {target}
        </p>
      )}
      {target && target !== name && models.includes(target) && (
        <p className='text-xs text-amber-700 dark:text-amber-300'>
          {t('The upstream model is also exposed to clients.')}
        </p>
      )}
    </section>
  )
}
