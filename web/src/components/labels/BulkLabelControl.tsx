import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { Label, LabelChange } from '@/api/labelTypes'
import type { WorkItem } from '@/api/workitems'
import { shouldAlignDropdownRight } from '@/utils/dropdownAlign'
import { bulkLabelRows } from '@/utils/labels'
import type { BulkLabelRow } from '@/utils/labels'
import { LabelListbox } from './LabelListbox'
import type { LabelRowMark } from './LabelListbox'

interface BulkLabelControlProps {
  /** Every label that reaches the project. */
  labels: Label[]
  selectedItems: WorkItem[]
  disabled?: boolean
  /** `{ add: [id] }` or `{ remove: [id] }`, for every selected item. */
  onChange: (change: LabelChange) => void
}

const MARK_OF: Record<BulkLabelRow['state'], LabelRowMark> = { all: 'checked', some: 'partial', none: 'none' }
const POPOVER_MIN_WIDTH = 320

/**
 * The Labels button of the bulk toolbar. Its popover lists the labels that can go on every selected
 * item: a row is ticked when every selected item has the label, dashed when some do. Choosing a row
 * that is not ticked adds the label to all of them; choosing a ticked one removes it from all.
 * The root carries `data-testid="bulk-labels"` to tell it from the filter bar's Labels control.
 */
export function BulkLabelControl({ labels, selectedItems, disabled = false, onChange }: BulkLabelControlProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [alignRight, setAlignRight] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)

  const rows = useMemo(() => bulkLabelRows(labels, selectedItems), [labels, selectedItems])
  const stateById = useMemo(() => new Map(rows.map((r) => [r.label.id, r.state])), [rows])
  const offered = useMemo(() => rows.map((r) => r.label), [rows])

  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  function close() {
    setOpen(false)
    triggerRef.current?.focus()
  }

  function toggleOpen() {
    if (!open) {
      const rect = rootRef.current?.getBoundingClientRect()
      setAlignRight(!!rect && shouldAlignDropdownRight(rect.left, rect.width, POPOVER_MIN_WIDTH, window.innerWidth))
    }
    setOpen(!open)
  }

  function toggle(label: Label) {
    const change: LabelChange = stateById.get(label.id) === 'all' ? { remove: [label.id] } : { add: [label.id] }
    // Closed first: while the change runs the rows must not take a second click.
    close()
    onChange(change)
  }

  return (
    <div ref={rootRef} className="relative" data-testid="bulk-labels">
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open && !disabled}
        disabled={disabled}
        onClick={toggleOpen}
        className="flex items-center justify-between gap-1 rounded-md border border-gray-300 bg-white px-3 py-2 text-sm text-gray-700 shadow-sm hover:bg-gray-50 focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:cursor-not-allowed disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700"
      >
        <span className="whitespace-nowrap">{t('labels.bulk.button')}</span>
        <svg className="h-4 w-4 shrink-0 text-gray-400 dark:text-gray-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      {open && !disabled && (
        <div
          className={`absolute z-20 mt-1 ${alignRight ? 'right-0' : 'left-0'} w-80 max-w-[calc(100vw-2rem)] rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800`}
        >
          <LabelListbox
            labels={offered}
            markOf={(label) => MARK_OF[stateById.get(label.id) ?? 'none']}
            onToggle={toggle}
            onClose={close}
            emptyText={offered.length === 0 ? t('labels.bulk.empty') : t('labels.picker.empty')}
          />
        </div>
      )}
    </div>
  )
}
