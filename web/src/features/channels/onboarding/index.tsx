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
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { useAuthStore } from '@/stores/auth-store'

import { getChannel, getChannels, searchChannels } from '../api'
import { ChannelsProvider } from '../components/channels-provider'
import { channelsQueryKeys } from '../lib'
import { OnboardingWorkspace } from './workspace'

export function ModelOnboarding(props: { channelId?: number; model?: string }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const user = useAuthStore((s) => s.auth.user)
  const canCreate = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )
  const [keyword, setKeyword] = useState('')
  const [page, setPage] = useState(1)
  const id = props.channelId ?? 0
  const channels = useQuery({
    queryKey: [...channelsQueryKeys.lists(), 'onboarding', keyword, page],
    queryFn: async () => {
      const params = { p: page, page_size: 50, id_sort: true }
      const response = keyword
        ? await searchChannels({ ...params, keyword })
        : await getChannels(params)
      if (!response.success || !response.data) {
        throw new Error(response.message || t('Loading failed'))
      }
      return response.data
    },
  })
  const detail = useQuery({
    queryKey: channelsQueryKeys.detail(id),
    enabled: id > 0,
    queryFn: () => getChannel(id),
    refetchOnWindowFocus: false,
    gcTime: 0,
  })
  const row = detail.data?.data
  const list = channels.data?.items ?? []
  return (
    <ChannelsProvider>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Model onboarding')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button size='sm' variant='outline' render={<Link to='/channels' />}>
            <ArrowLeft />
            {t('Channels')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <div className='mx-auto max-w-7xl space-y-3'>
            <div className='flex flex-wrap items-center gap-2'>
              <Input
                type='search'
                className='w-full sm:w-52'
                aria-label={t('Search channels')}
                placeholder={t('Search channels')}
                value={keyword}
                onChange={(e) => {
                  setKeyword(e.target.value)
                  setPage(1)
                }}
              />
              <select
                className='border-input bg-background h-9 min-w-0 flex-1 rounded-md border px-2 text-sm'
                aria-label={t('Channel')}
                value={id}
                onChange={(e) =>
                  void navigate({
                    to: '/channels/onboarding',
                    search: { channelId: Number(e.target.value) || undefined },
                  })
                }
              >
                <option value={0} disabled={!canCreate}>
                  {canCreate ? t('Create Channel') : t('Select a channel')}
                </option>
                {id > 0 && !list.some((item) => item.id === id) && (
                  <option value={id}>
                    #{id} {row?.name}
                  </option>
                )}
                {list.map((item) => (
                  <option key={item.id} value={item.id}>
                    #{item.id} {item.name}
                  </option>
                ))}
              </select>
              {(page > 1 || (channels.data?.total ?? 0) > 50) && (
                <>
                  <Button
                    variant='outline'
                    disabled={page === 1}
                    onClick={() => setPage(page - 1)}
                  >
                    {t('Previous')}
                  </Button>
                  <Button
                    variant='outline'
                    disabled={page * 50 >= (channels.data?.total ?? 0)}
                    onClick={() => setPage(page + 1)}
                  >
                    {t('Next')}
                  </Button>
                </>
              )}
            </div>
            {channels.isError && (
              <Button variant='outline' onClick={() => void channels.refetch()}>
                {t('Retry')}
              </Button>
            )}
            {id > 0 &&
              !row &&
              (detail.isPending ? (
                <p role='status'>{t('Loading...')}</p>
              ) : (
                <Button onClick={() => void detail.refetch()}>
                  {t('Retry')}
                </Button>
              ))}
            {!id && !canCreate && <p>{t('Select a channel')}</p>}
            {((!id && canCreate) || row) && (
              <OnboardingWorkspace
                key={id}
                initial={row}
                initialModel={props.model}
              />
            )}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </ChannelsProvider>
  )
}
