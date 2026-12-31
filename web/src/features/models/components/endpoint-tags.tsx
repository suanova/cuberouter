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

import { Plus, X } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import {
  endpointOptions,
  parseEndpoints,
  protocolLabel,
  serializeEndpoints,
  type EndpointMap,
} from '../lib/endpoints'

type Props = {
  value: string
  original: string
  disabled: boolean
  onChange: (raw: string) => void
}

function ResetEndpoints({ onReset }: { onReset: () => void }) {
  const { t } = useTranslation()
  const [confirming, setConfirming] = useState(false)
  return (
    <>
      <Button
        type='button'
        variant='outline'
        size='sm'
        onClick={() => setConfirming(true)}
      >
        {t('Reset endpoints')}
      </Button>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('Reset endpoint configuration?')}
        desc={t(
          'Saving will replace the existing endpoints. Leave the selection empty to infer protocols from channels, or add protocols manually.'
        )}
        confirmText={t('Confirm')}
        handleConfirm={onReset}
      />
    </>
  )
}

export function EndpointTags({ value, original, disabled, onChange }: Props) {
  const { t } = useTranslation()
  const labelId = useId()
  const [custom, setCustom] = useState(false)
  const entries = parseEndpoints(value)
  if (!entries) {
    return (
      <div className='space-y-1 sm:col-span-2'>
        <span className='text-sm font-medium'>
          {t('Endpoint Configuration')}
        </span>
        <p role='alert' className='text-destructive text-sm'>
          {t('Invalid endpoint configuration')}
        </p>
        {!disabled && (
          <ResetEndpoints key={value} onReset={() => onChange('')} />
        )}
      </div>
    )
  }

  const options: EndpointMap = {
    ...endpointOptions,
    ...parseEndpoints(original),
  }
  const available = Object.keys(options).filter(
    (key) => !Object.hasOwn(entries, key)
  )
  const selected = Object.keys(entries)
  function change(next: EndpointMap) {
    if (!disabled) onChange(serializeEndpoints(next, original))
  }
  return (
    <div className='min-w-0 space-y-2 sm:col-span-2'>
      <span className='text-sm font-medium' id={labelId}>
        {t('Endpoint Configuration')}
      </span>
      <div
        role='group'
        aria-labelledby={labelId}
        className='border-input flex min-h-11 flex-wrap items-center gap-2 rounded-lg border p-2'
      >
        {selected.length > 0 && value.trimStart().startsWith('[') && (
          <span className='text-muted-foreground text-xs'>{t('Inferred')}</span>
        )}
        {selected.map((key) => {
          const label = protocolLabel(key, t)
          const entry = entries[key]
          const detail =
            typeof entry === 'string'
              ? `POST ${entry}`
              : `${entry.method || 'POST'} ${entry.path}`
          return (
            <Badge
              key={key}
              title={detail}
              variant='secondary'
              className='h-auto min-h-7 max-w-full gap-1 px-2.5 py-0.5'
            >
              <span className='truncate'>{label}</span>
              {!disabled && (
                <button
                  type='button'
                  aria-label={t('Remove {{value}}', { value: label })}
                  className='hover:bg-foreground/10 focus-visible:ring-ring -me-1 inline-flex size-6 shrink-0 items-center justify-center rounded-full focus-visible:ring-2 focus-visible:outline-none'
                  onClick={() => {
                    const next = { ...entries }
                    delete next[key]
                    change(next)
                  }}
                >
                  <X className='size-3.5' aria-hidden />
                </button>
              )}
            </Badge>
          )
        })}
        {!disabled && (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 rounded-full border-dashed text-xs'
                />
              }
            >
              <Plus aria-hidden className='size-3.5' />
              {t('Add protocol')}
            </DropdownMenuTrigger>
            <DropdownMenuContent className='max-h-72 w-56 max-w-[85vw]'>
              {available.map((key) => (
                <DropdownMenuItem
                  key={key}
                  onClick={() => change({ ...entries, [key]: options[key] })}
                >
                  <span className='truncate'>{protocolLabel(key, t)}</span>
                </DropdownMenuItem>
              ))}
              {available.length > 0 && <DropdownMenuSeparator />}
              <DropdownMenuItem onClick={() => setCustom(true)}>
                <Plus aria-hidden />
                {t('Custom protocol')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {!selected.length && disabled && (
          <span className='text-muted-foreground text-xs'>{t('Inferred')}</span>
        )}
      </div>
      <p className='text-muted-foreground text-xs'>
        {selected.length
          ? t('Adding a protocol does not verify compatibility.')
          : t(
              'With no protocols selected, endpoints are inferred from channels.'
            )}
      </p>
      {custom && !disabled && (
        <CustomEndpoint
          entries={entries}
          onClose={() => setCustom(false)}
          onAdd={change}
        />
      )}
    </div>
  )
}

function CustomEndpoint({
  entries,
  onClose,
  onAdd,
}: {
  entries: EndpointMap
  onClose: () => void
  onAdd: (value: EndpointMap) => void
}) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [path, setPath] = useState('')
  const [method, setMethod] = useState('POST')
  const key = name.trim()
  const duplicate = Object.hasOwn(entries, key)
  const duplicateId = useId()
  const valid = key && !duplicate && /^\/(?!\/)[^\s]*$/.test(path.trim())
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent className='sm:max-w-sm' aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>{t('Custom protocol')}</DialogTitle>
        </DialogHeader>
        <form
          className='space-y-4'
          onSubmit={(event) => {
            event.preventDefault()
            event.stopPropagation()
            if (!valid) return
            onAdd({ ...entries, [key]: { path: path.trim(), method } })
            onClose()
          }}
        >
          <Label className='grid gap-2'>
            {t('Protocol name')}
            <Input
              value={name}
              aria-invalid={duplicate}
              aria-describedby={duplicate ? duplicateId : undefined}
              onChange={(event) => setName(event.target.value)}
              placeholder='custom-api'
              required
            />
          </Label>
          {duplicate && (
            <p
              id={duplicateId}
              className='text-destructive text-xs'
              role='alert'
            >
              {t('This protocol is already selected.')}
            </p>
          )}
          <Label className='grid gap-2'>
            {t('Request method')}
            <select
              className='border-input bg-background h-9 rounded-md border px-2'
              value={method}
              onChange={(event) => setMethod(event.target.value)}
            >
              {['POST', 'GET', 'PUT', 'PATCH', 'DELETE'].map((m) => (
                <option key={m}>{m}</option>
              ))}
            </select>
          </Label>
          <Label className='grid gap-2'>
            {t('Path')}
            <Input
              placeholder='/v1/custom'
              value={path}
              onChange={(event) => setPath(event.target.value)}
              required
            />
          </Label>
          <DialogFooter>
            <Button type='button' variant='outline' onClick={onClose}>
              {t('Cancel')}
            </Button>
            <Button type='submit' disabled={!valid}>
              {t('Add')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
