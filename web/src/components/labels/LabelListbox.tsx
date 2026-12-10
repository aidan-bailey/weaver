import { useEffect, useId, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { Label } from '@/api/labelTypes'
import { useSuppressShortcuts } from '@/hooks/useSuppressShortcuts'
import { filterLabels, groupLabels, moveHighlight } from '@/utils/labels'
import type { LabelGroup } from '@/utils/labels'

export type LabelRowMark = 'none' | 'checked' | 'partial' | 'excluded'

interface LabelListboxProps {
  labels: Label[]
  /** Repository labels show only for these repositories. Every repository's shows when omitted. */
  linkedRepositoryIds?: string[]
  markOf: (label: Label) => LabelRowMark
  onToggle: (label: Label) => void
  onClose: () => void
  /** Shown above the search box, e.g. the filter's all/any switch. */
  header?: ReactNode
  /** Shown below the list with the typed query, e.g. the create row. */
  footer?: (query: string) => ReactNode
  emptyText: string
}

const MARK_GLYPH: Record<LabelRowMark, string> = { none: '', checked: '✓', partial: '–', excluded: '⊘' }

/**
 * The body of a label popover: a search box over a keyboard-driven, grouped, multi-select list.
 * Arrow keys, Home and End move the highlight, Enter toggles it, Escape asks the owner to close.
 * Global shortcuts are off while it is mounted.
 */
export function LabelListbox({
  labels,
  linkedRepositoryIds,
  markOf,
  onToggle,
  onClose,
  header,
  footer,
  emptyText,
}: LabelListboxProps) {
  const { t } = useTranslation()
  const id = useId()
  const listId = `${id}-list`
  const [query, setQuery] = useState('')
  const [highlight, setHighlight] = useState(-1)
  const footerRef = useRef<HTMLDivElement>(null)
  useSuppressShortcuts()

  const groups = useMemo(
    () => groupLabels(filterLabels(labels, query), { linkedRepositoryIds }),
    [labels, query, linkedRepositoryIds],
  )
  const rows = useMemo(() => groups.flatMap((g) => g.labels), [groups])
  // A highlight left over from a longer list points past its end.
  const active = highlight < rows.length ? highlight : -1
  const optionId = (label: Label) => `${id}-opt-${label.id}`
  const activeOptionId = active >= 0 ? optionId(rows[active]) : undefined

  useEffect(() => {
    if (activeOptionId) document.getElementById(activeOptionId)?.scrollIntoView({ block: 'nearest' })
  }, [activeOptionId])

  const footerNode = footer?.(query)

  function groupTitle(group: LabelGroup): string {
    const title = t(`labels.group.${group.scope}`, { owner: group.owner })
    // A group with no known owner would end in a dangling separator.
    return group.owner ? title : title.replace(/\s*·\s*$/, '')
  }

  function handleKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    // Enter and the arrows belong to an input method's candidate list while it composes.
    if (e.nativeEvent.isComposing) return
    switch (e.key) {
      case 'ArrowDown':
      case 'ArrowUp':
      case 'Home':
      case 'End':
        // Home and End edit the query when there is nothing to move through.
        if (rows.length === 0) return
        e.preventDefault()
        setHighlight(moveHighlight(active, rows.length, e.key))
        break
      case 'Enter':
        // Cmd/Ctrl+Enter is the surrounding form's submit; it must not also toggle a row, which the
        // submit would miss.
        if (e.metaKey || e.ctrlKey) return
        // Never submits a form the popover sits in.
        e.preventDefault()
        if (active >= 0) onToggle(rows[active])
        // With nothing to toggle, Enter takes the footer's first action (the create row).
        else if (rows.length === 0) footerRef.current?.querySelector('button')?.click()
        break
      case 'Escape':
        // Closes only the popover, not the modal or page behind it.
        e.preventDefault()
        e.stopPropagation()
        onClose()
        break
    }
  }

  return (
    <div className="p-2">
      {header}
      <input
        autoFocus
        type="text"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          setHighlight(0)
        }}
        onKeyDown={handleKeyDown}
        placeholder={t('labels.picker.placeholder')}
        aria-label={t('labels.picker.placeholder')}
        aria-controls={listId}
        aria-activedescendant={activeOptionId}
        autoComplete="off"
        className="block w-full min-w-0 rounded-md border border-gray-300 px-2 py-1.5 text-sm shadow-sm focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 dark:placeholder-gray-400"
      />
      <ul
        id={listId}
        role="listbox"
        aria-multiselectable="true"
        aria-label={t('labels.field')}
        className="mt-2 max-h-[40dvh] overflow-y-auto overscroll-contain"
      >
        {rows.length === 0 && (
          <li role="presentation" className="px-2 py-2 text-sm text-gray-400 dark:text-gray-500">
            {emptyText}
          </li>
        )}
        {groups.map((group) => (
          <li key={group.key} role="presentation">
            <div
              id={`${id}-group-${group.key}`}
              className="px-2 pt-2 pb-1 text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400"
            >
              {groupTitle(group)}
            </div>
            <ul role="group" aria-labelledby={`${id}-group-${group.key}`}>
              {group.labels.map((label) => {
                const mark = markOf(label)
                const isActive = rows[active] === label
                return (
                  <li
                    key={label.id}
                    id={optionId(label)}
                    role="option"
                    aria-selected={mark === 'checked'}
                    data-mark={mark}
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setHighlight(rows.indexOf(label))}
                    onClick={() => onToggle(label)}
                    className={`flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-sm text-gray-800 dark:text-gray-200 ${isActive ? 'bg-gray-100 dark:bg-gray-700' : ''}`}
                  >
                    <span aria-hidden="true" className="w-3 shrink-0 text-center text-xs text-gray-600 dark:text-gray-300">
                      {MARK_GLYPH[mark]}
                    </span>
                    {(mark === 'partial' || mark === 'excluded') && (
                      <span className="sr-only">{t(`labels.mark.${mark}`)}</span>
                    )}
                    <span
                      aria-hidden="true"
                      className="h-2.5 w-2.5 shrink-0 rounded-full"
                      style={{ backgroundColor: label.color }}
                    />
                    {/* The name is never cut: two long names may differ only at the end. It wraps within
                        the row and takes the room it needs first; the description gets what is left. */}
                    <span className="min-w-0 max-w-[calc(100%-2.5rem)] shrink-0 font-medium [overflow-wrap:anywhere]">
                      {label.name}
                    </span>
                    {label.description && (
                      <span className="min-w-0 flex-1 truncate text-xs text-gray-500 dark:text-gray-400">{label.description}</span>
                    )}
                  </li>
                )
              })}
            </ul>
          </li>
        ))}
      </ul>
      {footerNode && (
        <div ref={footerRef} className="mt-1 border-t border-gray-100 pt-1 dark:border-gray-700">
          {footerNode}
        </div>
      )}
    </div>
  )
}
