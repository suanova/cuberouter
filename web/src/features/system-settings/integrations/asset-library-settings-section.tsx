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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { useMemo, type ReactNode } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getChannels } from '@/features/channels/api'
import { CHANNEL_TYPES } from '@/features/channels/constants'
import { useDebounce } from '@/hooks'

import { validateAssetProviderConfig } from '../api'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsFormGridItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import {
  parseAssetProviderChannels,
  serializeAssetProviderChannels,
  type AssetProviderChannelFormValues,
} from './asset-library-settings-utils'

const ASSET_PROVIDER_CHANNEL_TYPES = [45, 54]

const createAssetLibrarySchema = (t: (key: string) => string) =>
  z.object({
    channelId: z
      .string()
      .refine(
        (value) => /^\d+$/.test(value.trim()) && Number(value.trim()) > 0,
        t('Select a channel')
      ),
    projectName: z.string(),
    endpoint: z.string().refine((value) => {
      const trimmed = value.trim()
      if (!trimmed) return true
      try {
        const url = new URL(trimmed)
        return url.protocol === 'https:'
      } catch {
        return false
      }
    }, t('Endpoint must be a valid https URL')),
    region: z.string(),
    qps: z.string().refine((value) => {
      const trimmed = value.trim()
      return trimmed === '' || (/^\d+$/.test(trimmed) && Number(trimmed) > 0)
    }, t('QPS must be a positive integer')),
    groups: z.string(),
  })

type AssetLibraryFormValues = z.infer<
  ReturnType<typeof createAssetLibrarySchema>
>

type AssetLibrarySettingsSectionProps = {
  defaultValues: {
    AssetProviderChannels: string
  }
}

export function AssetLibrarySettingsSection(
  props: AssetLibrarySettingsSectionProps
) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const schema = createAssetLibrarySchema(t)

  const initialValues = useMemo(
    () => parseAssetProviderChannels(props.defaultValues.AssetProviderChannels),
    [props.defaultValues.AssetProviderChannels]
  )
  const form = useForm<AssetLibraryFormValues>({
    resolver: zodResolver(schema),
    defaultValues: initialValues,
  })
  useResetForm(form, initialValues)

  const watchedValues = useWatch({ control: form.control })
  const currentValues = useMemo<AssetProviderChannelFormValues>(
    () => ({
      ...initialValues,
      ...(watchedValues as Partial<AssetProviderChannelFormValues>),
    }),
    [initialValues, watchedValues]
  )

  const candidateValue = useMemo(
    () =>
      serializeAssetProviderChannels(
        props.defaultValues.AssetProviderChannels,
        currentValues
      ),
    [props.defaultValues.AssetProviderChannels, currentValues]
  )
  const debouncedCandidate = useDebounce(candidateValue, 300)

  const validationQuery = useQuery({
    queryKey: ['asset-library-config-validation', debouncedCandidate],
    queryFn: () => validateAssetProviderConfig(debouncedCandidate),
    retry: false,
  })
  const warnings = validationQuery.data?.data?.warnings ?? []

  const channelsQuery = useQuery({
    queryKey: ['asset-library-channels'],
    queryFn: async () => {
      const responses = await Promise.all(
        ASSET_PROVIDER_CHANNEL_TYPES.map((type) =>
          getChannels({ p: 1, page_size: 100, type })
        )
      )
      const seen = new Set<number>()
      return responses
        .flatMap((response) => response.data?.items ?? [])
        .filter((channel) => {
          if (seen.has(channel.id)) return false
          seen.add(channel.id)
          return true
        })
    },
    staleTime: 60_000,
  })

  const channelOptions = useMemo(() => {
    const options = (channelsQuery.data ?? []).map((channel) => {
      const typeName =
        (CHANNEL_TYPES as Record<number, string>)[channel.type] ??
        String(channel.type)
      return {
        value: String(channel.id),
        label: `#${channel.id} ${channel.name} (${typeName})`,
      }
    })
    const current = currentValues.channelId.trim()
    if (current && !options.some((option) => option.value === current)) {
      options.unshift({ value: current, label: `#${current}` })
    }
    return options
  }, [channelsQuery.data, currentValues.channelId])

  const onSubmit = async (values: AssetLibraryFormValues) => {
    const nextValue = serializeAssetProviderChannels(
      props.defaultValues.AssetProviderChannels,
      values
    )
    const result = await updateOption.mutateAsync({
      key: 'AssetProviderChannels',
      value: nextValue,
    })
    if (result?.success) {
      form.reset(values)
    }
  }

  let validationFeedback: ReactNode = null
  if (warnings.length > 0) {
    validationFeedback = (
      <Alert variant='destructive'>
        <AlertTitle>{t('Configuration warnings')}</AlertTitle>
        <AlertDescription>
          <ul className='list-disc space-y-1 pl-5'>
            {warnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        </AlertDescription>
      </Alert>
    )
  } else if (validationQuery.isSuccess) {
    validationFeedback = (
      <Alert variant='success'>
        <AlertTitle>{t('Configuration valid')}</AlertTitle>
        <AlertDescription>
          {t('Asset library configuration passed validation.')}
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <SettingsSection title={t('Asset Library')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)} autoComplete='off'>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending || form.formState.isSubmitting}
            isSaveDisabled={!form.formState.isDirty || updateOption.isPending}
            saveLabel='Save Asset Library settings'
          />
          <SettingsFormGrid>
            <SettingsFormGridItem span='full'>
              <FormField
                control={form.control}
                name='channelId'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Ark channel')}</FormLabel>
                    <Select
                      items={channelOptions}
                      value={field.value || null}
                      onValueChange={(value) => field.onChange(value ?? '')}
                    >
                      <FormControl>
                        <SelectTrigger
                          aria-label={t('Ark channel')}
                          className='w-full'
                        >
                          <SelectValue placeholder={t('Select a channel')} />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectGroup>
                          {channelOptions.map((option) => (
                            <SelectItem key={option.value} value={option.value}>
                              {option.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <FormDescription>
                      {t(
                        'VolcEngine or DoubaoVideo channel whose AK|SK credentials can manage Ark assets.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </SettingsFormGridItem>

            <FormField
              control={form.control}
              name='projectName'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Project name')}</FormLabel>
                  <FormControl>
                    <Input placeholder='default' {...field} />
                  </FormControl>
                  <FormDescription>
                    {t('Must match the Ark project of the inference keys.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='region'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Region')}</FormLabel>
                  <FormControl>
                    <Input placeholder='cn-beijing' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='endpoint'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Endpoint')}</FormLabel>
                  <FormControl>
                    <Input
                      type='url'
                      placeholder='https://ark.cn-beijing.volcengineapi.com'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Must be a valid https URL.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='qps'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('QPS')}</FormLabel>
                  <FormControl>
                    <Input type='number' min={1} placeholder='8' {...field} />
                  </FormControl>
                  <FormDescription>
                    {t('Default is 8 QPS per asset channel.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <SettingsFormGridItem span='full'>
              <FormField
                control={form.control}
                name='groups'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Allowed groups')}</FormLabel>
                    <FormControl>
                      <Input placeholder='yiguang, default' {...field} />
                    </FormControl>
                    <FormDescription>
                      {t(
                        "Comma-separated group names. Leave blank to inherit the channel's groups."
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </SettingsFormGridItem>
          </SettingsFormGrid>

          {validationFeedback}
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
