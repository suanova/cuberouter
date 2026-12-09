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
import type { TFunction } from 'i18next'

// The backend emits price-item labels and units in Chinese regardless of the
// UI language (the price sheet is an internal admin tool whose labels come
// from service/pricesheet). Known values are mapped back to i18n keys here;
// anything unknown (for example a task-plugin schema label) is preserved.
const LABEL_KEYS: Record<string, string> = {
  按次: 'Per call',
  固定费用: 'Fixed fee',
  视频生成: 'Video generation',
  视频生成时长: 'Video generation duration',
  视频输入: 'Video input',
  视频输入时长: 'Video input duration',
  视频输出: 'Video output',
  图片: 'Image',
  输入: 'Input',
  输出: 'Output',
  缓存读取: 'Cache read',
  缓存写入: 'Cache write',
  '缓存写入（5m）': 'Cache write (5m)',
  '缓存写入（1h）': 'Cache write (1h)',
  '缓存写入（12h）': 'Cache write (12h)',
  '缓存存储（1h）': 'Cache storage (1h)',
  文本输入: 'Text input',
  图像输入: 'Image input',
  图像输出: 'Image output',
  图像缓存读取: 'Image cache read',
  图片输入数量: 'Image input count',
  图片数量: 'Image count',
  音频数量: 'Audio count',
  请求次数: 'Request count',
  联网搜索: 'Web search',
  网页抓取: 'Web fetch',
}

const UNIT_KEYS: Record<string, string> = {
  秒: 'sec',
  分钟: 'min',
  小时: 'hour',
  次: 'call',
  张: 'image',
  字符: 'char',
  页: 'page',
  百万像素: 'megapixel',
  积分: 'credit',
}

// priceLabelText translates a backend label, keeping a " - <tier>" suffix
// (for example "视频生成 - 720P" → "Video generation - 720P").
export function priceLabelText(t: TFunction, label: string): string {
  const separator = label.indexOf(' - ')
  const base = separator === -1 ? label : label.slice(0, separator)
  const suffix = separator === -1 ? '' : label.slice(separator)
  const key = LABEL_KEYS[base]
  return key === undefined ? label : `${t(key)}${suffix}`
}

// priceUnitText translates a backend unit; unknown units are preserved.
export function priceUnitText(t: TFunction, unit: string): string {
  const key = UNIT_KEYS[unit]
  return key === undefined ? unit : t(key)
}
