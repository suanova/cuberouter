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
import { Copy } from 'lucide-react'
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

type PriceSheetFormatDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  error?: string | null
}

const FORMAT_LINES = [
  'File name: UC<MMDD>.xlsx, for example UC1201.xlsx (UC is fixed, MMDD is the four-digit month/day).',
  'The first worksheet is read. Row 1 must be the header: A1 = id, B1 = 折扣 (a vendor date header such as 12-01-26 is also accepted; the date comes from the file name).',
  'Column A: model id exactly as in the AstraFlow price list (matching ignores letter case and the last "/" prefix). Required; identical aliases after normalization are merged, conflicting discounts are rejected.',
  'Column B: discount. Use a decimal from 0 to 1 (0.85 = 85%), a whole-number percentage from 2 to 100 (85 = 85%), or a fractional percentage with % (1.5% = 1.5%). A bare fractional number above 1 (for example 1.5) is rejected as ambiguous. 暂时免费/免费 is treated as 0. Required; negative values or values above 100 are rejected.',
  'Columns C and beyond and blank rows are ignored.',
  'Only .xlsx files up to 5 MB are supported. Unknown model ids are reported as unmatched, not format errors.',
]

const EXAMPLE = `id\t折扣
Qwen/Qwen3-Coder\t0.85
gpt-5\t85
bge-reranker-v2-m3\t35%
BAAI/bge-large-zh-v1.5\t暂时免费`

export function PriceSheetFormatDialog(props: PriceSheetFormatDialogProps) {
  const { t } = useTranslation()

  function formatDescription(): string {
    return [
      t('Discount sheet format'),
      '',
      ...FORMAT_LINES.map((line) => `- ${t(line)}`),
      '',
      `${t('Example:')}\n${EXAMPLE}`,
    ].join('\n')
  }

  async function copyFormat() {
    try {
      await navigator.clipboard.writeText(formatDescription())
      toast.success(t('Format description copied.'))
    } catch {
      toast.error(t('Failed to copy the format description.'))
    }
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-xl'>
        <DialogHeader>
          <DialogTitle>{t('Discount sheet format')}</DialogTitle>
          {props.error ? (
            <DialogDescription className='text-destructive'>
              {props.error}
            </DialogDescription>
          ) : (
            <DialogDescription className='sr-only'>
              {t('Discount sheet format')}
            </DialogDescription>
          )}
        </DialogHeader>

        <div className='space-y-3 text-sm'>
          <ul className='list-disc space-y-2 pl-5'>
            {FORMAT_LINES.map((line) => (
              <li key={line}>{t(line)}</li>
            ))}
          </ul>
          <div>
            <p className='mb-1.5 font-medium'>{t('Example:')}</p>
            <pre className='bg-muted overflow-x-auto rounded-md p-3 font-mono text-xs whitespace-pre'>
              {EXAMPLE}
            </pre>
          </div>
        </div>

        <DialogFooter>
          <Button variant='outline' onClick={() => void copyFormat()}>
            <Copy aria-hidden='true' />
            {t('Copy format description')}
          </Button>
          <Button onClick={() => props.onOpenChange(false)}>
            {t('Close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
