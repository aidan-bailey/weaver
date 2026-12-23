import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { FolderKanban } from 'lucide-react'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAllProjects } from '@/hooks/useProjects'
import { useScope } from '@/hooks/useScope'
import { projectListScope, scopeProjectGroups, scopeProjectLabel, scopeProjectOptions } from '@/utils/scopeProjects'
import type { ScopeProjectOption } from '@/utils/scopeProjects'
import { ProjectKeyBadge } from '@/components/ui/ProjectKeyBadge'
import { Spinner } from '@/components/ui/Spinner'

const ROW_CLASS = 'w-full text-start px-3 py-2 text-sm flex items-center gap-2.5'
const CURRENT_ROW_CLASS = 'bg-indigo-50 dark:bg-indigo-900/30 text-indigo-700 dark:text-indigo-300'
const OTHER_ROW_CLASS = 'text-gray-700 dark:text-gray-300'

/**
 * The Project half of the sidebar's scope switcher: the scope's project on the
 * trigger, and a searchable list of All projects and the projects to switch to
 * (every namespace's under Global, the scope's own under a namespace). Picking
 * a project also moves Namespace to the project's.
 */
export function ProjectScopeDropdown({ showLabels, customerOnly }: { showLabels: boolean; customerOnly: boolean }) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { scope, setScope } = useScope()
  const { namespaces } = useNamespaceContext()
  const { data: projects, isPending } = useAllProjects()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [highlighted, setHighlighted] = useState(0)
  const ref = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)

  const options = scopeProjectOptions(projects ?? [], user?.portal_projects ?? [], customerOnly)
  const namespaceNames: Record<string, string> = {}
  for (const ns of namespaces) namespaceNames[ns.slug] = ns.display_name
  const groups = scopeProjectGroups(options, projectListScope(scope, customerOnly), query, namespaceNames)
  const label = scopeProjectLabel(options, scope)

  // The keyboard's rows: All (unless a customer), then every project row.
  const showAll = !customerOnly
  const flat: (ScopeProjectOption | null)[] = [...(showAll ? [null] : []), ...groups.flatMap((g) => g.projects)]

  // Focus the search box on open.
  useEffect(() => {
    if (open) inputRef.current?.focus()
  }, [open])

  // Close on a click outside or Escape while the list is open.
  useEffect(() => {
    if (!open) return
    const onMouseDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setOpen(false)
      triggerRef.current?.focus()
    }
    document.addEventListener('mousedown', onMouseDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onMouseDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])

  function toggle() {
    if (!open) {
      setQuery('')
      setHighlighted(0)
    }
    setOpen(!open)
  }

  function pick(option: ScopeProjectOption | null) {
    setOpen(false)
    setScope(
      option
        ? { namespace: option.namespace, projectKey: option.key }
        : { namespace: scope.namespace, projectKey: null },
    )
  }

  function move(index: number) {
    setHighlighted(index)
    listRef.current?.querySelector(`[data-row-index="${index}"]`)?.scrollIntoView({ block: 'nearest' })
  }

  function onSearchKeyDown(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      move(Math.min(highlighted + 1, flat.length - 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      move(Math.max(highlighted - 1, 0))
    } else if (e.key === 'Enter' && flat.length > 0) {
      e.preventDefault()
      pick(flat[Math.min(highlighted, flat.length - 1)])
    }
  }

  // A customer-only user has no All, so a scope with no project reads as the
  // generic switch prompt rather than "All projects".
  const emptyTriggerName = customerOnly ? t('scope.switchProject') : t('scope.allProjects')
  const triggerName = label ? (label.name ?? label.key) : emptyTriggerName
  // The current entry has the indigo background, as in the namespace list; the
  // keyboard highlight is gray so it can't be mistaken for it.
  const rowClass = (index: number, current: boolean) => {
    const highlight = index === highlighted
    const surface = current
      ? highlight
        ? 'bg-indigo-100 dark:bg-indigo-900/50 text-indigo-700 dark:text-indigo-300'
        : CURRENT_ROW_CLASS
      : `${OTHER_ROW_CLASS} ${highlight ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-100 dark:hover:bg-gray-700'}`
    return `${ROW_CLASS} ${surface}`
  }

  let rowIndex = showAll ? 1 : 0

  return (
    <div className="relative mb-1" ref={ref}>
      <button
        ref={triggerRef}
        type="button"
        data-testid="project-switcher-badge"
        onClick={toggle}
        aria-label={t('scope.switchProject')}
        aria-expanded={open}
        className={`group/proj w-full flex items-center gap-2.5 rounded-md text-sm font-semibold transition-colors ${
          showLabels ? 'px-3 py-2' : 'justify-center py-2'
        } text-gray-900 dark:text-gray-100 hover:bg-gray-100 dark:hover:bg-gray-800`}
      >
        {label ? (
          <ProjectKeyBadge size={showLabels ? 'nav' : 'icon'}>{label.key}</ProjectKeyBadge>
        ) : (
          <FolderKanban className="h-5 w-5 shrink-0" />
        )}
        {showLabels && label?.name != null && <span className="flex-1 truncate text-start">{label.name}</span>}
        {showLabels && label === null && <span className="flex-1 truncate text-start">{emptyTriggerName}</span>}
        {!showLabels && !open && (
          <span className="pointer-events-none absolute left-full ml-2 rounded bg-gray-900 px-2 py-1 text-xs whitespace-nowrap text-white opacity-0 transition-opacity group-hover/proj:opacity-100 dark:bg-gray-700 z-50">
            {triggerName}
          </span>
        )}
      </button>
      {open && (
        <div
          data-testid="scope-project-list"
          className={`absolute z-50 w-64 max-w-[calc(100vw-2rem)] bg-white/95 dark:bg-gray-800/95 sm:bg-white/40 sm:dark:bg-gray-800/40 backdrop-blur-sm rounded-md shadow-lg border border-gray-200 dark:border-gray-600 py-1 ${
            showLabels ? 'left-0 top-full mt-1' : 'left-full top-0 ml-2'
          }`}
        >
          <div className="px-2 pb-1">
            <input
              ref={inputRef}
              type="text"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value)
                setHighlighted(0)
              }}
              onKeyDown={onSearchKeyDown}
              placeholder={t('projects.switcher.search')}
              aria-label={t('projects.switcher.search')}
              className="block w-full rounded-md border border-gray-300 dark:border-gray-600 px-2.5 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:text-gray-100 dark:placeholder-gray-400"
            />
          </div>
          {/* The sidebar is sticky, so the page can't scroll the list's end
              into view: the list scrolls instead. */}
          <div ref={listRef} className="max-h-[40dvh] overflow-y-auto">
            {showAll && (
              <button
                type="button"
                data-row-index={0}
                onClick={() => pick(null)}
                onMouseEnter={() => setHighlighted(0)}
                className={rowClass(0, scope.projectKey === null)}
              >
                <FolderKanban className="h-4 w-4 shrink-0" />
                <span className="min-w-0 flex-1 font-medium truncate">{t('scope.allProjects')}</span>
                {scope.projectKey === null && (
                  <span className="text-xs text-indigo-600 dark:text-indigo-400 shrink-0">{t('common.current')}</span>
                )}
              </button>
            )}
            {groups.map((group) => (
              <div key={group.namespace}>
                {group.heading !== null && (
                  <div className="px-3 py-1.5 text-xs font-medium text-gray-400 dark:text-gray-500 uppercase tracking-wider">
                    {group.heading}
                  </div>
                )}
                {group.projects.map((option) => {
                  const index = rowIndex++
                  const current = option.key === scope.projectKey && option.namespace === scope.namespace
                  return (
                    <button
                      type="button"
                      key={`${option.namespace}/${option.key}`}
                      data-row-index={index}
                      onClick={() => pick(option)}
                      onMouseEnter={() => setHighlighted(index)}
                      className={rowClass(index, current)}
                    >
                      <ProjectKeyBadge size="icon">{option.key}</ProjectKeyBadge>
                      <span className="min-w-0 flex-1 font-medium truncate">{option.name}</span>
                      {current && (
                        <span className="text-xs text-indigo-600 dark:text-indigo-400 shrink-0">{t('common.current')}</span>
                      )}
                    </button>
                  )
                })}
              </div>
            ))}
            {groups.length === 0 && isPending && (
              <div className="flex justify-center py-3">
                <Spinner size="sm" />
              </div>
            )}
            {groups.length === 0 && !isPending && (
              <p className="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">{t('projects.noProjectsFound')}</p>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
