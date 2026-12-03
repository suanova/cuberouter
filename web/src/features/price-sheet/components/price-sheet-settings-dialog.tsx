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
import axios from 'axios'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'

import { updatePriceSheetSettings } from '../api'
import type { PriceSheetSettings } from '../types'

type PriceSheetSettingsDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  settings: PriceSheetSettings | null
  onSaved: () => void
}

export function PriceSheetSettingsDialog(props: PriceSheetSettingsDialogProps) {
  const { t } = useTranslation()
  const [apiKey, setApiKey] = useState('')
  const [saving, setSaving] = useState(false)
  const settingsLoaded = props.settings !== null

  useEffect(() => {
    if (props.open) setApiKey('')
  }, [props.open])

  async function save() {
    const payload: { astraflow_api_key?: string } = {}
    if (apiKey !== '') {
      payload.astraflow_api_key = apiKey
    }

    setSaving(true)
    try {
      const response = await updatePriceSheetSettings(payload)
      if (!response.success) {
        throw new Error(response.message || t('Failed to save settings.'))
      }
      toast.success(t('Settings saved.'))
      props.onSaved()
      props.onOpenChange(false)
    } catch (error) {
      if (axios.isAxiosError(error)) {
        handleServerError(error)
        return
      }
      toast.error(
        error instanceof Error ? error.message : t('Failed to save settings.')
      )
    } finally {
      setSaving(false)
    }
  }

  let placeholder = t('Enter the API key')
  if (!settingsLoaded) {
    placeholder = t('Loading price sheet…')
  } else if (props.settings?.astraflow_api_key_set) {
    placeholder = t('Configured — leave blank to keep unchanged')
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('AstraFlow API key')}</DialogTitle>
          <DialogDescription>
            {t(
              'The platform model API key used by the AstraFlow channel. The key is never shown again after saving.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-1'>
          <Label htmlFor='price-sheet-api-key'>{t('API key')}</Label>
          <Input
            id='price-sheet-api-key'
            type='password'
            value={apiKey}
            disabled={!settingsLoaded}
            onChange={(event) => setApiKey(event.target.value)}
            placeholder={placeholder}
          />
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={saving}
          >
            {t('Cancel')}
          </Button>
          <Button
            onClick={() => void save()}
            disabled={saving || !settingsLoaded}
          >
            {saving ? t('Saving…') : t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
