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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import {
  useEffect,
  useEffectEvent,
  useState,
  useCallback,
  useMemo,
  useRef,
} from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import {
  SideDrawerSection,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  sideDrawerSwitchItemClassName,
} from '@/components/drawer-layout'
import { TagInput } from '@/components/tag-input'
import { Badge } from '@/components/ui/badge'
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
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { updateSystemOption } from '@/features/system-settings/api'
import {
  useSystemOptions,
  getOptionValue,
} from '@/features/system-settings/hooks/use-system-options'
import type { ModelRatioData } from '@/features/system-settings/models/model-pricing-core'
import {
  ModelPricingSheet,
  type ModelPricingEditorPanelHandle,
} from '@/features/system-settings/models/model-pricing-sheet'
import {
  getModeLabel,
  getPriceDetail,
  getPriceSummary,
  isTaskUsageVideoExpression,
} from '@/features/system-settings/models/model-pricing-snapshots'
import {
  getModelPricingData,
  getModelPricingSnapshot,
  buildModelPricingOptionUpdates,
  buildModelPricingRenameUpdates,
  type ModelPricingSettings,
} from '@/features/system-settings/models/model-pricing-store'
import type { ModelSettings } from '@/features/system-settings/types'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { createModel, updateModel, getModel, getVendors } from '../../api'
import { getNameRuleOptions } from '../../constants'
import {
  notifyModelMetadataSaved,
  useModelMetadataSync,
} from '../../hooks/use-model-metadata-sync'
import { modelsQueryKeys, vendorsQueryKeys, parseModelTags } from '../../lib'
import { isInferredEndpoints } from '../../lib/endpoints'
import type { Model } from '../../types'
import { EndpointTags } from '../endpoint-tags'

const extendedModelFormSchema = z.object({
  id: z.number().optional(),
  model_name: z.string().min(1, 'Model name is required'),
  description: z.string(),
  icon: z.string(),
  tags: z.array(z.string()),
  vendor_id: z.number().optional(),
  endpoints: z.string(),
  name_rule: z.number(),
  status: z.boolean(),
  sync_official: z.boolean(),
})

type ExtendedModelFormValues = z.infer<typeof extendedModelFormSchema>

type ModelSettingsWithPricing = ModelSettings & ModelPricingSettings

type ModelMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: Model | null
}

