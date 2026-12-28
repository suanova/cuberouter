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
import { formatQuotaToCents, isCurrencyDisplayEnabled } from '@/lib/currency'
import { formatLogQuota } from '@/lib/format'

/** Usage-page cost: money keeps two decimals; token displays stay high precision. */
export function formatUsageCost(quota: number): string {
  if (!isCurrencyDisplayEnabled()) {
    return formatLogQuota(quota)
  }
  return formatQuotaToCents(quota)
}

/**
 * Discount rate as a percentage with up to two decimals and no trailing zeros.
 * Missing rates (0) and "no discount" (>= 1) render as an em dash.
 */
export function formatDiscountRate(rate: number): string {
  if (!Number.isFinite(rate) || rate <= 0 || rate >= 1) {
    return '—'
  }
  const percent = (rate * 100).toFixed(2).replace(/\.?0+$/, '')
  return `${percent}%`
}
