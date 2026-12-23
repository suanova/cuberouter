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
import { useQuery } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Bar, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from 'recharts'

import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from '@/components/ui/chart'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { getErrorMetrics } from '@/features/performance-metrics/api'
import {
  buildErrorChartData,
  canShowServiceErrorRate,
  serviceErrorRate,
  type ErrorChartPoint,
} from '@/features/performance-metrics/lib/error-metrics'
import dayjs from '@/lib/dayjs'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ErrorBreakdownTable } from './error-breakdown-table'

const RANGE_OPTIONS = [
  { value: '1', label: 'Last 1 hour' },
  { value: '6', label: 'Last 6 hours' },
  { value: '24', label: 'Last 24 hours' },
  { value: '168', label: 'Last 7 days' },
]
const SOURCE_FILTERS = ['all', 'client', 'upstream', 'gateway'] as const
type SourceFilter = (typeof SOURCE_FILTERS)[number]

const SOURCE_COLORS: Record<string, string> = {
  client: '#3b82f6',
  upstream: '#f97316',
  gateway: '#ef4444',
  rate: '#8b5cf6',
}

function formatAxisTick(value: unknown): string {
  const ms = typeof value === 'number' ? value : Number(value)
  return dayjs(Number.isFinite(ms) ? ms : 0).format('HH:mm')
}

function formatTooltipTime(ms: number): string {
  return dayjs(Number.isFinite(ms) ? ms : 0).format('MM-DD HH:mm')
}

