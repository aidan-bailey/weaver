import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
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
import { LG_MEDIA_QUERY, XL_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { useServerLogList } from '@/hooks/useServerLogs'
import { getLocalizedError } from '@/utils/apiError'
import { localTimeFormatter } from '@/utils/localTime'
import {
  formatLogDuration,
  logItemPath,
  logSummary,
  mergeServerLogParams,
  serverLogFilterFromParams,
} from '@/utils/serverLogs'

const ENTRY_PARAM = 'entry'
/** Halves a cell's padding from sm up (the class is on the header cell, the cell and the column alike). */
const TIGHT = 'sm:px-3!'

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
  const isLg = useMediaQuery(LG_MEDIA_QUERY)
  const isXl = useMediaQuery(XL_MEDIA_QUERY)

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
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.delete(ENTRY_PARAM)
        return next
      },
      { replace: true },
    )
  }

  const list = useServerLogList(scope, filter, { live })
  const entries = list.data?.pages.flatMap((page) => page.data) ?? []
  const activeRowIndex = entryId ? entries.findIndex((e) => e.id === entryId) : -1

  const formatTime = localTimeFormatter(i18n.language)
  // `DataTable` is table-fixed, so each width below comes out of the one flexible column, What. The cells keep
  // 0.75rem of padding a side (`TIGHT`) instead of 1.5rem, which would leave the narrow columns no room, and the
  // widths sum to 41rem: with the sidebar open at 1280px What keeps about 18rem. The open entry's panel stands
  // beside the table from lg up and takes 24rem of its room, so then the table keeps only Time, What and Result
  // (13rem + 5rem) and the panel holds the rest. Kind shows from xl up.
  const compact = !!entryId && isLg

  function actorText(entry: ServerLogEntry): string {
    const byKey = entry.actor_type === 'agent_session' || entry.actor_type === 'assistant'
    if (byKey && entry.key_name) return entry.key_name
    return entry.user_email || entry.key_name || t(`logs.actor.${entry.actor_type}`)
  }

  function resultText(entry: ServerLogEntry): string {
    return entry.kind === 'api' && entry.status ? String(entry.status) : t(`logs.outcome.${entry.outcome}`)
  }

  const columns: Column<ServerLogEntry>[] = [
    {
      key: 'time',
      header: t('logs.column.time'),
      className: `w-52 ${TIGHT}`,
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
            <span className="truncate">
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
  const shownColumns = columns.filter((c) => {
    if (compact) return c.key === 'time' || c.key === 'what' || c.key === 'result'
    return c.key !== 'kind' || isXl
  })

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
            <Button variant="secondary" disabled={list.isFetchingNextPage} onClick={() => list.fetchNextPage()}>
              {t('common.loadMore')}
            </Button>
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-4">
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
        showNamespaceFilter={showNamespaceFilter}
        search={search}
        onSearchChange={setSearch}
      />
      <div className="flex flex-col gap-4 lg:flex-row">
        <div className="min-w-0 flex-1">{renderBody()}</div>
        {entryId && <ServerLogDetailPanel scope={scope} entryId={entryId} onClose={closeEntry} onFilter={updateFilter} />}
      </div>
    </div>
  )
}