export function ModelMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: ModelMutateDrawerProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  useModelMetadataSync()
  const [endpointConflict, setEndpointConflict] = useState(false)
  const currentModelId = currentRow?.id
  const isEditing = Boolean(currentModelId)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [oldModelName, setOldModelName] = useState<string>('')
  const [pricingSheetOpen, setPricingSheetOpen] = useState(false)
  const [pricingSaving, setPricingSaving] = useState(false)
  const pricingSheetRef = useRef<ModelPricingEditorPanelHandle>(null)

  // Fetch vendors for dropdown
  const { data: vendorsData } = useQuery({
    queryKey: vendorsQueryKeys.list(),
    queryFn: () => getVendors({ page_size: 1000 }),
    enabled: open,
  })

  const vendors = vendorsData?.data?.items || []

  // Fetch model detail if editing
  const { data: modelData } = useQuery({
    queryKey: modelsQueryKeys.detail(currentModelId || 0),
    queryFn: () => {
      if (!currentModelId) {
        throw new Error('Model ID is required')
      }
      return getModel(currentModelId)
    },
    enabled: open && isEditing,
  })

  // Fetch system options for the shared pricing editor
  const canPrice = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const { data: systemOptionsData } = useSystemOptions(open && canPrice)

  // Get model settings from system options
  const modelSettings = useMemo<ModelSettingsWithPricing | null>(() => {
    if (!canPrice || !systemOptionsData?.data) return null
    const defaultModelSettings: ModelSettingsWithPricing = {
      'global.pass_through_request_enabled': false,
      'global.thinking_model_blacklist': '[]',
      'global.chat_completions_to_responses_policy': '{}',
      'general_setting.ping_interval_enabled': false,
      'general_setting.ping_interval_seconds': 60,
      'gemini.safety_settings': '',
      'gemini.version_settings': '',
      'gemini.supported_imagine_models': '',
      'gemini.thinking_adapter_enabled': false,
      'gemini.thinking_adapter_budget_tokens_percentage': 0.6,
      'gemini.function_call_thought_signature_enabled': false,
      'gemini.remove_function_response_id_enabled': true,
      'claude.model_headers_settings': '',
      'claude.default_max_tokens': '',
      'claude.thinking_adapter_enabled': true,
      'claude.thinking_adapter_budget_tokens_percentage': 0.8,
      ModelPrice: '',
      ModelRatio: '',
      CacheRatio: '',
      CompletionRatio: '',
      ImageRatio: '',
      AudioRatio: '',
      AudioCompletionRatio: '',
      ExposeRatioEnabled: false,
      'billing_setting.billing_mode': '{}',
      'billing_setting.billing_expr': '{}',
      VideoPrice: '{}',
      ImagePrice: '{}',
      'tool_price_setting.prices': '{}',
      TopupGroupRatio: '',
      GroupRatio: '',
      UserUsableGroups: '',
      GroupGroupRatio: '',
      AutoGroups: '',
      MaxTokenAutoGroups: 5,
      DefaultUseAutoGroup: false,
      CreateCacheRatio: '',
      'group_ratio_setting.group_special_usable_group': '{}',
      'grok.violation_deduction_enabled': false,
      'grok.violation_deduction_amount': 0,
      RetryTimes: 0,
      ChannelDisableThreshold: '',
      AutomaticDisableChannelEnabled: false,
      AutomaticEnableChannelEnabled: false,
      AutomaticDisableKeywords: '',
      AutomaticDisableStatusCodes: '401',
      AutomaticRetryStatusCodes:
        '100-199,300-399,401-407,409-499,500-503,505-523,525-599',
      'monitor_setting.auto_test_channel_enabled': false,
      'monitor_setting.auto_test_channel_minutes': 10,
      'monitor_setting.channel_test_concurrency': 1,
      'monitor_setting.channel_test_mode': 'scheduled_all',
      'channel_affinity_setting.enabled': false,
      'channel_affinity_setting.switch_on_success': true,
      'channel_affinity_setting.keep_on_channel_disabled': false,
      'channel_affinity_setting.max_entries': 100000,
      'channel_affinity_setting.default_ttl_seconds': 3600,
      'channel_affinity_setting.rules': '[]',
      'model_deployment.ionet.api_key': '',
      'model_deployment.ionet.enabled': false,
    }
    return getOptionValue(systemOptionsData.data, defaultModelSettings)
  }, [canPrice, systemOptionsData])

  const waitingForModel = isEditing && !modelData?.data
  const form = useForm<ExtendedModelFormValues>({
    disabled: waitingForModel,
    resolver: zodResolver(extendedModelFormSchema),
    defaultValues: {
      model_name: '',
      description: '',
      icon: '',
      tags: [],
      vendor_id: undefined,
      endpoints: '',
      name_rule: 0,
      status: true,
      sync_official: true,
    },
  })

  const watchedModelName = form.watch('model_name')

  const pricingSnapshot = useMemo(
    () =>
      modelSettings
        ? getModelPricingSnapshot(modelSettings, watchedModelName)
        : null,
    [modelSettings, watchedModelName]
  )
  const pricingSummary = pricingSnapshot
    ? getPriceSummary(pricingSnapshot, t, true)
    : t('Not configured')
  const isUsageVideo = isTaskUsageVideoExpression(pricingSnapshot?.billingExpr)
  const priceMode =
    pricingSnapshot?.billingMode === 'tiered_expr'
      ? t('Custom pricing')
      : t(getModeLabel(pricingSnapshot?.billingMode))
  const pricingDetail =
    pricingSnapshot &&
    (pricingSnapshot.billingMode !== 'tiered_expr' || isUsageVideo)
      ? getPriceDetail(pricingSnapshot, t)
      : ''
  const pricingEditData = useMemo<ModelRatioData | null>(() => {
    const name = watchedModelName.trim()
    if (!modelSettings || !name) return null
    return getModelPricingData(modelSettings, name) ?? { name }
  }, [modelSettings, watchedModelName])

  const handlePricingSave = useCallback(async () => {
    const draft = await pricingSheetRef.current?.commitDraft()
    if (!draft) return
    if (!modelSettings) {
      toast.error(t('System options are not loaded yet.'))
      return
    }

    setPricingSaving(true)
    try {
      const updates = buildModelPricingOptionUpdates(modelSettings, draft)
      if (updates.length === 0) {
        toast.info(t('No pricing changes to save'))
        setPricingSheetOpen(false)
        return
      }
      for (const update of updates) {
        const response = await updateSystemOption(update)
        if (!response.success) {
          throw new Error(response.message || t('Failed to save model pricing'))
        }
      }
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      queryClient.invalidateQueries({ queryKey: ['pricing'] })
      toast.success(t('Model pricing updated successfully'))
      setPricingSheetOpen(false)
    } catch (error: unknown) {
      toast.error(
        (error as Error)?.message || t('Failed to save model pricing')
      )
    } finally {
      setPricingSaving(false)
    }
  }, [modelSettings, queryClient, t])

  const { dirtyFields, defaultValues } = form.formState
  const loadModel = useEffectEvent((model: Model) => {
    const sameModel = defaultValues?.id === model.id
    if (
      sameModel &&
      dirtyFields.endpoints &&
      (model.endpoints ?? '') !== defaultValues?.endpoints
    ) {
      setEndpointConflict(true)
    }
    setOldModelName(model.model_name)
    form.reset(
      {
        id: model.id,
        model_name: model.model_name,
        description: model.description || '',
        icon: model.icon || '',
        tags: parseModelTags(model.tags),
        vendor_id: model.vendor_id,
        endpoints: model.endpoints || '',
        name_rule: model.name_rule || 0,
        status: model.status === 1,
        sync_official: model.sync_official === 1,
      },
      { keepDirtyValues: sameModel }
    )
  })

  useEffect(() => {
    if (!open) {
      form.reset()
      setEndpointConflict(false)
    } else if (isEditing && modelData?.data) {
      loadModel(modelData.data)
    } else if (!isEditing) {
      // Pre-fill model name if passed from missing models.
      const modelName = currentRow?.model_name || ''
      setOldModelName('')
      form.reset({
        model_name: modelName,
        description: '',
        icon: '',
        tags: [],
        vendor_id: undefined,
        endpoints: '',
        name_rule: 0,
        status: true,
        sync_official: true,
      })
    }
  }, [open, isEditing, modelData, currentRow, form])

  const onSubmit = useCallback(
    async (values: ExtendedModelFormValues): Promise<void> => {
      if (endpointConflict) return
      setIsSubmitting(true)
      try {
        const submitData = {
          ...values,
          // Keep automatic inference when only other model fields changed.
          endpoints: isInferredEndpoints(values.endpoints)
            ? ''
            : values.endpoints,
          id: isEditing ? currentModelId : undefined,
          tags: Array.isArray(values.tags) ? values.tags.join(',') : '',
          status: values.status ? 1 : 0,
          sync_official: values.sync_official ? 1 : 0,
        }

        const response =
          isEditing && currentModelId
            ? await updateModel({ ...submitData, id: currentModelId })
            : await createModel(submitData)

        if (response.success) {
          const finalModelName = values.model_name
          const affectsRules =
            values.name_rule !== 0 || Boolean(currentRow?.name_rule)
          notifyModelMetadataSaved(
            affectsRules || (isEditing && oldModelName !== finalModelName)
              ? ''
              : finalModelName
          )
          if (
            isEditing &&
            oldModelName &&
            oldModelName !== finalModelName &&
            modelSettings
          ) {
            try {
              const updates = buildModelPricingRenameUpdates(
                modelSettings,
                oldModelName,
                finalModelName
              )
              for (const update of updates) {
                const result = await updateSystemOption(update)
                if (!result.success) {
                  throw new Error(
                    result.message || t('Failed to migrate model pricing')
                  )
                }
              }
              queryClient.invalidateQueries({ queryKey: ['system-options'] })
              queryClient.invalidateQueries({ queryKey: ['pricing'] })
            } catch (error: unknown) {
              toast.error(
                (error as Error)?.message ||
                  t('Failed to migrate model pricing')
              )
            }
          }

          toast.success(
            isEditing
              ? 'Model updated successfully'
              : 'Model created successfully'
          )
          queryClient.invalidateQueries({ queryKey: modelsQueryKeys.all })
          queryClient.invalidateQueries({
            queryKey: ['channel-model-metadata'],
          })
          queryClient.invalidateQueries({ queryKey: ['pricing'] })
          queryClient.invalidateQueries({ queryKey: ['system-options'] })
          onOpenChange(false)
        } else {
          toast.error(response.message || 'Operation failed')
        }
      } catch (error: unknown) {
        toast.error((error as Error)?.message || 'Operation failed')
      } finally {
        setIsSubmitting(false)
      }
    },
    [
      isEditing,
      endpointConflict,
      currentRow?.name_rule,
      currentModelId,
      queryClient,
      onOpenChange,
      oldModelName,
      modelSettings,
      t,
    ]
  )

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent className={sideDrawerContentClassName('sm:max-w-2xl')}>
          <SheetHeader className={sideDrawerHeaderClassName()}>
            <SheetTitle>
              {isEditing ? t('Edit Model') : t('Create Model')}
            </SheetTitle>
            <SheetDescription>
              {isEditing
                ? t(
                    "Update model configuration and click save when you're done."
                  )
                : t(
                    'Add a new model to the system by providing the necessary information.'
                  )}
            </SheetDescription>
          </SheetHeader>

          <Form {...form}>
            <form
              id='model-form'
              onSubmit={form.handleSubmit(
                onSubmit as Parameters<typeof form.handleSubmit>[0]
              )}
              className={sideDrawerFormClassName()}
            >
              {/* Basic Information */}
              <SideDrawerSection>
                <h3 className='text-sm font-semibold'>
                  {t('Basic Information')}
                </h3>

                <FormField
                  control={form.control}
                  name='model_name'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Model Name *')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder={t('gpt-4, claude-3-opus, etc.')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('The unique identifier for this model')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='description'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Description')}</FormLabel>
                      <FormControl>
                        <Textarea
                          placeholder={t('Describe this model...')}
                          rows={3}
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='icon'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Icon')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder={t('OpenAI, Anthropic, etc.')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription className='text-xs'>
                        {t('@lobehub/icons key')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='vendor_id'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Vendor')}</FormLabel>
                      <Select
                        items={vendors.map((vendor) => ({
                          value: String(vendor.id),
                          label: vendor.name,
                        }))}
                        onValueChange={(value) =>
                          field.onChange(
                            value ? Number.parseInt(value) : undefined
                          )
                        }
                        value={field.value ? String(field.value) : null}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue placeholder={t('Select vendor')} />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {vendors.map((vendor) => (
                              <SelectItem
                                key={vendor.id}
                                value={String(vendor.id)}
                              >
                                {vendor.name}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='tags'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Tags')}</FormLabel>
                      <FormControl>
                        <TagInput
                          value={field.value || []}
                          onChange={field.onChange}
                          placeholder={t('Add tags...')}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Press Enter or comma to add tags')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SideDrawerSection>

              {/* Matching Configuration */}
              <SideDrawerSection>
                <h3 className='text-sm font-semibold'>{t('Matching Rules')}</h3>

                <FormField
                  control={form.control}
                  name='name_rule'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Name Rule')}</FormLabel>
                      <FormControl>
                        <RadioGroup
                          onValueChange={(value) =>
                            field.onChange(Number.parseInt(value))
                          }
                          value={String(field.value)}
                          className='grid grid-cols-2 gap-4'
                        >
                          {getNameRuleOptions(t).map((option) => (
                            <div
                              key={option.value}
                              className='flex items-center space-x-2'
                            >
                              <RadioGroupItem
                                value={String(option.value)}
                                id={`rule-${option.value}`}
                              />
                              <Label
                                htmlFor={`rule-${option.value}`}
                                className='cursor-pointer font-normal'
                              >
                                {option.label}
                              </Label>
                            </div>
                          ))}
                        </RadioGroup>
                      </FormControl>
                      <FormDescription>
                        {t('How this model name should match requests')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SideDrawerSection>

              {/* Endpoints Configuration */}
              <SideDrawerSection>
                <FormField
                  control={form.control}
                  name='endpoints'
                  render={({ field, formState }) => (
                    <EndpointTags
                      value={field.value}
                      original={formState.defaultValues?.endpoints ?? ''}
                      disabled={isSubmitting || waitingForModel}
                      onChange={field.onChange}
                    />
                  )}
                />
              </SideDrawerSection>

              {/* Model Pricing */}
              {canPrice && (
                <SideDrawerSection>
                  <div className='flex items-start justify-between gap-3'>
                    <div className='space-y-1'>
                      <h3 className='text-sm font-semibold'>
                        {t('Model Pricing')}
                      </h3>
                      <p className='text-muted-foreground text-xs leading-5'>
                        {t(
                          'Global pricing applies to all channels using this model.'
                        )}
                      </p>
                    </div>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      disabled={!modelSettings || !watchedModelName.trim()}
                      onClick={() => setPricingSheetOpen(true)}
                    >
                      {pricingSnapshot ? t('Edit pricing') : t('Set pricing')}
                    </Button>
                  </div>
                  <div className='rounded-lg border p-3'>
                    {pricingSnapshot ? (
                      <div className='space-y-1.5'>
                        <div className='flex flex-wrap items-center gap-2'>
                          <Badge variant='outline'>
                            {isUsageVideo ? t('Video pricing') : priceMode}
                          </Badge>
                          <span className='text-sm font-medium'>
                            {pricingSummary}
                          </span>
                        </div>
                        <p className='text-muted-foreground text-xs'>
                          {pricingDetail}
                        </p>
                      </div>
                    ) : (
                      <p className='text-muted-foreground text-xs'>
                        {t('No pricing configured yet.')}
                      </p>
                    )}
                  </div>
                  {!watchedModelName.trim() && (
                    <p className='text-muted-foreground text-xs'>
                      {t('Enter a model name first.')}
                    </p>
                  )}
                </SideDrawerSection>
              )}

              {/* Status & Sync */}
              <SideDrawerSection>
                <h3 className='text-sm font-semibold'>{t('Status & Sync')}</h3>

                <FormField
                  control={form.control}
                  name='status'
                  render={({ field }) => (
                    <FormItem className={sideDrawerSwitchItemClassName()}>
                      <div className='flex flex-col gap-0.5'>
                        <FormLabel className='text-base'>
                          {t('Enabled')}
                        </FormLabel>
                        <FormDescription>
                          {t('Enable or disable this model')}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='sync_official'
                  render={({ field }) => (
                    <FormItem className={sideDrawerSwitchItemClassName()}>
                      <div className='flex flex-col gap-0.5'>
                        <FormLabel className='text-base'>
                          {t('Official Sync')}
                        </FormLabel>
                        <FormDescription>
                          {t('Sync this model with official upstream')}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
              </SideDrawerSection>
            </form>
          </Form>

          <SheetFooter className={sideDrawerFooterClassName()}>
            <SheetClose
              render={<Button variant='outline' disabled={isSubmitting} />}
            >
              {t('Cancel')}
            </SheetClose>
            {endpointConflict && (
              <div role='alert' className='text-destructive text-sm'>
                {t('Model metadata changed. Reload before saving.')}
                <Button
                  type='button'
                  variant='link'
                  size='sm'
                  onClick={() => {
                    if (!modelData?.data) return
                    form.resetField('endpoints', {
                      defaultValue: modelData.data.endpoints ?? '',
                    })
                    setEndpointConflict(false)
                  }}
                >
                  {t('Discard draft and reload')}
                </Button>
              </div>
            )}
            <Button
              form='model-form'
              type='submit'
              disabled={waitingForModel || isSubmitting || endpointConflict}
            >
              {isSubmitting && (
                <Loader2 className='mr-2 h-4 w-4 animate-spin' />
              )}
              {isEditing ? t('Update Model') : t('Save changes')}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
      {canPrice && (
        <ModelPricingSheet
          ref={pricingSheetRef}
          open={pricingSheetOpen}
          onOpenChange={setPricingSheetOpen}
          editData={pricingEditData}
          onSave={handlePricingSave}
          isSaving={pricingSaving}
          simplePricingOnly
        />
      )}
    </>
  )
}
