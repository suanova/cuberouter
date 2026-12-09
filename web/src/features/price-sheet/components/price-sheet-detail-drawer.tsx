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
import { priceLabelText, priceUnitText } from '../lib/labels'
import type { PriceSheetRow } from '../types'

type PriceSheetDetailDrawerProps = {
  row: PriceSheetRow | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

// pricesEqual mirrors the backend comparison (service/pricesheet
// pricesEqual): equal after rounding to 4 decimals, or within a small
// relative tolerance so rounded coefficients on large prices (200 vs
// 200.00029) do not render as a mismatch the server calls "ok".
function pricesEqual(left: number, right: number): boolean {
  if (Math.round(left * 1e4) === Math.round(right * 1e4)) return true
  const scale = Math.max(Math.abs(left), Math.abs(right))
  return scale > 0 && Math.abs(left - right) / scale <= 1e-5
}

function compareMark(left: number, right: number): string {
  return pricesEqual(left, right) ? '✓' : '✗'
}

// visibleTierCondition returns the tier condition unless it is empty or a
// generic default label; a single 720P tier still needs its condition shown.
function visibleTierCondition(condition: string | undefined): string | null {
  const trimmed = (condition ?? '').trim()
  if (trimmed === '') return null
  const lower = trimmed.toLowerCase()
  if (lower === 'base' || lower === 'default' || trimmed === '默认') return null
  return trimmed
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
  const sourceTiers = row?.source_detail?.tiers ?? []
  const sourcePriceIn = row?.price_in
  const sourcePriceOut = row?.price_out
  // Per-request/video/image models have no token price; zero input/output
  // means "not token-priced", not "free tokens" (mirrors the backend, which
  // only compares token prices).
  const localHasTokenPrices =
    local !== undefined &&
    (local.token_priced === true || local.input !== 0 || local.output !== 0)

  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent className='w-full overflow-y-auto sm:max-w-xl'>
        <SheetHeader>
          <SheetTitle>{row?.model_name ?? t('Price details')}</SheetTitle>
          {row?.source ? (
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
                  {sourceTiers.map((tier) => {
                    const condition = visibleTierCondition(tier.condition)
                    return (
                      <div key={JSON.stringify(tier)} className='space-y-1'>
                        {condition ? (
                          <p className='text-muted-foreground text-xs'>
                            {condition}
                          </p>
                        ) : null}
                        {(tier.rates ?? []).map((rate) => (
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
                    )
                  })}
                </div>
              ) : (
                <p className='text-muted-foreground text-sm'>-</p>
              )}
            </section>

            <section className='space-y-2'>
              <h3 className='text-sm font-semibold'>{t('Local price')}</h3>
              {local ? (
                <div className='space-y-1'>
                  {localHasTokenPrices ? (
                    <>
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
                    </>
                  ) : null}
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
                      <span>{priceLabelText(t, item.label)}</span>
                      <span className='tabular-nums'>
                        {formatPrice(item.price)}/{priceUnitText(t, item.unit)}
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
