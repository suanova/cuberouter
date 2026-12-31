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
import { isAxiosError } from 'axios'
import { Loader2 } from 'lucide-react'
import { useEffect, useEffectEvent, useState, useCallback, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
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
  mediaRemovalNotice,
  pricingValues,
  useModelPricing,
} from '@/features/system-settings/models/model-pricing-store'
import { useDebounce } from '@/hooks/use-debounce'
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
  version: z.string(),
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
  const [conflictingFields, setConflictingFields] = useState<
    (keyof ExtendedModelFormValues)[]
  >([])
  const hasConflict = conflictingFields.length > 0
  const currentModelId = currentRow?.id
  const isEditing = Boolean(currentModelId)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [pricingSheetOpen, setPricingSheetOpen] = useState(false)
  const [priceConflict, setPriceConflict] = useState(false)
  const [priceRemoval, setPriceRemoval] = useState<{
    name: string
    version: string
    values: ReturnType<typeof pricingValues>
    notice: string
  } | null>(null)
  const pricingSheetRef = useRef<ModelPricingEditorPanelHandle>(null)

  // Fetch vendors for dropdown
  const { data: vendorsData } = useQuery({
    queryKey: vendorsQueryKeys.list(),
    queryFn: () => getVendors({ page_size: 1000 }),
    enabled: open,
  })

  const vendors = vendorsData?.data?.items || []

  // Fetch model detail if editing
  const detail = useQuery({
    queryKey: modelsQueryKeys.detail(currentModelId || 0),
    queryFn: async ({ signal }) => {
      if (!currentModelId) {
        throw new Error('Model ID is required')
      }
      const result = await getModel(currentModelId, signal)
      if (
        !result.success ||
        result.data?.id !== currentModelId ||
        !result.data.version
      ) {
        throw new Error(result.message || t('Loading failed'))
      }
      return result.data
    },
    enabled: open && isEditing,
    meta: { errorPolicy: 'local' },
    retry: false,
  })

  const canPrice = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const { data: model, refetch: reloadModel } = detail
  const waitingForModel = isEditing && !model
  // This endpoint replaces the whole model. Keep local edits visible, but
  // never send the cached snapshot during or after a failed detail refresh.
  const detailBlocked =
    waitingForModel ||
    (isEditing && (detail.fetchStatus !== 'idle' || detail.isError))
  const nameLocked = Boolean(model?.name_locked)
  const form = useForm<ExtendedModelFormValues>({
    disabled: waitingForModel,
    resolver: zodResolver(extendedModelFormSchema),
    defaultValues: {
      version: '',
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

  const pendingName = useDebounce(watchedModelName.trim(), 350)
  const renamed = isEditing && model?.model_name !== watchedModelName
  const priceName = isEditing ? model?.model_name : pendingName
  const {
    query: pricing,
    saved,
    update,
  } = useModelPricing(
    open && canPrice && !renamed && priceName === watchedModelName.trim()
      ? priceName
      : ''
  )
  const pricingSnapshot =
    saved && pricing.data && Object.keys(pricing.data.values).length
      ? { ...saved, hasConflict: false }
      : null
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
  async function handlePricingSave() {
    if (priceConflict || update.isPending || !saved || !pricing.data) return
    const draft = await pricingSheetRef.current?.commitDraft()
    if (!draft || draft.name !== saved.name) return
    const values = pricingValues(draft)
    if (JSON.stringify(values) === JSON.stringify(pricingValues(saved))) {
      toast.info(t('No pricing changes to save'))
      setPricingSheetOpen(false)
      return
    }
    const notice = mediaRemovalNotice(pricing.data, values, t)
    if (notice) {
      setPriceRemoval({
        name: saved.name,
        version: pricing.data.version,
        values,
        notice,
      })
      return
    }
    await savePricing(values)
  }

  async function savePricing(values: ReturnType<typeof pricingValues>) {
    try {
      await update.mutateAsync(values)
      setPricingSheetOpen(false)
      toast.success(t('Model pricing updated successfully'))
      if (isEditing) void detail.refetch()
    } catch (error) {
      if (isAxiosError(error) && error.response?.status === 409) {
        setPriceConflict(true)
        return
      }
      toast.error(
        (error as Error)?.message || t('Failed to save model pricing')
      )
    }
  }

  const { dirtyFields, defaultValues } = form.formState
  const loadModel = useEffectEvent((model: Model & { version: string }) => {
    const sameModel = defaultValues?.id === model.id
    const next: ExtendedModelFormValues = {
      id: model.id,
      version: model.version,
      model_name: model.model_name,
      description: model.description || '',
      icon: model.icon || '',
      tags: parseModelTags(model.tags),
      vendor_id: model.vendor_id,
      endpoints: model.endpoints || '',
      name_rule: model.name_rule || 0,
      status: model.status === 1,
      sync_official: model.sync_official === 1,
    }
    if (sameModel) {
      const draft = form.getValues()
      const touched = Object.keys(
        dirtyFields
      ) as (keyof ExtendedModelFormValues)[]
      setConflictingFields((previous) =>
        touched.filter((key) => {
          const incoming = JSON.stringify(next[key])
          return (
            (previous.includes(key) ||
              incoming !== JSON.stringify(defaultValues?.[key])) &&
            incoming !== JSON.stringify(draft[key])
          )
        })
      )
      form.reset(next, { keepDirtyValues: true })
      // keepDirtyValues also keeps the old flags for fields that now agree.
      // Allow subsequent remote updates to flow through for those fields.
      for (const key of touched) {
        if (JSON.stringify(draft[key]) === JSON.stringify(next[key])) {
          form.resetField(key)
        }
      }
    } else {
      setConflictingFields([])
      form.reset(next)
    }
  })

  useEffect(() => {
    if (!open) {
      form.reset()
      setConflictingFields([])
      setPricingSheetOpen(false)
      setPriceRemoval(null)
      setPriceConflict(false)
    } else if (isEditing && model) {
      loadModel(model)
    } else if (!isEditing) {
      // Pre-fill model name if passed from missing models.
      const modelName = currentRow?.model_name || ''
      form.reset({
        version: '',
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
  }, [open, isEditing, model, currentRow, form])

  const onSubmit = useCallback(
    async ({ version, ...values }: ExtendedModelFormValues): Promise<void> => {
      if (hasConflict || detailBlocked) return
      // The storage event can invalidate the query before React disables submit.
      if (currentModelId) {
        const latest = queryClient.getQueryState(
          modelsQueryKeys.detail(currentModelId)
        )
        if (
          latest?.status !== 'success' ||
          latest.fetchStatus !== 'idle' ||
          latest.data !== model ||
          version !== model?.version
        ) {
          return
        }
      }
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
            ? await updateModel({ ...submitData, id: currentModelId, version })
            : await createModel(submitData)

        if (response.success) {
          const finalModelName = values.model_name
          const affectsRules =
            values.name_rule !== 0 || Boolean(model?.name_rule)
          notifyModelMetadataSaved(
            affectsRules || (isEditing && model?.model_name !== finalModelName)
              ? ''
              : finalModelName
          )
          toast.success(
            isEditing
              ? t('Model updated successfully')
              : t('Model created successfully')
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
        if (
          isAxiosError(error) &&
          error.response?.status === 409 &&
          error.response.data?.reason === 'model_metadata_conflict'
        ) {
          // Reuse the cross-tab merge policy. Keep dirty fields, surface
          // overlaps and never replay a full-record write automatically.
          toast.error(t('Model metadata changed. Reload before saving.'))
          await reloadModel()
          return
        }
        if (
          isAxiosError(error) &&
          error.response?.status === 409 &&
          error.response.data?.reason === 'model_name_in_use'
        ) {
          form.setError(
            'model_name',
            {
              message: t(
                'A model with channels or pricing cannot be renamed. Choose an unused name.'
              ),
            },
            { shouldFocus: true }
          )
          return
        }
        toast.error((error as Error)?.message || t('Operation failed'))
      } finally {
        setIsSubmitting(false)
      }
    },
    [
      isEditing,
      hasConflict,
      model,
      currentModelId,
      queryClient,
      onOpenChange,
      detailBlocked,
      reloadModel,
      form,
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

          {detailBlocked && (
            <div
              className='flex items-center gap-3 px-6 py-4'
              role={detail.isError ? 'alert' : 'status'}
            >
              {detail.isError ? (
                <>
                  {t('Failed to load model details.')}
                  <Button
                    type='button'
                    variant='outline'
                    disabled={detail.isFetching}
                    onClick={() => void detail.refetch()}
                  >
                    {t('Retry')}
                  </Button>
                </>
              ) : (
                t('Loading...')
              )}
            </div>
          )}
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
                          readOnly={nameLocked}
                          placeholder={t('gpt-4, claude-3-opus, etc.')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {nameLocked
                          ? t(
                              'The name and matching rule are locked because this model has channels or pricing.'
                            )
                          : t('The unique identifier for this model')}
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
                          disabled={nameLocked || waitingForModel}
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
                      disabled={isSubmitting || waitingForModel || hasConflict}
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
                      disabled={
                        !saved ||
                        waitingForModel ||
                        renamed ||
                        pricing.isFetching
                      }
                      onClick={() => setPricingSheetOpen(true)}
                    >
                      {pricingSnapshot ? t('Edit pricing') : t('Set pricing')}
                    </Button>
                  </div>
                  {pricing.isError && (
                    <div role='alert'>
                      {t('Loading failed')}{' '}
                      <Button
                        type='button'
                        variant='outline'
                        onClick={() => void pricing.refetch()}
                      >
                        {t('Retry')}
                      </Button>
                    </div>
                  )}
                  {renamed && !waitingForModel && (
                    <p className='text-muted-foreground text-xs'>
                      {t('Save the new model name before editing pricing.')}
                    </p>
                  )}
                  {pricing.data && pricing.data.billingKey !== priceName && (
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Shared billing key for base prices and ratios: {{key}}',
                        { key: pricing.data.billingKey }
                      )}
                    </p>
                  )}
                  {saved && (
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
                  )}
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
            {hasConflict && (
              <div role='alert' className='text-destructive text-sm'>
                {t('Model metadata changed. Reload before saving.')}
                <Button
                  type='button'
                  variant='link'
                  size='sm'
                  onClick={() => {
                    for (const key of conflictingFields) form.resetField(key)
                    setConflictingFields([])
                  }}
                >
                  {t('Discard draft and reload')}
                </Button>
              </div>
            )}
            <Button
              form='model-form'
              type='submit'
              disabled={detailBlocked || isSubmitting || hasConflict}
            >
              {isSubmitting && (
                <Loader2 className='mr-2 h-4 w-4 animate-spin' />
              )}
              {isEditing ? t('Update Model') : t('Save changes')}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
      {canPrice && pricingSheetOpen && saved && (
        <ModelPricingSheet
          ref={pricingSheetRef}
          open
          onOpenChange={(next) => {
            if (update.isPending) return
            if (!next && priceConflict) {
              setPriceConflict(false)
              void pricing.refetch()
            }
            if (!next) setPriceRemoval(null)
            setPricingSheetOpen(next)
          }}
          editData={saved}
          lockedCompletionRatio={pricing.data?.lockedCompletionRatio}
          effectiveCompletionRatio={pricing.data?.effectiveCompletionRatio}
          onSave={priceConflict ? undefined : handlePricingSave}
          isSaving={update.isPending}
          notice={
            priceConflict && (
              <div
                role='alert'
                className='text-destructive space-y-2 px-4 pt-3 text-sm'
              >
                <p>{t('Pricing changed elsewhere. Reload before saving.')}</p>
                <Button
                  type='button'
                  variant='outline'
                  disabled={pricing.isFetching}
                  onClick={async () => {
                    const result = await pricing.refetch()
                    if (!result.isSuccess) return
                    setPriceConflict(false)
                    setPricingSheetOpen(false)
                  }}
                >
                  {t('Discard pricing draft and reload')}
                </Button>
              </div>
            )
          }
          simplePricingOnly
        />
      )}
      {canPrice &&
        pricingSheetOpen &&
        priceRemoval &&
        priceRemoval.name === saved?.name && (
          <ConfirmDialog
            open
            title={t('Review changes')}
            desc={priceRemoval.notice}
            confirmText={t('Save changes')}
            destructive
            onOpenChange={(next) => {
              if (!next) setPriceRemoval(null)
            }}
            handleConfirm={() => {
              if (update.isPending) return
              setPriceRemoval(null)
              if (priceRemoval.version !== pricing.data?.version) {
                setPriceConflict(true)
                return
              }
              void savePricing(priceRemoval.values)
            }}
          />
        )}
    </>
  )
}
