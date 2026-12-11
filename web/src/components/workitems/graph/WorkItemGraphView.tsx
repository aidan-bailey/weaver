import { lazy, Suspense, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import type { UseQueryResult } from '@tanstack/react-query'
import type { AgentSession } from '@/api/agentSessions'
import type { TFunction } from 'i18next'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { TransitionWarningsBanner } from '@/components/workitems/TransitionWarningsBanner'
import { Button } from '@/components/ui/Button'
import { ChunkErrorBoundary } from '@/components/ui/ChunkErrorBoundary'
import { Spinner } from '@/components/ui/Spinner'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { StartAgentModal } from '@/components/agent/StartAgentModal'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import { useGraphItemMove } from '@/hooks/useGraphItemMove'
import { useResolvedTheme } from '@/hooks/useResolvedTheme'
import { paneNamespace } from '@/utils/agentDock'
import { agentStateLines } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import type { Point } from '@/utils/memoryGraphModel'
import {
  buildWorkItemGraph,
  findGraphNodes,
  graphViewState,
  nodeLinks,
  type GraphNode,
  type NodeLinks,
  type WorkItemGraph,
} from '@/utils/workItemGraph'
import { AGENT_MARKS, agentMarkImage, marksByNode, nodeAgents, type NodeAgent } from '@/utils/workItemGraphAgents'
import type { GraphData, GraphItem } from '@/utils/workItemGraphData'
import { agentInk, fadeColor, priorityMark, workItemGraphColors, type WorkItemGraphColors } from '@/utils/workItemGraphPaint'
import { BlockedChip, GraphSelectionCard } from './GraphSelectionCard'

const WorkItemGraphCanvas = lazy(() => import('./WorkItemGraphCanvas'))

const CHECKBOX = 'rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800'
const NOTE = 'py-8 text-center text-sm text-gray-500 dark:text-gray-400'

/** The most matches the Find list shows. */
const FIND_LIMIT = 8
/** The most display IDs a tooltip section lists before it says how many more there are. */
const TOOLTIP_IDS = 5

export interface WorkItemGraphViewProps {
  query: UseQueryResult<GraphData<GraphItem>>
  /** Identifies one load: a new value mounts the canvas afresh, which lays out once; the same value merges a refetch in place. */
  layoutKey: string
  /** The namespace of items that carry none of their own (the project page's). */
  namespaceSlug: string
  /**
   * The items' agent sessions by work item ID, empty while loom is off or the list failed. They are joined
   * to the graph here, beside it: a change restyles its nodes and never lays the graph out again.
   */
  agentSessions: ReadonlyMap<string, AgentSession>
  onOpen: (node: GraphNode, newTab: boolean) => void
  /** The item page's address, for the selection card's Open item link. */
  hrefFor: (node: GraphNode) => string
  /**
   * From `lg` up, take the room the parent leaves (a flex column, as `GRAPH_PAGE_CLASS` makes it)
   * and let the canvas fill it, instead of the canvas's 60% of the window. Below `lg` nothing changes.
   */
  fill?: boolean
}

/** The root of a page whose graph fills the window from `lg` up; the view must be a direct child. */
export const GRAPH_PAGE_CLASS = 'space-y-4 lg:flex lg:h-(--app-fill-h) lg:flex-col'

/** The hovered node, where to put its tooltip and which side of that point the tooltip hangs on. */
interface Hover {
  layoutKey: string
  node: GraphNode
  point: Point
  left: boolean
  above: boolean
}

/**
 * A combobox that finds one of the graph's nodes (hidden unlinked ones included) by display ID or
 * title. Arrow keys move the highlight, Enter chooses the highlighted match (the first when none is
 * highlighted) and Escape or a click outside closes. Choosing a match clears the field.
 */
function GraphFind({ graph, onChoose }: { graph: WorkItemGraph; onChoose: (node: GraphNode) => void }) {
  const { t } = useTranslation()
  const inputId = useId()
  const listId = useId()
  const [query, setQuery] = useState('')
  const [open, setOpen] = useState(false)
  const [highlight, setHighlight] = useState(-1)
  const ref = useRef<HTMLDivElement>(null)

  const results = useMemo(() => findGraphNodes(graph, query, FIND_LIMIT), [graph, query])
  const expanded = open && query.trim() !== ''
  // A highlight left over from a longer result list points past its end.
  const active = highlight < results.length ? highlight : -1

  useEffect(() => {
    if (!open) return
    const onMouseDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onMouseDown)
    return () => document.removeEventListener('mousedown', onMouseDown)
  }, [open])

  const choose = (node: GraphNode) => {
    setQuery('')
    setOpen(false)
    setHighlight(-1)
    onChoose(node)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') {
      // Closing the list handles the key, so the view's Escape keeps the selection.
      if (expanded) e.preventDefault()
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
        {t('workitems.graph.find')}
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
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          setHighlight(-1)
          setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={onKeyDown}
        className="block w-full rounded-md border border-gray-300 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:border-gray-600 dark:text-gray-100"
      />
      {expanded && (
        <div className="absolute z-20 mt-1 w-full rounded-md border border-gray-200 bg-white shadow-lg dark:border-gray-600 dark:bg-gray-800">
          {results.length > 0 ? (
            <ul id={listId} role="listbox" aria-label={t('workitems.graph.find')} className="max-h-60 overflow-auto py-1">
              {results.map((node, i) => (
                <li key={node.id} role="none">
                  <button
                    type="button"
                    role="option"
                    id={`${listId}-${i}`}
                    aria-selected={i === active}
                    tabIndex={-1}
                    // Keeps the focus in the input, so choosing doesn't blur and reopen it.
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setHighlight(i)}
                    onClick={() => choose(node)}
                    className={`block w-full break-words px-3 py-2 text-left text-sm text-gray-700 dark:text-gray-300 ${
                      i === active ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-700'
                    }`}
                  >
                    <span className="font-mono text-xs text-gray-500 dark:text-gray-400">{node.displayId}</span> {node.title}
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p role="status" className="px-3 py-3 text-sm text-gray-400 dark:text-gray-500">
              {t('workitems.graph.findNoMatch')}
            </p>
          )}
        </div>
      )}
    </div>
  )
}

/** One legend entry: a swatch and its name. */
function LegendItem({ swatch, children }: { swatch: ReactNode; children: ReactNode }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      {swatch}
      <span>{children}</span>
    </span>
  )
}

const DOT = 'inline-block h-3 w-3 shrink-0 rounded-full'
/** A priority mark as a legend swatch, as wide as a dot. */
const GLYPH = 'inline-block w-3 shrink-0 text-center font-bold leading-none'

/** A short line in a legend: solid or dashed, with an arrowhead or without. */
function LineSwatch({ color, dashed, arrow }: { color: string; dashed?: boolean; arrow?: boolean }) {
  return (
    <svg width="24" height="8" viewBox="0 0 24 8" aria-hidden="true" className="shrink-0">
      <line x1="0" y1="4" x2={arrow ? 18 : 24} y2="4" stroke={color} strokeWidth="2" strokeDasharray={dashed ? '4 3' : undefined} />
      {arrow && <path d="M24 4 L16 0.5 L16 7.5 Z" fill={color} />}
    </svg>
  )
}

/**
 * What a node's fill, ring, halo and agent mark, and a line's style, mean. Sits over a corner of the
 * canvas. The agent marks show only while loom is on (`showAgents`): the canvas draws none otherwise.
 */
function Legend({ colors, showAgents }: { colors: WorkItemGraphColors; showAgents: boolean }) {
  const { t } = useTranslation()
  const fills: { key: string; color: string }[] = [
    { key: 'todo', color: colors.todo },
    { key: 'in_progress', color: colors.inProgress },
    // The canvas always draws done and cancelled nodes faded.
    { key: 'done', color: fadeColor(colors, colors.done) },
    { key: 'cancelled', color: fadeColor(colors, colors.cancelled) },
  ]
  const ring = (color: string) => ({ boxShadow: `inset 0 0 0 2px ${color}` })
  return (
    <div
      data-testid="work-item-graph-legend"
      className="pointer-events-none absolute bottom-2 left-2 right-2 flex flex-wrap gap-x-3 gap-y-1 rounded-md bg-white/85 px-2 py-1 text-xs text-gray-700 dark:bg-gray-900/85 dark:text-gray-300 sm:right-auto sm:max-w-md"
    >
      {fills.map((f) => (
        <LegendItem key={f.key} swatch={<span className={DOT} style={{ background: f.color }} />}>
          {t(`global.categories.${f.key}`)}
        </LegendItem>
      ))}
      <LegendItem swatch={<span className={DOT} style={ring(colors.canStart)} />}>{t('workitems.graph.legend.canStart')}</LegendItem>
      <LegendItem swatch={<span className={DOT} style={ring(colors.blocked)} />}>{t('workitems.graph.legend.blocked')}</LegendItem>
      <LegendItem
        swatch={<span className={DOT} style={{ background: colors.todo, boxShadow: `0 0 0 1px ${colors.background}, 0 0 0 3px ${colors.halo}` }} />}
      >
        {t('workitems.graph.legend.readyToClose')}
      </LegendItem>
      <LegendItem swatch={<span className={DOT} style={{ background: fadeColor(colors, colors.todo) }} />}>
        {t('workitems.graph.legend.standIn')}
      </LegendItem>
      <LegendItem swatch={<span className={GLYPH}>{priorityMark('critical')}</span>}>{t('workitems.priorities.critical')}</LegendItem>
      <LegendItem swatch={<span className={GLYPH}>{priorityMark('high')}</span>}>{t('workitems.priorities.high')}</LegendItem>
      {showAgents &&
        AGENT_MARKS.map((mark) => (
          <LegendItem
            key={mark}
            swatch={
              <span className={DOT} style={{ background: colors.inProgress }}>
                <img alt="" src={agentMarkImage(mark, agentInk(colors.inProgress, mark === 'stalled'))} className="h-full w-full" />
              </span>
            }
          >
            {t(`workitems.graph.legend.agent.${mark}`)}
          </LegendItem>
        ))}
      <LegendItem swatch={<LineSwatch color={colors.subItemEdge} />}>{t('workitems.graph.legend.subItem')}</LegendItem>
      <LegendItem swatch={<LineSwatch color={colors.blocksEdge} arrow />}>{t('workitems.graph.legend.blocks')}</LegendItem>
      <LegendItem swatch={<LineSwatch color={colors.relatedEdge} dashed />}>{t('workitems.graph.legend.related')}</LegendItem>
    </div>
  )
}

const NO_AGENTS: ReadonlyMap<string, NodeAgent> = new Map()

const LINK_SECTIONS = ['parent', 'subItems', 'blockedBy', 'blocks', 'relatesTo', 'duplicates', 'duplicatedBy', 'causedBy', 'causes'] as const

/** The nodes a tooltip lists under a heading: the parent alone, or a list. */
function sectionNodes(links: NodeLinks, key: (typeof LINK_SECTIONS)[number]): GraphNode[] {
  if (key === 'parent') return links.parent ? [links.parent] : []
  return links[key]
}

/** The `{{completed}} of {{total}} done` line for a rollup, or null when it is unset or empty. */
function progressLine(t: TFunction, rollup: GraphNode['subItems']): string | null {
  if (!rollup || rollup.total <= 0) return null
  return t('workitems.graph.progress', { completed: rollup.completed, total: rollup.total })
}

/**
 * The hovered node's tooltip: its identity, state, its agent's state (as the List's agent indicator
 * words it) and neighbours by kind. It never takes the pointer.
 */
function NodeTooltip({ hover, graph, agent }: { hover: Hover; graph: WorkItemGraph; agent: NodeAgent | undefined }) {
  const { t } = useTranslation()
  const { node, point } = hover
  const links = useMemo(() => nodeLinks(graph, node.id), [graph, node.id])
  const status = t(`workitems.statuses.${node.status}`, { defaultValue: node.status })
  // PriorityBadge's label, as text: the tooltip takes no pointer, so the badge's own tooltip can't show.
  const priority = node.priority ? t(`workitems.priorities.${node.priority}`, { defaultValue: node.priority }) : null
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 max-w-xs space-y-1 rounded bg-gray-900 px-2.5 py-2 text-xs text-white shadow-lg dark:bg-gray-700"
      style={{
        left: point.x,
        top: point.y,
        transform: `translate(${hover.left ? 'calc(-100% - 14px)' : '14px'}, ${hover.above ? 'calc(-100% - 14px)' : '14px'})`,
      }}
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="font-mono font-semibold">{node.displayId}</span>
        <span className="text-gray-300">{status}</span>
        {priority && <span className="text-gray-300">{priority}</span>}
        {node.blocked && <BlockedChip />}
      </div>
      {agent && (
        <div data-testid="work-item-graph-tooltip-agent">
          {agentStateLines(agent.session, t).map((line, i) => (
            <div key={i} className={i > 0 ? 'text-gray-300' : undefined}>
              {line}
            </div>
          ))}
        </div>
      )}
      <div className="break-words">{node.title}</div>
      {LINK_SECTIONS.map((key) => {
        const nodes = sectionNodes(links, key)
        if (nodes.length === 0) return null
        const progress = key === 'parent' ? progressLine(t, links.parent?.subItems ?? null) : key === 'subItems' ? progressLine(t, node.subItems) : null
        const rest = nodes.length - TOOLTIP_IDS
        return (
          <div key={key}>
            <span className="font-medium text-gray-300">{t(`workitems.graph.links.${key}`)}</span>{' '}
            <span className="font-mono">{nodes.slice(0, TOOLTIP_IDS).map((n) => n.displayId).join(', ')}</span>
            {rest > 0 && <span className="text-gray-300"> {t('workitems.graph.more', { count: rest })}</span>}
            {progress && <div className="text-gray-300">{progress}</div>}
          </div>
        )
      })}
    </div>
  )
}

