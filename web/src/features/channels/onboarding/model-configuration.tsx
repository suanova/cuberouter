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
import {
  ChevronDown,
  Coins,
  FileText,
  FlaskConical,
  Pencil,
} from 'lucide-react'
import { type ReactNode, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

import { CompatibilitySection } from './compatibility'
import { MetadataSection, type MetadataSectionHandle } from './metadata'
import { PricingSection, type PricingSectionHandle } from './pricing'

export type SectionHandle = PricingSectionHandle | MetadataSectionHandle
export type EditorStatus = {
  price?: string
  metadata?: string
  test?: string
  priceDirty?: boolean
  metadataDirty?: boolean
  shared?: number
}
type PanelProps = {
  title: string
  summary?: string
  icon: ReactNode
  open: boolean
  toggle: () => void
  shared?: boolean
  dirty?: boolean
  children: ReactNode
}

function ConfigurationPanel(props: PanelProps) {
  const { t } = useTranslation()
  const id = useId()
  return (
    <section className='min-w-0 border-t'>
      <button
        type='button'
        aria-expanded={props.open}
        aria-controls={id}
        onClick={props.toggle}
        className='hover:bg-muted/40 flex w-full flex-wrap items-center gap-2 px-4 py-4 text-left text-sm font-semibold'
      >
        {props.icon}
        {props.title}
        <Badge variant='outline'>
          {props.shared ? t('Global') : t('This channel')}
        </Badge>
        {props.dirty && (
          <Badge variant='secondary'>{t('Unsaved changes')}</Badge>
        )}
        <span className='text-muted-foreground order-last basis-full text-xs font-normal break-all md:order-none md:ml-auto md:basis-auto'>
          {props.summary}
        </span>
        <ChevronDown
          aria-hidden
          className={cn('ml-auto size-4 md:ml-1', props.open && 'rotate-180')}
        />
      </button>
      <div id={id} hidden={!props.open} className='min-w-0 px-4 pb-4'>
        {props.children}
      </div>
    </section>
  )
}

type Props = {
  name: string
  upstreamModel?: string
  id: number
  type: number
  canPrice: boolean
  canEditMetadata: boolean
  canOperate: boolean
  disabled: boolean
  status: EditorStatus
  onChange: (patch: EditorStatus) => void
  register: (part: 'price' | 'metadata', handle: SectionHandle | null) => void
  changed: boolean
}

export function ModelConfiguration(props: Props) {
  const { t } = useTranslation()
  const [price, setPrice] = useState(false)
  const [meta, setMeta] = useState(false)
  const [tests, setTests] = useState(true)
  const [detected, setDetected] = useState<string[]>()
  const [filled, setFilled] = useState(false)
  const status = props.status
  const shared = status.shared ?? 0
  return (
    <>
      {shared > 0 && (
        <p className='bg-amber-500/10 px-4 py-2 text-xs text-amber-800 dark:text-amber-200'>
          {t('This model is also used by {{count}} other channels.', {
            count: shared,
          })}
        </p>
      )}
      <section className='min-w-0 border-t'>
        <button
          type='button'
          aria-haspopup='dialog'
          disabled={!props.canPrice || !status.price}
          className='hover:bg-muted/40 flex w-full flex-wrap items-center gap-2 px-4 py-4 text-left text-sm font-semibold disabled:cursor-default'
          onClick={() => setPrice(true)}
        >
          <Coins className='size-4' />
          {t('Model pricing')}
          <Badge variant='outline'>{t('Global')}</Badge>
          {status.priceDirty && (
            <Badge variant='secondary'>{t('Unsaved changes')}</Badge>
          )}
          <span className='text-muted-foreground order-last basis-full text-xs font-normal wrap-anywhere md:order-none md:ml-auto md:basis-auto'>
            {props.canPrice ? status.price : t('Root only')}
          </span>
          {props.canPrice && (
            <Pencil aria-hidden className='ml-auto size-4 md:ml-1' />
          )}
        </button>
        {props.canPrice && (
          <PricingSection
            open={price}
            onOpenChange={setPrice}
            ref={(handle) => props.register('price', handle)}
            modelName={props.name}
            onDirty={(priceDirty) => props.onChange({ priceDirty })}
            onState={(label) => props.onChange({ price: label })}
            onSaved={() => props.onChange({ priceDirty: false })}
          />
        )}
      </section>
      <ConfigurationPanel
        title={t('Model metadata')}
        shared
        summary={status.metadata}
        dirty={status.metadataDirty}
        open={meta}
        toggle={() => setMeta(!meta)}
        icon={<FileText className='size-4' />}
      >
        <MetadataSection
          readOnly={!props.canEditMetadata}
          ref={(handle) => props.register('metadata', handle)}
          modelName={props.name}
          channelId={props.id}
          detected={detected}
          onDetectionHandled={(result) => {
            setDetected(undefined)
            if (result === 'added') setFilled(true)
            if (result === 'blocked') setMeta(true)
          }}
          onDirty={(metadataDirty) => {
            if (!metadataDirty) setFilled(false)
            props.onChange({ metadataDirty })
          }}
          onShared={(count) => props.onChange({ shared: count })}
          onState={(label) => props.onChange({ metadata: label })}
          onSaved={() => props.onChange({ metadataDirty: false })}
        />
      </ConfigurationPanel>
      <ConfigurationPanel
        title={t('Protocol compatibility')}
        summary={status.test}
        open={tests}
        toggle={() => setTests(!tests)}
        icon={<FlaskConical className='size-4' />}
      >
        {props.canOperate ? (
          <CompatibilitySection
            key={props.changed || status.priceDirty ? 'draft' : 'saved'}
            channelId={props.id}
            channelType={props.type}
            modelName={props.name}
            upstreamModel={props.upstreamModel}
            disabled={
              props.disabled ||
              !!status.priceDirty ||
              (!!status.metadataDirty && !filled)
            }
            onState={(test) => props.onChange({ test })}
            onDetected={props.canEditMetadata ? setDetected : undefined}
            onEditPricing={props.canPrice ? () => setPrice(true) : undefined}
          />
        ) : (
          <p>{t('No permission to perform this action')}</p>
        )}
        {filled && status.metadataDirty && (
          <p className='text-muted-foreground mt-2 text-xs' role='status'>
            {t(
              'Endpoints added to the metadata draft. Review changes to save.'
            )}
          </p>
        )}
      </ConfigurationPanel>
    </>
  )
}
