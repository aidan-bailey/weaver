import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { ItemLabel, Label, LabelInput } from '@/api/labelTypes'
import { getLocalizedError } from '@/utils/apiError'
import { canCreateLabel } from '@/utils/labels'
import { LabelChips } from './LabelChips'
import { LabelForm } from './LabelForm'
import { LabelListbox } from './LabelListbox'

interface LabelPickerProps {
  /** Everything that reaches the project. */
  labels: Label[]
  /** Repository labels are offered only for these repositories. */
  linkedRepositoryIds: string[]
  selected: ItemLabel[]
  onToggle: (label: Label, selected: boolean) => void | Promise<void>
  /** Offers to create a project label from a name that matches none. */
  canCreate: boolean
  /** Creates the label; must reject with the API error on failure. */
  onCreate?: (input: LabelInput) => Promise<Label>
  disabled?: boolean
}

/** A selected label as a list entry, for one that is no longer among the labels that reach the item. */
function asListLabel(label: ItemLabel): Label {
  return { ...label, item_count: 0, can_manage: false, created_at: '', updated_at: '' }
}

/**
 * A button showing the selected labels that opens a searchable multi-select popover, with an inline
 * form to create a project label. A selected label that no longer reaches the item still gets a row,
 * so it can be removed.
 */
export function LabelPicker({
  labels,
  linkedRepositoryIds,
  selected,
  onToggle,
  canCreate,
  onCreate,
  disabled = false,
}: LabelPickerProps) {
  const { t } = useTranslation()
  const chipsId = useId()
  const [open, setOpen] = useState(false)
  /** The name the create form opens with, or null while the list shows. */
  const [creatingName, setCreatingName] = useState<string | null>(null)
  const [createError, setCreateError] = useState<string | null>(null)
  const [createPending, setCreatePending] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const popoverRef = useRef<HTMLDivElement>(null)

  const selectedIds = useMemo(() => new Set(selected.map((l) => l.id)), [selected])

  const { options, offeredRepositoryIds } = useMemo(() => {
    const known = new Set(labels.map((l) => l.id))
    const orphans = selected.filter((l) => !known.has(l.id)).map(asListLabel)
    const orphanRepos = orphans.flatMap((l) => (l.repository_id ? [l.repository_id] : []))
    return { options: [...labels, ...orphans], offeredRepositoryIds: [...linkedRepositoryIds, ...orphanRepos] }
  }, [labels, selected, linkedRepositoryIds])

  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false)
        setCreatingName(null)
      }
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  // The field can sit low in a scrolling sidebar, where the popover would open below the fold.
  const showingForm = creatingName !== null
  useEffect(() => {
    if (open) popoverRef.current?.scrollIntoView({ block: 'nearest' })
  }, [open, showingForm])

  function closeAndRefocus() {
    setOpen(false)
    setCreatingName(null)
    setCreateError(null)
    triggerRef.current?.focus()
  }

  async function create(input: LabelInput) {
    if (!onCreate) return
    setCreatePending(true)
    setCreateError(null)
    let created: Label
    try {
      created = await onCreate(input)
    } catch (err) {
      setCreateError(getLocalizedError(err, t, 'labels.form.saveFailed'))
      return
    } finally {
      setCreatePending(false)
    }
    setCreatingName(null)
    await onToggle(created, true)
  }

  return (
    <div ref={rootRef} className="relative">
      <button
        ref={triggerRef}
        type="button"
        disabled={disabled}
        aria-label={t('labels.field')}
        aria-describedby={chipsId}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => (open ? closeAndRefocus() : setOpen(true))}
        className="flex min-h-[2.375rem] w-full items-center gap-1 rounded-md border border-gray-300 bg-white px-2 py-1.5 text-left text-sm shadow-sm focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800"
      >
        <span id={chipsId} className="min-w-0 flex-1">
          {selected.length > 0 ? (
            <LabelChips labels={selected} maxVisible={6} />
          ) : (
            <span className="text-gray-400 dark:text-gray-500">{t('labels.picker.none')}</span>
          )}
        </span>
        <ChevronDown className="h-4 w-4 shrink-0 text-gray-400" aria-hidden="true" />
      </button>

      {open && (
        <div ref={popoverRef} className="absolute z-20 mt-1 w-full rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800">
          {creatingName !== null ? (
            <LabelForm
              initial={{ name: creatingName }}
              submitLabel={t('labels.form.create')}
              error={createError}
              pending={createPending}
              onSubmit={create}
              onCancel={() => {
                setCreatingName(null)
                setCreateError(null)
              }}
            />
          ) : (
            <LabelListbox
              labels={options}
              linkedRepositoryIds={offeredRepositoryIds}
              markOf={(label) => (selectedIds.has(label.id) ? 'checked' : 'none')}
              onToggle={(label) => onToggle(label, !selectedIds.has(label.id))}
              onClose={closeAndRefocus}
              emptyText={selected.length === 0 && options.length === 0 ? t('labels.picker.none') : t('labels.picker.empty')}
              footer={(query) =>
                canCreate && onCreate && canCreateLabel(query, options) ? (
                  <button
                    type="button"
                    onClick={() => setCreatingName(query.trim())}
                    className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm text-indigo-600 hover:bg-gray-100 dark:text-indigo-400 dark:hover:bg-gray-700"
                  >
                    <span aria-hidden="true">+</span>
                    <span className="min-w-0 truncate">{t('labels.picker.create', { name: query.trim() })}</span>
                  </button>
                ) : null
              }
            />
          )}
        </div>
      )}
    </div>
  )
}
