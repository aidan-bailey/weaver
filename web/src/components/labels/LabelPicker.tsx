import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { ItemLabel, Label, LabelInput } from '@/api/labelTypes'
import { getLocalizedError } from '@/utils/apiError'
import { canCreateLabel } from '@/utils/labels'
import { placePopover, type PopoverPlacement } from '@/utils/popoverPlacement'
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

/** At least 16rem wide, so names read in the narrow item sidebar; 0.25rem below the trigger (mt-1). */
const POPOVER = { minWidth: 256, gap: 4, inset: 8 }

const TABBABLE = 'input, select, textarea, button, [href], [tabindex]:not([tabindex="-1"])'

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
  const [placement, setPlacement] = useState<PopoverPlacement | null>(null)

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
      const target = e.target as Node
      if (rootRef.current && !rootRef.current.contains(target) && !popoverRef.current?.contains(target)) {
        setOpen(false)
        setCreatingName(null)
        setCreateError(null)
      }
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  // The popover is portalled to the body and fixed against the trigger: the item sidebar and the create
  // modal's form both scroll, and a scroller clips an absolute popover wider than the field (the sidebar
  // is narrower than the 16rem minimum). It follows the trigger as anything scrolls, flips above it when
  // only above has room, and keeps inside the modal's sides. It is placed before the first paint, so its
  // unplaced first render needs no hiding (a hidden filter input could not take its autoFocus).
  const showingForm = creatingName !== null
  useLayoutEffect(() => {
    const root = rootRef.current
    const popover = popoverRef.current
    if (!open || !root || !popover) return
    const place = () => {
      const viewport = document.documentElement
      const dialog = root.closest('[role="dialog"]')?.getBoundingClientRect()
      const bounds = { top: 0, bottom: viewport.clientHeight, left: dialog?.left ?? 0, right: dialog?.right ?? viewport.clientWidth }
      // The natural height: the content's, though capped, plus the borders.
      const height = popover.scrollHeight + popover.offsetHeight - popover.clientHeight
      setPlacement(placePopover(root.getBoundingClientRect(), height, bounds, POPOVER))
    }
    // Scrolling the list inside the popover moves nothing.
    const onScroll = (e: Event) => {
      if (!popover.contains(e.target as Node)) place()
    }
    place()
    // The content, not the popover: a capped popover keeps its size while the list under it changes.
    const resize = new ResizeObserver(place)
    if (popover.firstElementChild) resize.observe(popover.firstElementChild)
    window.addEventListener('resize', place)
    window.addEventListener('scroll', onScroll, true)
    return () => {
      resize.disconnect()
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', onScroll, true)
      setPlacement(null)
    }
  }, [open, showingForm])

  /** The popover sits at the end of the body: Tab out of it as if it followed the trigger. */
  function keepTabOrder(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== 'Tab') return
    const tabbable = [...e.currentTarget.querySelectorAll<HTMLElement>(TABBABLE)].filter((el) => !el.matches(':disabled'))
    const leavingBack = e.shiftKey && document.activeElement === tabbable[0]
    const leavingForward = !e.shiftKey && document.activeElement === tabbable.at(-1)
    if (!leavingBack && !leavingForward) return
    closeAndRefocus()
    // Forward, the browser's own Tab then moves on from the trigger; back, the trigger is the stop.
    if (leavingBack) e.preventDefault()
  }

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
        className="flex min-h-[2.375rem] w-full items-center gap-1 rounded-md border border-gray-300 bg-white px-2 py-1.5 text-start text-sm shadow-sm focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800"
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

      {open &&
        createPortal(
          <div
            ref={popoverRef}
            onKeyDown={keepTabOrder}
            style={placement ?? { top: 0, left: 0 }}
            className="fixed z-[60] overflow-y-auto overscroll-contain rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800"
          >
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
                      className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-start text-sm text-indigo-600 hover:bg-gray-100 dark:text-indigo-400 dark:hover:bg-gray-700"
                    >
                      <span aria-hidden="true">+</span>
                      <span className="min-w-0 truncate">{t('labels.picker.create', { name: query.trim() })}</span>
                    </button>
                  ) : null
                }
              />
            )}
          </div>,
          document.body,
        )}
    </div>
  )
}
