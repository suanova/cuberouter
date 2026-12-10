/*
Copyright (C) 2023-2026 QuantumNous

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
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  ACCOUNT_CONTEXT_TYPE,
  useAccountContextStore,
} from '@/stores/account-context-store'
import { useAuthStore } from '@/stores/auth-store'

import { getUserGroups, getUserModels } from '../api'
import { DEFAULT_GROUP, SHOW_PLAYGROUND_GROUP_SELECTOR } from '../constants'
import {
  getGroupFallback,
  getModelFallback,
  getOptionLoadErrorMessage,
  shouldClearModelForGroup,
} from '../lib'
import type { GroupOption, ModelOption, PlaygroundConfig } from '../types'

type UsePlaygroundOptionsParams = {
  currentGroup: string
  currentModel: string
  setGroups: (groups: GroupOption[]) => void
  setModels: (models: ModelOption[]) => void
  updateConfig: <K extends keyof PlaygroundConfig>(
    key: K,
    value: PlaygroundConfig[K]
  ) => void
}

export function usePlaygroundOptions({
  currentGroup,
  currentModel,
  setGroups,
  setModels,
  updateConfig,
}: UsePlaygroundOptionsParams) {
  const { t } = useTranslation()
  // 分组与模型都跟着账户上下文走：组织上下文用组织分组，个人上下文用
  // auth.user.group。选择器隐藏时，账户分组就是唯一可选分组。上下文接口失败
  // 或加载中时 current 为 null，退回个人分组（读不出的上下文不该挡下拉）。
  const currentContext = useAccountContextStore(
    (state) => state.accountContext.current
  )
  const authGroup = useAuthStore((state) => state.auth.user?.group ?? '')
  const ownGroup =
    (currentContext?.type === ACCOUNT_CONTEXT_TYPE.ORGANIZATION
      ? currentContext.group
      : '') || authGroup
  const queryGroup = SHOW_PLAYGROUND_GROUP_SELECTOR
    ? currentGroup
    : ownGroup || DEFAULT_GROUP

  const {
    data: modelsData,
    error: modelsError,
    isError: isModelsError,
    isLoading: isLoadingModels,
  } = useQuery({
    queryKey: ['playground-models', queryGroup],
    queryFn: () => getUserModels(queryGroup),
    enabled: queryGroup !== '',
  })

  const {
    data: groupsData,
    error: groupsError,
    isError: isGroupsError,
  } = useQuery({
    queryKey: ['playground-groups'],
    queryFn: getUserGroups,
    enabled: SHOW_PLAYGROUND_GROUP_SELECTOR,
  })

  useEffect(() => {
    if (!isModelsError) return

    toast.error(
      getOptionLoadErrorMessage(
        modelsError,
        t('Failed to load playground models')
      )
    )
  }, [isModelsError, modelsError, t])

  useEffect(() => {
    if (!isGroupsError) return

    toast.error(
      getOptionLoadErrorMessage(
        groupsError,
        t('Failed to load playground groups')
      )
    )
  }, [isGroupsError, groupsError, t])

  useEffect(() => {
    if (!modelsData) return

    setModels(modelsData)
    const fallback = getModelFallback(modelsData, currentModel)

    if (fallback) {
      updateConfig('model', fallback)
      return
    }

    if (shouldClearModelForGroup(modelsData, currentModel)) {
      updateConfig('model', '')
    }
  }, [modelsData, currentModel, setModels, updateConfig])

  useEffect(() => {
    if (SHOW_PLAYGROUND_GROUP_SELECTOR || queryGroup === currentGroup) return

    updateConfig('group', queryGroup)
  }, [queryGroup, currentGroup, updateConfig])

  useEffect(() => {
    if (!groupsData) return

    setGroups(groupsData)
    if (!SHOW_PLAYGROUND_GROUP_SELECTOR) return

    const fallback = getGroupFallback(groupsData, currentGroup)

    if (fallback) {
      updateConfig('group', fallback)
    }
  }, [groupsData, currentGroup, setGroups, updateConfig])

  return {
    isLoadingModels,
  }
}
