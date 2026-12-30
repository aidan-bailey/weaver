import { useEffect, useRef } from 'react'
import type { ReactElement, RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Brain, Building2, FileText, Flag, FolderKanban, GitBranch, type LucideIcon } from 'lucide-react'
import type { AssistantTagKind, AssistantTagResult } from '@/api/assistantTypes'
import { useAnchoredPopover } from '@/hooks/useAnchoredPopover'
import { tagRowKey } from '@/utils/assistantTags'

interface TagPickerProps {
  /** In popup order: grouped by kind, so the arrow keys walk the rows as drawn. */
  results: AssistantTagResult[]
  /** Index into `results` of the highlighted row. */
  active: number
  /** The rows are not current for the typed query: its search is still on its way (stale rows may show meanwhile). */
  loading: boolean
  /** The localized reason the search failed, or null. */
  error: string | null
  onPick: (r: AssistantTagResult) => void
  /** With it the list is fixed against this element, for a caller that portals it out of a scroller; else it lies above its parent. */
  anchor?: RefObject<HTMLElement | null>
  /** The anchor is no longer on screen. */
  onHidden: () => void
}

/** Where `max-h-56 mb-1` put it, as numbers. */
const POPOVER = { minWidth: 0, gap: 4, inset: 8, above: true, maxHeight: 224 }

const KIND_ICON: Record<AssistantTagKind, LucideIcon> = {
  work_item: FileText,
  project: FolderKanban,
  milestone: Flag,
  namespace: Building2,
  repository: GitBranch,
  memories: Brain,
}

/** The list of things an `@` in the message offers to tag. */
export function TagPicker({ results, active, loading, error, onPick, anchor, onHidden }: TagPickerProps): ReactElement {
  const { t } = useTranslation()
  const activeRef = useRef<HTMLDivElement | null>(null)
  const list = useRef<HTMLDivElement | null>(null)
  const placement = useAnchoredPopover(anchor, list, anchor !== undefined, POPOVER, onHidden)

  useEffect(() => {
    activeRef.current?.scrollIntoView?.({ block: 'nearest' })
  }, [active, results])

  const kinds = results.reduce<AssistantTagKind[]>((acc, r) => (acc.includes(r.kind) ? acc : [...acc, r.kind]), [])

  return (
    <div
      ref={list}
      role="listbox"
      aria-label={t('assistant.tags.picker')}
      aria-busy={loading}
      style={anchor && (placement ?? { top: 0, left: 0 })}
      className={`${
        anchor ? 'fixed z-[60] overscroll-contain' : 'absolute bottom-full left-0 right-0 z-10 mb-1'
      } max-h-56 overflow-y-auto rounded-md border border-gray-200 bg-white py-1 shadow-lg dark:border-gray-700 dark:bg-gray-800`}
    >
      {error ? (
        <p className="px-3 py-2 text-sm text-red-600 dark:text-red-400">{error}</p>
      ) : (
        (results.length === 0 || loading) && (
          <p className="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">
            {loading ? t('assistant.tags.loading') : t('assistant.tags.none')}
          </p>
        )
      )}
      {kinds.map((kind) => {
        const label = t(`assistant.tags.kind.${kind}`)
        const Icon = KIND_ICON[kind]
        return (
          <div key={kind} role="group" aria-label={label} className={loading ? 'opacity-60' : undefined}>
            <div className="px-3 pb-0.5 pt-1.5 text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400" aria-hidden>
              {label}
            </div>
            {results.map((r, index) =>
              r.kind !== kind ? null : (
                <div
                  key={tagRowKey(r)}
                  ref={index === active ? activeRef : undefined}
                  role="option"
                  aria-selected={index === active}
                  data-testid="assistant-tag-option"
                  // The textarea keeps focus: a click must not blur it before the pick.
                  onMouseDown={(e) => {
                    e.preventDefault()
                    onPick(r)
                  }}
                  className={`flex cursor-pointer items-center gap-2 px-3 py-1.5 text-sm ${
                    index === active ? 'bg-indigo-50 dark:bg-indigo-900/30' : 'hover:bg-gray-50 dark:hover:bg-gray-700/50'
                  }`}
                >
                  <Icon className="h-3.5 w-3.5 shrink-0 text-gray-500 dark:text-gray-400" aria-hidden />
                  <span className="shrink-0 font-mono text-gray-900 dark:text-gray-100">{r.label}</span>
                  <span className="min-w-0 truncate text-gray-700 dark:text-gray-300">{r.title}</span>
                  {r.subtitle && <span className="min-w-0 truncate text-gray-500 dark:text-gray-400">{r.subtitle}</span>}
                </div>
              ),
            )}
          </div>
        )
      })}
    </div>
  )
}
