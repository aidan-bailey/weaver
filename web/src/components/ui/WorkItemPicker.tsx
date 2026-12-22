import { useState, useRef, useEffect, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { unifiedSearch } from '@/api/search'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDebounce } from '@/hooks/useDebounce'
import { Spinner } from '@/components/ui/Spinner'
import { linkableWorkItems } from '@/utils/workItemSearch'

/** Searches work items in every project of the active namespace, or in `projectKey` alone. */
interface WorkItemPickerProps {
  /** The current item's display ID, left out of the results. */
  excludeDisplayId?: string
  value: string
  onChange: (value: string) => void
  onSelect: (displayId: string) => void
  placeholder?: string
  /** Searches only this project of the active namespace. */
  projectKey?: string
  /** The input's accessible name. */
  label?: string
}

export function WorkItemPicker({
  excludeDisplayId,
  value,
  onChange,
  onSelect,
  placeholder,
  projectKey,
  label,
}: WorkItemPickerProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [highlightIndex, setHighlightIndex] = useState(-1)
  const ref = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLUListElement>(null)

  const { activeNamespace } = useNamespaceContext()
  const debouncedSearch = useDebounce(value, 300).trim()
  // A project key without its namespace could resolve to another namespace's project.
  const shouldSearch = open && debouncedSearch.length >= 2 && (!projectKey || !!activeNamespace)

  const { data, isFetching } = useQuery({
    queryKey: ['work-item-picker-search', activeNamespace?.slug ?? 'default', projectKey ?? '', debouncedSearch],
    queryFn: ({ signal }) =>
      unifiedSearch(debouncedSearch, {
        entityTypes: ['work_item'],
        limit: 10,
        project: projectKey,
        namespace: projectKey ? activeNamespace?.slug : undefined,
        signal,
      }),
    enabled: shouldSearch,
  })

  const items = useMemo(
    () =>
      shouldSearch && data
        ? linkableWorkItems(data.fts.results ?? [], {
            namespace: activeNamespace?.slug,
            exclude: new Set(excludeDisplayId ? [excludeDisplayId] : []),
          })
        : [],
    [shouldSearch, data, activeNamespace?.slug, excludeDisplayId],
  )

  // A highlight left over from a longer result list points past its end.
  const activeIndex = highlightIndex < items.length ? highlightIndex : -1

  // Scroll highlighted item into view
  useEffect(() => {
    if (highlightIndex < 0 || !listRef.current) return
    const el = listRef.current.children[highlightIndex] as HTMLElement | undefined
    el?.scrollIntoView({ block: 'nearest' })
  }, [highlightIndex])

  // Close on click outside
  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  function handleKeyDown(e: React.KeyboardEvent) {
    if (!open || items.length === 0) return

    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        setHighlightIndex((i) => (i < items.length - 1 ? i + 1 : 0))
        break
      case 'ArrowUp':
        e.preventDefault()
        setHighlightIndex((i) => (i > 0 ? i - 1 : items.length - 1))
        break
      case 'Enter':
        e.preventDefault()
        if (activeIndex >= 0) {
          onSelect(items[activeIndex].displayId)
          setOpen(false)
        }
        break
      case 'Escape':
        setOpen(false)
        break
    }
  }

  return (
    <div ref={ref} className="relative">
      <input
        ref={inputRef}
        className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-100 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
        placeholder={placeholder ?? t('workItemPicker.searchPlaceholder')}
        aria-label={label}
        value={value}
        onChange={(e) => {
          onChange(e.target.value)
          setHighlightIndex(-1)
          if (!open) setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={handleKeyDown}
      />

      {open && value.length >= 2 && (
        <div className="absolute z-20 mt-1 w-full bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-600 rounded-md shadow-lg">
          {isFetching ? (
            <div className="flex items-center justify-center py-3">
              <Spinner size="sm" />
            </div>
          ) : items.length > 0 ? (
            <ul ref={listRef} className="max-h-48 overflow-auto py-1" role="listbox">
              {items.map((item, idx) => (
                <li key={item.id} role="option" aria-selected={idx === activeIndex}>
                  <button
                    type="button"
                    // The focus stays in the input, not on an option that is about to go.
                    onMouseDown={(e) => e.preventDefault()}
                    className={`w-full text-left px-3 py-2 text-sm ${idx === activeIndex ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-700'}`}
                    onClick={() => {
                      onSelect(item.displayId)
                      setOpen(false)
                    }}
                    onMouseEnter={() => setHighlightIndex(idx)}
                  >
                    <span className="font-mono font-medium text-indigo-600 dark:text-indigo-400">
                      {item.displayId}
                    </span>
                    <span className="ml-2 text-gray-700 dark:text-gray-300 truncate">
                      {item.title}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <div className="px-3 py-3 text-sm text-gray-400 dark:text-gray-500">
              {t('workItemPicker.noItems')}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
