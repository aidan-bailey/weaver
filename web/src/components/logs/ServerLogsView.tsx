import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { ServerLogEntry, ServerLogFilter, ServerLogScope } from '@/api/serverLogs'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { Spinner } from '@/components/ui/Spinner'
import { Toggle } from '@/components/ui/Toggle'
import { ServerLogDetailPanel } from '@/components/logs/ServerLogDetailPanel'
import { ServerLogFilters } from '@/components/logs/ServerLogFilters'
import { useDebounce } from '@/hooks/useDebounce'
import { XL_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { useServerLog, useServerLogList } from '@/hooks/useServerLogs'
import { getLocalizedError } from '@/utils/apiError'
import { localTimeFormatter } from '@/utils/localTime'
import {
  formatLogDuration,
  logColumnLayout,
  logItemPath,
  logSummary,
  mergeServerLogParams,
  serverLogFilterFromParams,
  shouldScrollToPanel,
  type PanelScroll,
} from '@/utils/serverLogs'

const ENTRY_PARAM = 'entry'
/** Halves a cell's padding from sm up (the class is on the header cell, the cell and the column alike). */
const TIGHT = 'sm:px-3!'

/**
 * Scrolls `el` to the top of the window and then below the page's pinned title row. The window's scroll padding
 * covers only the top bar, so `scrollIntoView` alone leaves the element's top under a `sticky-page-header`, whose
 * height differs from page to page: measure it once the page has scrolled and it is stuck.
 */
function scrollBelowStickyHeader(el: Element) {
  el.scrollIntoView({ block: 'start' })
  let stuckBottom = 0
  for (const header of document.querySelectorAll('.sticky-page-header')) {
    if (getComputedStyle(header).position === 'sticky') stuckBottom = Math.max(stuckBottom, header.getBoundingClientRect().bottom)
  }
  const hidden = stuckBottom + 8 - el.getBoundingClientRect().top
  if (hidden > 0) window.scrollBy(0, -hidden)
}

interface ServerLogsViewProps {
  scope: ServerLogScope
  /** The system page narrows by namespace; a namespace's own page is already narrowed. */
  showNamespaceFilter?: boolean
}

/** The server log: filters, a table of entries and, beside it, the open entry in full. The URL holds the filters and the open entry. */
export function ServerLogsView({ scope, showNamespaceFilter = false }: ServerLogsViewProps) {
  const { t, i18n } = useTranslation()
  const [params, setParams] = useSearchParams()
  const filter = useMemo(() => serverLogFilterFromParams(params), [params])
  const entryId = params.get(ENTRY_PARAM) ?? undefined
  const [live, setLive] = useState(false)
  // The entry's panel stands beside the table from xl up and under it below.
  const panelBeside = useMediaQuery(XL_MEDIA_QUERY)
  const tableBoxRef = useRef<HTMLDivElement>(null)
  const panelBoxRef = useRef<HTMLDivElement>(null)
  // The room the table has, which the columns follow: it depends on the sidebar, the page around the view and the panel.
  const [tableWidth, setTableWidth] = useState<number | undefined>()
  // The widths are in rem, which the font-size preference scales: read the page's rem with the width.
  const [remPx, setRemPx] = useState(16)
  useLayoutEffect(() => {
    const box = tableBoxRef.current
    if (!box) return
    const measure = (width: number) => {
      setTableWidth(width)
      setRemPx(parseFloat(getComputedStyle(document.documentElement).fontSize) || 16)
    }
    measure(box.getBoundingClientRect().width)
    const observer = new ResizeObserver(([entry]) => measure(entry.contentRect.width))
    observer.observe(box)
    return () => observer.disconnect()
  }, [])

  // A filter write replaces the owned params, the open entry among them, and keeps the rest (a page's `tab`).
  const updateFilter = useCallback(
    (patch: Partial<ServerLogFilter>) => {
      setParams((prev) => mergeServerLogParams(prev, { ...serverLogFilterFromParams(prev), ...patch }), { replace: true })
    },
    [setParams],
  )

  const [search, setSearch] = useState(filter.q ?? '')
  const debouncedSearch = useDebounce(search, 300)
  // The debounced search box writes the q param, and a q that changes from outside (a link to this page)
  // rewrites the box. `knownQ` is the q both sides have accounted for, so neither echoes the other.
  const knownQ = useRef(filter.q ?? '')
  useEffect(() => {
    const q = debouncedSearch.trim()
    if (q === knownQ.current) return
    knownQ.current = q
    updateFilter({ q: q || undefined })
  }, [debouncedSearch, updateFilter])
  useEffect(() => {
    const q = filter.q ?? ''
    if (q === knownQ.current) return
    knownQ.current = q
    setSearch(q)
  }, [filter.q])

  function openEntry(id: string) {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.set(ENTRY_PARAM, id)
        return next
      },
      { replace: true },
    )
  }

  function closeEntry() {
    // Under the table, the panel's removal would leave the page where the panel was, below the list: bring the row back.
    const row = panelBeside ? null : tableBoxRef.current?.querySelector('tr[data-active="true"]')
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.delete(ENTRY_PARAM)
        return next
      },
      { replace: true },
    )
    if (row) requestAnimationFrame(() => row.scrollIntoView({ block: 'nearest' }))
  }

  const list = useServerLogList(scope, filter, { live })
  // The rows of the previous filter stay up (dimmed and inert, out of reach of the mouse, the keyboard and assistive tech) while the new list loads: they are not this list's, so nothing scrolls to or opens from them.
  const listStale = list.isPlaceholderData
  const entries = list.data?.pages.flatMap((page) => page.data) ?? []
  const activeRowIndex = entryId ? entries.findIndex((e) => e.id === entryId) : -1

  const formatTime = localTimeFormatter(i18n.language)
  // `DataTable` is table-fixed, so every fixed width comes out of the one flexible column, What. The cells keep
  // 0.75rem of padding a side (`TIGHT`) instead of 1.5rem, which leaves the narrow columns room. The fixed widths
  // are Time 13rem, Kind 5rem, Actor 12rem, Result 5rem and Took 6rem (41rem with all five). The table shows
  // only the columns that leave What 10rem at the width it has (`logColumnLayout`: Kind goes first, then Took,
  // then Actor), and below that Time narrows to 7rem and wraps onto two lines. The open entry's panel stands
  // beside the table from xl up and takes 24rem of its room (so the table shows Time, What and Result, plus
  // Actor where the page around it leaves room), and under the table below that. At 1280px with the sidebar
  // open What is about 12.9rem with the panel closed and the page at full width (948px at a 17.6px rem).

  function actorText(entry: ServerLogEntry): string {
    const byKey = entry.actor_type === 'agent_session' || entry.actor_type === 'assistant'
    if (byKey && entry.key_name) return entry.key_name
    return entry.user_email || entry.key_name || t(`logs.actor.${entry.actor_type}`)
  }

  function resultText(entry: ServerLogEntry): string {
    return entry.kind === 'api' && entry.status ? String(entry.status) : t(`logs.outcome.${entry.outcome}`)
  }

  const layout = logColumnLayout(tableWidth, remPx)
  const columns: Column<ServerLogEntry>[] = [
    {
      key: 'time',
      header: t('logs.column.time'),
      className: `${layout.narrowTime ? 'w-28' : 'w-52'} ${TIGHT}`,
      render: (e) => <span className="block whitespace-normal">{formatTime(e.time)}</span>,
    },
    {
      key: 'kind',
      header: t('logs.column.kind'),
      className: `w-20 ${TIGHT}`,
      render: (e) => <span className="block truncate">{t(`logs.kind.${e.kind}`)}</span>,
    },
    {
      key: 'actor',
      header: t('logs.column.actor'),
      className: `w-48 ${TIGHT}`,
      render: (e) => <span className="block truncate">{actorText(e)}</span>,
    },
    {
      key: 'what',
      header: t('logs.column.what'),
      className: TIGHT,
      render: (e) => {
        const itemLink = logItemPath(e)
        return (
          <div className="flex items-center gap-1.5">
            {/* Wraps below sm, where the table has no room to spare; DataTable's nowrap cell needs whitespace-normal here. */}
            <span className="min-w-0 whitespace-normal break-words sm:truncate">
              {logSummary(e)}
              {(e.attempt ?? 0) > 1 && ` (${t('logs.attempt', { count: e.attempt })})`}
            </span>
            {itemLink && (
              <Link
                to={itemLink}
                onClick={(ev) => ev.stopPropagation()}
                className="shrink-0 font-medium text-indigo-600 hover:text-indigo-800 dark:text-indigo-400 dark:hover:text-indigo-300"
              >
                {e.item_display_id}
              </Link>
            )}
          </div>
        )
      },
    },
    {
      key: 'result',
      header: t('logs.column.result'),
      className: `w-20 ${TIGHT}`,
      render: (e) => <span className={e.outcome === 'error' ? 'text-red-600 dark:text-red-400' : ''}>{resultText(e)}</span>,
    },
    { key: 'took', header: t('logs.column.took'), className: `w-24 ${TIGHT}`, render: (e) => formatLogDuration(e.duration_ms) },
  ]
  const shownColumns = columns.filter((c) => (layout.columns as string[]).includes(c.key))

  // Under the table the panel opens out of sight, so bring it into view once per entry, when the list and the entry
  // have loaded (an address with `entry` opens it before the rows exist, and they push it down; a panel that is
  // still loading is short, and would leave most of itself below the window). The rows change height as the
  // columns settle, so a layout change in the first 2 s scrolls to the panel again, unless the user has scrolled
  // since: then the page is theirs (`shouldScrollToPanel`).
  // The panel reads the same entry query, so this adds no request; it tells when the panel has its full height.
  const entryPending = useServerLog(scope, entryId).isPending && !!entryId
  const scrolled = useRef<PanelScroll | undefined>(undefined)
  useEffect(() => {
    if (!entryId) scrolled.current = undefined
  }, [entryId])
  useEffect(() => {
    const markMoved = () => {
      if (scrolled.current) scrolled.current.moved = true
    }
    // A script's scroll fires none of these; the user's wheel, finger and keys do.
    const events = ['wheel', 'touchmove', 'keydown'] as const
    for (const name of events) window.addEventListener(name, markMoved, { passive: true })
    return () => {
      for (const name of events) window.removeEventListener(name, markMoved)
    }
  }, [])
  useEffect(() => {
    const now = Date.now()
    if (!shouldScrollToPanel({ entryId, panelBeside, pending: list.isPending || listStale || entryPending, scrolled: scrolled.current, now })) return
    if (scrolled.current?.id !== entryId) scrolled.current = { id: entryId!, at: now, moved: false }
    // A frame later, so it comes after the table's own scroll to the open row (which would otherwise win).
    const frame = requestAnimationFrame(() => {
      const panel = panelBoxRef.current?.firstElementChild
      if (panel) scrollBelowStickyHeader(panel)
    })
    return () => cancelAnimationFrame(frame)
  }, [entryId, panelBeside, list.isPending, listStale, entryPending, tableWidth, layout.narrowTime, layout.columns.length])

  function renderBody() {
    if (list.isPending) {
      return (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      )
    }
    const listError = list.error ? (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(list.error, t, 'logs.loadError')}
      </p>
    ) : null
    if (entries.length === 0) {
      return (
        listError ?? (
          <div className="rounded-lg border border-dashed border-gray-300 p-6 text-center dark:border-gray-600">
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('logs.empty')}</p>
          </div>
        )
      )
    }
    // A failed refetch or "Load more" keeps the loaded rows, and the button to try again.
    return (
      <div className="space-y-2">
        {listError}
        <DataTable
          columns={shownColumns}
          data={entries}
          onRowClick={(entry) => openEntry(entry.id)}
          activeRowIndex={activeRowIndex}
          alwaysShowHeader
        />
        {list.hasNextPage && !live && (
          <div className="flex justify-center pt-2">
            <Button variant="secondary" disabled={list.isFetchingNextPage || listStale} onClick={() => list.fetchNextPage()}>
              {t('common.loadMore')}
            </Button>
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h3 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('logs.title')}</h3>
        <div className="flex items-center gap-2">
          <span className="text-sm text-gray-600 dark:text-gray-300" aria-hidden="true">
            {t('logs.autoRefresh')}
          </span>
          <Toggle enabled={live} onChange={setLive} label={t('logs.autoRefresh')} />
        </div>
      </div>
      <ServerLogFilters
        filter={filter}
        onChange={updateFilter}
        entries={entries}
        showNamespaceFilter={showNamespaceFilter}
        search={search}
        onSearchChange={setSearch}
      />
      <div className="flex flex-col gap-4 xl:flex-row">
        <div
          ref={tableBoxRef}
          aria-busy={listStale || undefined}
          inert={listStale || undefined}
          className={`min-w-0 flex-1 transition-opacity ${listStale ? 'pointer-events-none opacity-50' : ''}`}
        >
          {renderBody()}
        </div>
        {/* `contents` keeps the panel a direct child of the flex row (it sticks within the row), and gives a ref to scroll it into view. */}
        <div ref={panelBoxRef} className="contents">
          {entryId && <ServerLogDetailPanel scope={scope} entryId={entryId} onClose={closeEntry} onFilter={updateFilter} />}
        </div>
      </div>
    </div>
  )
}
