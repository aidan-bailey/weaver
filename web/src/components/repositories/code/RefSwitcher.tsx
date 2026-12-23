import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, ChevronDown, GitBranch, Tag } from 'lucide-react'
import type { RepoRef, RepoRefs } from '@/api/repoCode'

type RefTab = 'branches' | 'tags'

/** The refs a tab lists after the filter: the default branch first on the Branches tab, then the API's order. */
function visibleRefs(refs: RepoRefs, tab: RefTab, filter: string): RepoRef[] {
  const all = tab === 'branches' ? [...refs.branches].sort((a, b) => Number(b.name === refs.default_branch) - Number(a.name === refs.default_branch)) : refs.tags
  const q = filter.trim().toLowerCase()
  return q ? all.filter((r) => r.name.toLowerCase().includes(q)) : all
}

function RefPanel({
  refs,
  currentRef,
  onPick,
  onClose,
}: {
  refs: RepoRefs
  currentRef: string
  onPick: (ref: string) => void
  onClose: () => void
}) {
  const { t } = useTranslation()
  const isBranch = refs.branches.some((r) => r.name === currentRef)
  const [tab, setTab] = useState<RefTab>(!isBranch && refs.tags.some((r) => r.name === currentRef) ? 'tags' : 'branches')
  const [filter, setFilter] = useState('')
  const rows = visibleRefs(refs, tab, filter)

  return (
    <div
      className="absolute left-0 z-20 mt-1 w-72 max-w-[calc(100vw-2rem)] rounded-lg border border-gray-200 bg-white shadow-lg dark:border-gray-700 dark:bg-gray-800"
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.stopPropagation()
          onClose()
        }
      }}
    >
      <div className="p-2">
        <input
          type="text"
          autoFocus
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && rows.length > 0) {
              e.preventDefault()
              onPick(rows[0].name)
            }
          }}
          placeholder={t('repositories.code.findRef')}
          aria-label={t('repositories.code.findRef')}
          className="block w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm text-gray-900 shadow-sm focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-900 dark:text-gray-100"
        />
      </div>
      <div role="tablist" className="flex border-b border-gray-200 px-2 dark:border-gray-700">
        {(['branches', 'tags'] as const).map((id) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={tab === id}
            onClick={() => setTab(id)}
            className={`-mb-px border-b-2 px-3 py-1.5 text-sm font-medium ${
              tab === id
                ? 'border-indigo-500 text-indigo-600 dark:text-indigo-400'
                : 'border-transparent text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'
            }`}
          >
            {t(`repositories.code.${id}`)}
          </button>
        ))}
      </div>
      <ul role="listbox" aria-label={t(`repositories.code.${tab}`)} className="max-h-72 overflow-y-auto py-1">
        {rows.length === 0 && <li className="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">{t('repositories.code.noRefs')}</li>}
        {rows.map((r) => {
          const current = r.name === currentRef
          return (
            <li key={r.name} role="option" aria-selected={current}>
              <button
                type="button"
                onClick={() => onPick(r.name)}
                className="flex w-full items-center gap-2 px-3 py-1.5 text-start text-sm text-gray-900 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-gray-700"
              >
                <Check className={`h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400 ${current ? '' : 'invisible'}`} aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate">{r.name}</span>
                {tab === 'branches' && r.name === refs.default_branch && (
                  <span className="shrink-0 rounded-full border border-gray-300 px-1.5 text-xs text-gray-500 dark:border-gray-600 dark:text-gray-400">
                    {t('repositories.code.default')}
                  </span>
                )}
              </button>
            </li>
          )
        })}
      </ul>
      {refs.truncated && (
        <p className="border-t border-gray-200 px-3 py-2 text-xs text-gray-500 dark:border-gray-700 dark:text-gray-400">{t('repositories.code.refsTruncated')}</p>
      )}
    </div>
  )
}

/** A button naming the ref being viewed that opens a filterable list of the repository's branches and tags. */
export function RefSwitcher({ refs, currentRef, onSelect }: { refs: RepoRefs; currentRef: string; onSelect: (ref: string) => void }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!open) return
    function onMouseDown(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onMouseDown)
    return () => document.removeEventListener('mousedown', onMouseDown)
  }, [open])

  const isTag = !refs.branches.some((r) => r.name === currentRef) && refs.tags.some((r) => r.name === currentRef)
  const Icon = isTag ? Tag : GitBranch

  function close() {
    setOpen(false)
    buttonRef.current?.focus()
  }

  return (
    <div ref={rootRef} className="relative shrink-0">
      <button
        ref={buttonRef}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={t('repositories.code.switchRef')}
        onClick={() => setOpen((v) => !v)}
        className="inline-flex max-w-56 items-center gap-1.5 rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm font-medium text-gray-700 shadow-sm hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700"
      >
        <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="truncate">{currentRef}</span>
        <ChevronDown className="h-4 w-4 shrink-0" aria-hidden="true" />
      </button>
      {open && (
        <RefPanel
          refs={refs}
          currentRef={currentRef}
          onClose={close}
          onPick={(ref) => {
            setOpen(false)
            onSelect(ref)
          }}
        />
      )}
    </div>
  )
}
