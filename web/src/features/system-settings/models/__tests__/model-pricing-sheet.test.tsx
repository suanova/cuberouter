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
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import i18next from 'i18next'
import { createRef } from 'react'
import { beforeAll, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import {
  ModelPricingEditorPanel,
  type ModelPricingEditorPanelHandle,
  type ModelRatioData,
} from '../model-pricing-sheet'
import { parseSimplePeakPricing } from '../model-pricing-simple'

const pricingData = vi.hoisted(() => ({
  models: [] as Array<{
    model_name: string
    billing_usage_schema?: Record<
      string,
      { type?: string; unit?: string; enum?: string[] }
    >
  }>,
  offPeakWindow: { start_hour: 22, end_hour: 8, timezone: 'Asia/Shanghai' },
}))

vi.mock('@/features/pricing/hooks/use-pricing-data', () => ({
  usePricingData: () => pricingData,
}))

function setDisplay(type: CurrencyDisplayType, rate: number): void {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: rate,
        customCurrencyExchangeRate: rate,
      },
    },
  }))
}

beforeAll(() => {
  i18next.addResourceBundle('en', 'translation', {
    'Price in {{symbol}} per 1M tokens.': 'Price in {{symbol}} per 1M tokens.',
    '{{symbol}}/1M tokens': '{{symbol}}/1M tokens',
    'Token prices': 'Token prices',
    'Cost in {{symbol}} per request, regardless of tokens used.':
      'Cost in {{symbol}} per request, regardless of tokens used.',
    'per request': 'per request',
    'Image per image': 'Image per image',
    'Image price ({{symbol}}/image)': 'Image price ({{symbol}}/image)',
    Quality: 'Quality',
    Fast: 'Fast',
    Standard: 'Standard',
    High: 'High',
  })
})

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
  pricingData.models = []
})

function openPerRequestTab(): void {
  fireEvent.click(screen.getByRole('tab', { name: 'Per-request' }))
}

describe('model pricing sheet currency copy', () => {
  test('CNY mode: per-request 输入前缀为 ¥、说明文案插值 ¥', () => {
    setDisplay('CNY', 7.3)
    render(<ModelPricingEditorPanel />)

    // 默认 per-token tab:价格单位随货币(而非写死 USD)
    expect(screen.getByText('¥/1M tokens')).toBeInTheDocument()

    openPerRequestTab()

    const input = screen.getByPlaceholderText('0.073')
    // FormControl 的 slot 会合并到 InputGroup 根节点,input 的父节点即输入框组;
    // 只断言可见的货币前缀与单位文案,不锁 DOM 层级
    const group = input.parentElement
    expect(group).not.toBeNull()
    expect(within(group as HTMLElement).getByText('¥')).toBeInTheDocument()
    expect(
      within(group as HTMLElement).getByText('per request')
    ).toBeInTheDocument()
    expect(
      screen.getByText('Cost in ¥ per request, regardless of tokens used.')
    ).toBeInTheDocument()
  })

  test('USD mode: per-request 输入前缀与说明文案保持 $', () => {
    render(<ModelPricingEditorPanel />)

    openPerRequestTab()

    const input = screen.getByPlaceholderText('0.01')
    const group = input.parentElement
    expect(group).not.toBeNull()
    expect(within(group as HTMLElement).getByText('$')).toBeInTheDocument()
    expect(
      within(group as HTMLElement).getByText('per request')
    ).toBeInTheDocument()
    expect(
      screen.getByText('Cost in $ per request, regardless of tokens used.')
    ).toBeInTheDocument()
  })
})

