import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'

/** One row of a `GraphSearchBox`: the thing's name, and a second, quieter line when it has a `detail`. */
export interface GraphSearchResult {
  id: string
  name: string
  detail?: string
}

/**
 * The combobox a graph view finds one thing with. The caller holds the typed `query` and gives the
 * `results` for it; while `pending` their answer is on its way, so the results of an older query stay
 * and `emptyText` waits. Choosing a result sets the text to its name, closes the list and calls
 * `onSelect`. Arrow keys move the highlight, Enter chooses the highlighted result (with none
 * highlighted the first, unless `pending`) and Escape or a click outside closes.
 */
export function GraphSearchBox({
  label,
  placeholder,
  emptyText,
  disabled = false,
  query,
  onQueryChange,
  results,
  pending = false,
  onSelect,
}: {
  label: string
  placeholder: string
  emptyText: string
  disabled?: boolean
  query: string
  onQueryChange: (query: string) => void
  results: GraphSearchResult[]
  pending?: boolean
  onSelect: (result: GraphSearchResult) => void
}) {
  const inputId = useId()
  const listId = useId()
  const [open, setOpen] = useState(false)
  // The highlighted result's ID, not its row: new results can arrive under a highlight.
  const [highlight, setHighlight] = useState<string | null>(null)
  const ref = useRef<HTMLDivElement>(null)
  const listRef = useRef<HTMLUListElement>(null)

  const active = results.findIndex((r) => r.id === highlight)
  // A highlight whose result left the list goes with it, so it doesn't come back with the result.
  if (highlight !== null && active < 0) setHighlight(null)
  const searching = query.trim() !== ''
  // While the first answer is on its way there is no box: neither an empty list nor `emptyText`.
  const expanded = open && !disabled && searching && (results.length > 0 || !pending)

  useEffect(() => {
    if (active < 0) return
    ;(listRef.current?.children[active] as HTMLElement | undefined)?.scrollIntoView({ block: 'nearest' })
  }, [active])

  useEffect(() => {
    if (!open) return
    const onMouseDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onMouseDown)
    return () => document.removeEventListener('mousedown', onMouseDown)
  }, [open])

  const choose = (result: GraphSearchResult) => {
    onQueryChange(result.name)
    setOpen(false)
    setHighlight(null)
    onSelect(result)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') {
      setOpen(false)
      return
    }
    if (!expanded || results.length === 0) return
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        setHighlight(results[active < results.length - 1 ? active + 1 : 0].id)
        break
      case 'ArrowUp':
        e.preventDefault()
        setHighlight(results[active > 0 ? active - 1 : results.length - 1].id)
        break
      case 'Enter':
        e.preventDefault()
        if (active >= 0) choose(results[active])
        // A pending list answers an older query, so its first result may be nothing like this one.
        else if (!pending) choose(results[0])
        break
    }
  }

  return (
    <div ref={ref} className="relative w-full sm:w-64">
      <label htmlFor={inputId} className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
        {label}
      </label>
      <input
        id={inputId}
        type="text"
        role="combobox"
        aria-expanded={expanded && results.length > 0}
        aria-controls={expanded && results.length > 0 ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={active >= 0 ? `${listId}-${active}` : undefined}
        autoComplete="off"
        disabled={disabled}
        placeholder={placeholder}
        value={query}
        onChange={(e) => {
          onQueryChange(e.target.value)
          setHighlight(null)
          setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={onKeyDown}
        className="block w-full rounded-md border border-gray-300 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:border-gray-600 dark:text-gray-100 disabled:opacity-50 disabled:cursor-not-allowed"
      />
      {expanded && (
        <div className="absolute z-20 mt-1 w-full rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800">
          {results.length > 0 ? (
            <ul ref={listRef} id={listId} role="listbox" aria-label={label} className="max-h-60 overflow-auto overscroll-contain py-1">
              {results.map((result, i) => (
                <li key={result.id} role="none">
                  <button
                    type="button"
                    role="option"
                    id={`${listId}-${i}`}
                    aria-selected={i === active}
                    tabIndex={-1}
                    // Keeps the focus in the input, so choosing doesn't blur and reopen it.
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setHighlight(result.id)}
                    onClick={() => choose(result)}
                    className={`block w-full break-words px-3 py-2 text-start text-sm text-gray-700 dark:text-gray-300 ${
                      i === active ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-700'
                    }`}
                  >
                    {result.detail ? (
                      // Blocks, so a screen reader reads two phrases and not one word.
                      <>
                        <span className="block">{result.name}</span>
                        <span className="block text-xs text-gray-500 dark:text-gray-400">{result.detail}</span>
                      </>
                    ) : (
                      result.name
                    )}
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p role="status" className="px-3 py-3 text-sm text-gray-400 dark:text-gray-500">{emptyText}</p>
          )}
        </div>
      )}
    </div>
  )
}
