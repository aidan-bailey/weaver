import { useEffect, useRef } from 'react'
import type { ReactElement, RefObject } from 'react'
import { useAnchoredPopover } from '@/hooks/useAnchoredPopover'

/** One command a `/` offers. Its texts may be a stranger's (a plugin's): they are drawn as text only. */
export interface CommandEntry {
  /** With its slash. */
  command: string
  description: string
  /** The heading it stands under; a list has one for every entry or for none. */
  group?: string
  badge?: string
  /** What to know before picking it. */
  note?: string
  /** It matches the typed name only loosely, so Enter doesn't take it unless an arrow key went to it. */
  loose?: boolean
}

interface CommandPickerProps {
  /** The entries of a group stand together: the arrow keys walk the rows as drawn. */
  entries: CommandEntry[]
  /** Index into `entries` of the highlighted row, -1 for none. */
  active: number
  /** The list's accessible name. */
  label: string
  /** What an empty list says. */
  none?: string
  onPick: (entry: CommandEntry) => void
  /** The list is fixed against this element: the caller portals it to the body, out of any scroller. */
  anchor: RefObject<HTMLElement | null>
  /** The anchor is no longer on screen. */
  onHidden: () => void
}

/** `maxHeight` is the list's own `max-h-56`. */
const POPOVER = { minWidth: 0, gap: 4, inset: 8, above: true, maxHeight: 224 }

/** The list of commands a `/` at the start of the message offers. */
export function CommandPicker({ entries, active, label, none, onPick, anchor, onHidden }: CommandPickerProps): ReactElement {
  const activeRef = useRef<HTMLDivElement | null>(null)
  const list = useRef<HTMLDivElement | null>(null)
  const placement = useAnchoredPopover(anchor, list, true, POPOVER, onHidden)

  useEffect(() => {
    if (active < 0) list.current?.scrollTo?.({ top: 0 })
    else activeRef.current?.scrollIntoView?.({ block: 'nearest' })
  }, [active, entries])

  const row = (entry: CommandEntry, index: number) => (
    <div
      key={entry.command}
      ref={index === active ? activeRef : undefined}
      role="option"
      aria-selected={index === active}
      data-testid="assistant-skill-option"
      // The textarea keeps focus: a click must not blur it before the pick.
      onMouseDown={(e) => {
        e.preventDefault()
        onPick(entry)
      }}
      className={`flex cursor-pointer items-baseline gap-2 px-3 py-1.5 text-sm ${
        index === active ? 'bg-indigo-50 dark:bg-indigo-900/30' : 'hover:bg-gray-50 dark:hover:bg-gray-700/50'
      }`}
    >
      {/* A plugin's command may be longer than the list is wide. */}
      <span className="max-w-full shrink-0 font-mono break-all text-gray-900 dark:text-gray-100">{entry.command}</span>
      {entry.badge !== undefined && (
        <span className="shrink-0 rounded bg-gray-100 px-1.5 text-xs text-gray-600 dark:bg-gray-700 dark:text-gray-300">{entry.badge}</span>
      )}
      <span className="min-w-0 truncate text-gray-500 dark:text-gray-400">{entry.description}</span>
      {entry.note !== undefined && <span className="ml-auto shrink-0 text-xs text-gray-500 dark:text-gray-400">{entry.note}</span>}
    </div>
  )

  const groups = Array.from(new Set(entries.map((entry) => entry.group)))

  return (
    <div
      ref={list}
      role="listbox"
      aria-label={label}
      style={placement ?? { top: 0, left: 0 }}
      // Above a <Modal> (z-50): the temp chat's box is in one.
      className="fixed z-[60] max-h-56 overflow-y-auto overscroll-contain rounded-md border border-gray-200 bg-white py-1 shadow-lg dark:border-gray-700 dark:bg-gray-800"
    >
      {entries.length === 0 && <p className="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">{none}</p>}
      {groups.map((group) => {
        const rows = entries.map((entry, index) => (entry.group === group ? row(entry, index) : null))
        if (group === undefined) return rows
        return (
          <div key={group} role="group" aria-label={group}>
            <div className="px-3 pb-0.5 pt-1.5 text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400" aria-hidden>
              {group}
            </div>
            {rows}
          </div>
        )
      })}
    </div>
  )
}