describe('model pricing sheet draft exchange-rate rebase', () => {
  test('CNY 打开存量 per-request 价:汇率切到 USD 后草稿 rebase,提交仍为原 USD 价', async () => {
    setDisplay('CNY', 7.3)
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        editData={{ name: 'gpt-video', price: '2.5' }}
      />
    )
    openPerRequestTab()

    // 加载边界:2.5 USD × 7.3 → ¥18.25 显示草稿
    const priceInput = screen.getByPlaceholderText('0.073')
    await waitFor(() => expect(priceInput).toHaveValue('18.25'))

    // 挂载中汇率切到 USD:草稿 rebase 回 2.5(不丢、不按旧汇率写回)
    act(() => setDisplay('USD', 1))
    await waitFor(() => expect(priceInput).toHaveValue('2.5'))

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.price).toBe('2.5')
  })
})

describe('model pricing sheet image tab', () => {
  test('image-per-image model opens the Image per image tab with its table; commitDraft carries imagePrices', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        editData={{
          name: 'qwen-image-2512',
          price: '',
          ratio: '',
          billingMode: 'image-per-image',
          imagePrices: {
            rows: [{ tier: 'fast', price: 0.0625 }],
          },
        }}
      />
    )

    // 图片按张模型自动停在 Image per image tab(不被 usage schema 切走)
    expect(
      screen.getByRole('tab', { name: 'Image per image' })
    ).toHaveAttribute('aria-selected', 'true')

    // 表内 USD/张 0.0625 原值直通草稿(USD 模式)
    expect(screen.getByDisplayValue('0.0625')).toBeInTheDocument()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('image-per-image')
    expect(data?.imagePrices).toEqual({
      rows: [{ tier: 'fast', price: 0.0625 }],
    })
  })
})

function renderSimplePricing(
  effectiveCompletionRatio?: number,
  model: Omit<ModelRatioData, 'name'> = { ratio: '1' }
) {
  const ref = createRef<ModelPricingEditorPanelHandle>()
  render(
    <ModelPricingEditorPanel
      ref={ref}
      simplePricingOnly
      effectiveCompletionRatio={effectiveCompletionRatio}
      editData={{ name: 'custom', ...model }}
    />
  )
  return ref
}

function enableHourlyCachePricing(): void {
  const name = '1h cache write price'
  fireEvent.click(screen.getByRole('switch', { name }))
  fireEvent.change(screen.getByRole('textbox', { name }), {
    target: { value: '3' },
  })
}

