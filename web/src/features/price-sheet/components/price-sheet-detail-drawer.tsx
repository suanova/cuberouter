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
import { useTranslation } from 'react-i18next'

import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'

import { formatPrice } from '../lib/format'
import type { PriceSheetRow } from '../types'

type PriceSheetDetailDrawerProps = {
  row: PriceSheetRow | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

function compareMark(left: number, right: number): string {
  return Math.round(left * 1e4) === Math.round(right * 1e4) ? '✓' : '✗'
}

function LocalPriceLine(props: {
  label: string
  value: number
  mark?: string
}) {
  return (
    <div className='flex items-center justify-between gap-4 text-sm'>
      <span>{props.label}</span>
      <span className='flex items-center gap-2 tabular-nums'>
        {formatPrice(props.value)}
        {props.mark ? <span>{props.mark}</span> : null}
      </span>
    </div>
  )
}

export function PriceSheetDetailDrawer(props: PriceSheetDetailDrawerProps) {
  const { t } = useTranslation()
  const row = props.row
  const local = row?.local_detail
  const sourcePriceIn = row?.price_in
  const sourcePriceOut = row?.price_out

  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent className='w-full overflow-y-auto sm:max-w-xl'>
        <SheetHeader>
          <SheetTitle>{row?.model_name ?? t('Price details')}</SheetTitle>
          {row ? (
            <SheetDescription>{`${t('Source')}: ${row.source}`}</SheetDescription>
          ) : null}
        </SheetHeader>

        {row ? (
          <div className='space-y-6 px-4 pb-6'>
            {row.mismatch_msg ? (
              <p className='rounded-md bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-500/10 dark:text-amber-300'>
                {row.mismatch_msg}
              </p>
            ) : null}

            <section className='space-y-2'>
              <h3 className='text-sm font-semibold'>{t('Purchase source')}</h3>
              {row.source_detail ? (
                <div className='space-y-3'>
                  {row.source_detail.tiers.map((tier) => (
                    <div
                      key={JSON.stringify(tier)}
                      className='space-y-1'
                    >
                      {row.source_detail !== undefined &&
                      row.source_detail.tiers.length > 1 &&
                      tier.condition ? (
                        <p className='text-muted-foreground text-xs'>
                          {tier.condition}
                        </p>
                      ) : null}
                      {tier.rates.map((rate) => (
                        <div
                          key={JSON.stringify(rate)}
                          className='flex items-center justify-between gap-4 text-sm'
                        >
                          <span>{rate.charge_item}</span>
                          <span className='tabular-nums'>
                            {formatPrice(rate.price)}
                            {rate.unit ? `/${rate.unit}` : ''}
                          </span>
                        </div>
                      ))}
                    </div>
                  ))}
                </div>
              ) : (
                <p className='text-muted-foreground text-sm'>-</p>
              )}
            </section>

            <section className='space-y-2'>
              <h3 className='text-sm font-semibold'>{t('Local price')}</h3>
              {local ? (
                <div className='space-y-1'>
                  <LocalPriceLine
                    label={t('Input')}
                    value={local.input}
                    mark={
                      sourcePriceIn !== undefined
                        ? compareMark(sourcePriceIn, local.input)
                        : undefined
                    }
                  />
                  <LocalPriceLine
                    label={t('Output')}
                    value={local.output}
                    mark={
                      sourcePriceOut !== undefined
                        ? compareMark(sourcePriceOut, local.output)
                        : undefined
                    }
                  />
                  {local.cache_read > 0 ? (
                    <LocalPriceLine
                      label={t('Cache read')}
                      value={local.cache_read}
                    />
                  ) : null}
                  {local.cache_write > 0 ? (
                    <LocalPriceLine
                      label={t('Cache write')}
                      value={local.cache_write}
                    />
                  ) : null}
                  {local.image_input > 0 ? (
                    <LocalPriceLine
                      label={t('Image input')}
                      value={local.image_input}
                    />
                  ) : null}
                  {local.audio_input > 0 ? (
                    <LocalPriceLine
                      label={t('Audio input')}
                      value={local.audio_input}
                    />
                  ) : null}
                  {local.audio_output > 0 ? (
                    <LocalPriceLine
                      label={t('Audio output')}
                      value={local.audio_output}
                    />
                  ) : null}
                  {(local.unit_prices ?? []).map((item) => (
                    <div
                      key={JSON.stringify(item)}
                      className='flex items-center justify-between gap-4 text-sm'
                    >
                      <span>{item.label}</span>
                      <span className='tabular-nums'>
                        {formatPrice(item.price)}/{item.unit}
                      </span>
                    </div>
                  ))}
                  {local.unresolved_expr ? (
                    <p className='text-muted-foreground text-sm'>
                      {t('Priced by billing expression')}
                    </p>
                  ) : null}
                </div>
              ) : (
                <p className='text-muted-foreground text-sm'>-</p>
              )}
            </section>
          </div>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}