/**
 * The Graph view of work items: a toolbar (Find, the unlinked toggle, Fit), the canvas with its
 * legend and hover tooltip, and a note instead of the canvas while there is nothing to draw. A click
 * on a node, or a Find, selects it until Escape, a click on the empty canvas, or the node going away.
 * The component stays mounted while its query is in error, and says so in place: an error over a
 * drawn graph shows above it, and the graph stays.
 */
export function WorkItemGraphView({
  query,
  layoutKey,
  namespaceSlug,
  agentSessions,
  onOpen,
  hrefFor,
  fill = false,
}: WorkItemGraphViewProps) {
  const { t, i18n } = useTranslation()
  const move = useGraphItemMove()
  const { showItem, showAgent } = useDockActions()
  const { activeNamespace } = useNamespaceContext()
  // The item whose Start agent dialog is open. The view owns the dialog, so it outlives the card
  // that opened it: a refresh that drops the item takes the card away, not a dialog being filled in.
  const [starting, setStarting] = useState<GraphNode | null>(null)
  const theme = useResolvedTheme()
  const colors = useMemo(() => workItemGraphColors(theme), [theme])
  const data = query.data
  const graph = useMemo(() => (data ? buildWorkItemGraph(data, { namespaceSlug }) : null), [data, namespaceSlug])
  const agents = useMemo(() => (graph ? nodeAgents(graph, agentSessions) : NO_AGENTS), [graph, agentSessions])
  const marks = useMemo(() => marksByNode(agents), [agents])
  const { enabled: loomEnabled } = useLoomSettings()
  // Off on every mount: the unlinked items are laid out with the rest and shown on request.
  const [showUnlinked, setShowUnlinked] = useState(false)
  // A Find request, with the load it was made for: a canvas mounted by a later load never serves it.
  const [focusRequest, setFocusRequest] = useState<{ nodeId: string; seq: number; layoutKey: string } | null>(null)
  const focusSeq = useRef(0)
  const [fitSeq, setFitSeq] = useState(0)
  const [hover, setHover] = useState<Hover | null>(null)
  // The selected node, with the load it was made in.
  const [selection, setSelection] = useState<{ layoutKey: string; id: string } | null>(null)
  // Where the canvas last drew the selected node; written synchronously by the canvas, never state.
  const selectedAtRef = useRef<{ point: Point; radius: number } | null>(null)
  const stageRef = useRef<HTMLDivElement>(null)
  // The selection's ring and card, moved by `placeSelection` on every camera frame without a render.
  const anchorRef = useRef<HTMLDivElement | null>(null)

  // The stage's and the card's sizes, measured only when they change (`measureSelection`), so a
  // camera frame does arithmetic and style writes and never forces a layout.
  const sizesRef = useRef({ stageW: 0, stageH: 0, cardW: 0, cardH: 0 })

  /**
   * Puts the anchor on the selected node's point, its card hung toward the stage's middle, and shifts
   * the card back inside the stage where the stage is too small for it to hang clear of the node.
   * Called on every camera frame: it reads refs and the cached sizes and writes styles, never a layout.
   */
  const placeSelection = useCallback(() => {
    const el = anchorRef.current
    const at = selectedAtRef.current
    if (!el) return
    if (!at) {
      el.style.display = 'none'
      return
    }
    const { stageW, stageH, cardW, cardH } = sizesRef.current
    const left = at.point.x > stageW / 2
    const above = at.point.y > stageH / 2
    const off = at.radius + 10
    el.dataset.left = String(left)
    el.dataset.above = String(above)
    // The ring sits 3 px outside the node's edge; the card's corner is radius + 10 px from its centre on each axis.
    el.style.setProperty('--sel-d', `${2 * (at.radius + 3)}px`)
    el.style.setProperty('--sel-off', `${off}px`)
    el.style.transform = `translate(${at.point.x}px, ${at.point.y}px)`
    el.style.display = ''
    const x = left ? at.point.x - off - cardW : at.point.x + off
    const y = above ? at.point.y - off - cardH : at.point.y + off
    el.style.setProperty('--sel-dx', `${Math.max(0, Math.min(x, stageW - cardW)) - x}px`)
    el.style.setProperty('--sel-dy', `${Math.max(0, Math.min(y, stageH - cardH)) - y}px`)
  }, [])

  /**
   * Measures the stage and the card, caps the card at the stage's height (it scrolls inside past
   * that), and places it again. Runs from a ResizeObserver: on a new selection, a resize, and a change
   * of the card's content (its menu opens, a move starts), never per camera frame.
   */
  const measureSelection = useCallback(() => {
    const el = anchorRef.current
    const stage = stageRef.current
    if (!el || !stage) return
    el.style.setProperty('--sel-max-h', `${stage.clientHeight}px`)
    const card = el.querySelector<HTMLElement>('[role="group"]')
    sizesRef.current = {
      stageW: stage.clientWidth,
      stageH: stage.clientHeight,
      cardW: card?.offsetWidth ?? 0,
      cardH: card?.offsetHeight ?? 0,
    }
    placeSelection()
  }, [placeSelection])

  /** Selects a node (a click or Find) and shows it in the dock; clearing the selection leaves the dock alone. */
  const select = (node: GraphNode) => {
    setSelection({ layoutKey, id: node.id })
    showItem({ namespace: node.namespaceSlug, projectKey: node.projectKey, itemNumber: node.itemNumber })
  }

  // The selected node as the graph holds it now: none after a new load, once a refresh drops the
  // item, or while it is unlinked and the unlinked items are hidden.
  const selectionNode = selection && selection.layoutKey === layoutKey ? graph?.nodes.get(selection.id) : undefined
  const selectedNode = selectionNode && (showUnlinked || !graph?.unlinked.has(selectionNode.id)) ? selectionNode : null
  const hasSelection = selectedNode !== null

  useEffect(() => {
    if (selection && !selectedNode) setSelection(null)
  }, [selection, selectedNode])

  // The stage and the card change size with no camera frame (a resize, the card's menu opening, a move
  // starting): measure them again then. An observer reports each element once when it starts.
  const selectedId = selectedNode?.id
  // A layout effect: the observer starts before the first paint, so its first report places a new card
  // before it shows.
  useLayoutEffect(() => {
    const stage = stageRef.current
    const card = selectedId ? anchorRef.current?.querySelector('[role="group"]') : null
    if (!stage || !card) return
    const observer = new ResizeObserver(() => measureSelection())
    observer.observe(stage)
    observer.observe(card)
    return () => observer.disconnect()
  }, [selectedId, measureSelection])

  useEffect(() => {
    if (!hasSelection) return
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      // Escape in a text field (a filter box) is the field's.
      const target = e.target
      if (target instanceof HTMLElement && (target.isContentEditable || target.matches('input, textarea, select'))) return
      // An open dialog or menu takes the key for itself.
      if (document.querySelector('[role="dialog"], [role="menu"]')) return
      setSelection(null)
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [hasSelection])

  const state = graphViewState({ graph, isError: query.isError, showUnlinked })
  const toolbar = graph !== null && (state === 'graph' || state === 'nothingLinked')

  let body: ReactNode = null
  if (state === 'loading') {
    body = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (state === 'error') {
    body = (
      <div role="alert" className="py-8 text-center text-sm text-red-700 dark:text-red-400">
        {getLocalizedError(query.error, t, 'workitems.graph.loadError')}
      </div>
    )
  } else if (state === 'empty') {
    body = <p className={NOTE}>{t('workitems.empty')}</p>
  } else if (state === 'nothingLinked') {
    body = (
      <div className={`${NOTE} space-y-3`}>
        <p>{t('workitems.graph.nothingLinked')}</p>
        <Button size="sm" variant="secondary" onClick={() => setShowUnlinked(true)}>
          {t('workitems.graph.showUnlinkedButton')}
        </Button>
      </div>
    )
  } else if (graph) {
    // The tooltip shows the node as the graph holds it now, so a refresh that changes or removes
    // the hovered item updates or clears it while the pointer is still.
    const shown = hover && hover.layoutKey === layoutKey ? hover : null
    const shownNode = shown ? graph.nodes.get(shown.node.id) : undefined
    body = (
      // Clips the selection card to the canvas without making the stage a scroller (`clip`, not `hidden`):
      // nothing, a focused menu entry included, can scroll the canvas out of its box.
      <div ref={stageRef} className={fill ? 'relative overflow-clip lg:min-h-0 lg:flex-1' : 'relative overflow-clip'}>
        <ChunkErrorBoundary message={t('workitems.graph.loadFailed')} retryLabel={t('workitems.graph.retry')}>
          <Suspense
            fallback={
              <div className="flex items-center justify-center py-12">
                <Spinner />
              </div>
            }
          >
            <WorkItemGraphCanvas
              key={layoutKey}
              graph={graph}
              colors={colors}
              showUnlinked={showUnlinked}
              focusRequest={focusRequest?.layoutKey === layoutKey ? focusRequest : null}
              fitSeq={fitSeq}
              fill={fill}
              agentMarks={marks}
              label={t('workitems.graph.canvasLabel')}
              onHover={(h) => {
                if (!h) {
                  setHover(null)
                  return
                }
                // Hang the tooltip toward the middle of the canvas, so it stays inside it.
                const stage = stageRef.current
                setHover({
                  layoutKey,
                  ...h,
                  left: !!stage && h.point.x > stage.clientWidth / 2,
                  above: !!stage && h.point.y > stage.clientHeight / 2,
                })
              }}
              onOpen={onOpen}
              selectedId={selectedNode?.id ?? null}
              onSelect={(node) => (node ? select(node) : setSelection(null))}
              onSelectedMove={(at) => {
                // Every camera frame, and with null while nothing is selected: refs and DOM writes only.
                selectedAtRef.current = at
                placeSelection()
              }}
            />
            <Legend colors={colors} showAgents={loomEnabled} />
          </Suspense>
        </ChunkErrorBoundary>
        {selectedNode && (
          <div
            ref={(el) => {
              anchorRef.current = el
              placeSelection()
            }}
            data-testid="work-item-graph-selection"
            className="group/sel absolute left-0 top-0"
            style={{ display: 'none' }}
          >
            <div
              data-testid="work-item-graph-ring"
              className="pointer-events-none absolute h-(--sel-d) w-(--sel-d) -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-indigo-500"
            />
            <GraphSelectionCard
              key={selectedNode.id}
              node={selectedNode}
              graph={graph}
              href={hrefFor(selectedNode)}
              move={move}
              agent={agents.get(selectedNode.id)}
              onOpen={() => onOpen(selectedNode, false)}
              onStartAgent={() => setStarting(selectedNode)}
              onClose={() => setSelection(null)}
            />
          </div>
        )}
        {shown && shownNode && shownNode.id !== selectedNode?.id && <NodeTooltip hover={{ ...shown, node: shownNode }} graph={graph} agent={agents.get(shownNode.id)} />}
      </div>
    )
  }

  return (
    <div className={fill ? 'space-y-3 min-w-0 lg:flex lg:min-h-0 lg:flex-1 lg:flex-col' : 'space-y-3 min-w-0'}>
      {data?.truncated && (
        <p role="status" className="text-sm text-amber-700 dark:text-amber-400">
          {t('workitems.graph.capped', {
            shown: data.items.length.toLocaleString(i18n.language),
            total: data.total.toLocaleString(i18n.language),
          })}
        </p>
      )}
      {move.dialog}
      {starting && (
        <StartAgentModal
          key={starting.id}
          projectKey={starting.projectKey}
          itemNumber={starting.itemNumber}
          namespace={paneNamespace(starting.namespaceSlug, activeNamespace?.slug)}
          displayId={starting.displayId}
          onClose={() => setStarting(null)}
          onStarted={() => {
            setStarting(null)
            showAgent({ namespace: starting.namespaceSlug, projectKey: starting.projectKey, itemNumber: starting.itemNumber })
          }}
        />
      )}
      {move.error !== undefined && (
        <div
          role="alert"
          className="flex items-center justify-between gap-2 rounded-md border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/30 px-3 py-2 text-sm text-red-700 dark:text-red-300"
        >
          {/* Named, as a warning is: the failed item need not be the one selected now. */}
          <span>{`${move.error.displayId}: ${getLocalizedError(move.error.cause, t, 'workitems.detail.updateError')}`}</span>
          <button
            type="button"
            onClick={move.dismissError}
            aria-label={t('common.close')}
            className="text-red-500 hover:text-red-700 dark:text-red-400 dark:hover:text-red-200 shrink-0"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      )}
      <TransitionWarningsBanner messages={move.warnings} onDismiss={move.dismissWarnings} />
      {query.isError && graph && (
        <div role="alert" className="text-sm text-red-700 dark:text-red-400">
          {getLocalizedError(query.error, t, 'workitems.graph.loadError')}
        </div>
      )}
      {toolbar && (
        <div className="flex flex-wrap items-end gap-x-4 gap-y-2">
          <GraphFind
            graph={graph}
            onChoose={(node) => {
              if (graph.unlinked.has(node.id)) setShowUnlinked(true)
              select(node)
              focusSeq.current += 1
              setFocusRequest({ nodeId: node.id, seq: focusSeq.current, layoutKey })
            }}
          />
          <label className="flex cursor-pointer items-center gap-2 py-2 text-sm text-gray-700 dark:text-gray-300">
            <input type="checkbox" checked={showUnlinked} onChange={(e) => {
                setShowUnlinked(e.target.checked)
                // A canvas mounted again by the toggle must not serve an old Find request.
                if (!e.target.checked) setFocusRequest(null)
              }} className={CHECKBOX} />
            {t('workitems.graph.showUnlinked', { count: graph.unlinked.size })}
          </label>
          <Button size="sm" variant="secondary" onClick={() => setFitSeq((n) => n + 1)} className="mb-1.5">
            {t('workitems.graph.fit')}
          </Button>
        </div>
      )}
      <div
        className={
          fill
            ? 'min-w-0 rounded-lg border border-gray-200 dark:border-gray-700 lg:flex lg:min-h-0 lg:flex-1 lg:flex-col'
            : 'min-w-0 rounded-lg border border-gray-200 dark:border-gray-700'
        }
      >
        {body}
      </div>
    </div>
  )
}