describe('converting simple ratio pricing', () => {
  test('an unchanged model keeps its implicit completion ratio unset', async () => {
    const ref = renderSimplePricing(1)

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('per-token')
    expect(data?.ratio).toBe('1')
    expect(data?.completionRatio).toBeFalsy()
  })

  test.each([
    ['Tiered by input length', 1, '2'],
    ['Peak / off-peak', 4, '8'],
  ] as const)(
    '%s carries the effective completion price into both branches',
    async (name, ratio, price) => {
      const ref = renderSimplePricing(ratio)

      fireEvent.click(screen.getByRole('radio', { name }))
      const outputs = screen.getAllByRole('textbox', {
        name: 'Completion price',
      })
      expect(outputs).toHaveLength(2)
      for (const output of outputs) expect(output).toHaveValue(price)

      const data = await act(async () => ref.current?.commitDraft())
      expect(data?.billingMode).toBe('tiered_expr')
      expect(data?.billingExpr?.match(/\bc \* [\d.]+/g)).toEqual([
        `c * ${price}`,
        `c * ${price}`,
      ])
    }
  )

  test.each([
    {
      description: 'implicit output pricing',
      model: { ratio: '1' },
      expected: 'tier("base", p * 2 + c * 8 + cc1h * 3)',
    },
    {
      description: 'a draft with explicitly free output',
      model: { ratio: '1', completionRatio: '0' },
      expected: 'tier("base", p * 2 + c * 0 + cc1h * 3)',
    },
    {
      description: 'a token expression with deliberately omitted output',
      model: {
        billingMode: 'tiered_expr' as const,
        billingExpr: 'v1:tier("custom", p * 2)',
      },
      expected: 'v1:tier("custom", p * 2 + cc1h * 3)',
    },
  ])(
    'adding 1h cache pricing preserves $description',
    async ({ model, expected }) => {
      const ref = renderSimplePricing(4, model)

      enableHourlyCachePricing()
      const data = await act(async () => ref.current?.commitDraft())
      expect(data?.billingMode).toBe('tiered_expr')
      expect(data?.billingExpr).toBe(expected)
    }
  )

  test('1h pricing previews the inherited price and allows an explicit zero override', async () => {
    const ref = renderSimplePricing(4)
    enableHourlyCachePricing()

    const name = 'Completion price'
    const output = screen.getByRole('textbox', { name })
    expect(output).toBeDisabled()
    expect(output).toHaveValue('8')
    fireEvent.change(screen.getByRole('textbox', { name: 'Input price' }), {
      target: { value: '3' },
    })
    expect(output).toHaveValue('12')
    fireEvent.click(screen.getByRole('switch', { name }))
    expect(output).toBeEnabled()
    expect(output).toHaveValue('12')
    fireEvent.change(output, { target: { value: '0' } })
    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingExpr).toBe('tier("base", p * 3 + c * 0 + cc1h * 3)')
  })

  test.each(['Tiered by input length', 'Peak / off-peak'])(
    '%s requires prices for both branches if the completion ratio is unknown',
    async (name) => {
      const ref = renderSimplePricing()
      fireEvent.click(screen.getByRole('radio', { name }))
      const [first, second] = screen.getAllByRole('textbox', {
        name: 'Completion price',
      })
      fireEvent.change(first, { target: { value: '0' } })
      expect(await act(async () => ref.current?.commitDraft())).toBeNull()
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Enter a completion price. Use 0 for free output.'
      )

      fireEvent.change(second, { target: { value: '5' } })
      const data = await act(async () => ref.current?.commitDraft())
      expect(data?.billingExpr?.match(/\bc \* [\d.]+/g)).toEqual([
        'c * 0',
        'c * 5',
      ])
    }
  )

  test('an unknown completion ratio blocks 1h conversion until a price is entered', async () => {
    const ref = renderSimplePricing()
    enableHourlyCachePricing()
    expect(await act(async () => ref.current?.commitDraft())).toBeNull()
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter a completion price. Use 0 for free output.'
    )
    const name = 'Completion price'
    const output = screen.getByRole('textbox', { name })
    fireEvent.click(screen.getByRole('switch', { name }))
    fireEvent.change(output, { target: { value: '0' } })
    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingExpr).toBe('tier("base", p * 2 + c * 0 + cc1h * 3)')
  })
})

