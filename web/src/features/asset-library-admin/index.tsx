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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo, type ReactNode } from 'react'
import {
  useFieldArray,
  useForm,
  useWatch,
  type UseFormReturn,
} from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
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
import type { Channel } from '@/features/channels/types'
import { useResetForm } from '@/features/system-settings/hooks/use-reset-form'
import { useDebounce } from '@/hooks'

import {
  getAssetLibraryConfig,
  updateAssetLibraryConfig,
  validateAssetLibraryConfig,
} from './api'
import {
  emptyAssetLibrary,
  parseAssetLibraries,
  serializeAssetLibraries,
  type AssetLibraryFormValues,
} from './utils'

const ASSET_PROVIDER_CHANNEL_TYPES = [45, 54]

type AssetLibraryForm = {
  libraries: AssetLibraryFormValues[]
}

const createAssetLibrarySchema = (t: (key: string) => string) =>
  z.object({
    libraries: z
      .array(
        z.object({
          key: z
            .string()
            .refine(
              (value) => value.trim() !== '',
              t('Library ID is required')
            ),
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
            return (
              trimmed === '' || (/^\d+$/.test(trimmed) && Number(trimmed) > 0)
            )
          }, t('QPS must be a positive integer')),
          groups: z.string(),
        })
      )
      .superRefine((libraries, ctx) => {
        const seen = new Set<string>()
        const duplicates = new Set<string>()
        for (const library of libraries) {
          const key = library.key.trim()
          if (!key) continue
          if (seen.has(key)) duplicates.add(key)
          seen.add(key)
        }
        if (duplicates.size === 0) return
        libraries.forEach((library, index) => {
          if (!duplicates.has(library.key.trim())) return
          ctx.addIssue({
            code: 'custom',
            path: [index, 'key'],
            message: t('Library IDs must be unique'),
          })
        })
      }),
  })

type ChannelOption = { value: string; label: string }

type LibraryFieldName = `libraries.${number}.${keyof AssetLibraryFormValues}`

type LibraryRowProps = {
  form: UseFormReturn<AssetLibraryForm>
  index: number
  channelId: string
  channelOptions: ChannelOption[]
  disabled: boolean
  onRemove: () => void
}

