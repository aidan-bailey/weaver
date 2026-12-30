import { lazy, Suspense, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { ChunkErrorBoundary } from '@/components/ui/ChunkErrorBoundary'
import { Spinner } from '@/components/ui/Spinner'
import { useCodeGraph } from '@/hooks/useCodeGraph'
import { useResolvedTheme } from '@/hooks/useResolvedTheme'
import { getLocalizedError, isClientError } from '@/utils/apiError'
import { codeGraphPath, groupCanvas, groupsCanvas, readGraphAddress, type GraphAddress } from '@/utils/codeGraph'
import { graphColors } from '@/utils/memoryGraph'
import type { CanvasGraph, Focus } from '@/utils/memoryGraphModel'
import { CodeGraphFind } from './CodeGraphFind'
import { CodeGraphState } from './CodeGraphState'
import { CodeGraphSummary } from './CodeGraphSummary'
import { CodeGroupPanel } from './CodeGroupPanel'
import { CodeNodePanel } from './CodeNodePanel'

const MemoryGraphCanvas = lazy(() => import('@/components/repositories/memories/MemoryGraphCanvas'))

/** The canvas's own height, for what stands in its place, so that nothing moves when it comes. */
const CANVAS_HEIGHT = 'h-[60dvh] min-h-80'

/** Asks the camera to go to a node; a new object asks again. */
interface GoTo {
  id: string
}

function Centred({ children }: { children: ReactNode }) {
  return <div className="flex h-full items-center justify-center p-4">{children}</div>
}

function LoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-red-700 dark:text-red-400">
      <span>{getLocalizedError(error, t, 'codeGraph.loadFailed')}</span>
      <Button size="sm" variant="secondary" onClick={onRetry}>
        {t('codeGraph.retry')}
      </Button>
    </div>
  )
}

/**
 * The canvas with one graph; another graph gets another `Drawing`, by its key. The camera goes to
 * the selected dot when `openAtSelected` and the drawing opens, and later to each new `goTo`.
 *
 * The canvas takes a request it was mounted with for one already served, so both are made in
 * effects here: this component's effects run after the canvas is mounted, chunk and all.
 */
function Drawing({
  graph,
  selectedId,
  openAtSelected = false,
  goTo = null,
  label,
  arrowheads,
  onSelect,
  onBackgroundClick,
}: {
  graph: CanvasGraph
  selectedId: string
  openAtSelected?: boolean
  goTo?: GoTo | null
  label: string
  arrowheads: boolean
  onSelect: (id: string) => void
  onBackgroundClick: () => void
}) {
  const colors = graphColors(useResolvedTheme())
  const selected = useMemo<Focus>(() => (selectedId ? { kind: 'entity', id: selectedId } : null), [selectedId])
  const [request, setRequest] = useState<{ entityId: string; seq: number } | null>(null)
  const goingTo = useRef<GoTo | null>(openAtSelected && selectedId ? { id: selectedId } : null)
  // One from before this drawing opened is not for it.
  const lastGoTo = useRef(goTo)
  useEffect(() => {
    if (goTo !== lastGoTo.current) goingTo.current = lastGoTo.current = goTo
    const target = goingTo.current
    if (!target) return
    goingTo.current = null
    setRequest((r) => ({ entityId: target.id, seq: (r?.seq ?? 0) + 1 }))
  }, [goTo])

  return (
    <MemoryGraphCanvas
      graph={graph}
      visible={graph}
      colors={colors}
      selected={selected}
      fitKey=""
      focusRequest={request}
      label={label}
      arrowheads={arrowheads}
      fillStage
      onEntityClick={onSelect}
      onFactClick={() => {}}
      onBackgroundClick={onBackgroundClick}
    />
  )
}

/**
 * The code graph: Find, a summary, the drawing and a panel with the group or node the address
 * names. What is shown follows from the address and the API's answers alone, so a reload, Back and
 * a shared link give the same view; only where the camera was sent is state.
 *
 * It stays mounted while a query is in error, and changes only what it draws.
 */
