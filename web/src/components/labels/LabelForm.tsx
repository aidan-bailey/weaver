import { useId, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { useSuppressShortcuts } from '@/hooks/useSuppressShortcuts'
import type { LabelInput } from '@/api/labelTypes'
import { LABEL_PRESET_COLORS, isHexColor, labelNameHasComma, normalizeHexInput } from '@/utils/labels'
import { LabelChip } from './LabelChip'

interface LabelFormProps {
  initial?: Partial<LabelInput>
  submitLabel: string
  error?: string | null
  pending?: boolean
  onSubmit: (input: LabelInput) => void
  onCancel: () => void
  /** Padding of the form's own box; a form that sits in a dialog passes `p-0`. */
  className?: string
}

/**
 * Name, description and colour of a label, with a live chip. Not a `<form>` element: it sits inside
 * popovers that may themselves be inside a form, so Enter submits it by key handling instead.
 */
export function LabelForm({ initial, submitLabel, error, pending = false, onSubmit, onCancel, className = 'p-3' }: LabelFormProps) {
  const { t } = useTranslation()
  const id = useId()
  const [name, setName] = useState(initial?.name ?? '')
  const [description, setDescription] = useState(initial?.description ?? '')
  const [color, setColor] = useState(initial?.color ?? LABEL_PRESET_COLORS[0])
  useSuppressShortcuts()

  const nameHasComma = labelNameHasComma(name)
  const hexValid = isHexColor(color)
  const valid = name.trim() !== '' && !nameHasComma && hexValid
  const previewColor = hexValid ? color : LABEL_PRESET_COLORS[0]

  function submit() {
    if (!valid || pending) return
    onSubmit({ name: name.trim(), color: color.toLowerCase(), description: description.trim() })
  }

  function handleKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.nativeEvent.isComposing) return
    if (e.key === 'Escape') {
      // Cancels only this form, not the modal or page behind it.
      e.preventDefault()
      e.stopPropagation()
      onCancel()
    } else if (e.key === 'Enter') {
      // Never submits a form the popover sits in, Cmd/Ctrl+Enter included: the item would be saved
      // before the new label is applied.
      e.stopPropagation()
      if (e.target instanceof HTMLInputElement) {
        e.preventDefault()
        submit()
      }
    }
  }

  return (
    <div className={`space-y-3 ${className}`} onKeyDown={handleKeyDown}>
      <div className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
        <span>{t('labels.form.preview')}</span>
        <LabelChip label={{ name: name.trim() || t('labels.form.name'), color: previewColor, scope: 'project' }} />
      </div>
      <Input
        id={`${id}-name`}
        label={t('labels.form.name')}
        requiredMarker
        autoFocus
        value={name}
        maxLength={100}
        onChange={(e) => setName(e.target.value)}
        error={nameHasComma ? t('errors.label_name_has_comma') : undefined}
        aria-invalid={nameHasComma}
        disabled={pending}
      />
      <Input
        id={`${id}-description`}
        label={t('labels.form.description')}
        value={description}
        maxLength={500}
        onChange={(e) => setDescription(e.target.value)}
        disabled={pending}
      />
      <div>
        <span className="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">{t('labels.form.color')}</span>
        <div role="radiogroup" aria-label={t('labels.form.color')} className="flex flex-wrap gap-1.5">
          {LABEL_PRESET_COLORS.map((preset) => {
            const selected = color.toLowerCase() === preset
            return (
              <button
                key={preset}
                type="button"
                role="radio"
                aria-checked={selected}
                aria-label={preset}
                disabled={pending}
                onClick={() => setColor(preset)}
                className={`h-5 w-5 rounded-full border-2 focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:ring-offset-1 dark:focus:ring-offset-gray-800 ${selected ? 'border-gray-900 dark:border-white' : 'border-transparent'}`}
                style={{ backgroundColor: preset }}
              />
            )
          })}
        </div>
      </div>
      <Input
        id={`${id}-hex`}
        label={t('labels.form.hex')}
        value={color}
        maxLength={7}
        spellCheck={false}
        onChange={(e) => setColor(normalizeHexInput(e.target.value))}
        error={hexValid ? undefined : t('errors.label_color_invalid')}
        aria-invalid={!hexValid}
        disabled={pending}
      />
      {error && (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {error}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="secondary" size="sm" onClick={onCancel} disabled={pending}>
          {t('labels.form.cancel')}
        </Button>
        <Button type="button" size="sm" onClick={submit} disabled={!valid || pending}>
          {submitLabel}
        </Button>
      </div>
    </div>
  )
}