export function ErrorOverviewCard(): React.JSX.Element | null {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const [hours, setHours] = useState('24')
  const [sourceFilter, setSourceFilter] = useState<SourceFilter>('all')
  const [node, setNode] = useState<string | null>(null)
  const [channelId, setChannelId] = useState<number | null>(null)

  const hoursNumber = Number(hours)
  const metricsQuery = useQuery({
    queryKey: ['error-metrics', hoursNumber, node, channelId],
    queryFn: () =>
      getErrorMetrics({
        hours: hoursNumber,
        node: node ?? undefined,
        channelId: channelId ?? undefined,
      }),
    staleTime: 60 * 1000,
    retry: false,
    meta: { errorPolicy: 'local' },
  })

  const series = useMemo(
    () => metricsQuery.data?.data.series ?? [],
    [metricsQuery.data]
  )
  const breakdown = metricsQuery.data?.data.breakdown
  const showRate = canShowServiceErrorRate(node, channelId, null)
  const chartData = useMemo(
    () => buildErrorChartData(series, showRate),
    [series, showRate]
  )

  const totals = useMemo(() => {
    let client = 0
    let upstream = 0
    let gateway = 0
    let attempts = 0
    for (const point of series) {
      client += point.client
      upstream += point.upstream
      gateway += point.gateway
      attempts += point.attempts
    }
    return {
      client,
      upstream,
      gateway,
      attempts,
      total: client + upstream + gateway,
    }
  }, [series])

  const chartConfig = useMemo<ChartConfig>(
    () => ({
      client: { label: t('Client'), color: SOURCE_COLORS.client },
      upstream: { label: t('Upstream'), color: SOURCE_COLORS.upstream },
      gateway: { label: t('Gateway'), color: SOURCE_COLORS.gateway },
      rate: { label: t('Service error rate'), color: SOURCE_COLORS.rate },
    }),
    [t]
  )

  if (user == null || user.role < ROLE.ADMIN) return null

  const sourceLabel = (value: SourceFilter): string => {
    if (value === 'all') return t('All sources')
    if (value === 'client') return t('Client')
    if (value === 'upstream') return t('Upstream')
    return t('Gateway')
  }
  const sourceItems = SOURCE_FILTERS.map((value) => ({
    value,
    label: sourceLabel(value),
  }))
  const showClient = sourceFilter === 'all' || sourceFilter === 'client'
  const showUpstream = sourceFilter === 'all' || sourceFilter === 'upstream'
  const showGateway = sourceFilter === 'all' || sourceFilter === 'gateway'
  const totalRate = serviceErrorRate(totals)
  const loading = metricsQuery.isLoading
  const activeFilters = [
    node !== null
      ? {
          key: 'node',
          label: t('Node'),
          value: node,
          clear: () => setNode(null),
        }
      : null,
    channelId !== null
      ? {
          key: 'channel',
          label: t('Channel'),
          value: `#${channelId}`,
          clear: () => setChannelId(null),
        }
      : null,
  ].filter((item): item is NonNullable<typeof item> => item !== null)

  let chartContent: ReactNode
  if (loading) {
    chartContent = <Skeleton className='h-60 w-full rounded-md' />
  } else if (metricsQuery.isError) {
    chartContent = (
      <div className='text-muted-foreground flex h-60 items-center justify-center rounded-md border border-dashed text-xs'>
        {t('Failed to load error metrics')}
      </div>
    )
  } else if (chartData.length === 0) {
    chartContent = (
      <div className='text-muted-foreground flex h-60 items-center justify-center rounded-md border border-dashed text-xs'>
        {t('No error data yet')}
      </div>
    )
  } else {
    chartContent = (
      <ChartContainer config={chartConfig} className='aspect-auto h-60 w-full'>
        <ComposedChart
          data={chartData}
          margin={{ top: 4, right: 4, bottom: 0, left: 4 }}
        >
          <CartesianGrid vertical={false} />
          <XAxis
            dataKey='tsMs'
            type='number'
            domain={['dataMin', 'dataMax']}
            tickLine={false}
            axisLine={false}
            tickMargin={6}
            minTickGap={48}
            tickFormatter={formatAxisTick}
          />
          <YAxis
            yAxisId='count'
            width={36}
            tickLine={false}
            axisLine={false}
            allowDecimals={false}
          />
          {showRate && (
            <YAxis
              yAxisId='rate'
              orientation='right'
              width={44}
              tickLine={false}
              axisLine={false}
              domain={[0, 100]}
              tickFormatter={(value) => `${value}%`}
            />
          )}
          <ChartTooltip
            content={
              <ChartTooltipContent
                labelFormatter={(_label, payload) => {
                  const point = payload?.[0]?.payload as
                    | ErrorChartPoint
                    | undefined
                  if (!point) return ''
                  const rateText =
                    point.rate === null
                      ? ''
                      : ` · ${t('Service error rate')}: ${point.rate}%`
                  const attemptsText = showRate ? point.attempts : '-'
                  return `${formatTooltipTime(point.tsMs)} · ${t('Attempts')}: ${attemptsText}${rateText}`
                }}
              />
            }
          />
          {showClient && (
            <Bar
              yAxisId='count'
              dataKey='client'
              stackId='errors'
              fill='var(--color-client)'
            />
          )}
          {showUpstream && (
            <Bar
              yAxisId='count'
              dataKey='upstream'
              stackId='errors'
              fill='var(--color-upstream)'
            />
          )}
          {showGateway && (
            <Bar
              yAxisId='count'
              dataKey='gateway'
              stackId='errors'
              fill='var(--color-gateway)'
              radius={[4, 4, 0, 0]}
            />
          )}
          {showRate && (
            <Line
              yAxisId='rate'
              type='monotone'
              dataKey='rate'
              stroke='var(--color-rate)'
              strokeWidth={1.75}
              dot={false}
              connectNulls={false}
              isAnimationActive={false}
            />
          )}
        </ComposedChart>
      </ChartContainer>
    )
  }

  return (
    <Card size='sm' className='h-full'>
      <CardHeader className='border-border/60 border-b'>
        <CardTitle>{t('Error monitoring')}</CardTitle>
        <CardAction>
          <div className='flex flex-wrap items-center gap-2'>
            <Select
              items={RANGE_OPTIONS.map((item) => ({
                value: item.value,
                label: t(item.label),
              }))}
              value={hours}
              onValueChange={(value) => {
                if (value) setHours(value)
              }}
            >
              <SelectTrigger size='sm' className='w-32'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {RANGE_OPTIONS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {t(item.label)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Select
              items={sourceItems}
              value={sourceFilter}
              onValueChange={(value) => {
                if (
                  value === 'all' ||
                  value === 'client' ||
                  value === 'upstream' ||
                  value === 'gateway'
                ) {
                  setSourceFilter(value)
                }
              }}
            >
              <SelectTrigger size='sm' className='w-32'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {sourceItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
        </CardAction>
      </CardHeader>
      <CardContent className='space-y-3'>
        {activeFilters.length > 0 && (
          <div className='flex flex-wrap items-center gap-1.5'>
            {activeFilters.map((item) => (
              <button
                key={item.key}
                type='button'
                onClick={item.clear}
                className='bg-muted/70 text-muted-foreground hover:bg-muted inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[11px]'
              >
                <span>
                  {item.label}: {item.value}
                </span>
                <X className='size-3' aria-hidden='true' />
                <span className='sr-only'>{t('Clear')}</span>
              </button>
            ))}
          </div>
        )}
        <div className='flex flex-wrap items-center gap-x-4 gap-y-1 text-xs'>
          <span className='text-muted-foreground'>
            {t('Total errors')}:{' '}
            <span className='text-foreground font-mono font-semibold tabular-nums'>
              {totals.total}
            </span>
          </span>
          <span className='text-muted-foreground'>
            {t('Service error rate')}:{' '}
            <span className='text-foreground font-mono font-semibold tabular-nums'>
              {totalRate === null
                ? '-'
                : `${Math.round(totalRate * 10000) / 100}%`}
            </span>
          </span>
          <span className='text-muted-foreground'>
            {t('Attempts')}:{' '}
            <span className='text-foreground font-mono font-semibold tabular-nums'>
              {showRate ? totals.attempts : '-'}
            </span>
          </span>
        </div>
        {sourceFilter !== 'all' && (
          <p className='text-muted-foreground text-[11px]'>
            {t(
              'Source filter affects chart bars only; rate, summary and breakdown cover all sources.'
            )}
          </p>
        )}
        {chartContent}
        {breakdown && (
          <ErrorBreakdownTable
            breakdown={breakdown}
            node={node}
            channelId={channelId}
            onToggleNode={(value) =>
              setNode((current) => (current === value ? null : value))
            }
            onToggleChannel={(value) =>
              setChannelId((current) => (current === value ? null : value))
            }
          />
        )}
        <p className='text-muted-foreground text-[11px]'>
          {t(
            'Counted by final request result; client errors are shown separately and excluded from service error rate.'
          )}
        </p>
      </CardContent>
    </Card>
  )
}
