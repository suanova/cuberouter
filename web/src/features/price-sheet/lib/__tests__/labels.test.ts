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
import i18next, { type TFunction } from 'i18next'
import { afterEach, describe, expect, test } from 'vitest'

import { priceLabelText, priceUnitText } from '../labels'

// The test i18n config has no translations, so t() returns the key; mapping
// to a key is exactly what these helpers need to do.
const t = ((key: string) => key) as TFunction

afterEach(async () => {
  i18next.removeResourceBundle('zh', 'translation')
  await i18next.changeLanguage('en')
})

test('uses the active language resources', async () => {
  i18next.addResourceBundle('zh', 'translation', {
    'Video generation duration': '影片生成時長（測試）',
    sec: '秒（測試）',
  })
  await i18next.changeLanguage('zh')
  const translated = i18next.t.bind(i18next) as TFunction

  expect(priceLabelText(translated, '视频生成时长')).toBe(
    '影片生成時長（測試）'
  )
  expect(priceUnitText(translated, '秒')).toBe('秒（測試）')
})

describe('priceLabelText', () => {
  test('maps known backend labels to i18n keys', () => {
    expect(priceLabelText(t, '按次')).toBe('Per call')
    expect(priceLabelText(t, '输入')).toBe('Input')
    expect(priceLabelText(t, '固定费用')).toBe('Fixed fee')
  })

  test('keeps the tier suffix after a mapped label', () => {
    expect(priceLabelText(t, '视频生成 - 720P')).toBe('Video generation - 720P')
  })

  test('preserves unknown labels unchanged', () => {
    expect(priceLabelText(t, 'seconds')).toBe('seconds')
    expect(priceLabelText(t, '自定义标签 - 4k')).toBe('自定义标签 - 4k')
  })
})

describe('priceUnitText', () => {
  test('maps known backend units to i18n keys', () => {
    expect(priceUnitText(t, '秒')).toBe('sec')
    expect(priceUnitText(t, '百万像素')).toBe('megapixel')
  })

  test('preserves unknown units unchanged', () => {
    expect(priceUnitText(t, 'Million Tokens')).toBe('Million Tokens')
  })
})