describe('simple pricing mode (admin metadata editor)', () => {
  test.each([
    [
      'context tiers',
      'v1:len <= 100 ? tier("short", p * 1 + c * 3) : tier("long", p * 2 + c * 5)',
      'c * 4',
    ],
    [
      'peak windows',
      'v1:(hour("UTC") >= 9 && hour("UTC") < 12) ? tier("peak", p * 3 + c * 5) : tier("off", p * 1 + c * 2)',
      'p * 4',
    ],
    ['image tokens', 'v1:tier("photo",p*1+c*0+img*2+img_o*3)', 'img_o * 4'],
    [
      'pixel tiers',
      'v1:c <= 249 ? tier("small", 3000000) : tier("large", 2000000)',
      '4000000',
    ],
  ])(
    'v1 %s preserve the original expression until edited and keep the version after editing',
    async (_, billingExpr, changedPrice) => {
      const ref = createRef<ModelPricingEditorPanelHandle>()
      render(
        <ModelPricingEditorPanel
          ref={ref}
          simplePricingOnly
          editData={{
            name: 'versioned',
            billingMode: 'tiered_expr',
            billingExpr,
          }}
        />
      )
      const field = screen.getByDisplayValue('3')
      const unchanged = await act(async () => ref.current?.commitDraft())
      expect(unchanged?.billingExpr).toBe(billingExpr)
      fireEvent.change(field, { target: { value: '4' } })
      const edited = await act(async () => ref.current?.commitDraft())
      expect(edited?.billingMode).toBe('tiered_expr')
      expect(edited?.billingExpr).toMatch(/^v1:(?!v1:)/)
      expect(edited?.billingExpr).toContain(changedPrice)
      fireEvent.change(field, { target: { value: '3' } })
      const restored = await act(async () => ref.current?.commitDraft())
      expect(restored?.billingExpr).toBe(billingExpr)
    }
  )

  test.each([
    'v2:tier("base", p * 1 + c * 2)',
    'v2:len <= 100 ? tier("short", p * 1 + c * 3) : tier("long", p * 2 + c * 5)',
    'v2:tier("photo", p * 1 + c * 0 + img_o * 3)',
    'v2:tier("video", u("seconds") * 0.4)',
  ])(
    'unknown versions remain read-only in simple mode: %s',
    async (billingExpr) => {
      pricingData.models = [
        {
          model_name: 'versioned',
          billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        },
      ]
      const ref = createRef<ModelPricingEditorPanelHandle>()
      render(
        <ModelPricingEditorPanel
          ref={ref}
          simplePricingOnly
          onSave={vi.fn()}
          editData={{
            name: 'versioned',
            billingMode: 'tiered_expr',
            billingExpr,
          }}
        />
      )
      expect(
        screen.getByText(/This model uses advanced pricing/)
      ).toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: 'Save model prices' })
      ).toBeNull()
      const draft = await act(async () => ref.current?.commitDraft())
      expect(draft).toBeNull()
    }
  )

  test('loads a length-tiered expression into the tiered form and saves it back as an expression', async () => {
    setDisplay('CNY', 7.3)
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'claude-tiered',
          billingMode: 'tiered_expr',
          billingExpr:
            'len <= 200000 ? tier("short", p * 1 + c * 2 + cr * 0.1 + cc * 0.2 + cc1h * 0.3) : tier("long", p * 2 + c * 4 + cr * 0.2)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(screen.getByDisplayValue('200000')).toBeInTheDocument()
    expect(screen.getByDisplayValue('2.19')).toHaveAccessibleName(
      '1h cache write price'
    )

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('len <= 200000 ? tier("short"')
    expect(data?.billingExpr).toContain(': tier("long"')
  })

  test('loads a flat 1h expression as simple fields and saves it back as an expression', async () => {
    setDisplay('CNY', 7.3)
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'claude-simple',
          billingMode: 'tiered_expr',
          billingExpr:
            'tier("base", p * 1 + c * 2 + cr * 0.1 + cc * 0.2 + cc1h * 0.3)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Per-token' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByDisplayValue('7.3')).toBeInTheDocument()
    expect(screen.getByDisplayValue('2.19')).toHaveAccessibleName(
      '1h cache write price'
    )

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('cc1h * 0.3')
  })

  test('loads a weekday peak/off-peak expression into the peak form and saves it back', async () => {
    setDisplay('CNY', 7.3)
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'deepseek-peak',
          billingMode: 'tiered_expr',
          billingExpr:
            '(weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") <= 5 && ((hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12) || (hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18))) ? tier("高峰", p * 0.273972602739726 + c * 1.0958904109589042 + cr * 0.00547945205479452) : tier("空闲", p * 0.136986301369863 + c * 0.5479452054794521 + cr * 0.0027397260273972603)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(
      screen.getAllByRole('textbox', { name: 'Input price' })
    ).toHaveLength(2)
    expect(screen.getByDisplayValue('9')).toBeInTheDocument()
    expect(screen.getByDisplayValue('18')).toBeInTheDocument()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('weekday("Asia/Shanghai") >= 1')
    expect(data?.billingExpr).toContain('hour("Asia/Shanghai") >= 9')
    expect(data?.billingExpr).toContain('tier("高峰"')
    expect(data?.billingExpr).toContain('tier("空闲"')
  })

  test('loads an image token expression into the image token form and saves it back', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'gpt-image-test',
          billingMode: 'tiered_expr',
          billingExpr:
            'tier("base", p * 4.931506849315069 + c * 0 + cr * 1.2328767123287672 + img * 7.89041095890411 + img_o * 29.589041095890412)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('tab', { name: 'Image per image' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByLabelText('Image output price')).toBeInTheDocument()
    expect(screen.getAllByText('Image token pricing').length).toBeGreaterThan(0)

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('img_o * 29.58904109589')
  })

  test('loads a pixel-tier image expression and saves it back as constants', async () => {
    setDisplay('CNY', 7.3)
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'doubao-seedream-5-5',
          billingMode: 'tiered_expr',
          billingExpr:
            'c <= 10195 ? tier("≤2.61MP 0.13元/张", 17808.219178082192) : tier(">2.61MP 0.23元/张", 31506.849315068493)',
        }}
      />
    )

    expect(
      screen.getByRole('tab', { name: 'Image per image' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByDisplayValue('2.60992')).toBeInTheDocument()
    expect(screen.getByDisplayValue('0.13')).toHaveAccessibleName(
      'Price per image'
    )
    expect(screen.getByDisplayValue('0.23')).toHaveAccessibleName(
      'Price per image'
    )
    expect(screen.getByDisplayValue('0.23')).toBeInTheDocument()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('c <= 10195 ? tier(')
    expect(data?.billingExpr).toContain('17808.219178082192')
    expect(data?.billingExpr).toContain('31506.84931506849')
  })

  test('commits the original video discount when off-peak pricing is toggled off and back on', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'viduq3-pro',
          billingMode: 'video-per-second',
          videoPrices: {
            rows: [
              {
                resolution: '1080p',
                normal_price: 0.75,
                off_peak_price: 0.375,
              },
            ],
          },
        }}
      />
    )

    const toggle = screen.getByRole('switch', { name: 'Enable off-peak price' })
    fireEvent.click(toggle)
    fireEvent.click(toggle)
    expect(toggle).toBeChecked()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.videoPrices).toEqual({
      rows: [
        { resolution: '1080p', normal_price: 0.75, off_peak_price: 0.375 },
      ],
    })
  })

  test('loads a fixed video price table into Video pricing and can disable off-peak pricing', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'viduq3-pro',
          billingMode: 'video-per-second',
          videoPrices: {
            rows: [
              {
                resolution: '1080p',
                normal_price: 0.75,
                off_peak_price: 0.375,
              },
            ],
          },
        }}
      />
    )

    expect(screen.getByRole('tab', { name: 'Video pricing' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(
      screen.getByRole('radio', { name: 'Fixed price per second' })
    ).toBeChecked()
    expect(
      screen.getByRole('switch', { name: 'Enable off-peak price' })
    ).toBeChecked()
    expect(screen.getByDisplayValue('0.375')).toBeInTheDocument()

    fireEvent.click(
      screen.getByRole('switch', { name: 'Enable off-peak price' })
    )
    expect(screen.queryByDisplayValue('0.375')).not.toBeInTheDocument()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('video-per-second')
    expect(data?.videoPrices).toEqual({
      rows: [{ resolution: '1080p', normal_price: 0.75, off_peak_price: 0.75 }],
    })
  })

  test.each([
    {
      kind: 'length tiers',
      billingExpr:
        'v1:len <= 100 ? tier("short", p * 1 + c * 3 + cr * 4) : tier("long", p * 2 + c * 8 + cc * 5 + cc1h * 6)',
    },
    {
      kind: 'peak and off-peak',
      billingExpr:
        'v1:(hour("UTC") >= 9 && hour("UTC") < 12) ? tier("peak", p * 1 + c * 3 + cc * 5) : tier("off", p * 2 + c * 8 + cr * 4 + cc1h * 6)',
    },
    {
      kind: 'image tokens',
      billingExpr:
        'v1:tier("photo", p * 1 + c * 3 + cr * 4 + cc * 5 + cc1h * 6 + img * 7 + img_o * 8)',
    },
  ])(
    '$kind reject an unfinished decimal in each optional price but allow zero or an empty field',
    async ({ kind, billingExpr }) => {
      const ref = createRef<ModelPricingEditorPanelHandle>()
      render(
        <ModelPricingEditorPanel
          ref={ref}
          simplePricingOnly
          editData={{
            name: 'optional',
            billingMode: 'tiered_expr',
            billingExpr,
          }}
        />
      )
      const prices: Record<string, string> = {
        c: '3',
        cr: '4',
        cc: '5',
        cc1h: '6',
      }
      if (kind === 'image tokens') prices.img = '7'

      for (const [term, price] of Object.entries(prices)) {
        const field = screen.getByDisplayValue(price)
        fireEvent.change(field, { target: { value: '.' } })
        expect(field).toHaveValue('.')
        expect(await act(async () => ref.current?.commitDraft())).toBeNull()

        fireEvent.change(field, { target: { value: '0' } })
        const free = await act(async () => ref.current?.commitDraft())
        expect(free?.billingExpr).toContain(`${term} * 0`)

        fireEvent.change(field, { target: { value: '' } })
        const cleared = await act(async () => ref.current?.commitDraft())
        expect(cleared?.billingMode).toBe('tiered_expr')
        if (term !== 'c') {
          expect(cleared?.billingExpr).not.toContain(`${term} *`)
        }
        fireEvent.change(field, { target: { value: price } })
      }
    }
  )

  test('image tokens keep a free required input editable and preserve the original price on save', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    const billingExpr = 'tier("photo", p * 0 + c * 2 + img_o * 3)'
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{ name: 'photo', billingMode: 'tiered_expr', billingExpr }}
      />
    )
    const field = screen.getByRole('textbox', { name: 'Input price' })
    expect(field).toHaveValue('0')
    const original = await act(async () => ref.current?.commitDraft())
    expect(original?.billingExpr).toBe(billingExpr)

    fireEvent.change(field, { target: { value: '1' } })
    const edited = await act(async () => ref.current?.commitDraft())
    expect(edited?.billingExpr).toBe('tier("photo", p * 1 + c * 2 + img_o * 3)')
  })

  test('clearing a token expression cannot silently replace it with free pricing', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    const billingExpr = 'v1:tier("custom", p * 1 + c * 5)'
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{ name: 'claude', billingMode: 'tiered_expr', billingExpr }}
      />
    )
    const prompt = screen.getByDisplayValue('1')
    const completion = screen.getByDisplayValue('5')
    fireEvent.change(completion, { target: { value: '' } })
    expect(await act(async () => ref.current?.commitDraft())).toBeNull()
    fireEvent.change(prompt, { target: { value: '' } })
    expect(await act(async () => ref.current?.commitDraft())).toBeNull()
    fireEvent.change(prompt, { target: { value: '0' } })
    fireEvent.change(completion, { target: { value: '0' } })
    const free = await act(async () => ref.current?.commitDraft())
    expect(free?.billingExpr).toBe('v1:tier("custom", p * 0 + c * 0)')
  })

  test('a video usage combination may be explicitly free but cannot be empty', async () => {
    pricingData.models = [
      {
        model_name: 'video',
        billing_usage_schema: {
          seconds: { type: 'number', unit: 'second' },
          mode: { enum: ['std', 'pro'] },
        },
      },
    ]
    const ref = createRef<ModelPricingEditorPanelHandle>()
    const billingExpr =
      'u("mode") == "pro" ? tier("pro", u("seconds") * 0.2) : tier("std", u("seconds") * 0)'
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{ name: 'video', billingMode: 'tiered_expr', billingExpr }}
      />
    )
    const free = screen.getByRole('textbox', { name: 'Video seconds: std' })
    expect(free).toHaveValue('0')
    const original = await act(async () => ref.current?.commitDraft())
    expect(original?.billingExpr).toBe(billingExpr)
    fireEvent.change(free, { target: { value: '' } })
    expect(await act(async () => ref.current?.commitDraft())).toBeNull()
    fireEvent.change(free, { target: { value: '0' } })
    fireEvent.change(screen.getByDisplayValue('0.2'), {
      target: { value: '0' },
    })
    const edited = await act(async () => ref.current?.commitDraft())
    expect(edited?.billingMode).toBe('tiered_expr')
    expect(edited?.billingExpr).toBe(billingExpr.replace('0.2', '0'))
  })

  test('loads a task-usage video expression into the readable usage table and saves it as a flat expression', async () => {
    pricingData.models = [
      {
        model_name: 'kling-test',
        billing_usage_schema: {
          seconds: { type: 'number', unit: 'second' },
          mode: { enum: ['std', 'pro'] },
          sound: { enum: ['on', 'off'] },
        },
      },
    ]
    const ref = createRef<ModelPricingEditorPanelHandle>()

    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'kling-test',
          billingMode: 'tiered_expr',
          billingExpr:
            'u("mode") == "pro" ? (u("sound") == "on" ? tier("pro_on", u("seconds") * 0.2) : tier("pro_off", u("seconds") * 0.1)) : tier("std", u("seconds") * 0.05)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Video pricing' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(
      screen.getByRole('radio', { name: 'Usage-based pricing' })
    ).toBeChecked()
    expect(screen.getAllByDisplayValue('0.05').length).toBeGreaterThan(0)
    fireEvent.change(screen.getByDisplayValue('0.2'), {
      target: { value: '0.3' },
    })
    act(() => setDisplay('CNY', 7.3))
    expect(screen.getByDisplayValue('2.19')).toBeInTheDocument()

    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain('u("seconds") * 0.3')
    expect(data?.billingExpr).toContain(
      'u("mode") == "pro" && u("sound") == "on" ? tier("pro_on", u("seconds") * 0.3)'
    )
    expect(data?.billingExpr).toContain(
      'u("mode") == "pro" ? tier("pro_off", u("seconds") * 0.1) : tier("std", u("seconds") * 0.05)'
    )
    expect(data?.billingExpr).not.toContain('? (')
  })

  test.each([
    ['p * 0 + c * 2', 'c'],
    ['p * 0 + c * 0 + cr * 2', 'cr'],
    ['p * 1 + c * 0 + ai * 0 + ao * 2', 'ao'],
  ])('a free base cannot erase paid prices in %s', async (body, lane) => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'free-prompt',
          billingMode: 'tiered_expr',
          billingExpr: `tier("base", ${body})`,
        }}
      />
    )
    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingMode).toBe('tiered_expr')
    expect(data?.billingExpr).toContain(`${lane} * 2`)
    fireEvent.change(screen.getByDisplayValue('2'), { target: { value: '3' } })
    const edited = await act(async () => ref.current?.commitDraft())
    expect(edited?.billingExpr).toContain(`${lane} * 3`)
  })

  test.each([
    '(weekday("UTC") >= 1 && weekday("UTC") <= 5) || (hour("UTC") >= 9 && hour("UTC") < 12)',
    '(hour("UTC") >= 9 && hour("UTC") < 12) && (hour("UTC") >= 14 && hour("UTC") < 16)',
    'weekday("UTC") >= 1 && weekday("UTC") <= 5 && (hour("UTC") >= 9 && hour("UTC") < 12) || (hour("UTC") >= 14 && hour("UTC") < 16)',
  ])(
    'keeps unsupported peak logic out of the simple editor: %s',
    (condition) => {
      expect(
        parseSimplePeakPricing({
          name: 'peak',
          billingMode: 'tiered_expr',
          billingExpr: `${
            condition
          } ? tier("peak", p * 2 + c * 4) : tier("off", p * 1 + c * 2)`,
        })
      ).toBeNull()
    }
  )

  test('adding tiers after removing an earlier tier keeps rows distinct', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'tiers',
          billingMode: 'tiered_expr',
          billingExpr:
            'len <= 100 ? tier("short", p * 1 + c * 2) : tier("long", p * 2 + c * 4)',
        }}
      />
    )
    const add = screen.getByRole('button', { name: 'Add tier' })
    fireEvent.click(add)
    fireEvent.click(add)
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove tier' })[0])
    fireEvent.click(add)
    const data = await act(async () => ref.current?.commitDraft())
    const labels = Array.from(
      data?.billingExpr?.matchAll(/tier\("([^"]+)"/g) ?? [],
      (match) => match[1]
    )
    expect(labels).toHaveLength(4)
    expect(new Set(labels).size).toBe(4)
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove tier' })[1])
    expect(screen.getAllByRole('button', { name: 'Remove tier' })).toHaveLength(
      3
    )
  })

  test('adjacent whole-token image tiers remain distinct after validation', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'pixels',
          billingMode: 'tiered_expr',
          billingExpr:
            'c <= 248 ? tier("a", 10000) : c <= 249 ? tier("b", 20000) : tier("c", 30000)',
        }}
      />
    )
    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingExpr).toContain('c <= 248 ?')
    expect(data?.billingExpr).toContain('c <= 249 ?')
  })

  test('rebuilding an exact pixel threshold never rounds 249 tokens down', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        simplePricingOnly
        editData={{
          name: 'pixels',
          billingMode: 'tiered_expr',
          billingExpr: 'c <= 249 ? tier("a", 10000) : tier("b", 20000)',
        }}
      />
    )
    const data = await act(async () => ref.current?.commitDraft())
    expect(data?.billingExpr).toContain('c <= 249 ?')
    fireEvent.change(screen.getByDisplayValue('0.063744'), {
      target: { value: '0.06374399' },
    })
    const edited = await act(async () => ref.current?.commitDraft())
    expect(edited?.billingExpr).toContain('c <= 248 ?')
  })

  test.each([
    ['tier("base", p * 1 + c * 2 + cc1h * 3)', 'cc1h * 4'],
    [
      'len <= 100 ? tier("short", p * 1 + c * 3) : tier("long", p * 2 + c * 5)',
      'c * 4',
    ],
    [
      '(hour("UTC") >= 9 && hour("UTC") < 12) ? tier("peak", p * 3 + c * 5) : tier("off", p * 1 + c * 2)',
      'p * 4',
    ],
    ['tier("base", p * 1 + c * 0 + img * 2 + img_o * 3)', 'img_o * 4'],
    ['c <= 249 ? tier("a", 3000000) : tier("b", 2000000)', '4000000'],
  ])(
    'a rate change preserves edited USD prices in %s',
    async (billingExpr, expected) => {
      setDisplay('CNY', 7.3)
      const ref = createRef<ModelPricingEditorPanelHandle>()
      render(
        <ModelPricingEditorPanel
          ref={ref}
          simplePricingOnly
          editData={{ name: 'edit', billingMode: 'tiered_expr', billingExpr }}
        />
      )
      fireEvent.change(screen.getByDisplayValue('21.9'), {
        target: { value: '29.2' },
      })
      act(() => setDisplay('USD', 1))
      expect(screen.getByDisplayValue('4')).toBeInTheDocument()
      const data = await act(async () => ref.current?.commitDraft())
      expect(data?.billingExpr).toContain(expected)
    }
  )

  test('locks complex expressions instead of exposing the expression editor', () => {
    const onSave = vi.fn()

    render(
      <ModelPricingEditorPanel
        simplePricingOnly
        onSave={onSave}
        editData={{
          name: 'claude-tiered',
          billingMode: 'tiered_expr',
          billingExpr:
            'len <= 200000 && c <= 200 ? tier("short", p * 1 + c * 2) : tier("long", p * 2 + c * 4)',
        }}
      />
    )

    expect(
      screen.queryByRole('tab', { name: 'Expression' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Save model prices' })
    ).not.toBeInTheDocument()
  })
})
