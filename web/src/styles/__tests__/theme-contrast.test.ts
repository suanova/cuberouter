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
import { readFileSync } from 'node:fs'
import path from 'node:path'

import { describe, expect, test } from 'vitest'

const themeCss = readFileSync(
  path.resolve(process.cwd(), 'src/styles/theme.css'),
  'utf8'
).replaceAll(/\/\*[\s\S]*?\*\//g, '')

// Unchecked checkboxes/radios/switches are drawn only by their control
// boundary in light mode, so --input and --border must stay distinguishable
// from the page background in both themes.
const MIN_INPUT_CONTRAST = 1.5
const MIN_BORDER_CONTRAST = 1.3

type Oklch = { l: number; c: number; h: number; alpha: number }

function extractTokens(selector: string): Map<string, string> {
  const block = themeCss.match(new RegExp(`${selector}\\s*\\{([^}]*)\\}`))
  if (!block) {
    throw new Error(`Missing ${selector} block in theme.css`)
  }
  const tokens = new Map<string, string>()
  for (const match of block[1].matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) {
    tokens.set(match[1], match[2].trim())
  }
  return tokens
}

function parseOklch(value: string): Oklch {
  const match = value.match(
    /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)(?:\s*\/\s*([\d.]+)(%?))?\s*\)$/
  )
  if (!match) {
    throw new Error(`Unsupported color value: ${value}`)
  }
  const alpha = match[4] ? Number(match[4]) / (match[5] === '%' ? 100 : 1) : 1
  return {
    l: Number(match[1]),
    c: Number(match[2]),
    h: Number(match[3]),
    alpha,
  }
}

function oklchToSrgb(color: Oklch): [number, number, number] {
  const hue = (color.h * Math.PI) / 180
  const a = color.c * Math.cos(hue)
  const b = color.c * Math.sin(hue)
  const l_ = color.l + 0.3963377774 * a + 0.2158037573 * b
  const m_ = color.l - 0.1055613458 * a - 0.0638541728 * b
  const s_ = color.l - 0.0894841775 * a - 1.291485548 * b
  const l = l_ ** 3
  const m = m_ ** 3
  const s = s_ ** 3
  const linear = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ]
  return linear.map((channel) => {
    const clamped = Math.min(1, Math.max(0, channel))
    return clamped <= 0.0031308
      ? 12.92 * clamped
      : 1.055 * clamped ** (1 / 2.4) - 0.055
  }) as [number, number, number]
}

function relativeLuminance(rgb: [number, number, number]): number {
  const [r, g, b] = rgb.map((channel) =>
    channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
  )
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrastRatio(foreground: Oklch, background: Oklch): number {
  const bg = oklchToSrgb(background)
  const fg = oklchToSrgb(foreground)
  const composited = fg.map(
    (channel, index) =>
      foreground.alpha * channel + (1 - foreground.alpha) * bg[index]
  ) as [number, number, number]
  const lighter = Math.max(relativeLuminance(composited), relativeLuminance(bg))
  const darker = Math.min(relativeLuminance(composited), relativeLuminance(bg))
  return (lighter + 0.05) / (darker + 0.05)
}

function getToken(tokens: Map<string, string>, name: string): string {
  const value = tokens.get(name)
  if (!value) {
    throw new Error(`Missing --${name} token`)
  }
  return value
}

function controlContrasts(selector: string) {
  const tokens = extractTokens(selector)
  const background = parseOklch(getToken(tokens, 'background'))
  return {
    input: contrastRatio(parseOklch(getToken(tokens, 'input')), background),
    border: contrastRatio(parseOklch(getToken(tokens, 'border')), background),
  }
}

describe('theme control contrast', () => {
  test('renders light-mode control boundaries visibly against the page background', () => {
    const contrasts = controlContrasts(':root')

    expect(contrasts.input).toBeGreaterThanOrEqual(MIN_INPUT_CONTRAST)
    expect(contrasts.border).toBeGreaterThanOrEqual(MIN_BORDER_CONTRAST)
  })

  test('renders dark-mode control boundaries visibly against the page background', () => {
    const contrasts = controlContrasts('\\.dark')

    expect(contrasts.input).toBeGreaterThanOrEqual(MIN_INPUT_CONTRAST)
    expect(contrasts.border).toBeGreaterThanOrEqual(MIN_BORDER_CONTRAST)
  })
})
