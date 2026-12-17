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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import dayjs from '@/lib/dayjs'
import { parseTimestampFromInput } from '@/lib/format'

import {
  getOrganizationExchangeRate,
  updateOrganizationExchangeRate,
} from '../api'
import type { OrganizationExchangeRateView } from '../types'
import { useOrganizationSurface } from './organization-page-provider'

/** Mirrors the backend's range (service/organization_exchange_rate.go). */
const RATE_MAX = 1000

/** Refetch at the next scheduled activation, but never wait longer than this. */
const MAX_SCHEDULED_REFRESH_MS = 60 * 60 * 1000
/** Buffer past the activation instant so the server's clock has crossed it. */
const SCHEDULED_REFRESH_BUFFER_MS = 1000

/** A rate is a small decimal; four places is more than the API compares on. */
function formatExchangeRate(rate: number): string {
  // Four places reads well for normal rates, but never collapse a small
  // positive rate to "0".
  if (rate > 0 && rate < 0.0001) return String(rate)
  return rate.toFixed(4).replace(/\.?0+$/, '')
}

type OrganizationExchangeRateCardProps = {
  organizationId: number
  /** The caller may change the organization's settlement rate. */
  canManage: boolean
  /**
   * The caller may set an effective time in the past. Organization
   * administrators cannot — they can only schedule "now" or later — while a
   * platform administrator can correct history.
   */
  canBackdate: boolean
}

/**
 * The organization's settlement exchange rate and its change history.
 *
 * The rate converts USD-anchored prices for the organization's members; it is
 * a display/settlement view only and never enters a billing formula. A blank
 * rate means "follow the site rate", and a blank effective time means "take
 * effect now" — the server stamps its own current time, which is the only way
 * an organization administrator may express "now" without backdating.
 */
