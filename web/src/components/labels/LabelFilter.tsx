import { useEffect, useId, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type { Label } from '@/api/labelTypes'
import { Tooltip } from '@/components/ui/Tooltip'
import { shouldAlignDropdownRight } from '@/utils/dropdownAlign'
import {
  cycleLabel,
  findFilterLabel,
  isUuidShaped,
  labelFilterCount,
  labelMatchMode,
  labelRowState,
  setLabelFilterMode,
} from '@/utils/labelFilter'
import type { LabelFilterLists, LabelRowState } from '@/utils/labelFilter'
import { LabelChip } from './LabelChip'
import { LabelListbox } from './LabelListbox'
import type { LabelRowMark } from './LabelListbox'

interface LabelFilterSummaryProps {
  /** Every label that reaches the project; may be empty or still loading, entries with no label show as unknown. */
  labels: Label[]
  value: LabelFilterLists
  onChange: (next: LabelFilterLists) => void
  /** Extra classes, e.g. `hidden lg:flex` to show the summary on wide screens only. */
  className?: string
}

interface LabelFilterProps extends Omit<LabelFilterSummaryProps, 'className'> {
  /** The all/any mode to use for the next include while nothing is included; kept by the parent so the desktop and mobile controls agree. */
  rememberedMode: 'all' | 'any'
  onRememberedModeChange: (mode: 'all' | 'any') => void
}

const MARK_OF: Record<LabelRowState, LabelRowMark> = { off: 'none', include: 'checked', exclude: 'excluded' }
const POPOVER_MIN_WIDTH = 320
/** The chip of an entry no label answers to: a neutral grey, like a label with no colour of its own. */
const UNKNOWN_COLOR = '#64748b'

function hasIncludes(lists: LabelFilterLists): boolean {
  return !!(lists.labels_all?.length || lists.labels_any?.length)
}

/**
 * The Labels button of the filter bar and its popover. Each row cycles off, include, exclude; the
 * Match switch says whether the included labels must all be present or any one of them.
 */
export function LabelFilter({ labels, value, onChange, rememberedMode, onRememberedModeChange }: LabelFilterProps) {
  const { t } = useTranslation()
  const switchId = useId()
  const [open, setOpen] = useState(false)
  const [alignRight, setAlignRight] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  const count = labelFilterCount(value)
  // In mixed mode neither radio is checked: the control can't produce it, so it names neither.
  const mode = labelMatchMode(value, rememberedMode)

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
    let next = cycleLabel(value, label.id)
    // With nothing included, cycleLabel can't know the mode the user picked first.
    if (!hasIncludes(value) && rememberedMode === 'any' && hasIncludes(next)) next = setLabelFilterMode(next, 'any')
    onChange(next)
  }

  function chooseMode(next: 'all' | 'any') {
    onRememberedModeChange(next)
    onChange(setLabelFilterMode(value, next))
  }

  const radioClass = (selected: boolean) =>
    `px-2 py-0.5 text-xs font-medium ${
      selected
        ? 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300'
        : 'bg-white text-gray-600 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700'
    }`

  const header = (
    <div className="mb-2 flex flex-wrap items-center gap-1.5 px-1 text-xs text-gray-600 dark:text-gray-300">
      <span id={switchId}>{t('labels.filter.match')}</span>
      <div
        role="radiogroup"
        aria-labelledby={switchId}
        className="inline-flex overflow-hidden rounded-md border border-gray-300 dark:border-gray-600"
      >
        <button type="button" role="radio" aria-checked={mode === 'all'} onClick={() => chooseMode('all')} className={radioClass(mode === 'all')}>
          {t('labels.filter.all')}
        </button>
        <button type="button" role="radio" aria-checked={mode === 'any'} onClick={() => chooseMode('any')} className={`border-l border-gray-300 dark:border-gray-600 ${radioClass(mode === 'any')}`}>
          {t('labels.filter.any')}
        </button>
      </div>
      <span>{t('labels.filter.ofIncluded')}</span>
    </div>
  )

  return (
    <div ref={rootRef} className="relative">
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={toggleOpen}
        className={`flex w-full items-center justify-between rounded-md border border-gray-300 bg-white px-3 py-2 text-sm shadow-sm hover:bg-gray-50 focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:hover:bg-gray-700 ${
          count > 0 ? 'text-gray-900 dark:text-gray-100' : 'text-gray-500 dark:text-gray-400'
        }`}
      >
        <span className="truncate whitespace-nowrap">{t('workitems.filters.labels')}</span>
        {count > 0 && (
          <span className="ml-1.5 inline-flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-indigo-100 px-1 text-[11px] font-semibold leading-none text-indigo-700 dark:bg-indigo-900/50 dark:text-indigo-300">
            {count}
          </span>
        )}
        <svg className="ml-1 h-4 w-4 shrink-0 text-gray-400 dark:text-gray-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      {open && (
        <div
          className={`absolute z-20 mt-1 ${alignRight ? 'right-0' : 'left-0'} w-80 max-w-[calc(100vw-2rem)] rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800`}
          onKeyDown={(e) => {
            // The listbox closes on Escape from its search box; this covers focus on the Match switch.
            if (e.key === 'Escape') {
              e.preventDefault()
              e.stopPropagation()
              close()
            }
          }}
        >
          <LabelListbox
            labels={labels}
            markOf={(label) => MARK_OF[labelRowState(value, label.id)]}
            onToggle={toggle}
            onClose={close}
            header={header}
            emptyText={t('labels.picker.empty')}
            footer={() => <p className="px-2 py-1 text-xs text-gray-500 dark:text-gray-400">{t('labels.filter.legend')}</p>}
          />
        </div>
      )}
    </div>
  )
}

