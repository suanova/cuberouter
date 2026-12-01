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
import { Download, RefreshCw, Settings, Upload } from 'lucide-react'
import { useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

type PriceSheetToolbarProps = {
  date: string
  dates: string[]
  onDateChange: (date: string) => void
  canManageSettings: boolean
  onOpenSettings: () => void
  onUpload: (file: File) => void
  onExport: () => void
  exportLabel: string
  onSync: () => void
  syncing: boolean
}

export function PriceSheetToolbar(props: PriceSheetToolbarProps) {
  const { t } = useTranslation()
  const fileInputRef = useRef<HTMLInputElement>(null)

  return (
    <div className='flex flex-wrap items-end gap-3'>
      <label className='flex flex-col gap-1 text-sm'>
        <span className='text-muted-foreground'>{t('Quote date')}</span>
        <select
          value={props.date}
          disabled={props.dates.length === 0}
          onChange={(event) => props.onDateChange(event.target.value)}
          className='border-input bg-background h-9 min-w-40 rounded-md border px-3 text-sm disabled:opacity-50'
        >
          {props.dates.map((date) => (
            <option key={date} value={date}>
              {date}
            </option>
          ))}
        </select>
      </label>

      <div className='flex flex-wrap items-center gap-2'>
        <input
          ref={fileInputRef}
          type='file'
          accept='.xlsx'
          className='sr-only'
          aria-label={t('Upload discount sheet')}
          onChange={(event) => {
            const file = event.target.files?.[0]
            if (file) props.onUpload(file)
            event.target.value = ''
          }}
        />
        <Button
          variant='outline'
          size='sm'
          onClick={() => fileInputRef.current?.click()}
        >
          <Upload aria-hidden='true' />
          {t('Upload discount sheet')}
        </Button>

        <Button
          variant='outline'
          size='sm'
          onClick={props.onSync}
          disabled={props.syncing}
        >
          <RefreshCw
            className={props.syncing ? 'animate-spin' : undefined}
            aria-hidden='true'
          />
          {props.syncing ? t('Syncing…') : t('Sync now')}
        </Button>

        <Button variant='outline' size='sm' onClick={props.onExport}>
          <Download aria-hidden='true' />
          {props.exportLabel}
        </Button>

        {props.canManageSettings ? (
          <Button
            variant='outline'
            size='sm'
            onClick={props.onOpenSettings}
          >
            <Settings aria-hidden='true' />
            {t('Settings')}
          </Button>
        ) : null}
      </div>
    </div>
  )
}