export function OrganizationExchangeRateCard(
  props: OrganizationExchangeRateCardProps
) {
  const { t } = useTranslation()
  const surface = useOrganizationSurface()
  const queryClient = useQueryClient()
  const [rateDraft, setRateDraft] = useState('')
  const [effectiveAtDraft, setEffectiveAtDraft] = useState('')
  const [formError, setFormError] = useState<string | null>(null)
  const [isSaving, setIsSaving] = useState(false)

  const queryKey = ['organization-exchange-rate', surface, props.organizationId]
  const rateQuery = useQuery({
    queryKey,
    queryFn: () => getOrganizationExchangeRate(surface, props.organizationId),
    refetchInterval: (query) => {
      const history = query.state.data?.data?.history
      if (!history) return false
      let nextEffectiveAt = Number.POSITIVE_INFINITY
      for (const item of history) {
        if (!item.scheduled) continue
        nextEffectiveAt = Math.min(nextEffectiveAt, item.effective_at * 1000)
      }
      if (!Number.isFinite(nextEffectiveAt)) return false
      const delay = nextEffectiveAt - Date.now() + SCHEDULED_REFRESH_BUFFER_MS
      return Math.min(
        Math.max(delay, SCHEDULED_REFRESH_BUFFER_MS),
        MAX_SCHEDULED_REFRESH_MS
      )
    },
  })
  const view: OrganizationExchangeRateView | undefined = rateQuery.data?.data
  const loadFailed =
    rateQuery.isError ||
    (rateQuery.data !== undefined && rateQuery.data.success === false) ||
    (rateQuery.data !== undefined && view === undefined)

  const applyRate = async (data: {
    rate: number | null
    effective_at?: number
  }) => {
    setIsSaving(true)
    setFormError(null)
    try {
      const result = await updateOrganizationExchangeRate(
        surface,
        props.organizationId,
        data
      )
      if (!result.success) return
      toast.success(t('Exchange rate updated'))
      setRateDraft('')
      setEffectiveAtDraft('')
      // Pricing displays the effective organization rate, so its cached
      // snapshot is stale after any rate change.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey }),
        queryClient.invalidateQueries({ queryKey: ['pricing'] }),
      ])
    } catch {
      // The API client's interceptor already surfaced the failure as a toast.
    } finally {
      setIsSaving(false)
    }
  }

  /**
   * "Follow site rate" is an immediate action, not a scheduled one: it clears
   * the custom rate from now on and leaves any future entry alone.
   */
  const followSiteRate = () => {
    void applyRate({ rate: null })
  }

  const save = () => {
    let rate: number | null = null
    const rateText = rateDraft.trim()
    if (rateText !== '') {
      const parsedRate = Number(rateText)
      if (
        !Number.isFinite(parsedRate) ||
        parsedRate <= 0 ||
        parsedRate > RATE_MAX
      ) {
        setFormError(t('Enter a rate greater than 0 and at most 1000.'))
        return
      }
      rate = parsedRate
    }

    let effectiveAt: number | undefined
    const effectiveAtText = effectiveAtDraft.trim()
    if (effectiveAtText !== '') {
      const parsedEffectiveAt = parseTimestampFromInput(effectiveAtText)
      if (!Number.isFinite(parsedEffectiveAt) || parsedEffectiveAt <= 0) {
        setFormError(t('Enter a valid effective time.'))
        return
      }
      // The server rejects a past time for anyone who cannot backdate; the
      // field says so up front instead of letting the round trip fail.
      if (
        !props.canBackdate &&
        parsedEffectiveAt < Math.floor(Date.now() / 1000)
      ) {
        setFormError(t('The effective time cannot be in the past.'))
        return
      }
      effectiveAt = parsedEffectiveAt
    }

    void applyRate(
      effectiveAt === undefined ? { rate } : { rate, effective_at: effectiveAt }
    )
  }

  const editor = (
    <form
      className='flex flex-col gap-3 rounded-lg border p-4'
      onSubmit={(event) => {
        event.preventDefault()
        save()
      }}
    >
      <div className='space-y-2'>
        <Label htmlFor='organization-exchange-rate-value'>{t('Rate')}</Label>
        <Input
          id='organization-exchange-rate-value'
          // Kept as text: a number input silently discards values it cannot
          // represent, which would turn an invalid rate into "follow site".
          type='text'
          inputMode='decimal'
          autoComplete='off'
          placeholder={t('Leave empty to follow the site rate')}
          value={rateDraft}
          onChange={(event) => {
            setRateDraft(event.target.value)
            setFormError(null)
          }}
          aria-invalid={formError !== null}
          disabled={isSaving}
        />
      </div>
      <div className='space-y-2'>
        <Label htmlFor='organization-exchange-rate-effective-at'>
          {t('Effective time')}
        </Label>
        <Input
          id='organization-exchange-rate-effective-at'
          type='datetime-local'
          value={effectiveAtDraft}
          onChange={(event) => {
            setEffectiveAtDraft(event.target.value)
            setFormError(null)
          }}
          disabled={isSaving}
        />
        <p className='text-muted-foreground text-xs'>
          {props.canBackdate
            ? t('Leave the time empty to take effect immediately.')
            : t(
                'Leave the time empty to take effect immediately. Only a platform administrator can set a past time.'
              )}
        </p>
      </div>
      {formError ? (
        <p className='text-destructive text-sm' role='alert'>
          {formError}
        </p>
      ) : null}
      <div className='flex flex-wrap justify-end gap-2'>
        <Button
          type='button'
          variant='outline'
          onClick={followSiteRate}
          disabled={isSaving}
        >
          {t('Follow site rate')}
        </Button>
        <Button type='submit' disabled={isSaving}>
          {isSaving ? t('Saving...') : t('Save rate')}
        </Button>
      </div>
    </form>
  )

  return (
    <Card className='max-w-2xl'>
      <CardHeader>
        <CardTitle>{t('Settlement exchange rate')}</CardTitle>
        <CardDescription>
          {t(
            'Converts USD-anchored prices for this organization. CNY-anchored models keep the site rate. The rate never changes what the platform charges.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='flex flex-col gap-4'>
        {rateQuery.isLoading ? (
          <p className='text-muted-foreground text-sm'>{t('Loading')}</p>
        ) : null}
        {loadFailed ? (
          <p className='text-destructive text-sm' role='alert'>
            {t('Failed to load the exchange rate.')}
          </p>
        ) : null}
        {view ? (
          <>
            <dl className='grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm'>
              <dt className='text-muted-foreground'>{t('Site rate')}</dt>
              <dd>{formatExchangeRate(view.site_exchange_rate)}</dd>
              <dt className='text-muted-foreground'>{t('Configured rate')}</dt>
              <dd>
                {view.configured_rate === null
                  ? t('Following site rate')
                  : formatExchangeRate(view.configured_rate)}
              </dd>
              <dt className='text-muted-foreground'>{t('Effective rate')}</dt>
              <dd>{formatExchangeRate(view.effective_rate)}</dd>
            </dl>

            {props.canManage ? editor : null}

            <div className='space-y-2'>
              <h3 className='text-sm font-medium'>{t('Rate history')}</h3>
              {view.history.length === 0 ? (
                <p className='text-muted-foreground text-sm'>
                  {t('No rate history yet.')}
                </p>
              ) : (
                <ul className='flex flex-col gap-1'>
                  {view.history.map((item) => (
                    <li
                      key={item.effective_at}
                      className='flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-sm'
                    >
                      <span className='text-muted-foreground'>
                        {dayjs
                          .unix(item.effective_at)
                          .format('YYYY-MM-DD HH:mm')}
                      </span>
                      <span className='flex items-center gap-2'>
                        <span>
                          {item.rate === null
                            ? t('Follow site rate')
                            : formatExchangeRate(item.rate)}
                        </span>
                        {item.scheduled ? (
                          <Badge variant='warning'>{t('Scheduled')}</Badge>
                        ) : null}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </>
        ) : null}
      </CardContent>
    </Card>
  )
}