/** One entry of a filter list as a chip: the label it names, or a neutral chip with its raw text. */
function EntryChip({
  labels,
  entry,
  struck = false,
  onRemove,
}: {
  labels: Label[]
  entry: string
  struck?: boolean
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const label = findFilterLabel(labels, entry)
  const shown = label ?? { name: isUuidShaped(entry) ? t('labels.filter.unknown') : entry, color: UNKNOWN_COLOR, scope: 'project' as const }
  return <LabelChip label={shown} className={struck ? 'line-through' : ''} onRemove={onRemove} />
}

function Operator({ children }: { children: ReactNode }) {
  return <span className="text-[11px] font-semibold tracking-wide text-gray-500 dark:text-gray-400">{children}</span>
}

/**
 * The active label filter under the filter bar, such as `bug AND weaver · api NOT wontfix`, each chip
 * removable, with a button that clears it. A filter with both an all and an any list (a URL can carry
 * one) shows both groups, joined by AND, the any-group in parentheses. Nothing renders when the filter
 * is empty.
 */
export function LabelFilterSummary({ labels, value, onChange, className = '' }: LabelFilterSummaryProps) {
  const { t } = useTranslation()
  if (labelFilterCount(value) === 0) return null

  const all = value.labels_all ?? []
  const any = value.labels_any ?? []
  const none = value.labels_none ?? []

  function remove(key: keyof LabelFilterLists, entry: string) {
    const next: LabelFilterLists = { ...value }
    const rest = (value[key] ?? []).filter((e) => e !== entry)
    if (rest.length) next[key] = rest
    else delete next[key]
    onChange(next)
  }

  function group(key: 'labels_all' | 'labels_any', joiner: string) {
    return (value[key] ?? []).map((entry, i) => (
      <span key={`${key}-${i}-${entry}`} className="inline-flex items-center gap-1.5">
        {i > 0 && <Operator>{joiner}</Operator>}
        <EntryChip labels={labels} entry={entry} onRemove={() => remove(key, entry)} />
      </span>
    ))
  }

  return (
    <div className={`flex flex-wrap items-center gap-x-1.5 gap-y-1 ${className}`} data-testid="label-filter-summary">
      {all.length > 0 && <span className="inline-flex flex-wrap items-center gap-1.5">{group('labels_all', t('labels.filter.and'))}</span>}
      {all.length > 0 && any.length > 0 && <Operator>{t('labels.filter.and')}</Operator>}
      {any.length > 0 && (
        <span className="inline-flex flex-wrap items-center gap-1.5">
          {/* After an all-group, the any-group is grouped: a AND b AND (c OR d), not (a AND b AND c) OR d. */}
          {all.length > 0 && any.length > 1 && <Operator>(</Operator>}
          {group('labels_any', t('labels.filter.or'))}
          {all.length > 0 && any.length > 1 && <Operator>)</Operator>}
        </span>
      )}
      {none.length > 0 && (
        <>
          <Operator>{t('labels.filter.not')}</Operator>
          <span className="inline-flex flex-wrap items-center gap-1.5">
            {none.map((entry, i) => (
              <EntryChip key={`none-${i}-${entry}`} labels={labels} entry={entry} struck onRemove={() => remove('labels_none', entry)} />
            ))}
          </span>
        </>
      )}
      <Tooltip content={t('labels.filter.clear')}>
        <button
          type="button"
          onClick={() => onChange({})}
          aria-label={t('labels.filter.clear')}
          className="rounded p-0.5 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </Tooltip>
    </div>
  )
}
