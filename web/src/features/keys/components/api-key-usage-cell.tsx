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

import { Progress } from '@/components/ui/progress'
import { formatQuota } from '@/lib/format'

import type { ApiKey, TokenUsageSummary } from '../types'

type ApiKeyUsageCellProps = {
  apiKey: ApiKey
  summary?: TokenUsageSummary
}

export function ApiKeyUsageCell(props: ApiKeyUsageCellProps) {
  const { t } = useTranslation()
  const used = props.apiKey.used_quota ?? 0
  const total = used + (props.apiKey.remain_quota ?? 0)
  const percent =
    total > 0 ? Math.min(Math.max((used / total) * 100, 0), 100) : 0

  return (
    <div className='flex flex-col gap-1 text-xs tabular-nums'>
      <div className='flex items-baseline justify-between gap-2'>
        <span className='text-muted-foreground'>{t('Today')}</span>
        <span>
          {props.summary ? formatQuota(props.summary.today_quota) : '-'}
        </span>
      </div>
      <div className='flex items-baseline justify-between gap-2'>
        <span className='text-muted-foreground'>{t('Last 30 days')}</span>
        <span>
          {props.summary ? formatQuota(props.summary.last_30d_quota) : '-'}
        </span>
      </div>
      <div className='flex items-baseline justify-between gap-2'>
        <span className='text-muted-foreground'>{t('Quota')}</span>
        <span>
          {props.apiKey.unlimited_quota
            ? t('Unlimited')
            : `${formatQuota(used)} / ${formatQuota(total)}`}
        </span>
      </div>
      {props.apiKey.unlimited_quota ? null : (
        <Progress
          value={percent}
          aria-label={t('Quota')}
          className='[&_[data-slot=progress-track]]:h-1.5'
        />
      )}
    </div>
  )
}