export function CodeGraphView({ repoId, base }: { repoId: string; base: string }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const address = readGraphAddress(params)
  const { outline, group, node, groupId, gone } = useCodeGraph(repoId, address)
  const [goTo, setGoTo] = useState<GoTo | null>(null)

  // On the lists they are made of: an answer that brings only another head commit keeps those as they are.
  const { groups, group_links } = outline.data ?? {}
  const allGroups = useMemo(() => (groups && group_links ? groupsCanvas({ groups, group_links }) : null), [groups, group_links])
  const { nodes, links } = group.data ?? {}
  const oneGroup = useMemo(() => (nodes && links ? groupCanvas({ nodes, links }) : null), [nodes, links])

  if (!outline.data || !allGroups || isClientError(outline.error)) {
    if (outline.error) return <CodeGraphState error={outline.error} onRetry={() => void outline.refetch()} />
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  const { counts } = outline.data
  if (counts.files + counts.functions + counts.definitions === 0) {
    return (
      <div className="space-y-3">
        <p className="py-8 text-center text-sm text-gray-500 dark:text-gray-400">{t('codeGraph.empty')}</p>
        <CodeGraphSummary outline={outline.data} drawing={null} />
      </div>
    )
  }

  const go = (to: Partial<GraphAddress>) => {
    const path = codeGraphPath(base, to)
    // Where the page is already is no new entry in the history.
    if (path !== codeGraphPath(base, address)) navigate(path)
  }
  const draw = address.draw && !gone
  // The API finds a group by its name too, so the answer has the ID.
  const shownGroup = group.data?.group.id ?? groupId
  const nodeId = gone ? '' : address.node

  const spinner = <Centred><Spinner /></Centred>

  let drawing: ReactNode
  if (!draw) {
    drawing = (
      <Drawing
        graph={allGroups}
        selectedId={gone ? '' : shownGroup}
        label={t('codeGraph.canvasGroups')}
        arrowheads={false}
        onSelect={(id) => go({ group: id })}
        onBackgroundClick={() => go({})}
      />
    )
  } else if (oneGroup && group.data) {
    const { id, name } = group.data.group
    drawing = (
      <Drawing
        graph={oneGroup}
        selectedId={nodeId}
        openAtSelected
        goTo={goTo}
        label={t('codeGraph.canvasGroup', { name })}
        arrowheads
        onSelect={(member) => go({ group: id, node: member, draw })}
        onBackgroundClick={() => go({ group: id, draw })}
      />
    )
  } else if (group.error) {
    drawing = <Centred><LoadError error={group.error} onRetry={() => void group.refetch()} /></Centred>
  } else {
    drawing = spinner
  }

  let panel: ReactNode
  if (nodeId !== '') {
    if (node.data) panel = <CodeNodePanel key={node.data.node.id} answer={node.data} base={base} draw={draw} />
    else if (node.error) panel = <LoadError error={node.error} onRetry={() => void node.refetch()} />
    else panel = spinner
  } else if (groupId !== '' && !gone) {
    if (group.data) panel = <CodeGroupPanel key={group.data.group.id} answer={group.data} base={base} draw={draw} />
    // Where the group would be drawn, the error stands there.
    else if (group.error) panel = !draw && <LoadError error={group.error} onRetry={() => void group.refetch()} />
    else panel = spinner
  } else {
    panel = <p className="text-sm text-gray-500 dark:text-gray-400">{t('codeGraph.hintGroups')}</p>
  }

  return (
    <div className="min-w-0 space-y-3">
      <CodeGraphFind
        repoId={repoId}
        builtAt={outline.data.built_at}
        onSelect={(found) => {
          setGoTo({ id: found.id })
          go({ group: found.group.id, node: found.id, draw: true })
        }}
      />
      <CodeGraphSummary
        outline={outline.data}
        drawing={
          draw
            ? null
            : {
                smallGroups: outline.data.groups.length - allGroups.entities.length,
                weakerLinks: allGroups.facts.length < outline.data.group_links.length,
              }
        }
      />
      {gone && (
        <p role="status" className="text-sm text-amber-700 dark:text-amber-400">
          {t('codeGraph.gone')}
        </p>
      )}
      {outline.error != null && <LoadError error={outline.error} onRetry={() => void outline.refetch()} />}
      {/* By the room the page has: beside the app's sidebar a tablet has too little for two columns. */}
      <div className="@container">
        <div className="flex flex-col items-start gap-4 @3xl:flex-row">
          <div className="w-full min-w-0 flex-1 rounded-lg border border-gray-200 dark:border-gray-700">
            <div className={CANVAS_HEIGHT}>
              <ChunkErrorBoundary
                key={draw ? `group:${shownGroup}` : 'groups'}
                message={t('codeGraph.loadFailed')}
                retryLabel={t('codeGraph.retry')}
              >
                <Suspense fallback={spinner}>{drawing}</Suspense>
              </ChunkErrorBoundary>
            </div>
          </div>
          {/* As high as the drawing's box, borders and all, whatever it holds: nothing moves when it fills. */}
          <aside
            aria-label={t('codeGraph.details')}
            className="flex w-full flex-col gap-3 rounded-lg border border-gray-200 p-3 dark:border-gray-700 @3xl:h-[calc(60dvh+2px)] @3xl:min-h-[calc(20rem+2px)] @3xl:w-80 @3xl:shrink-0 @3xl:overflow-y-auto @3xl:overscroll-contain"
          >
            {panel}
          </aside>
        </div>
      </div>
    </div>
  )
}
