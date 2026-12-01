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
  const [publicKey, setPublicKey] = useState('')
  const [privateKey, setPrivateKey] = useState('')
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!props.open) return
    setPublicKey(props.settings?.astraflow_public_api_key ?? '')
    setPrivateKey('')
  }, [props.open, props.settings])

  async function save() {
    const payload: {
      astraflow_public_api_key?: string
      astraflow_private_api_key?: string
    } = {}
    if (publicKey !== '') {
      payload.astraflow_public_api_key = publicKey
    }
    if (privateKey !== '') {
      payload.astraflow_private_api_key = privateKey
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
      toast.error(
        error instanceof Error ? error.message : t('Failed to save settings.')
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('AstraFlow API keys')}</DialogTitle>
          <DialogDescription>
            {t(
              'Keys from the UCloud console API key page. The private key is never shown again after saving.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-3'>
          <div className='space-y-1'>
            <Label htmlFor='price-sheet-public-key'>
              {t('Public API key')}
            </Label>
            <Input
              id='price-sheet-public-key'
              value={publicKey}
              onChange={(event) => setPublicKey(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='price-sheet-private-key'>
              {t('Private API key')}
            </Label>
            <Input
              id='price-sheet-private-key'
              type='password'
              value={privateKey}
              onChange={(event) => setPrivateKey(event.target.value)}
              placeholder={
                props.settings?.astraflow_private_api_key_set
                  ? t('Configured — leave blank to keep unchanged')
                  : t('Enter the private API key')
              }
            />
          </div>
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={saving}
          >
            {t('Cancel')}
          </Button>
          <Button onClick={() => void save()} disabled={saving}>
            {saving ? t('Saving…') : t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
