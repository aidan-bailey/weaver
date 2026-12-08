import { Component, lazy, Suspense, useMemo, useState, type ReactElement, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { Trans, useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryGraphSearch } from './MemoryGraphSearch'
import { useMemoryGraph } from '@/hooks/useMemories'
import { useResolvedTheme } from '@/hooks/useResolvedTheme'
import { getLocalizedError } from '@/utils/apiError'
import { sourceLabel } from '@/utils/memoryFacts'
import {
  entityFacts,
  factStatusLines,
  graphColors,
  visibleGraph,
  type FactStatusLine,
  type GraphFilters,
} from '@/utils/memoryGraph'
import type { Focus } from '@/utils/memoryGraphModel'
import type { MemoryFactSource, MemoryFile, MemoryGraphFact } from '@/utils/memoryTypes'

const MemoryGraphCanvas = lazy(() => import('./MemoryGraphCanvas'))

/**
 * Shows `fallback` instead of its children once they throw: a canvas chunk that fails to load (a
 * network blip, or an upgrade that removed the old hashed chunk while the tab was open) or a canvas
 * that throws. `web/src` has no error boundary, so without this the whole app would unmount.
 */
class CanvasBoundary extends Component<{ fallback: ReactNode; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    return this.state.failed ? this.props.fallback : this.props.children
  }
}

const SOURCE_LINK = 'font-mono text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'
const CHECKBOX = 'rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800'

/** A date the API sent in UTC, as a date (no time) in the user's timezone. */
const day = (iso: string) => new Date(iso).toLocaleDateString()

/** One status line under a fact. */
function StatusLine({ line, sourceHref }: { line: FactStatusLine; sourceHref: (src: MemoryFactSource) => string }) {
  const { t } = useTranslation()
  const link = (src: MemoryFactSource): ReactElement[] => [<Link key="by" to={sourceHref(src)} className={SOURCE_LINK} />]
  switch (line.kind) {
    case 'invalidSince':
      return (
        <p>
          <Trans
            i18nKey="memories.graph.invalidSince"
            values={{ date: day(line.date), label: sourceLabel(line.by, '') }}
            components={link(line.by)}
          />
        </p>
      )
    case 'contradictedBy':
      return (
        <p>
          <Trans i18nKey="memories.graph.contradictedBy" values={{ label: sourceLabel(line.by, '') }} components={link(line.by)} />
        </p>
      )
    case 'ended':
      return <p>{t('memories.graph.ended', { date: day(line.date) })}</p>
    case 'from':
      return <p>{t('memories.graph.from', { date: day(line.date) })}</p>
    case 'replacedBy':
      // Paragraphs, not a nested list, so each fact of an entity stays one list item.
      return (
        <div>
          <p className="font-medium">{t('memories.facts.replacedBy')}</p>
          {line.facts.map((r) => (
            <p key={r.id} className="pl-3 break-words">{r.fact}</p>
          ))}
        </div>
      )
    case 'older':
      return <p>{t('memories.graph.older')}</p>
  }
}

/** A fact in the detail panel: relation, text, source versions and status lines. */
function FactDetail({ fact, sourceHref }: { fact: MemoryGraphFact; sourceHref: (src: MemoryFactSource) => string }) {
  return (
    <div className="min-w-0 space-y-1">
      <p className="font-mono text-[11px] uppercase tracking-wide text-gray-500 dark:text-gray-400">{fact.relation}</p>
      <p className={`text-sm break-words ${fact.valid ? 'text-gray-900 dark:text-gray-100' : 'text-gray-500 dark:text-gray-400 line-through'}`}>{fact.fact}</p>
      {fact.sources.length > 0 && (
        <p className="flex flex-wrap items-center gap-x-2 text-xs">
          {fact.sources.map((src) => (
            <Link key={`${src.path}:${src.version_id}`} to={sourceHref(src)} className={SOURCE_LINK}>
              {sourceLabel(src, '')}
            </Link>
          ))}
        </p>
      )}
      <div className="space-y-0.5 text-xs text-gray-600 dark:text-gray-300">
        {factStatusLines(fact).map((line) => (
          <StatusLine key={line.kind} line={line} sourceHref={sourceHref} />
        ))}
      </div>
    </div>
  )
}

/**
 * The repository's memory graph: a toolbar of filters, a summary, the canvas, and a panel with the
 * selected fact or entity. The filters live in the page's address (`filters`, `onFiltersChange`).
 * It stays mounted while its query errors, showing the error in place of the canvas.
 */
