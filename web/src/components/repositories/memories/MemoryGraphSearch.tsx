import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { searchEntities } from '@/utils/memoryGraphModel'
import type { MemoryGraphEntity } from '@/utils/memoryTypes'

const MAX_RESULTS = 10

/**
 * A combobox that finds one of `entities` by name (the matches are computed here, on every
 * keystroke: the list is in memory). Choosing a match fills the input with its name, closes the list
 * and calls `onSelect` with the entity's ID. Arrow keys move the highlight, Enter chooses the
 * highlighted match (the first when none is highlighted) and Escape or a click outside closes.
 */
export function MemoryGraphSearch({
  entities,
  disabled,
  onSelect,
}: {
  entities: MemoryGraphEntity[]
  disabled: boolean
  onSelect: (entityId: string) => void
}) {
  const { t } = useTranslation()
  const inputId = useId()
  const listId = useId()
  const [query, setQuery] = useState('')
  const [open, setOpen] = useState(false)
  const [highlight, setHighlight] = useState(-1)
  const ref = useRef<HTMLDivElement>(null)
  const listRef = useRef<HTMLUListElement>(null)

  const results = useMemo(() => searchEntities(entities, query, MAX_RESULTS), [entities, query])
  const searching = query.trim() !== ''
  const expanded = open && !disabled && searching
  // A highlight left over from a longer result list points past its end.
  const active = highlight < results.length ? highlight : -1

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

  const choose = (entity: MemoryGraphEntity) => {
    setQuery(entity.name)
    setOpen(false)
    setHighlight(-1)
    onSelect(entity.id)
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
        setHighlight(active < results.length - 1 ? active + 1 : 0)
        break
      case 'ArrowUp':
        e.preventDefault()
        setHighlight(active > 0 ? active - 1 : results.length - 1)
        break
      case 'Enter':
        e.preventDefault()
        choose(results[active >= 0 ? active : 0])
        break
    }
  }

  return (
    <div ref={ref} className="relative w-full sm:w-64">
      <label htmlFor={inputId} className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
        {t('memories.graph.find')}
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
        placeholder={t('memories.graph.findPlaceholder')}
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          setHighlight(-1)
          setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={onKeyDown}
        className="block w-full rounded-md border border-gray-300 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:border-gray-600 dark:text-gray-100 disabled:opacity-50 disabled:cursor-not-allowed"
      />
      {expanded && (
        <div className="absolute z-20 mt-1 w-full rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800">
          {results.length > 0 ? (
            <ul ref={listRef} id={listId} role="listbox" aria-label={t('memories.graph.find')} className="max-h-60 overflow-auto py-1">
              {results.map((entity, i) => (
                <li key={entity.id} role="none">
                  <button
                    type="button"
                    role="option"
                    id={`${listId}-${i}`}
                    aria-selected={i === active}
                    tabIndex={-1}
                    // Keeps the focus in the input, so choosing doesn't blur and reopen it.
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setHighlight(i)}
                    onClick={() => choose(entity)}
                    className={`block w-full break-words px-3 py-2 text-start text-sm text-gray-700 dark:text-gray-300 ${
                      i === active ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-700'
                    }`}
                  >
                    {entity.name}
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p role="status" className="px-3 py-3 text-sm text-gray-400 dark:text-gray-500">{t('memories.graph.noEntityMatch')}</p>
          )}
        </div>
      )}
    </div>
  )
}
