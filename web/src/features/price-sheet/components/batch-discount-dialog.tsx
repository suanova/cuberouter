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

type BatchDiscountDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  count: number
  onApply: (value: number | null) => void
}

export function BatchDiscountDialog(props: BatchDiscountDialogProps) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState('')

  useEffect(() => {
    if (props.open) setDraft('')
  }, [props.open])

  const parsed = draft.trim() === '' ? null : Number(draft)
  const valid =
    parsed !== null &&
    Number.isFinite(parsed) &&
    parsed >= 0 &&
    parsed <= 1

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {t('Set discount for {{count}} models', { count: props.count })}
          </DialogTitle>
          <DialogDescription>
            {t(
              'The discount applies to the current filtered rows and is only used for this quote.'
            )}
          </DialogDescription>
        </DialogHeader>

        <Input
          type='number'
          min={0}
          max={1}
          step={0.01}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          aria-label={t('Discount')}
          placeholder={t('e.g. 0.9')}
        />

        <DialogFooter>
          <Button variant='outline' onClick={() => props.onApply(null)}>
            {t('Clear discount')}
          </Button>
          <Button
            disabled={!valid}
            onClick={() => {
              if (parsed !== null) props.onApply(parsed)
            }}
          >
            {t('Apply')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
