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
import { AlertTriangle, ChevronDown, Save } from 'lucide-react'
import {
  forwardRef,
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { sideDrawerContentClassName } from '@/components/drawer-layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field'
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
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import {
  createDefaultTaskVisualConfig,
  generateTaskExprFromConfig,
} from '@/features/pricing/lib/task-expr'
import type { ImagePriceTable, VideoPriceTable } from '@/features/pricing/types'
import { useBillingCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'

import { ImagePriceEditor } from './image-price-editor'
import {
  EMPTY_LANE_ENABLED,
  EMPTY_LANE_PRICES,
  basePriceToRatio,
  buildPricingSubmitData,
  createInitialLaneState,
  createModelPricingSchema,
  getInitialPricingMode,
  hasValue,
  laneConfigs,
  numericDraftRegex,
  ratioFieldByLane,
  toNumberOrNull,
  usdPriceToDisplay,
  type LaneKey,
  type ModelPricingFormValues,
  type ModelRatioData,
  type PricingMode,
} from './model-pricing-core'
import {
  CompactPriceLane,
  LabeledPriceInput,
  PriceInput,
} from './model-pricing-inputs'
import {
  buildSimpleImagePixelExpression,
  buildSimpleImageTokenExpression,
  buildSimplePeakExpression,
  buildSimpleTieredExpression,
  buildSimpleTokenExpression,
  buildSimpleTokenRatioFields,
  buildSimpleVideoUsageExpression,
  canUseSimpleVideoUsagePricing,
  createDefaultSimpleVideoUsagePricing,
  imageTokensForMegapixels,
  parseSimpleImagePixelPricing,
  parseSimpleImageTokenPricing,
  parseSimplePeakPricing,
  parseSimpleTieredPricing,
  parseSimpleTokenPricing,
  parseSimpleVideoUsagePricing,
  type SimpleImagePixelTier,
  type SimpleImageTokenPricing,
  type SimplePeakPricing,
  type SimpleTokenPrices,
  type SimpleTokenTier,
  type SimpleVideoUsagePricing,
} from './model-pricing-simple'
import { formatPricingNumber, rebaseDisplayPriceDraft } from './pricing-format'
import { SimpleImagePixelPricingEditor } from './simple-image-pixel-pricing-editor'
import { SimpleImageTokenPricingEditor } from './simple-image-token-pricing-editor'
import { SimplePeakPricingEditor } from './simple-peak-pricing-editor'
import { SimpleTieredPricingEditor } from './simple-tiered-pricing-editor'
import { SimpleVideoUsagePricingEditor } from './simple-video-usage-pricing-editor'
import { TaskUsagePricingEditor } from './task-usage-pricing-editor'
import { TieredPricingEditor } from './tiered-pricing-editor'
import { VideoPriceEditor } from './video-price-editor'

export type { ModelRatioData } from './model-pricing-core'

type ModelPricingSheetProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  editData?: ModelRatioData | null
  onSave?: () => void | Promise<void>
  isSaving?: boolean
  /** Hide raw expression editing and auto-generate expressions for 1h cache write. */
  simplePricingOnly?: boolean
  lockedCompletionRatio?: number
  /** Read-only relay rate used when converting ratio prices to an expression. */
  effectiveCompletionRatio?: number
  saveLabel?: string
  notice?: React.ReactNode
}

type ModelPricingEditorPanelProps = Omit<
  ModelPricingSheetProps,
  'open' | 'onOpenChange' | 'notice'
> & {
  className?: string
}

export type ModelPricingEditorPanelHandle = {
  commitDraft: () => Promise<ModelRatioData | null>
}

const DEFAULT_TOKEN_BILLING_EXPR = 'tier("base", p * 0 + c * 0)'

function hasInvalidOptionalTokenPrice(
  prices: SimpleTokenPrices & { imageInputPrice?: string }
): boolean {
  const optional = [
    prices.outputPrice,
    prices.cacheReadPrice,
    prices.cacheWritePrice,
    prices.cacheWrite1hPrice,
    prices.imageInputPrice,
  ]
  return optional.some((value) => {
    if (!hasValue(value)) return false
    const price = toNumberOrNull(value)
    return price === null || price < 0
  })
}

export const ModelPricingSheet = forwardRef<
  ModelPricingEditorPanelHandle,
  ModelPricingSheetProps
>(function ModelPricingSheet(
  {
    open,
    onOpenChange,
    editData,
    onSave,
    isSaving,
    simplePricingOnly,
    lockedCompletionRatio,
    effectiveCompletionRatio,
    saveLabel,
    notice,
  },
  ref
) {
  const { t } = useTranslation()
  const title = editData ? t('Edit model pricing') : t('Add model pricing')
  const description = editData?.name || t('New model')

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side='right'
        className={sideDrawerContentClassName('sm:max-w-2xl')}
      >
        <SheetHeader className='sr-only'>
          <SheetTitle>{title}</SheetTitle>
          <SheetDescription>{description}</SheetDescription>
        </SheetHeader>
        {notice}
        <ModelPricingEditorPanel
          ref={ref}
          editData={editData}
          onSave={onSave}
          isSaving={isSaving}
          simplePricingOnly={simplePricingOnly}
          lockedCompletionRatio={lockedCompletionRatio}
          effectiveCompletionRatio={effectiveCompletionRatio}
          saveLabel={saveLabel}
          className='h-full rounded-none border-0'
        />
      </SheetContent>
    </Sheet>
  )
})

export const ModelPricingEditorPanel = forwardRef<
  ModelPricingEditorPanelHandle,
  ModelPricingEditorPanelProps
