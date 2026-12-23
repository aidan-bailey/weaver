import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Spinner } from '@/components/ui/Spinner'
import { IssueStateBadge } from '@/components/issues/IssueBits'
import type { GitHubIssue, IssueRepo } from '@/api/githubIssues'
import { useDebounce } from '@/hooks/useDebounce'
import { useIssueList } from '@/hooks/useGitHubIssues'
import { getLocalizedError } from '@/utils/apiError'
import { issueRef } from '@/utils/githubIssues'

interface IssuePickerProps {
  projectKey: string
  /** The repositories the references are worked out against (see `issueRef`). */
  repositories: IssueRepo[]
  /** IDs of issues left out of the results. */
  exclude: Set<string>
  onSelect: (issue: GitHubIssue) => void
}

/** Searches the project's issues, open and closed, by number or title, and picks one. */
export function IssuePicker({ projectKey, repositories, exclude, onSelect }: IssuePickerProps) {
  const { t } = useTranslation()
  const listId = useId()
  const [value, setValue] = useState('')
  const [open, setOpen] = useState(false)
  const [highlightIndex, setHighlightIndex] = useState(-1)
  const ref = useRef<HTMLDivElement>(null)
  const listRef = useRef<HTMLUListElement>(null)

  const typed = value.trim()
  const q = useDebounce(value, 300).trim()
  const search = useIssueList(projectKey, { state: 'all', q }, { enabled: open && q !== '' })
  // Until the search for what is typed has answered, there is nothing to show or to pick.
  const pending = typed !== q || search.isFetching
  const issues = pending ? [] : (search.data?.pages[0]?.data ?? []).filter((issue) => !exclude.has(issue.id)).slice(0, 10)
  const shown = open && typed !== ''

  // A highlight left over from a longer result list points past its end.
  const activeIndex = highlightIndex < issues.length ? highlightIndex : -1

  useEffect(() => {
    if (highlightIndex < 0 || !listRef.current) return
    const el = listRef.current.children[highlightIndex] as HTMLElement | undefined
    el?.scrollIntoView({ block: 'nearest' })
  }, [highlightIndex])

  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  function pick(issue: GitHubIssue) {
    setValue('')
    setOpen(false)
    setHighlightIndex(-1)
    onSelect(issue)
  }

  function handleKeyDown(e: React.KeyboardEvent) {
    if (!shown) return
    if (e.key === 'Escape') {
      setOpen(false)
      return
    }
    if (issues.length === 0) return
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setHighlightIndex(activeIndex < issues.length - 1 ? activeIndex + 1 : 0)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setHighlightIndex(activeIndex > 0 ? activeIndex - 1 : issues.length - 1)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (activeIndex >= 0) pick(issues[activeIndex])
    }
  }

  function renderResults() {
    if (pending) {
      return (
        <div className="flex items-center justify-center py-3">
          <Spinner size="sm" />
        </div>
      )
    }
    if (search.error) {
      return (
        <p role="alert" className="px-3 py-3 text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(search.error, t, 'issues.loadFailed')}
        </p>
      )
    }
    if (issues.length === 0) {
      return <p className="px-3 py-3 text-sm text-gray-500 dark:text-gray-400">{t('issues.link.noMatch')}</p>
    }
    return (
      <ul ref={listRef} id={listId} role="listbox" className="max-h-48 overflow-auto overscroll-contain py-1">
        {issues.map((issue, idx) => (
          <li key={issue.id} id={`${listId}-${idx}`} role="option" aria-selected={idx === activeIndex}>
            <button
              type="button"
              // The focus stays in the input, not on an option that is about to go.
              onMouseDown={(e) => e.preventDefault()}
              className={`flex w-full items-center gap-2 px-3 py-2 text-start text-sm ${idx === activeIndex ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-700'}`}
              onClick={() => pick(issue)}
              onMouseEnter={() => setHighlightIndex(idx)}
            >
              <span className="shrink-0 font-mono font-medium text-indigo-600 dark:text-indigo-400">
                {issueRef(issue, repositories)}
              </span>
              <span className="min-w-0 flex-1 truncate text-gray-700 dark:text-gray-300">{issue.title}</span>
              <IssueStateBadge issue={issue} />
            </button>
          </li>
        ))}
      </ul>
    )
  }

  return (
    <div ref={ref} className="relative">
      <input
        type="text"
        role="combobox"
        aria-label={t('issues.link.search')}
        aria-expanded={shown && issues.length > 0}
        aria-controls={shown && issues.length > 0 ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={shown && activeIndex >= 0 ? `${listId}-${activeIndex}` : undefined}
        placeholder={t('issues.link.search')}
        value={value}
        onChange={(e) => {
          setValue(e.target.value)
          setHighlightIndex(-1)
          setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={handleKeyDown}
        className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-100 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
      />
      {shown && (
        <div className="absolute z-20 mt-1 w-full rounded-md border border-gray-200 dark:border-gray-600 bg-white dark:bg-gray-800 shadow-lg">
          {renderResults()}
        </div>
      )}
    </div>
  )
}
