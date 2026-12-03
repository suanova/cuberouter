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
import { Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Combobox,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxTrigger,
  ComboboxValue,
} from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'

import {
  discountToPercent,
  isValidPercent,
  removeDiscount,
  upsertDiscount,
} from '../lib/model-discount'
import type { UserModelDiscounts } from '../types'

type ModelDiscountEditorProps = {
  value: UserModelDiscounts
  onChange: (next: UserModelDiscounts) => void
  modelOptions: string[]
  disabled?: boolean
  /**
   * The models this editor is pinned to, when the caller also restricts which
   * models the member may use. Rows are then exactly these models, in this
   * order, and there is no control to add, rename or remove one — the access
   * list is what decides the set, not this editor. A row whose percent is left
   * empty means the model has no discount, which is the absence of an entry
   * rather than a percent of zero.
   *
   * Every entry of `value` outside the list — a discount kept from before the
   * restriction, or one this caller cannot see — still travels out through
   * `onChange`, so pinning the rows never drops a stored discount.
   */
  lockedModels?: string[]
}

/** The row started by the add button: no model yet, kept out of `value`. */
type NewRow = {
  model: string | null
  percentText: string
}

export function ModelDiscountEditor(props: ModelDiscountEditorProps) {
  const { t } = useTranslation()
  const [percentDrafts, setPercentDrafts] = useState<Record<string, string>>({})
  const [newRow, setNewRow] = useState<NewRow | null>(null)

  const options = useMemo(
    () => [...new Set([...Object.keys(props.value), ...props.modelOptions])],
    [props.value, props.modelOptions]
  )

  const dropPercentDraft = (model: string) => {
    setPercentDrafts((prev) => {
      if (!(model in prev)) return prev
      const next = { ...prev }
      delete next[model]
      return next
    })
  }

  /**
   * What a percent input shows for a model: the text being typed, else the
   * stored discount. The display rounds to 4 decimals before turning the number
   * into text, because 0.29 * 100 is 28.999999999999996 in binary floating
   * point.
   */
  const percentText = (model: string, discount: number | undefined): string => {
    if (percentDrafts[model] !== undefined) return percentDrafts[model]
    if (discount === undefined) return ''
    return String(Math.round(discountToPercent(discount) * 1e4) / 1e4)
  }

  const handlePercentInput = (model: string, text: string) => {
    // Keep the typed text as-is so an invalid percent stays visible (with its
    // error) instead of snapping back to the committed value.
    setPercentDrafts((prev) => ({ ...prev, [model]: text }))
    const percent = Number(text)
    if (isValidPercent(percent)) {
      props.onChange(upsertDiscount(props.value, model, percent))
    }
  }

  /**
   * A pinned row has no model picker, so its input carries the whole row: a
   * valid percent writes the model's entry, and an empty one removes it —
   * "no discount" is the absence of an entry, not a percent of zero.
   *
   * Both writes go through the full map, which is what keeps the entries of
   * the models the pinned list does not show. An untouched row rests at the
   * 100% default (see renderLockedRows); the empty box only appears while a
   * cleared box is being edited.
   */
  const handleLockedPercentInput = (model: string, text: string) => {
    // Keep the typed text as-is, for the same reason as the free rows.
    setPercentDrafts((prev) => ({ ...prev, [model]: text }))
    if (text.trim() === '') {
      if (model in props.value) {
        props.onChange(removeDiscount(props.value, model))
      }
      return
    }
    const percent = Number(text)
    if (isValidPercent(percent)) {
      props.onChange(upsertDiscount(props.value, model, percent))
    }
  }

  const handleModelChange = (model: string, nextModel: string | null) => {
    if (!nextModel || nextModel === model) return
    const renamed = removeDiscount(props.value, model)
    renamed[nextModel] = props.value[model]
    dropPercentDraft(model)
    dropPercentDraft(nextModel)
    props.onChange(renamed)
  }

  const handleRemove = (model: string) => {
    dropPercentDraft(model)
    props.onChange(removeDiscount(props.value, model))
  }

  const handleNewRowModel = (nextModel: string | null) => {
    if (!newRow || !nextModel) return
    const percent = Number(newRow.percentText)
    if (!isValidPercent(percent)) {
      // Keep the row so the percent error stays on screen and the pick is kept.
      setNewRow({ ...newRow, model: nextModel })
      return
    }
    setPercentDrafts((prev) => ({ ...prev, [nextModel]: newRow.percentText }))
    setNewRow(null)
    props.onChange(upsertDiscount(props.value, nextModel, percent))
  }

  const handleNewRowPercent = (text: string) => {
    if (!newRow) return
    const { model } = newRow
    const percent = Number(text)
    if (model && isValidPercent(percent)) {
      setPercentDrafts((prev) => ({ ...prev, [model]: text }))
      setNewRow(null)
      props.onChange(upsertDiscount(props.value, model, percent))
      return
    }
    setNewRow({ ...newRow, percentText: text })
  }

  /**
   * One row per pinned model. The model is a label rather than a picker, and
   * there is no remove button: what may be discounted is the access list's
   * answer, and the only thing left to say here is the percent.
   */
  const renderLockedRows = () => (
    <div className='space-y-3'>
      {props.lockedModels?.map((model) => {
        // A model without an entry and without text being typed shows the
        // 100% default: "no entry" and 100% are the same state, and a filled
        // box reads better than an empty one on a preselected list. Text being
        // typed wins, so clearing the box keeps it empty while editing.
        const text =
          percentDrafts[model] !== undefined
            ? percentDrafts[model]
            : percentText(model, props.value[model]) || '100'
        // An empty percent is a row with no discount, not an invalid one.
        const invalidPercent =
          text.trim() !== '' && !isValidPercent(Number(text))
        return (
          <div
            key={model}
            className='space-y-1'
            data-slot='model-discount-locked-row'
            data-model={model}
          >
            <div className='flex items-center gap-2'>
              <span className='min-w-0 flex-1 truncate text-sm'>{model}</span>
              <Input
                type='number'
                min={1}
                max={100}
                step='any'
                className='w-24 shrink-0'
                aria-label={t('Discount (%)')}
                aria-invalid={invalidPercent || undefined}
                value={text}
                disabled={props.disabled}
                onChange={(event) =>
                  handleLockedPercentInput(model, event.target.value)
                }
              />
            </div>
            {invalidPercent ? (
              <p className='text-destructive text-xs'>
                {t('Discount must be between 1% and 100%')}
              </p>
            ) : null}
          </div>
        )
      })}
    </div>
  )

  /**
   * The model picker of a free row. The trigger keeps the old select look and
   * shows the current model; the search box lives inside the popup, so every
   * open starts with an empty query and typing filters the model list without
   * having to clear the selected model's name first.
   */
  const renderModelPicker = (
    value: string | null,
    onChange: (next: string | null) => void,
    invalid?: boolean
  ) => (
    <Combobox
      items={options}
      value={value}
      onValueChange={onChange}
      disabled={props.disabled}
      autoHighlight
    >
      <ComboboxTrigger
        className='border-input focus-visible:border-ring focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20 dark:bg-input/30 dark:hover:bg-input/50 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40 flex h-8 min-w-0 flex-1 items-center justify-between gap-1.5 rounded-lg border bg-transparent py-2 pr-2 pl-2.5 text-sm whitespace-nowrap transition-colors outline-none select-none focus-visible:ring-3 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:ring-3'
        aria-label={t('Model Discounts')}
        aria-invalid={invalid || undefined}
      >
        <span className='min-w-0 flex-1 truncate text-left'>
          <ComboboxValue placeholder={t('Select a model')} />
        </span>
      </ComboboxTrigger>
      <ComboboxContent>
        <ComboboxInput
          showTrigger={false}
          className='w-full'
          placeholder={t('Search models...')}
          aria-label={t('Search models')}
        />
        <ComboboxList>
          <ComboboxCollection>
            {(model: string) => (
              <ComboboxItem key={model} value={model}>
                <span className='truncate'>{model}</span>
              </ComboboxItem>
            )}
          </ComboboxCollection>
        </ComboboxList>
        <ComboboxEmpty>{t('No models matched your search.')}</ComboboxEmpty>
      </ComboboxContent>
    </Combobox>
  )

  const renderFreeRows = () => (
    <>
      <div className='space-y-3'>
        {Object.entries(props.value).map(([model, discount]) => {
          const text = percentText(model, discount)
          const invalidPercent = !isValidPercent(Number(text))
          return (
            <div key={model} className='space-y-1'>
              <div className='flex items-center gap-2'>
                {renderModelPicker(model, (next) =>
                  handleModelChange(model, next)
                )}
                <Input
                  type='number'
                  min={1}
                  max={100}
                  step='any'
                  className='w-24 shrink-0'
                  aria-label={t('Discount (%)')}
                  aria-invalid={invalidPercent || undefined}
                  value={text}
                  disabled={props.disabled}
                  onChange={(event) =>
                    handlePercentInput(model, event.target.value)
                  }
                />
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-sm'
                  className='text-muted-foreground shrink-0'
                  aria-label={t('Remove')}
                  disabled={props.disabled}
                  onClick={() => handleRemove(model)}
                >
                  <Trash2 aria-hidden='true' />
                </Button>
              </div>
              {invalidPercent ? (
                <p className='text-destructive text-xs'>
                  {t('Discount must be between 1% and 100%')}
                </p>
              ) : null}
            </div>
          )
        })}
        {newRow ? (
          <div className='space-y-1'>
            <div className='flex items-center gap-2'>
              {renderModelPicker(
                newRow.model,
                handleNewRowModel,
                newRow.model === null
              )}
              <Input
                type='number'
                min={1}
                max={100}
                step='any'
                className='w-24 shrink-0'
                aria-label={t('Discount (%)')}
                aria-invalid={
                  !isValidPercent(Number(newRow.percentText)) || undefined
                }
                value={newRow.percentText}
                disabled={props.disabled}
                onChange={(event) => handleNewRowPercent(event.target.value)}
              />
              <Button
                type='button'
                variant='ghost'
                size='icon-sm'
                className='text-muted-foreground shrink-0'
                aria-label={t('Remove')}
                disabled={props.disabled}
                onClick={() => setNewRow(null)}
              >
                <Trash2 aria-hidden='true' />
              </Button>
            </div>
            {newRow.model === null ? (
              <p className='text-destructive text-xs'>
                {t('Model name is required')}
              </p>
            ) : null}
            {!isValidPercent(Number(newRow.percentText)) ? (
              <p className='text-destructive text-xs'>
                {t('Discount must be between 1% and 100%')}
              </p>
            ) : null}
          </div>
        ) : null}
      </div>
      <Button
        type='button'
        variant='outline'
        size='sm'
        disabled={props.disabled}
        onClick={() => setNewRow({ model: null, percentText: '100' })}
      >
        <Plus className='mr-1 h-3 w-3' aria-hidden='true' />
        {t('Add model discount')}
      </Button>
    </>
  )

  return (
    <div className='space-y-3' data-slot='model-discount-editor'>
      <div className='text-sm font-medium'>{t('Model Discounts')}</div>
      {props.lockedModels !== undefined ? renderLockedRows() : renderFreeRows()}
    </div>
  )
}