>(function ModelPricingEditorPanel(
  {
    editData,
    className,
    onSave,
    isSaving,
    simplePricingOnly = false,
    lockedCompletionRatio,
    effectiveCompletionRatio,
    saveLabel,
  },
  ref
) {
  const { t } = useTranslation()
  const { symbol: currencySymbol, exchangeRate } = useBillingCurrency()
  const [pricingMode, setPricingMode] = useState<PricingMode>('per-token')
  const [videoPriceTable, setVideoPriceTable] = useState<VideoPriceTable>({
    rows: [],
  })
  const [imagePriceTable, setImagePriceTable] = useState<ImagePriceTable>({
    rows: [],
  })
  const [promptPrice, setPromptPrice] = useState('')
  const [lanePrices, setLanePrices] = useState<Record<LaneKey, string>>({
    ...EMPTY_LANE_PRICES,
  })
  const [laneEnabled, setLaneEnabled] = useState<Record<LaneKey, boolean>>({
    ...EMPTY_LANE_ENABLED,
  })
  const [mediaOpen, setMediaOpen] = useState(false)
  const [createCache1hPrice, setCreateCache1hPrice] = useState('')
  const [createCache1hEnabled, setCreateCache1hEnabled] = useState(false)
  const [simplePricingKind, setSimplePricingKind] = useState<
    'flat' | 'tiered' | 'peak'
  >('flat')
  const [simpleTiers, setSimpleTiers] = useState<SimpleTokenTier[]>([])
  const [simplePeak, setSimplePeak] = useState<SimplePeakPricing | null>(null)
  const [simpleImageKind, setSimpleImageKind] = useState<
    'fixed' | 'token' | 'pixel'
  >('fixed')
  const [simpleImageToken, setSimpleImageToken] =
    useState<SimpleImageTokenPricing | null>(null)
  const [simpleImagePixelTiers, setSimpleImagePixelTiers] = useState<
    SimpleImagePixelTier[]
  >([])
  const [simpleVideoKind, setSimpleVideoKind] = useState<'fixed' | 'usage'>(
    'fixed'
  )
  const [simpleVideoUsage, setSimpleVideoUsage] =
    useState<SimpleVideoUsagePricing | null>(null)
  const [billingExpr, setBillingExpr] = useState('')
  const [requestRuleExpr, setRequestRuleExpr] = useState('')
  const [editorReloadToken, setEditorReloadToken] = useState(0)
  const autoSwitchedForRef = useRef<string | null>(null)
  // 显示货币草稿(price/promptPrice/lanePrices)的换算基准汇率;汇率变化时 rebase,
  // 保证提交端 ÷当前汇率与草稿显示的是同一底层美元意图。
  const draftRateRef = useRef(exchangeRate)
  const loadedEditDataRef = useRef(editData)
  const isEditMode = !!editData
  const { models: pricingModels, offPeakWindow } = usePricingData()

  const form = useForm<ModelPricingFormValues>({
    resolver: zodResolver(createModelPricingSchema(t)),
    defaultValues: {
      name: '',
      price: '',
      ratio: '',
      cacheRatio: '',
      createCacheRatio: '',
      completionRatio: '',
      imageRatio: '',
      audioRatio: '',
      audioCompletionRatio: '',
    },
  })
  const watchedValues = form.watch()
  const usageSchemaByModel = useMemo(
    () =>
      new Map(
        pricingModels.map((model) => [
          model.model_name,
          model.billing_usage_schema,
        ])
      ),
    [pricingModels]
  )
  const usageExamplesByModel = useMemo(
    () =>
      new Map(
        pricingModels.map((model) => [
          model.model_name,
          model.billing_usage_examples,
        ])
      ),
    [pricingModels]
  )
  const taskUsageSchema = usageSchemaByModel.get(watchedValues.name.trim())
  const taskUsageExamples = usageExamplesByModel.get(watchedValues.name.trim())
  const defaultTaskBillingExpr = useMemo(
    () =>
      taskUsageSchema
        ? generateTaskExprFromConfig(
            createDefaultTaskVisualConfig(taskUsageSchema),
            taskUsageSchema
          )
        : '',
    [taskUsageSchema]
  )
  const resolvedBillingExpr =
    taskUsageSchema &&
    (!billingExpr || billingExpr === DEFAULT_TOKEN_BILLING_EXPR)
      ? defaultTaskBillingExpr
      : billingExpr

  const simpleTokenPricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimpleTokenPricing(editData)
        : null,
    [editData, simplePricingOnly]
  )
  const simpleTieredPricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimpleTieredPricing(editData)
        : null,
    [editData, simplePricingOnly]
  )
  const simplePeakPricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimplePeakPricing(editData)
        : null,
    [editData, simplePricingOnly]
  )
  const simpleImageTokenPricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimpleImageTokenPricing(editData)
        : null,
    [editData, simplePricingOnly]
  )
  const simpleImagePixelPricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimpleImagePixelPricing(editData)
        : null,
    [editData, simplePricingOnly]
  )
  const simpleVideoUsagePricing = useMemo(
    () =>
      simplePricingOnly && editData?.billingMode === 'tiered_expr'
        ? parseSimpleVideoUsagePricing(editData, taskUsageSchema)
        : null,
    [editData, simplePricingOnly, taskUsageSchema]
  )
  const canUseVideoUsagePricing = canUseSimpleVideoUsagePricing(taskUsageSchema)
  const isAdvancedPricing =
    simplePricingOnly &&
    editData?.billingMode === 'tiered_expr' &&
    !simpleTokenPricing &&
    !simpleTieredPricing &&
    !simplePeakPricing &&
    !simpleImageTokenPricing &&
    !simpleImagePixelPricing &&
    !simpleVideoUsagePricing

  useEffect(() => {
    const nextLaneState = createInitialLaneState(editData)
    setCreateCache1hPrice('')
    setCreateCache1hEnabled(false)
    setSimplePricingKind('flat')
    setSimpleTiers([])
    setSimplePeak(null)
    setSimpleImageKind('fixed')
    setSimpleImageToken(null)
    setSimpleImagePixelTiers([])
    setSimpleVideoKind('fixed')
    setSimpleVideoUsage(null)

    const simple = simpleTokenPricing

    if (editData && simple) {
      form.reset({
        name: editData.name,
        price: '',
        ...buildSimpleTokenRatioFields(simple),
      })
      setPricingMode('per-token')
      setSimplePricingKind('flat')
      setSimpleTiers([])
      setSimplePeak(null)
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice(simple.promptPrice)
      setLanePrices(simple.lanePrices)
      setLaneEnabled(simple.laneEnabled)
      setCreateCache1hPrice(simple.createCache1hPrice)
      setCreateCache1hEnabled(simple.createCache1hEnabled)
      setMediaOpen(
        Boolean(
          simple.laneEnabled.image ||
          simple.laneEnabled.audioInput ||
          simple.laneEnabled.audioOutput
        )
      )
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData && simpleTieredPricing) {
      form.reset({
        name: editData.name,
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('per-token')
      setSimplePricingKind('tiered')
      setSimpleTiers(simpleTieredPricing.value)
      setSimplePeak(null)
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice('')
      setLanePrices({ ...EMPTY_LANE_PRICES })
      setLaneEnabled({ ...EMPTY_LANE_ENABLED })
      setCreateCache1hPrice('')
      setCreateCache1hEnabled(false)
      setMediaOpen(false)
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData && simplePeakPricing) {
      form.reset({
        name: editData.name,
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('per-token')
      setSimplePricingKind('peak')
      setSimpleTiers([])
      setSimplePeak(simplePeakPricing.value)
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice('')
      setLanePrices({ ...EMPTY_LANE_PRICES })
      setLaneEnabled({ ...EMPTY_LANE_ENABLED })
      setCreateCache1hPrice('')
      setCreateCache1hEnabled(false)
      setMediaOpen(false)
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData && simpleImageTokenPricing) {
      form.reset({
        name: editData.name,
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('image-per-image')
      setSimpleImageKind('token')
      setSimpleImageToken(simpleImageTokenPricing.value)
      setSimpleImagePixelTiers([])
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice('')
      setLanePrices({ ...EMPTY_LANE_PRICES })
      setLaneEnabled({ ...EMPTY_LANE_ENABLED })
      setCreateCache1hPrice('')
      setCreateCache1hEnabled(false)
      setMediaOpen(false)
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData && simpleImagePixelPricing) {
      form.reset({
        name: editData.name,
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('image-per-image')
      setSimpleImageKind('pixel')
      setSimpleImageToken(null)
      setSimpleImagePixelTiers(simpleImagePixelPricing.value)
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice('')
      setLanePrices({ ...EMPTY_LANE_PRICES })
      setLaneEnabled({ ...EMPTY_LANE_ENABLED })
      setCreateCache1hPrice('')
      setCreateCache1hEnabled(false)
      setMediaOpen(false)
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData && simpleVideoUsagePricing) {
      form.reset({
        name: editData.name,
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('video-per-second')
      setSimpleVideoKind('usage')
      setSimpleVideoUsage(simpleVideoUsagePricing)
      setSimpleImageKind('fixed')
      setSimpleImageToken(null)
      setSimpleImagePixelTiers([])
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
      setPromptPrice('')
      setLanePrices({ ...EMPTY_LANE_PRICES })
      setLaneEnabled({ ...EMPTY_LANE_ENABLED })
      setCreateCache1hPrice('')
      setCreateCache1hEnabled(false)
      setMediaOpen(false)
      setEditorReloadToken((token) => token + 1)
      autoSwitchedForRef.current = null
      return
    }

    if (editData) {
      // 编辑态数值字段一律为显示货币:price(美元单价)换算后进表单;ratio 家族为倍率原样保留
      form.reset({
        name: editData.name,
        price: editData.price ? usdPriceToDisplay(Number(editData.price)) : '',
        ratio: editData.ratio || '',
        cacheRatio: editData.cacheRatio || '',
        createCacheRatio: editData.createCacheRatio || '',
        completionRatio: editData.completionRatio || '',
        imageRatio: editData.imageRatio || '',
        audioRatio: editData.audioRatio || '',
        audioCompletionRatio: editData.audioCompletionRatio || '',
      })
      setPricingMode(getInitialPricingMode(editData))
      setVideoPriceTable(
        editData.videoPrices && editData.videoPrices.rows.length > 0
          ? editData.videoPrices
          : { rows: [] }
      )
      setImagePriceTable(
        editData.imagePrices && editData.imagePrices.rows.length > 0
          ? editData.imagePrices
          : { rows: [] }
      )
      setBillingExpr(editData.billingExpr || '')
      setRequestRuleExpr(editData.requestRuleExpr || '')
    } else {
      form.reset({
        name: '',
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('per-token')
      setVideoPriceTable({ rows: [] })
      setImagePriceTable({ rows: [] })
      setBillingExpr('')
      setRequestRuleExpr('')
    }

    setPromptPrice(nextLaneState.promptPrice)
    setLanePrices(nextLaneState.prices)
    setLaneEnabled(nextLaneState.enabled)
    setMediaOpen(
      Boolean(
        nextLaneState.enabled.image ||
        nextLaneState.enabled.audioInput ||
        nextLaneState.enabled.audioOutput
      )
    )
    setEditorReloadToken((token) => token + 1)
    autoSwitchedForRef.current = null
  }, [
    editData,
    form,
    simpleImagePixelPricing,
    simpleImageTokenPricing,
    simplePeakPricing,
    simplePricingOnly,
    simpleTieredPricing,
    simpleTokenPricing,
    simpleVideoUsagePricing,
  ])

  // 展示货币汇率变化时 rebase 显示货币草稿(保留底层 USD 意图,不丢用户录入):
  // - per-request price:提交时 ÷当前汇率落库,不 rebase 会把旧汇率显示值按新汇率写回;
  // - per-token 主价/lane 价:显示字符串同源重算,后续比率推导(显示价相除)不受混合汇率影响。
  // 编辑对象切换(editData 身份变化)时,上面的加载 effect 已按当前汇率重建草稿,
  // 这里只同步基准、不再重换算。
  useEffect(() => {
    const nextRate = exchangeRate
    let prevRate = draftRateRef.current
    if (loadedEditDataRef.current !== editData) {
      loadedEditDataRef.current = editData
      draftRateRef.current = nextRate
      prevRate = nextRate
    }
    if (prevRate === nextRate) return
    draftRateRef.current = nextRate
    const rebase = (price: string) =>
      rebaseDisplayPriceDraft(price, prevRate, nextRate)
    const rebaseTokenPrices = <T extends SimpleTokenPrices>(prices: T) => ({
      ...prices,
      inputPrice: rebase(prices.inputPrice),
      outputPrice: rebase(prices.outputPrice),
      cacheReadPrice: rebase(prices.cacheReadPrice),
      cacheWritePrice: rebase(prices.cacheWritePrice),
      cacheWrite1hPrice: rebase(prices.cacheWrite1hPrice),
    })
    setPromptPrice(rebase)
    setCreateCache1hPrice(rebase)
    setSimpleTiers((prev) => prev.map(rebaseTokenPrices))
    setSimplePeak(
      (prev) =>
        prev && {
          ...prev,
          peakPrices: rebaseTokenPrices(prev.peakPrices),
          offPeakPrices: rebaseTokenPrices(prev.offPeakPrices),
        }
    )
    setSimpleImageToken(
      (prev) =>
        prev && {
          ...rebaseTokenPrices(prev),
          imageInputPrice: rebase(prev.imageInputPrice),
          imageOutputPrice: rebase(prev.imageOutputPrice),
        }
    )
    setSimpleImagePixelTiers((prev) =>
      prev.map((tier) => ({ ...tier, price: rebase(tier.price) }))
    )
    setSimpleVideoUsage(
      (prev) =>
        prev && {
          ...prev,
          tiers: prev.tiers.map((tier) => ({
            ...tier,
            prices: Object.fromEntries(
              Object.entries(tier.prices).map(([field, price]) => [
                field,
                rebase(price),
              ])
            ),
          })),
        }
    )
    setLanePrices((prev) => {
      let next = prev
      for (const lane of laneConfigs) {
        const rebased = rebase(prev[lane.key])
        if (rebased !== prev[lane.key]) {
          next = next === prev ? { ...prev } : next
          next[lane.key] = rebased
        }
      }
      return next
    })
    form.setValue('price', rebase(form.getValues('price') ?? ''))
  }, [editData, exchangeRate, form])

  useEffect(() => {
    if (!editData || simplePricingOnly) return
    if (editData.billingMode === 'tiered_expr') return
    // 视频按秒模型保持视频模式,不被 usage schema 自动切到表达式计费;
    // 图片按张模型同理。用与打开时相同的模式判定:只有价格表、无显式
    // billingMode 时也命中
    const initialMode = getInitialPricingMode(editData)
    if (
      initialMode === 'video-per-second' ||
      initialMode === 'image-per-image'
    ) {
      return
    }
    if (editData.price || editData.ratio) return

    const usageSchema = usageSchemaByModel.get(editData.name)
    if (!usageSchema || Object.keys(usageSchema).length === 0) return
    if (autoSwitchedForRef.current === editData.name) return

    setPricingMode('tiered_expr')
    autoSwitchedForRef.current = editData.name
  }, [editData, simplePricingOnly, usageSchemaByModel])

  const setFormValue = (field: keyof ModelPricingFormValues, value: string) => {
    form.setValue(field, value, {
      shouldDirty: true,
      shouldValidate: true,
    })
  }

  const deriveLaneRatio = (
    lane: LaneKey,
    price: string,
    nextPromptPrice = promptPrice,
    nextLanePrices = lanePrices
  ) => {
    const priceNumber = toNumberOrNull(price)
    if (priceNumber === null) return ''

    if (lane === 'audioOutput') {
      const audioInputPrice = toNumberOrNull(nextLanePrices.audioInput)
      if (audioInputPrice === null || audioInputPrice === 0) return ''
      return formatPricingNumber(priceNumber / audioInputPrice)
    }

    const inputPrice = toNumberOrNull(nextPromptPrice)
    if (inputPrice === null || inputPrice === 0) return ''
    return formatPricingNumber(priceNumber / inputPrice)
  }

  const syncLaneRatios = (
    nextPromptPrice = promptPrice,
    nextLanePrices = lanePrices,
    nextLaneEnabled = laneEnabled
  ) => {
    // 基准 ratio 推导收敛到 core 换算边界(显示主价 → USD → ÷$2 基准),
    // 落库倍率与 USD 模式推导一致(汇率无关),由 basePriceToRatio 单测 pin。
    setFormValue('ratio', basePriceToRatio(nextPromptPrice))

    laneConfigs.forEach(({ key }) => {
      const ratioField = ratioFieldByLane[key]
      if (key === 'completion' && lockedCompletionRatio != null) {
        setFormValue('completionRatio', lockedCompletionRatio.toString())
        return
      }
      if (!nextLaneEnabled[key]) {
        setFormValue(ratioField, '')
        return
      }
      setFormValue(
        ratioField,
        deriveLaneRatio(
          key,
          nextLanePrices[key],
          nextPromptPrice,
          nextLanePrices
        )
      )
    })
  }

  const handlePromptPriceChange = (value: string) => {
    if (!numericDraftRegex.test(value)) return
    setPromptPrice(value)
    if (lockedCompletionRatio != null) {
      const input = toNumberOrNull(value)
      const completion =
        input == null ? '' : formatPricingNumber(input * lockedCompletionRatio)
      setLanePrices((previous) => ({ ...previous, completion }))
    }
    syncLaneRatios(value, lanePrices, laneEnabled)
  }

  const handleLanePriceChange = (lane: LaneKey, value: string) => {
    if (!numericDraftRegex.test(value)) return
    const nextLanePrices = { ...lanePrices, [lane]: value }
    setLanePrices(nextLanePrices)

    if (laneEnabled[lane]) {
      setFormValue(
        ratioFieldByLane[lane],
        deriveLaneRatio(lane, value, promptPrice, nextLanePrices)
      )
    }

    if (lane === 'audioInput' && laneEnabled.audioOutput) {
      setFormValue(
        'audioCompletionRatio',
        deriveLaneRatio(
          'audioOutput',
          nextLanePrices.audioOutput,
          promptPrice,
          nextLanePrices
        )
      )
    }
  }

  const convertingRatio =
    simplePricingOnly &&
    pricingMode === 'per-token' &&
    editData?.billingMode !== 'tiered_expr'
  const useFlatExpression =
    simplePricingOnly &&
    pricingMode === 'per-token' &&
    simplePricingKind === 'flat' &&
    (simpleTokenPricing != null ||
      createCache1hEnabled ||
      // A positive dependent price cannot be recovered from a zero base ratio.
      laneConfigs.some(
        ({ key }) =>
          laneEnabled[key] &&
          Number(lanePrices[key]) > 0 &&
          toNumberOrNull(
            key === 'audioOutput' ? lanePrices.audioInput : promptPrice
          ) === 0
      ))

  // An omitted completion ratio inherits a model-specific rate. An omitted
  // expression term is free. Never persist the inferred rate in ratio mode.
  let completionPrice = laneEnabled.completion ? lanePrices.completion : ''
  if (
    convertingRatio &&
    !laneEnabled.completion &&
    effectiveCompletionRatio != null &&
    Number.isFinite(effectiveCompletionRatio) &&
    effectiveCompletionRatio >= 0
  ) {
    const input = toNumberOrNull(promptPrice)
    if (input != null) {
      completionPrice = formatPricingNumber(input * effectiveCompletionRatio)
    }
  }
  const inheritCompletion =
    convertingRatio && useFlatExpression && !laneEnabled.completion

  const handleLaneToggle = (lane: LaneKey, checked: boolean) => {
    const nextEnabled = { ...laneEnabled, [lane]: checked }
    let nextPrices = lanePrices

    if (checked && lane === 'completion' && inheritCompletion) {
      nextPrices = { ...nextPrices, completion: completionPrice }
    }
    if (!checked) {
      nextPrices = { ...nextPrices, [lane]: '' }
      setFormValue(ratioFieldByLane[lane], '')
      if (lane === 'audioInput') {
        nextEnabled.audioOutput = false
        nextPrices.audioOutput = ''
        setFormValue('audioCompletionRatio', '')
      }
    }

    setLaneEnabled(nextEnabled)
    setLanePrices(nextPrices)

    if (checked) {
      setFormValue(
        ratioFieldByLane[lane],
        deriveLaneRatio(lane, nextPrices[lane], promptPrice, nextPrices)
      )
    }
  }

  const handleModeChange = (value: string) => {
    const nextMode = value as PricingMode
    setPricingMode(nextMode)
    if (nextMode === 'tiered_expr' && !billingExpr) {
      setBillingExpr(defaultTaskBillingExpr || DEFAULT_TOKEN_BILLING_EXPR)
    }
  }

  const hasMediaPricing =
    laneEnabled.image || laneEnabled.audioInput || laneEnabled.audioOutput

  const handleSimplePricingKindChange = (value: string) => {
    const flatPrices: SimpleTokenPrices = {
      inputPrice: promptPrice,
      outputPrice: completionPrice,
      cacheReadPrice: laneEnabled.cache ? lanePrices.cache : '',
      cacheWritePrice: laneEnabled.createCache ? lanePrices.createCache : '',
      cacheWrite1hPrice: createCache1hEnabled ? createCache1hPrice : '',
    }
    const storedTier = simpleTiers[0]
    const fallbackPrices: SimpleTokenPrices = storedTier
      ? {
          inputPrice: storedTier.inputPrice,
          outputPrice: storedTier.outputPrice,
          cacheReadPrice: storedTier.cacheReadPrice,
          cacheWritePrice: storedTier.cacheWritePrice,
          cacheWrite1hPrice: storedTier.cacheWrite1hPrice,
        }
      : flatPrices
    const basePrices =
      toNumberOrNull(promptPrice) === null && simplePricingKind !== 'flat'
        ? fallbackPrices
        : flatPrices

    const applyFlatPrices = (prices: SimpleTokenPrices) => {
      const nextPrices = {
        ...EMPTY_LANE_PRICES,
        completion: prices.outputPrice,
        cache: prices.cacheReadPrice,
        createCache: prices.cacheWritePrice,
      }
      const nextEnabled = {
        ...EMPTY_LANE_ENABLED,
        completion: prices.outputPrice !== '',
        cache: prices.cacheReadPrice !== '',
        createCache: prices.cacheWritePrice !== '',
      }
      setPromptPrice(prices.inputPrice)
      setLanePrices(nextPrices)
      setLaneEnabled(nextEnabled)
      setCreateCache1hPrice(prices.cacheWrite1hPrice)
      setCreateCache1hEnabled(prices.cacheWrite1hPrice !== '')
      syncLaneRatios(prices.inputPrice, nextPrices, nextEnabled)
    }

    if (value === 'tiered') {
      if (hasMediaPricing) return
      setSimplePricingKind('tiered')
      setSimpleTiers((current) => {
        if (current.length >= 2) return current
        return [
          { ...basePrices, id: 'short', label: 'short', maxLen: '200000' },
          { ...basePrices, id: 'long', label: 'long', maxLen: '' },
        ]
      })
      return
    }

    if (value === 'peak') {
      if (hasMediaPricing) return
      setSimplePricingKind('peak')
      setSimplePeak(
        (current) =>
          current ?? {
            timezone: 'Asia/Shanghai',
            weekdaysOnly: true,
            windows: [
              { id: 'window-0', start: '9', end: '12' },
              { id: 'window-1', start: '14', end: '18' },
            ],
            peakLabel: '高峰',
            offPeakLabel: '空闲',
            peakPrices: basePrices,
            offPeakPrices: basePrices,
          }
      )
      return
    }

    if (toNumberOrNull(promptPrice) === null) {
      if (simplePeak) applyFlatPrices(simplePeak.peakPrices)
      else if (storedTier) applyFlatPrices(fallbackPrices)
    }
    setSimplePricingKind('flat')
  }

  const handleSimpleImageKindChange = (value: string) => {
    if (value === 'token') {
      setSimpleImageKind('token')
      setSimpleImageToken(
        (current) =>
          current ?? {
            label: 'base',
            inputPrice: '',
            outputPrice: '',
            cacheReadPrice: '',
            cacheWritePrice: '',
            cacheWrite1hPrice: '',
            imageInputPrice: '',
            imageOutputPrice: '',
          }
      )
      return
    }
    if (value === 'pixel') {
      setSimpleImageKind('pixel')
      setSimpleImagePixelTiers((current) => {
        if (current.length > 0) return current
        const maxPrice = imagePriceTable.rows.reduce(
          (max, row) => Math.max(max, row.price),
          0
        )
        const seed = maxPrice > 0 ? usdPriceToDisplay(maxPrice) : ''
        return [
          { id: `tier-${Date.now()}-0`, maxMp: '2.61', price: seed },
          { id: `tier-${Date.now()}-1`, maxMp: '', price: seed },
        ]
      })
      return
    }
    setSimpleImageKind('fixed')
  }

  const handleSimpleVideoKindChange = (value: string) => {
    if (value === 'usage') {
      if (!taskUsageSchema) return
      const defaults = createDefaultSimpleVideoUsagePricing(taskUsageSchema)
      if (!defaults) return
      setSimpleVideoKind('usage')
      setSimpleVideoUsage((current) => current ?? defaults)
      return
    }
    setSimpleVideoKind('fixed')
  }

  const derivedCreateCache1hPrice =
    laneEnabled.createCache && hasValue(lanePrices.createCache)
      ? formatPricingNumber((toNumberOrNull(lanePrices.createCache) ?? 0) * 1.6)
      : ''

  const simpleTierIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'per-token' ||
      simplePricingKind !== 'tiered'
    ) {
      return ''
    }
    if (simpleTiers.length < 2) return t('Add at least two tiers')
    for (let index = 0; index < simpleTiers.length - 1; index += 1) {
      const limit = Number(simpleTiers[index].maxLen)
      if (!Number.isInteger(limit) || limit <= 0) {
        return t('Enter a positive input length for each tier')
      }
      if (index > 0 && limit <= Number(simpleTiers[index - 1].maxLen)) {
        return t('Tier limits must increase')
      }
    }
    if (simpleTiers.some((tier) => toNumberOrNull(tier.inputPrice) === null)) {
      return t('Enter an input price for every tier')
    }
    if (simpleTiers.some(hasInvalidOptionalTokenPrice)) {
      return t('Invalid model pricing')
    }
    return ''
  }, [pricingMode, simplePricingKind, simplePricingOnly, simpleTiers, t])

  const simplePeakIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'per-token' ||
      simplePricingKind !== 'peak'
    ) {
      return ''
    }
    if (!simplePeak) return t('Add at least one peak time window')
    if (!simplePeak.timezone.trim()) return t('Select a timezone')
    if (simplePeak.windows.length === 0) {
      return t('Add at least one peak time window')
    }
    for (const window of simplePeak.windows) {
      if (!/^\d+$/.test(window.start) || !/^\d+$/.test(window.end)) {
        return t(
          'Enter valid peak windows: start must be before end, within 0–24.'
        )
      }
      const start = Number(window.start)
      const end = Number(window.end)
      if (start < 0 || start >= 24 || end <= 0 || end > 24 || start >= end) {
        return t(
          'Enter valid peak windows: start must be before end, within 0–24.'
        )
      }
    }
    if (
      toNumberOrNull(simplePeak.peakPrices.inputPrice) === null ||
      toNumberOrNull(simplePeak.offPeakPrices.inputPrice) === null
    ) {
      return t('Enter an input price for peak and off-peak.')
    }
    if (
      hasInvalidOptionalTokenPrice(simplePeak.peakPrices) ||
      hasInvalidOptionalTokenPrice(simplePeak.offPeakPrices)
    ) {
      return t('Invalid model pricing')
    }
    return ''
  }, [pricingMode, simplePeak, simplePricingKind, simplePricingOnly, t])

  const simpleImageTokenIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'image-per-image' ||
      simpleImageKind !== 'token'
    ) {
      return ''
    }
    if (!simpleImageToken) return t('Enter an input price.')
    if (toNumberOrNull(simpleImageToken.inputPrice) === null) {
      return t('Enter an input price.')
    }
    if (toNumberOrNull(simpleImageToken.imageOutputPrice) === null) {
      return t('Enter an image output price.')
    }
    if (hasInvalidOptionalTokenPrice(simpleImageToken)) {
      return t('Invalid model pricing')
    }
    return ''
  }, [pricingMode, simpleImageKind, simpleImageToken, simplePricingOnly, t])

  const simpleImagePixelIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'image-per-image' ||
      simpleImageKind !== 'pixel'
    ) {
      return ''
    }
    if (simpleImagePixelTiers.length === 0) {
      return t('Add at least one image price tier')
    }
    let previousTokens = 0
    for (let index = 0; index < simpleImagePixelTiers.length; index += 1) {
      const tier = simpleImagePixelTiers[index]
      const price = toNumberOrNull(tier.price)
      if (price === null || price <= 0) {
        return t('Enter a positive price for every image tier')
      }
      const isLast = index === simpleImagePixelTiers.length - 1
      if (simpleImagePixelTiers.length > 1 && !isLast) {
        if (!/^\d+(\.\d+)?$/.test(tier.maxMp.trim())) {
          return t('Enter valid output size limits in MP.')
        }
        const tokens = imageTokensForMegapixels(tier.maxMp)
        if (!Number.isFinite(tokens) || tokens <= 0) {
          return t('Enter valid output size limits in MP.')
        }
        if (tokens <= previousTokens) {
          return t('Image tier limits must increase.')
        }
        previousTokens = tokens
      }
    }
    return ''
  }, [
    pricingMode,
    simpleImageKind,
    simpleImagePixelTiers,
    simplePricingOnly,
    t,
  ])

  const simpleVideoFixedIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'video-per-second' ||
      simpleVideoKind !== 'fixed'
    ) {
      return ''
    }
    if (videoPriceTable.rows.length === 0) {
      return t('Add at least one resolution price.')
    }
    for (const row of videoPriceTable.rows) {
      if (
        !row.resolution.trim() ||
        !(row.normal_price > 0) ||
        !(row.off_peak_price > 0)
      ) {
        return t('Enter a resolution and positive prices for every row.')
      }
    }
    return ''
  }, [pricingMode, simplePricingOnly, simpleVideoKind, t, videoPriceTable])

  const videoUsageExpression = useMemo(
    () =>
      simpleVideoUsage
        ? buildSimpleVideoUsageExpression(simpleVideoUsage, taskUsageSchema)
        : '',
    [simpleVideoUsage, taskUsageSchema]
  )
  const simpleVideoUsageIssue = useMemo(() => {
    if (
      !simplePricingOnly ||
      pricingMode !== 'video-per-second' ||
      simpleVideoKind !== 'usage'
    ) {
      return ''
    }
    if (
      !taskUsageSchema ||
      !simpleVideoUsage ||
      simpleVideoUsage.usageFields.length === 0
    ) {
      return t('Task usage pricing schema is unavailable.')
    }
    return videoUsageExpression
      ? ''
      : t('Enter a valid price for every combination.')
  }, [
    pricingMode,
    simplePricingOnly,
    simpleVideoKind,
    simpleVideoUsage,
    t,
    taskUsageSchema,
    videoUsageExpression,
  ])

  let tokenPriceIssue = ''
  if (pricingMode === 'per-token') {
    const missingInput = toNumberOrNull(promptPrice) === null
    if (
      missingInput &&
      laneConfigs.some(
        ({ key }) => laneEnabled[key] && hasValue(lanePrices[key])
      )
    ) {
      tokenPriceIssue = t(
        'Input price is required before saving dependent prices.'
      )
    } else if (
      convertingRatio &&
      ((useFlatExpression && toNumberOrNull(completionPrice) === null) ||
        (simplePricingKind === 'tiered' &&
          simpleTiers.some((tier) => !hasValue(tier.outputPrice))) ||
        (simplePricingKind === 'peak' &&
          simplePeak &&
          (!hasValue(simplePeak.peakPrices.outputPrice) ||
            !hasValue(simplePeak.offPeakPrices.outputPrice))))
    ) {
      tokenPriceIssue = t('Enter a completion price. Use 0 for free output.')
    } else if (
      useFlatExpression &&
      (missingInput ||
        laneConfigs.some(
          ({ key }) =>
            laneEnabled[key] && toNumberOrNull(lanePrices[key]) === null
        ))
    ) {
      // Never turn a cleared expression input into an explicit zero.
      tokenPriceIssue = t('Invalid model pricing')
    }
  }

  const warnings = useMemo(() => {
    const nextWarnings: string[] = []
    const hasConflict =
      !!editData?.price &&
      [
        editData.ratio,
        lockedCompletionRatio == null ? editData.completionRatio : undefined,
        editData.cacheRatio,
        editData.createCacheRatio,
        editData.imageRatio,
        editData.audioRatio,
        editData.audioCompletionRatio,
      ].some(hasValue)

    if (hasConflict) {
      nextWarnings.push(
        t(
          'This model has both fixed-price and token-price settings. Saving the current mode will rewrite the conflicting fields.'
        )
      )
    }

    if (tokenPriceIssue) nextWarnings.push(tokenPriceIssue)

    if (
      pricingMode === 'per-token' &&
      laneEnabled.audioOutput &&
      !hasValue(lanePrices.audioInput)
    ) {
      nextWarnings.push(t('Audio output price requires an audio input price.'))
    }

    if (
      simplePricingOnly &&
      pricingMode === 'per-token' &&
      createCache1hEnabled &&
      toNumberOrNull(createCache1hPrice) === null
    ) {
      nextWarnings.push(t('Enter 1h cache write price or disable it.'))
    }

    if (simpleTierIssue) nextWarnings.push(simpleTierIssue)
    if (simplePeakIssue) nextWarnings.push(simplePeakIssue)
    if (simpleImageTokenIssue) nextWarnings.push(simpleImageTokenIssue)
    if (simpleImagePixelIssue) nextWarnings.push(simpleImagePixelIssue)
    if (simpleVideoFixedIssue) nextWarnings.push(simpleVideoFixedIssue)
    if (simpleVideoUsageIssue) nextWarnings.push(simpleVideoUsageIssue)

    return nextWarnings
  }, [
    createCache1hEnabled,
    createCache1hPrice,
    editData,
    lockedCompletionRatio,
    laneEnabled,
    lanePrices,
    pricingMode,
    tokenPriceIssue,
    simpleImagePixelIssue,
    simpleImageTokenIssue,
    simplePeakIssue,
    simplePricingOnly,
    simpleTierIssue,
    simpleVideoFixedIssue,
    simpleVideoUsageIssue,
    t,
  ])

  const validatePricingValues = useCallback(() => {
    if (tokenPriceIssue) {
      form.setError('ratio', { message: tokenPriceIssue })
      return false
    }

    if (
      pricingMode === 'per-token' &&
      laneEnabled.audioOutput &&
      !hasValue(lanePrices.audioInput)
    ) {
      form.setError('audioRatio', {
        message: t('Audio output price requires an audio input price.'),
      })
      return false
    }

    if (
      simplePricingOnly &&
      pricingMode === 'per-token' &&
      createCache1hEnabled &&
      toNumberOrNull(createCache1hPrice) === null
    ) {
      form.setError('createCacheRatio', {
        message: t('Enter 1h cache write price or disable it.'),
      })
      return false
    }

    if (simpleTierIssue) {
      form.setError('ratio', { message: simpleTierIssue })
      return false
    }

    if (simplePeakIssue) {
      form.setError('ratio', { message: simplePeakIssue })
      return false
    }

    if (simpleImageTokenIssue) {
      form.setError('ratio', { message: simpleImageTokenIssue })
      return false
    }

    if (simpleImagePixelIssue) {
      form.setError('ratio', { message: simpleImagePixelIssue })
      return false
    }

    if (simpleVideoFixedIssue) {
      form.setError('ratio', { message: simpleVideoFixedIssue })
      return false
    }

    if (simpleVideoUsageIssue) {
      form.setError('ratio', { message: simpleVideoUsageIssue })
      return false
    }

    return true
  }, [
    createCache1hEnabled,
    createCache1hPrice,
    form,
    laneEnabled,
    lanePrices,
    pricingMode,
    tokenPriceIssue,
    simpleImagePixelIssue,
    simpleImageTokenIssue,
    simplePeakIssue,
    simplePricingOnly,
    simpleTierIssue,
    simpleVideoFixedIssue,
    simpleVideoUsageIssue,
    t,
  ])

  const buildSubmitData = useCallback(
    (values: ModelPricingFormValues) => {
      // 提交组装统一走 core 的换算出口(price 显示货币 → USD 落库)
      const data = buildPricingSubmitData(values, pricingMode, {
        billingExpr: resolvedBillingExpr,
        requestRuleExpr,
        videoPrices: videoPriceTable,
        imagePrices: imagePriceTable,
      })
      if (
        simplePricingOnly &&
        pricingMode === 'image-per-image' &&
        simpleImageKind === 'token' &&
        simpleImageToken
      ) {
        const imageTokenExpression = buildSimpleImageTokenExpression({
          value: simpleImageToken,
          original: simpleImageTokenPricing?.original,
        })
        if (imageTokenExpression) {
          return {
            ...data,
            billingMode: 'tiered_expr' as const,
            billingExpr: imageTokenExpression,
            requestRuleExpr: '',
          }
        }
      }
      if (
        simplePricingOnly &&
        pricingMode === 'image-per-image' &&
        simpleImageKind === 'pixel'
      ) {
        const imagePixelExpression = buildSimpleImagePixelExpression({
          value: simpleImagePixelTiers,
          original: simpleImagePixelPricing?.original,
        })
        if (imagePixelExpression) {
          return {
            ...data,
            billingMode: 'tiered_expr' as const,
            billingExpr: imagePixelExpression,
            requestRuleExpr: '',
          }
        }
      }
      if (
        simplePricingOnly &&
        pricingMode === 'per-token' &&
        simplePricingKind === 'peak' &&
        simplePeak
      ) {
        const peakExpression = buildSimplePeakExpression({
          value: simplePeak,
          original: simplePeakPricing?.original,
        })
        if (peakExpression) {
          return {
            ...data,
            billingMode: 'tiered_expr' as const,
            billingExpr: peakExpression,
            requestRuleExpr: '',
          }
        }
      }
      if (
        simplePricingOnly &&
        pricingMode === 'per-token' &&
        simplePricingKind === 'tiered'
      ) {
        const tieredExpression = buildSimpleTieredExpression({
          value: simpleTiers,
          original: simpleTieredPricing?.original,
        })
        if (tieredExpression) {
          return {
            ...data,
            billingMode: 'tiered_expr' as const,
            billingExpr: tieredExpression,
            requestRuleExpr: '',
          }
        }
      }
      if (
        simplePricingOnly &&
        pricingMode === 'video-per-second' &&
        simpleVideoKind === 'usage'
      ) {
        return {
          ...data,
          billingMode: 'tiered_expr' as const,
          billingExpr: videoUsageExpression,
          requestRuleExpr: '',
          videoPrices: undefined,
        }
      }
      if (useFlatExpression) {
        return {
          ...data,
          billingMode: 'tiered_expr' as const,
          billingExpr: buildSimpleTokenExpression({
            original: simpleTokenPricing?.original,
            promptPrice,
            lanePrices: inheritCompletion
              ? { ...lanePrices, completion: completionPrice }
              : lanePrices,
            laneEnabled: inheritCompletion
              ? { ...laneEnabled, completion: true }
              : laneEnabled,
            createCache1hPrice,
            createCache1hEnabled,
          }),
          requestRuleExpr: '',
        }
      }
      return data
    },
    [
      completionPrice,
      inheritCompletion,
      useFlatExpression,
      createCache1hEnabled,
      createCache1hPrice,
      laneEnabled,
      lanePrices,
      pricingMode,
      promptPrice,
      requestRuleExpr,
      resolvedBillingExpr,
      simpleImageKind,
      simpleImagePixelPricing,
      simpleImagePixelTiers,
      simpleImageTokenPricing,
      simpleImageToken,
      simplePeakPricing,
      simplePeak,
      simplePricingKind,
      simplePricingOnly,
      simpleTieredPricing,
      simpleTiers,
      simpleTokenPricing,
      simpleVideoKind,
      videoUsageExpression,
      videoPriceTable,
      imagePriceTable,
    ]
  )

  useImperativeHandle(
    ref,
    () => ({
      commitDraft: async () => {
        if (isAdvancedPricing) return null
        const isValid = await form.trigger()
        if (!isValid || !validatePricingValues()) return null
        return buildSubmitData(form.getValues())
      },
    }),
    [form, isAdvancedPricing, validatePricingValues, buildSubmitData]
  )

  const showActions = Boolean(onSave) && !isAdvancedPricing

  return (
    <div
      className={cn(
        'bg-background flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border',
        className
      )}
    >
      <div className='border-b p-4'>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-0'>
            <h3 className='truncate text-base font-medium'>
              {isEditMode ? t('Edit model pricing') : t('Add model pricing')}
            </h3>
          </div>
        </div>
      </div>

      <Form {...form}>
        <form
          onSubmit={(event) => event.preventDefault()}
          className='flex min-h-0 flex-1 flex-col'
          autoComplete='off'
        >
          <div className='min-h-0 flex-1 overflow-y-auto p-4 pb-6'>
            <FieldGroup>
              {warnings.length > 0 && (
                <Alert variant='destructive'>
                  <AlertTriangle data-icon='inline-start' />
                  <AlertDescription>
                    <div className='flex flex-col gap-1'>
                      {warnings.map((warning) => (
                        <span key={warning}>{warning}</span>
                      ))}
                    </div>
                  </AlertDescription>
                </Alert>
              )}

              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Model name')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={t('gpt-4')}
                        {...field}
                        disabled={isEditMode}
                      />
                    </FormControl>
                    <FormDescription>
                      {t('The exact model identifier as used in API requests.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              {isAdvancedPricing ? (
                <Alert>
                  <AlertDescription>
                    {t(
                      'This model uses advanced pricing configured by a super administrator. Please edit it in System Settings → Model Pricing.'
                    )}
                  </AlertDescription>
                </Alert>
              ) : (
                <Tabs
                  value={pricingMode}
                  onValueChange={handleModeChange}
                  className='gap-4'
                >
                  <TabsList
                    className={cn(
                      'grid w-full',
                      simplePricingOnly ? 'grid-cols-4' : 'grid-cols-5'
                    )}
                  >
                    <TabsTrigger value='per-token'>
                      {t('Per-token')}
                    </TabsTrigger>
                    <TabsTrigger value='per-request'>
                      {t('Per-request')}
                    </TabsTrigger>
                    {!simplePricingOnly && (
                      <TabsTrigger value='tiered_expr'>
                        {t('Expression')}
                      </TabsTrigger>
                    )}
                    <TabsTrigger value='video-per-second'>
                      {simplePricingOnly
                        ? t('Video pricing')
                        : t('Video per second')}
                    </TabsTrigger>
                    <TabsTrigger value='image-per-image'>
                      {t('Image per image')}
                    </TabsTrigger>
                  </TabsList>

                  <TabsContent value='per-token' className='pt-0'>
                    {!simplePricingOnly &&
                      taskUsageSchema &&
                      Object.keys(taskUsageSchema).length > 0 && (
                        <Alert className='mb-4'>
                          <AlertDescription className='flex flex-col gap-3 text-xs'>
                            <p>
                              {t(
                                'This is a task model billed by usage (e.g. seconds, resolution). Prices entered here act as a per-call base rate, not per-token prices.'
                              )}
                            </p>
                            <p>
                              {t(
                                'Tip: after configuring one model, select others in the table and use bulk copy.'
                              )}
                            </p>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              className='w-fit'
                              onClick={() => handleModeChange('tiered_expr')}
                            >
                              {t('Configure task pricing')}
                            </Button>
                          </AlertDescription>
                        </Alert>
                      )}
                    <FieldGroup className='gap-5'>
                      {simplePricingOnly && (
                        <div className='space-y-2'>
                          <span className='text-sm font-medium'>
                            {t('Billing method')}
                          </span>
                          <RadioGroup
                            value={simplePricingKind}
                            onValueChange={handleSimplePricingKindChange}
                            className='flex flex-wrap gap-4'
                          >
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='flat'
                                id='simple-pricing-flat'
                              />
                              <Label
                                htmlFor='simple-pricing-flat'
                                className='font-normal'
                              >
                                {t('Flat price')}
                              </Label>
                            </div>
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='tiered'
                                id='simple-pricing-tiered'
                                disabled={hasMediaPricing}
                              />
                              <Label
                                htmlFor='simple-pricing-tiered'
                                className='font-normal'
                              >
                                {t('Tiered by input length')}
                              </Label>
                            </div>
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='peak'
                                id='simple-pricing-peak'
                                disabled={hasMediaPricing}
                              />
                              <Label
                                htmlFor='simple-pricing-peak'
                                className='font-normal'
                              >
                                {t('Peak / off-peak')}
                              </Label>
                            </div>
                          </RadioGroup>
                          {hasMediaPricing && (
                            <p className='text-muted-foreground text-xs'>
                              {t(
                                'Tiered and peak/off-peak pricing do not support image or audio prices yet.'
                              )}
                            </p>
                          )}
                        </div>
                      )}
                      {simplePricingOnly && simplePricingKind === 'tiered' && (
                        <SimpleTieredPricingEditor
                          tiers={simpleTiers}
                          onChange={setSimpleTiers}
                        />
                      )}
                      {simplePricingOnly &&
                        simplePricingKind === 'peak' &&
                        simplePeak && (
                          <SimplePeakPricingEditor
                            value={simplePeak}
                            onChange={setSimplePeak}
                          />
                        )}
                      {(!simplePricingOnly || simplePricingKind === 'flat') && (
                        <>
                          <div className='space-y-3'>
                            <div className='flex items-center justify-between gap-3'>
                              <h4 className='text-sm font-semibold'>
                                {t('Token prices')}
                              </h4>
                              <span className='bg-muted text-muted-foreground rounded-md px-2 py-1 text-xs'>
                                {t('{{symbol}}/1M tokens', {
                                  symbol: currencySymbol,
                                })}
                              </span>
                            </div>
                            <div className='grid gap-4 sm:grid-cols-2'>
                              <LabeledPriceInput
                                label={t('Input price')}
                                value={promptPrice}
                                placeholder={usdPriceToDisplay(3)}
                                onChange={handlePromptPriceChange}
                              />

                              {laneConfigs
                                .filter((lane) =>
                                  [
                                    'completion',
                                    'cache',
                                    'createCache',
                                  ].includes(lane.key)
                                )
                                .map((lane) => (
                                  <CompactPriceLane
                                    key={lane.key}
                                    title={t(lane.titleKey)}
                                    placeholder={usdPriceToDisplay(
                                      Number(lane.placeholder)
                                    )}
                                    value={
                                      lane.key === 'completion' &&
                                      inheritCompletion
                                        ? completionPrice
                                        : lanePrices[lane.key]
                                    }
                                    hint={
                                      lane.key === 'completion' &&
                                      inheritCompletion &&
                                      completionPrice
                                        ? t(
                                            'Using the current completion ratio. Turn on to override.'
                                          )
                                        : undefined
                                    }
                                    enabled={laneEnabled[lane.key]}
                                    disabled={
                                      lane.key === 'completion' &&
                                      lockedCompletionRatio != null
                                    }
                                    onEnabledChange={(checked) =>
                                      handleLaneToggle(lane.key, checked)
                                    }
                                    onChange={(value) =>
                                      handleLanePriceChange(lane.key, value)
                                    }
                                  />
                                ))}
                              {simplePricingOnly ? (
                                <CompactPriceLane
                                  title={t('1h cache write price')}
                                  placeholder={usdPriceToDisplay(6)}
                                  value={createCache1hPrice}
                                  enabled={createCache1hEnabled}
                                  onEnabledChange={(checked) => {
                                    setCreateCache1hEnabled(checked)
                                    if (!checked) setCreateCache1hPrice('')
                                  }}
                                  onChange={(value) => {
                                    if (numericDraftRegex.test(value)) {
                                      setCreateCache1hPrice(value)
                                    }
                                  }}
                                />
                              ) : (
                                <Field className='gap-1.5 sm:col-span-2'>
                                  <FieldLabel>
                                    {t('1h cache write price')}
                                  </FieldLabel>
                                  <PriceInput
                                    aria-label={t('1h cache write price')}
                                    value={derivedCreateCache1hPrice}
                                    placeholder='—'
                                    disabled
                                    onChange={() => undefined}
                                  />
                                  <FieldDescription>
                                    {t(
                                      'Auto: 5m cache write × 1.6. Use Expression mode for a separate 1h price.'
                                    )}
                                  </FieldDescription>
                                </Field>
                              )}
                            </div>
                          </div>

                          <Collapsible
                            open={mediaOpen}
                            onOpenChange={setMediaOpen}
                          >
                            <CollapsibleTrigger
                              render={
                                <Button
                                  type='button'
                                  variant='ghost'
                                  size='sm'
                                  className='h-8 w-fit px-2'
                                />
                              }
                            >
                              <ChevronDown
                                className={cn(
                                  'mr-1 h-4 w-4 transition-transform',
                                  mediaOpen && 'rotate-180'
                                )}
                              />
                              {t('Image & audio prices')}
                            </CollapsibleTrigger>
                            <CollapsibleContent className='grid gap-4 pt-3 sm:grid-cols-2'>
                              {laneConfigs
                                .filter((lane) =>
                                  [
                                    'image',
                                    'audioInput',
                                    'audioOutput',
                                  ].includes(lane.key)
                                )
                                .map((lane) => {
                                  const disabled =
                                    lane.key === 'audioOutput' &&
                                    (!laneEnabled.audioInput ||
                                      !hasValue(lanePrices.audioInput))
                                  return (
                                    <CompactPriceLane
                                      key={lane.key}
                                      title={t(lane.titleKey)}
                                      placeholder={usdPriceToDisplay(
                                        Number(lane.placeholder)
                                      )}
                                      value={lanePrices[lane.key]}
                                      enabled={laneEnabled[lane.key]}
                                      disabled={disabled}
                                      hint={
                                        disabled
                                          ? t(
                                              'Configure audio input price first'
                                            )
                                          : undefined
                                      }
                                      onEnabledChange={(checked) =>
                                        handleLaneToggle(lane.key, checked)
                                      }
                                      onChange={(value) =>
                                        handleLanePriceChange(lane.key, value)
                                      }
                                    />
                                  )
                                })}
                            </CollapsibleContent>
                          </Collapsible>
                        </>
                      )}
                    </FieldGroup>
                  </TabsContent>

                  <TabsContent value='per-request' className='pt-0'>
                    <FieldGroup className='gap-5'>
                      <FormField
                        control={form.control}
                        name='price'
                        render={({ field }) => (
                          <FormItem className='contents'>
                            <Field>
                              <FieldLabel>{t('Fixed price')}</FieldLabel>
                              <FormControl>
                                <InputGroup>
                                  <InputGroupAddon>
                                    {currencySymbol}
                                  </InputGroupAddon>
                                  <InputGroupInput
                                    inputMode='decimal'
                                    placeholder={usdPriceToDisplay(0.01)}
                                    {...field}
                                    onChange={(event) => {
                                      const value = event.target.value
                                      if (numericDraftRegex.test(value)) {
                                        field.onChange(value)
                                      }
                                    }}
                                  />
                                  <InputGroupAddon align='inline-end'>
                                    {t('per request')}
                                  </InputGroupAddon>
                                </InputGroup>
                              </FormControl>
                              <FieldDescription>
                                {t(
                                  'Cost in {{symbol}} per request, regardless of tokens used.',
                                  { symbol: currencySymbol }
                                )}
                              </FieldDescription>
                              <FormMessage />
                            </Field>
                          </FormItem>
                        )}
                      />
                    </FieldGroup>
                  </TabsContent>

                  {!simplePricingOnly && (
                    <TabsContent value='tiered_expr' className='pt-0'>
                      <FieldGroup className='gap-5'>
                        {taskUsageSchema ? (
                          <TaskUsagePricingEditor
                            key={`${editorReloadToken}:${watchedValues.name}`}
                            billingExpr={resolvedBillingExpr}
                            requestRuleExpr={requestRuleExpr}
                            usageSchema={taskUsageSchema}
                            usageExamples={taskUsageExamples}
                            onBillingExprChange={setBillingExpr}
                            onRequestRuleExprChange={setRequestRuleExpr}
                          />
                        ) : (
                          <TieredPricingEditor
                            key={editorReloadToken}
                            modelName={watchedValues.name}
                            billingExpr={billingExpr}
                            requestRuleExpr={requestRuleExpr}
                            onBillingExprChange={setBillingExpr}
                            onRequestRuleExprChange={setRequestRuleExpr}
                          />
                        )}
                      </FieldGroup>
                    </TabsContent>
                  )}
                  <TabsContent value='video-per-second' className='pt-0'>
                    <FieldGroup className='gap-5'>
                      {simplePricingOnly && (
                        <div className='space-y-2'>
                          <span className='text-sm font-medium'>
                            {t('Billing method')}
                          </span>
                          <RadioGroup
                            value={simpleVideoKind}
                            onValueChange={handleSimpleVideoKindChange}
                            className='flex flex-wrap gap-4'
                          >
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='fixed'
                                id='simple-video-fixed'
                              />
                              <Label
                                htmlFor='simple-video-fixed'
                                className='font-normal'
                              >
                                {t('Fixed price per second')}
                              </Label>
                            </div>
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='usage'
                                id='simple-video-usage'
                                disabled={!canUseVideoUsagePricing}
                              />
                              <Label
                                htmlFor='simple-video-usage'
                                className='font-normal'
                              >
                                {t('Usage-based pricing')}
                              </Label>
                            </div>
                          </RadioGroup>
                          {!canUseVideoUsagePricing && (
                            <p className='text-muted-foreground text-xs'>
                              {t(
                                'This model does not declare usage-based billing fields.'
                              )}
                            </p>
                          )}
                        </div>
                      )}
                      {simplePricingOnly &&
                        simpleVideoKind === 'usage' &&
                        taskUsageSchema &&
                        simpleVideoUsage && (
                          <SimpleVideoUsagePricingEditor
                            value={simpleVideoUsage}
                            schema={taskUsageSchema}
                            onChange={setSimpleVideoUsage}
                          />
                        )}
                      {(!simplePricingOnly || simpleVideoKind === 'fixed') && (
                        <VideoPriceEditor
                          key={editorReloadToken}
                          table={videoPriceTable}
                          simpleMode={simplePricingOnly}
                          offPeakWindow={offPeakWindow}
                          onChange={setVideoPriceTable}
                        />
                      )}
                    </FieldGroup>
                  </TabsContent>
                  <TabsContent value='image-per-image' className='pt-0'>
                    <FieldGroup className='gap-5'>
                      {simplePricingOnly && (
                        <div className='space-y-2'>
                          <span className='text-sm font-medium'>
                            {t('Billing method')}
                          </span>
                          <RadioGroup
                            value={simpleImageKind}
                            onValueChange={handleSimpleImageKindChange}
                            className='flex flex-wrap gap-4'
                          >
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='fixed'
                                id='simple-image-fixed'
                              />
                              <Label
                                htmlFor='simple-image-fixed'
                                className='font-normal'
                              >
                                {t('Fixed price per image')}
                              </Label>
                            </div>
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='token'
                                id='simple-image-token'
                              />
                              <Label
                                htmlFor='simple-image-token'
                                className='font-normal'
                              >
                                {t('Image token pricing')}
                              </Label>
                            </div>
                            <div className='flex items-center gap-2'>
                              <RadioGroupItem
                                value='pixel'
                                id='simple-image-pixel'
                              />
                              <Label
                                htmlFor='simple-image-pixel'
                                className='font-normal'
                              >
                                {t('Tiered by output pixels')}
                              </Label>
                            </div>
                          </RadioGroup>
                        </div>
                      )}
                      {simplePricingOnly &&
                        simpleImageKind === 'token' &&
                        simpleImageToken && (
                          <SimpleImageTokenPricingEditor
                            value={simpleImageToken}
                            onChange={setSimpleImageToken}
                          />
                        )}
                      {simplePricingOnly && simpleImageKind === 'pixel' && (
                        <SimpleImagePixelPricingEditor
                          tiers={simpleImagePixelTiers}
                          onChange={setSimpleImagePixelTiers}
                        />
                      )}
                      {(!simplePricingOnly || simpleImageKind === 'fixed') && (
                        <ImagePriceEditor
                          key={editorReloadToken}
                          table={imagePriceTable}
                          onChange={setImagePriceTable}
                        />
                      )}
                    </FieldGroup>
                  </TabsContent>
                </Tabs>
              )}
            </FieldGroup>
          </div>
          {showActions && (
            <div className='bg-background/95 supports-[backdrop-filter]:bg-background/80 shrink-0 border-t p-3 backdrop-blur'>
              <div className='flex flex-col-reverse gap-2 sm:flex-row sm:justify-end'>
                {onSave && (
                  <Button
                    type='button'
                    onClick={onSave}
                    disabled={isSaving}
                    className='w-full sm:w-auto'
                  >
                    <Save data-icon='inline-start' />
                    {isSaving
                      ? t('Saving...')
                      : (saveLabel ?? t('Save model prices'))}
                  </Button>
                )}
              </div>
            </div>
          )}
        </form>
      </Form>
    </div>
  )
})