export function MemoryGraphView({
  repoId,
  files,
  polling,
  filters,
  onFiltersChange,
  sourceHref,
}: {
  repoId: string
  files: MemoryFile[]
  polling: boolean
  filters: GraphFilters
  onFiltersChange: (f: GraphFilters) => void
  sourceHref: (src: MemoryFactSource) => string
}) {
  const { t } = useTranslation()
  const query = useMemoryGraph(repoId, true, polling)
  const colors = graphColors(useResolvedTheme())
  const [selected, setSelected] = useState<Focus>(null)
  // A new `seq` asks the canvas to move the camera to the entity just found.
  const [focusRequest, setFocusRequest] = useState<{ entityId: string; seq: number } | null>(null)
  const graph = query.data
  // Keyed on the filter values: the page builds a new `filters` object on every render.
  const { file, showInvalid, showOlder } = filters
  const visible = useMemo(
    () => (graph ? visibleGraph(graph, { file, showInvalid, showOlder }) : null),
    [graph, file, showInvalid, showOlder],
  )
  const paths = useMemo(() => files.map((f) => f.path).sort(), [files])

  const selectedFact = selected?.kind === 'fact' ? visible?.facts.find((f) => f.id === selected.id) : undefined
  const selectedEntity = selected?.kind === 'entity' ? visible?.entities.find((e) => e.id === selected.id) : undefined
  // A filter (or a refetch) that hides the selection clears it, so it doesn't come back later.
  if (selected && visible && !selectedFact && !selectedEntity) setSelected(null)

  // The detail panel and its hint show only beside a drawn graph, not beside an empty or no-match note.
  const drawn = !!visible && visible.facts.length > 0

  let canvas
  if (query.isPending) {
    canvas = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (!graph || !visible) {
    canvas = null
  } else if (graph.facts.length === 0) {
    canvas = <p className="py-8 text-center text-sm text-gray-500 dark:text-gray-400">{t('memories.graph.empty')}</p>
  } else if (visible.facts.length === 0) {
    canvas = <p className="py-8 text-center text-sm text-gray-500 dark:text-gray-400">{t('memories.graph.noMatch')}</p>
  } else {
    canvas = (
      <CanvasBoundary
        fallback={
          <div role="alert" className="flex flex-wrap items-center justify-center gap-2 py-12 text-sm text-red-700 dark:text-red-400">
            <span>{t('memories.graph.loadFailed')}</span>
            {/* A reload, not a new import(): the browser keeps a failed module import for the life of
                the page, and after an upgrade only the new page knows the new chunk's name. The
                filters are in the address, so nothing is lost. */}
            <Button size="sm" variant="secondary" onClick={() => window.location.reload()}>
              {t('memories.graph.retry')}
            </Button>
          </div>
        }
      >
        <Suspense
          fallback={
            <div className="flex items-center justify-center py-12">
              <Spinner />
            </div>
          }
        >
          <MemoryGraphCanvas
            graph={graph}
            visible={visible}
            colors={colors}
            selected={selected}
            fitKey={`${file}|${showInvalid}|${showOlder}`}
            focusRequest={focusRequest}
            label={t('memories.graph.canvasLabel')}
            onFactClick={(id) => setSelected({ kind: 'fact', id })}
            onEntityClick={(id) => setSelected({ kind: 'entity', id })}
            onBackgroundClick={() => setSelected(null)}
          />
        </Suspense>
      </CanvasBoundary>
    )
  }

  return (
    <div className="space-y-3 min-w-0">
      <div className="flex flex-wrap items-end gap-x-4 gap-y-2">
        <div className="w-full sm:w-64">
          <Select
            id="memory-graph-file"
            label={t('memories.graph.file')}
            value={filters.file}
            onChange={(e) => onFiltersChange({ ...filters, file: e.target.value })}
          >
            <option value="">{t('memories.graph.allFiles')}</option>
            {paths.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </Select>
        </div>
        <MemoryGraphSearch
          entities={visible?.entities ?? []}
          disabled={!drawn}
          onSelect={(id) => {
            setSelected({ kind: 'entity', id })
            setFocusRequest((prev) => ({ entityId: id, seq: (prev?.seq ?? 0) + 1 }))
          }}
        />
        <label className="flex items-center gap-2 py-2 text-sm text-gray-700 dark:text-gray-300 cursor-pointer">
          <input
            type="checkbox"
            checked={filters.showInvalid}
            onChange={(e) => onFiltersChange({ ...filters, showInvalid: e.target.checked })}
            className={CHECKBOX}
          />
          {t('memories.graph.showInvalid')}
        </label>
        <label className="flex items-center gap-2 py-2 text-sm text-gray-700 dark:text-gray-300 cursor-pointer">
          <input
            type="checkbox"
            checked={filters.showOlder}
            onChange={(e) => onFiltersChange({ ...filters, showOlder: e.target.checked })}
            className={CHECKBOX}
          />
          {t('memories.graph.showOlder')}
        </label>
      </div>
      {visible && (
        <p role="status" className="text-sm text-gray-600 dark:text-gray-300">
          {t('memories.graph.summary', {
            entities: t('memories.graph.entityCount', { count: visible.entities.length }),
            facts: t('memories.graph.factCount', { count: visible.facts.length }),
          })}
        </p>
      )}
      {graph?.extracting && (
        <p role="status" className="text-sm text-gray-500 dark:text-gray-400">
          {t('memories.graph.extracting')}
        </p>
      )}
      {query.isError && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-red-700 dark:text-red-400">
          <span>{getLocalizedError(query.error, t, 'memories.graph.loadFailed')}</span>
          <Button size="sm" variant="secondary" onClick={() => void query.refetch()}>
            {t('memories.graph.retry')}
          </Button>
        </div>
      )}
      <div className="flex flex-col md:flex-row gap-4 items-start">
        <div className="min-w-0 w-full flex-1 rounded-lg border border-gray-200 dark:border-gray-700">{canvas}</div>
        {drawn && (
          <aside
            aria-label={t('memories.graph.details')}
            className="w-full md:w-80 md:shrink-0 rounded-lg border border-gray-200 dark:border-gray-700 p-3 space-y-2 md:max-h-[60vh] md:overflow-y-auto"
          >
            {selectedFact ? (
              <FactDetail fact={selectedFact} sourceHref={sourceHref} />
            ) : selectedEntity && visible ? (
              <>
                <h4 className="text-sm font-semibold text-gray-900 dark:text-gray-100 break-words">{selectedEntity.name}</h4>
                <ul className="divide-y divide-gray-100 dark:divide-gray-800">
                  {entityFacts(visible, selectedEntity.id).map((f) => (
                    <li key={f.id} className="py-2">
                      <FactDetail fact={f} sourceHref={sourceHref} />
                    </li>
                  ))}
                </ul>
              </>
            ) : (
              <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.graph.hint')}</p>
            )}
          </aside>
        )}
      </div>
    </div>
  )
}