function LibraryRow(props: LibraryRowProps) {
  const { t } = useTranslation()
  const fieldName = (name: keyof AssetLibraryFormValues) =>
    `libraries.${props.index}.${name}` as LibraryFieldName

  const options = useMemo(() => {
    const current = props.channelId.trim()
    if (
      current &&
      !props.channelOptions.some((option) => option.value === current)
    ) {
      return [{ value: current, label: `#${current}` }, ...props.channelOptions]
    }
    return props.channelOptions
  }, [props.channelId, props.channelOptions])

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex items-center justify-between gap-2'>
        <h3 className='text-sm font-medium'>
          {t('Library')} #{props.index + 1}
        </h3>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          disabled={props.disabled}
          onClick={props.onRemove}
        >
          {t('Remove')}
        </Button>
      </div>
      <div className='grid gap-4 sm:grid-cols-2'>
        <FormField
          control={props.form.control}
          name={fieldName('key')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Library ID')}</FormLabel>
              <FormControl>
                <Input
                  placeholder='yiguang'
                  {...field}
                  disabled={props.disabled}
                />
              </FormControl>
              <FormDescription>
                {t('Used in the library_id field and to identify the library.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name={fieldName('channelId')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Ark channel')}</FormLabel>
              <Select
                items={options}
                value={field.value || null}
                onValueChange={(value) => field.onChange(value ?? '')}
                disabled={props.disabled}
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
                    {options.map((option) => (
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
        <FormField
          control={props.form.control}
          name={fieldName('projectName')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Project name')}</FormLabel>
              <FormControl>
                <Input
                  placeholder='default'
                  {...field}
                  disabled={props.disabled}
                />
              </FormControl>
              <FormDescription>
                {t('Must match the Ark project of the upstream API keys.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name={fieldName('region')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Region')}</FormLabel>
              <FormControl>
                <Input
                  placeholder='cn-beijing'
                  {...field}
                  disabled={props.disabled}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name={fieldName('endpoint')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Endpoint')}</FormLabel>
              <FormControl>
                <Input
                  type='url'
                  placeholder='https://ark.cn-beijing.volcengineapi.com'
                  {...field}
                  disabled={props.disabled}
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
          control={props.form.control}
          name={fieldName('qps')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('QPS')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={1}
                  placeholder='8'
                  {...field}
                  disabled={props.disabled}
                />
              </FormControl>
              <FormDescription>
                {t('Default is 8 QPS per asset channel.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <div className='sm:col-span-2'>
          <FormField
            control={props.form.control}
            name={fieldName('groups')}
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Allowed groups')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder='yiguang, default'
                    {...field}
                    disabled={props.disabled}
                  />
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
        </div>
      </div>
    </div>
  )
}

function AssetLibrarySettingsForm(props: { raw: string }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const schema = useMemo(() => createAssetLibrarySchema(t), [t])
  const initialLibraries = useMemo(
    () => parseAssetLibraries(props.raw),
    [props.raw]
  )
  const form = useForm<AssetLibraryForm>({
    resolver: zodResolver(schema),
    defaultValues: { libraries: initialLibraries },
  })
  useResetForm(form, { libraries: initialLibraries })
  const { fields, append, remove } = useFieldArray({
    control: form.control,
    name: 'libraries',
  })

  const watched = useWatch({ control: form.control })
  const libraries = useMemo(
    () => (watched.libraries ?? initialLibraries) as AssetLibraryFormValues[],
    [watched.libraries, initialLibraries]
  )
  const candidateValue = useMemo(
    () => serializeAssetLibraries(props.raw, libraries),
    [props.raw, libraries]
  )
  const debouncedCandidate = useDebounce(candidateValue, 300)

  const validationQuery = useQuery({
    queryKey: ['asset-library-admin-validation', debouncedCandidate],
    queryFn: () => validateAssetLibraryConfig(debouncedCandidate),
    retry: false,
  })
  const validationCurrent = candidateValue === debouncedCandidate
  const warnings = validationCurrent
    ? (validationQuery.data?.data?.warnings ?? [])
    : []

  const channelsQuery = useQuery({
    queryKey: ['asset-library-admin-channels'],
    queryFn: async () => {
      const fetchTypeChannels = async (type: number): Promise<Channel[]> => {
        const channels: Channel[] = []
        let page = 1
        let total = 0
        do {
          const response = await getChannels({ p: page, page_size: 100, type })
          const items = response.data?.items ?? []
          channels.push(...items)
          total = response.data?.total ?? channels.length
          if (items.length === 0) break
          page += 1
        } while (channels.length < total)
        return channels
      }
      const pages = await Promise.all(
        ASSET_PROVIDER_CHANNEL_TYPES.map(fetchTypeChannels)
      )
      const seen = new Set<number>()
      return pages.flat().filter((channel) => {
        if (seen.has(channel.id)) return false
        seen.add(channel.id)
        return true
      })
    },
    staleTime: 60_000,
  })

  const channelOptions = useMemo<ChannelOption[]>(
    () =>
      (channelsQuery.data ?? []).map((channel) => {
        const typeName =
          (CHANNEL_TYPES as Record<number, string>)[channel.type] ??
          String(channel.type)
        return {
          value: String(channel.id),
          label: `#${channel.id} ${channel.name} (${typeName})`,
        }
      }),
    [channelsQuery.data]
  )

  const updateMutation = useMutation({
    mutationFn: updateAssetLibraryConfig,
    onSuccess: async (data) => {
      if (!data.success) {
        toast.error(data.message || t('Failed to update setting'))
        return
      }
      toast.success(t('Setting updated successfully'))
      await queryClient.invalidateQueries({
        queryKey: ['asset-library-admin-config'],
      })
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to update setting'))
    },
  })

  const isSaving = updateMutation.isPending || form.formState.isSubmitting
  const onSubmit = async (values: AssetLibraryForm) => {
    const next = serializeAssetLibraries(props.raw, values.libraries)
    const result = await updateMutation.mutateAsync(next)
    if (result.success) {
      form.reset(values)
    }
  }

  const pendingValidation = (
    <p className='text-muted-foreground text-sm'>
      {t('Validating configuration...')}
    </p>
  )
  let validationFeedback: ReactNode = null
  if (!validationCurrent) {
    validationFeedback = pendingValidation
  } else if (warnings.length > 0) {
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
  } else if (validationQuery.isFetching) {
    validationFeedback = pendingValidation
  }

  return (
    <Form {...form}>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Asset Library')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            type='button'
            size='sm'
            onClick={form.handleSubmit(onSubmit)}
            disabled={isSaving || !form.formState.isDirty}
          >
            {t('Save Asset Library settings')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <div className='space-y-4'>
            {fields.length === 0 ? (
              <p className='text-muted-foreground text-sm'>
                {t('No asset libraries configured.')}
              </p>
            ) : (
              fields.map((field, index) => (
                <LibraryRow
                  key={field.id}
                  form={form}
                  index={index}
                  channelId={libraries[index]?.channelId ?? ''}
                  channelOptions={channelOptions}
                  disabled={isSaving}
                  onRemove={() => remove(index)}
                />
              ))
            )}
            <Button
              type='button'
              variant='outline'
              disabled={isSaving}
              onClick={() => append(emptyAssetLibrary())}
            >
              {t('Add library')}
            </Button>
            {validationFeedback}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </Form>
  )
}

export function AssetLibraryAdminPage() {
  const { t } = useTranslation()
  const configQuery = useQuery({
    queryKey: ['asset-library-admin-config'],
    queryFn: getAssetLibraryConfig,
  })

  if (configQuery.isLoading) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Asset Library')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='text-muted-foreground flex min-h-40 items-center justify-center text-sm'>
            {t('Loading settings...')}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  if (configQuery.isError) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Asset Library')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <Alert variant='destructive'>
            <AlertDescription>
              {t('Failed to load asset library settings.')}
            </AlertDescription>
          </Alert>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  return (
    <AssetLibrarySettingsForm
      raw={configQuery.data?.data?.AssetProviderChannels ?? '{}'}
    />
  )
}
