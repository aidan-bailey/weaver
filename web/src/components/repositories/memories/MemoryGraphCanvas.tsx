// The memory graph drawn by Sigma.js (WebGL2) over a Graphology graph. This module is the only one
// that imports `sigma`, `graphology` and `@sigma/utils`, and the Graph view loads it with
// React.lazy, so none of them reach the main bundle. ForceAtlas2 runs in the layout worker; this
// module imports only types from the layout module, so ForceAtlas2 stays out of this chunk too.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MultiDirectedGraph } from 'graphology'
import Sigma from 'sigma'
import { extremityArrow, layerDashed, layerPlain, pathCurved, pathLine, pathLoop } from 'sigma/rendering'
import { fitViewportToNodes } from '@sigma/utils'
import { Spinner } from '@/components/ui/Spinner'
import type { GraphColors, VisibleGraph } from '@/utils/memoryGraph'
import type { LayoutRequest, LayoutResponse } from '@/utils/memoryGraphLayout'
import {
  activeFocus,
  diffModels,
  focusSet,
  graphModel,
  placeNear,
  seedPosition,
  visibleIds,
  type EntityAttrs,
  type FactAttrs,
  type Focus,
  type GraphModel,
  type IdSets,
  type Point,
} from '@/utils/memoryGraphModel'
import type { MemoryGraph } from '@/utils/memoryTypes'

export interface MemoryGraphCanvasProps {
  graph: MemoryGraph
  visible: VisibleGraph
  colors: GraphColors
  selected: Focus
  /** Changes when the filters change; the camera refits to the visible nodes then. */
  fitKey: string
  /** A new `seq` moves the camera to the entity, if it is drawn (`null`: no request yet). */
  focusRequest: { entityId: string; seq: number } | null
  /** The canvas's accessible name; the detail panel is the text alternative. */
  label: string
  onFactClick: (factId: string) => void
  onEntityClick: (entityId: string) => void
  onBackgroundClick: () => void
}

/** Read-only, on the canvas container element as `memoryGraph`; for the E2E spec. */
export interface MemoryGraphTestHandle {
  /** The first layout has been applied and the camera is not animating. */
  ready(): boolean
  /** Layouts applied since mount (a dropped, stale result doesn't count). */
  layoutCount(): number
  /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
  viewportPoint(entityName: string): Point | null
  /** The node's position in graph space, or null if unknown. */
  graphPosition(entityName: string): Point | null
  /** Names of the focused entities (the hovered or selected one and its neighbours), sorted; [] with no focus. */
  focusedEntities(): string[]
}

// Graphology's attribute types need index-signature-compatible object types, which interfaces are not.
type Flat<T> = { [K in keyof T]: T[K] }
type NodeAttrs = Flat<EntityAttrs & Point>
type EdgeAttrs = Flat<FactAttrs>
type Graph = MultiDirectedGraph<NodeAttrs, EdgeAttrs>
type Handlers = Pick<MemoryGraphCanvasProps, 'onFactClick' | 'onEntityClick' | 'onBackgroundClick'>

/** How far apart the seed positions spread: wider for bigger graphs, so the layout starts untangled. */
const seedScale = (nodeCount: number) => 10 * Math.sqrt(nodeCount)

/**
 * The renderer: straight directed links, curved when parallel and looped when a fact names one
 * entity twice, dashed when invalid. The style functions read the colours from `colors`, so a theme
 * change needs only a refresh. While the graph state `hasFocus` is set, a node or link without the
 * `focused` state fades and loses its label, and a focused one draws on the top depth layer.
 */
function createRenderer(graph: Graph, container: HTMLElement, colors: { current: GraphColors }) {
  const fontFamily = getComputedStyle(document.body).fontFamily
  const linkColor = (a: EdgeAttrs) =>
    a.status === 'invalid' ? colors.current.invalidLink : a.status === 'older' ? colors.current.olderLink : colors.current.link
  const fadedOut = (s: { focused: boolean }, gs: { hasFocus: boolean }) => gs.hasFocus && !s.focused
  return new Sigma(graph, container, {
    settings: {
      allowInvalidContainer: true,
      renderEdgeLabels: true,
      enableEdgeEvents: true,
      // Sizes in pixels, as `size` means: v4's default measures them in graph units, where a hub drawn
      // at the layout's scale swallows its neighbours.
      itemSizesReference: 'screen',
    },
    primitives: {
      edges: {
        paths: [pathLine(), pathCurved(), pathLoop()],
        extremities: [extremityArrow()],
        // Both layers blend over each other: a valid link draws the plain layer and no dashes (a
        // zero dash size draws nothing); an invalid one a transparent plain layer under the dashes.
        variables: {
          solidColor: { type: 'color', default: 'transparent' },
          dashSize: { type: 'number', default: 0 },
        },
        layers: [
          layerPlain({ color: { attribute: 'solidColor' } }),
          layerDashed({ dashSize: { attribute: 'dashSize', default: 0 }, gapSize: { value: 4 }, solidExtremities: 'head' }),
        ],
      },
    },
    customNodeState: { hidden: false, focused: false },
    customEdgeState: { hidden: false, focused: false },
    customGraphState: { hasFocus: false },
    styles: {
      nodes: {
        x: { attribute: 'x' },
        y: { attribute: 'y' },
        size: { attribute: 'size' },
        color: (_a, s, gs) => (fadedOut(s, gs) ? colors.current.faded : colors.current.node),
        depth: { whenState: 'focused', then: 'topNodes', else: 'nodes' },
        label: { attribute: 'label' },
        labelColor: () => colors.current.foreground,
        labelFont: fontFamily,
        labelDepth: { whenState: 'focused', then: 'topNodes', else: 'nodes' },
        labelVisibility: (_a, s, gs) => (s.focused ? 'visible' : gs.hasFocus ? 'hidden' : 'auto'),
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
      },
      edges: {
        path: 'straight',
        parallelPath: 'curved',
        selfLoopPath: 'loop',
        head: 'arrow',
        size: 1.5,
        color: (a: EdgeAttrs, s, gs) => (fadedOut(s, gs) ? colors.current.faded : linkColor(a)),
        solidColor: (a: EdgeAttrs, s, gs) =>
          a.status === 'invalid' ? 'transparent' : fadedOut(s, gs) ? colors.current.faded : linkColor(a),
        dashSize: (a: EdgeAttrs) => (a.status === 'invalid' ? 4 : 0),
        depth: { whenState: 'focused', then: 'topEdges', else: 'edges' },
        label: { attribute: 'label' },
        labelColor: () => colors.current.foreground,
        labelBackgroundColor: () => colors.current.background,
        labelFont: fontFamily,
        labelDepth: { whenState: 'focused', then: 'topEdges', else: 'edges' },
        labelVisibility: { whenState: 'focused', then: 'visible', else: 'hidden' },
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
      },
    },
  })
}

type Renderer = ReturnType<typeof createRenderer>

/**
 * Frames the camera on the nodes (none: no move). `@sigma/utils` types its renderer parameter as a
 * bare `Sigma`, which a renderer with typed attributes and states is not assignable to.
 */
function fitTo(renderer: Renderer, nodes: string[], animate: boolean) {
  if (nodes.length > 0) void fitViewportToNodes(renderer as unknown as Sigma, nodes, { animate })
}

/** The closest the camera zooms for a found entity (a smaller ratio is closer); it never zooms back out. */
const FOCUS_RATIO = 0.3
const FOCUS_DURATION_MS = 500

/** Hides what the filters leave out, through the `hidden` state; the graph itself is untouched. */
function applyVisibility(graph: Graph, renderer: Renderer, visible: VisibleGraph) {
  const ids = visibleIds(visible)
  graph.forEachNode((id) => renderer.setNodeState(id, { hidden: !ids.entities.has(id) }))
  graph.forEachEdge((id) => renderer.setEdgeState(id, { hidden: !ids.facts.has(id) }))
  renderer.refresh({ skipIndexation: true })
}

/** What the focus has lit so far, with the hovered entity and the selection that drive it. */
interface FocusTracker {
  hovered: string | null
  selected: Focus
  lit: IdSets | null
}

/**
 * Lights the neighbourhood of the hovered entity, else of the selection, and fades the rest. Only
 * the nodes and links whose `focused` state changed are marked dirty, and nothing is re-indexed
 * (Sigma's state setters schedule an in-place restyle, and the styles don't depend on position). But
 * the restyle itself covers every node and link, on every enter or leave of a node: the style values
 * are functions, so Sigma treats the styles as dependent on graph state, and its own `isHovered`
 * flips the graph state `hasHovered` (as `hasFocus` does here). Fading everything outside the
 * focus costs O(nodes + links) per hover change however it is written, so a move over blank canvas
 * or within one node costs nothing and a change of hovered node costs one pass. Measured at 1,800
 * nodes and 5,000 links in headless Chromium: about 13 ms of script per change.
 */
function syncFocus(graph: Graph, renderer: Renderer, visible: VisibleGraph, tracker: FocusTracker) {
  const next = focusSet(visible, activeFocus(tracker.hovered, tracker.selected))
  const prev = tracker.lit
  tracker.lit = next
  const nothing: IdSets = { entities: new Set(), facts: new Set() }
  const before = prev ?? nothing
  const after = next ?? nothing
  for (const id of before.entities) if (!after.entities.has(id) && graph.hasNode(id)) renderer.setNodeState(id, { focused: false })
  for (const id of before.facts) if (!after.facts.has(id) && graph.hasEdge(id)) renderer.setEdgeState(id, { focused: false })
  for (const id of after.entities) if (!before.entities.has(id) && graph.hasNode(id)) renderer.setNodeState(id, { focused: true })
  for (const id of after.facts) if (!before.facts.has(id) && graph.hasEdge(id)) renderer.setEdgeState(id, { focused: true })
  renderer.setGraphState({ hasFocus: next !== null })
}

/** Turns the graph into `next` in place: positions stay, new nodes start near their placed neighbours. */
function mergeModel(graph: Graph, prev: GraphModel, next: GraphModel) {
  const d = diffModels(prev, next)
  for (const id of d.dropEdges) if (graph.hasEdge(id)) graph.dropEdge(id)
  for (const id of d.dropNodes) if (graph.hasNode(id)) graph.dropNode(id)

  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  graph.forEachNode((_, a) => {
    minX = Math.min(minX, a.x)
    minY = Math.min(minY, a.y)
    maxX = Math.max(maxX, a.x)
    maxY = Math.max(maxY, a.y)
  })
  const jitter = graph.order > 0 ? 0.05 * Math.hypot(maxX - minX, maxY - minY) : 0
  const added = new Set(d.addNodes)
  const neighbours = new Map<string, string[]>()
  const link = (from: string, to: string) => {
    if (!added.has(from) || from === to) return
    const list = neighbours.get(from)
    if (list) list.push(to)
    else neighbours.set(from, [to])
  }
  for (const e of next.edges.values()) {
    link(e.source, e.target)
    link(e.target, e.source)
  }
  for (const id of d.addNodes) {
    const placed = (neighbours.get(id) ?? []).filter((n) => graph.hasNode(n)).map((n) => {
      const a = graph.getNodeAttributes(n)
      return { x: a.x, y: a.y }
    })
    graph.addNode(id, { ...next.nodes.get(id)!, ...placeNear(id, placed, jitter, seedScale(next.nodes.size)) })
  }
  for (const id of d.updateNodes) graph.mergeNodeAttributes(id, next.nodes.get(id)!)
  for (const id of d.updateEdges) graph.mergeEdgeAttributes(id, next.edges.get(id)!)
  for (const id of d.addEdges) {
    const e = next.edges.get(id)!
    graph.addEdgeWithKey(id, e.source, e.target, { ...e })
  }
}

/**
 * Draws the graph. The first data is laid out once in a worker, with a spinner meanwhile; later data
 * is merged in place without a new layout, a camera move or a new normalisation frame. Filters hide
 * nodes and links through state, so positions never change on a toggle; a new `fitKey` animates the
 * camera to what stays.
 */
export default function MemoryGraphCanvas({
  graph,
  visible,
  colors,
  selected,
  fitKey,
  focusRequest,
  label,
  onFactClick,
  onEntityClick,
  onBackgroundClick,
}: MemoryGraphCanvasProps) {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const graphRef = useRef<Graph | null>(null)
  const rendererRef = useRef<Renderer | null>(null)
  const workerRef = useRef<Worker | null>(null)
  // The model drawn, or null until the first layout lands; the latest layout request.
  const modelRef = useRef<GraphModel | null>(null)
  const pendingRef = useRef<{ id: number; model: GraphModel } | null>(null)
  const nextRequestRef = useRef(1)
  const layoutCountRef = useRef(0)
  const fitKeyRef = useRef(fitKey)
  // The request already served (or present at mount, which is stale), so a re-render doesn't repeat it.
  const focusSeqRef = useRef(focusRequest?.seq ?? 0)
  // The latest props, for the handlers given to Sigma and the worker once.
  const handlers = useRef<Handlers>({ onFactClick, onEntityClick, onBackgroundClick })
  const colorsRef = useRef(colors)
  const visibleRef = useRef(visible)
  // The hovered entity, the selection and what they light, for the hover handlers and the effects.
  const focusRef = useRef<FocusTracker>({ hovered: null, selected, lit: null })
  const [laidOut, setLaidOut] = useState(false)
  // A failed layout is rethrown during render, so the view's error boundary shows Retry.
  const [layoutError, setLayoutError] = useState<Error | null>(null)
  if (layoutError) throw layoutError

  useEffect(() => {
    handlers.current = { onFactClick, onEntityClick, onBackgroundClick }
    visibleRef.current = visible
    focusRef.current.selected = selected
  })

  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    let live = true
    const g: Graph = new MultiDirectedGraph<NodeAttrs, EdgeAttrs>()
    const renderer = createRenderer(g, container, colorsRef)
    container.style.background = colorsRef.current.background
    renderer.on('clickNode', ({ node }) => handlers.current.onEntityClick(node))
    renderer.on('clickEdge', ({ edge }) => handlers.current.onFactClick(edge))
    renderer.on('clickStage', () => handlers.current.onBackgroundClick())
    const hover = (node: string | null) => {
      focusRef.current.hovered = node
      syncFocus(g, renderer, visibleRef.current, focusRef.current)
    }
    renderer.on('enterNode', ({ node }) => hover(node))
    renderer.on('leaveNode', () => hover(null))

    const worker = new Worker(new URL('../../../workers/memoryGraphLayout.worker.ts', import.meta.url), { type: 'module' })
    const fail = (err: Error) => {
      if (live) setLayoutError(err)
    }
    worker.onerror = (e) => fail(new Error(`memory graph layout failed: ${e.message}`))
    worker.onmessageerror = () => fail(new Error('memory graph layout sent an unreadable result'))
    worker.onmessage = (e: MessageEvent<LayoutResponse>) => {
      const pending = pendingRef.current
      if (!live || !pending || e.data.id !== pending.id) return
      pendingRef.current = null
      try {
        const { model } = pending
        const scale = seedScale(model.nodes.size)
        for (const [id, attrs] of model.nodes) g.addNode(id, { ...attrs, ...(e.data.positions[id] ?? seedPosition(id, scale)) })
        for (const [id, attrs] of model.edges) g.addEdgeWithKey(id, attrs.source, attrs.target, { ...attrs })
        modelRef.current = model
        applyVisibility(g, renderer, visibleRef.current)
        syncFocus(g, renderer, visibleRef.current, focusRef.current)
        renderer.refresh()
        // Freeze the normalisation frame at the laid-out graph's extent: otherwise a merged node
        // outside it rescales the frame, and the whole picture shifts under a still camera.
        const { x, y } = renderer.getBBox()
        renderer.setCustomBBox({ x: [x[0], x[1]], y: [y[0], y[1]] })
        fitTo(renderer, [...visibleIds(visibleRef.current).entities], false)
        layoutCountRef.current += 1
        setLaidOut(true)
      } catch (err) {
        fail(err instanceof Error ? err : new Error(String(err)))
      }
    }

    const observer = new ResizeObserver(() => {
      renderer.resize()
      renderer.refresh({ skipIndexation: true })
    })
    observer.observe(container)

    const nodeByName = (name: string) => g.findNode((_, a) => a.label === name)
    const handle: MemoryGraphTestHandle = {
      ready: () => modelRef.current !== null && !renderer.getCamera().isAnimating(),
      layoutCount: () => layoutCountRef.current,
      viewportPoint: (name) => {
        const id = nodeByName(name)
        if (id === undefined || renderer.getNodeState(id).hidden) return null
        const display = renderer.getNodeDisplayData(id)
        if (!display) return null
        // v4's display position is in the framed (normalised) space the camera works in.
        const p = renderer.framedGraphToViewport({ x: display.x, y: display.y })
        return { x: p.x, y: p.y }
      },
      graphPosition: (name) => {
        const id = nodeByName(name)
        if (id === undefined) return null
        const a = g.getNodeAttributes(id)
        return { x: a.x, y: a.y }
      },
      focusedEntities: () =>
        [...(focusRef.current.lit?.entities ?? [])].flatMap((id) => (g.hasNode(id) ? [g.getNodeAttribute(id, 'label')] : [])).sort(),
    }
    const host = container as HTMLDivElement & { memoryGraph?: MemoryGraphTestHandle }
    host.memoryGraph = handle

    graphRef.current = g
    rendererRef.current = renderer
    workerRef.current = worker
    modelRef.current = null
    pendingRef.current = null
    layoutCountRef.current = 0
    focusRef.current.hovered = null
    focusRef.current.lit = null
    return () => {
      live = false
      worker.terminate()
      renderer.kill()
      observer.disconnect()
      delete host.memoryGraph
      graphRef.current = null
      rendererRef.current = null
      workerRef.current = null
      modelRef.current = null
      pendingRef.current = null
    }
  }, [])

  // New data: the first is laid out (a newer graph replaces a request still running), later ones merged.
  useEffect(() => {
    const g = graphRef.current
    const renderer = rendererRef.current
    const worker = workerRef.current
    if (!g || !renderer || !worker) return
    const next = graphModel(graph)
    const prev = modelRef.current
    if (prev === null) {
      const scale = seedScale(next.nodes.size)
      const request: LayoutRequest = {
        id: nextRequestRef.current++,
        input: {
          nodes: [...next.nodes.keys()].map((id) => ({ id, ...seedPosition(id, scale) })),
          edges: [...next.edges.values()].map((e): [string, string] => [e.source, e.target]),
        },
      }
      pendingRef.current = { id: request.id, model: next }
      worker.postMessage(request)
      return
    }
    mergeModel(g, prev, next)
    modelRef.current = next
    applyVisibility(g, renderer, visibleRef.current)
    syncFocus(g, renderer, visibleRef.current, focusRef.current)
  }, [graph])

  useEffect(() => {
    const g = graphRef.current
    const renderer = rendererRef.current
    if (!g || !renderer || modelRef.current === null) return
    applyVisibility(g, renderer, visible)
    syncFocus(g, renderer, visible, focusRef.current)
  }, [visible])

  useEffect(() => {
    const g = graphRef.current
    const renderer = rendererRef.current
    if (!g || !renderer || modelRef.current === null) return
    syncFocus(g, renderer, visibleRef.current, focusRef.current)
  }, [selected])

  useEffect(() => {
    if (fitKeyRef.current === fitKey) return
    fitKeyRef.current = fitKey
    const renderer = rendererRef.current
    if (!renderer || modelRef.current === null) return
    // Only a filter change moves the camera; `visible` alone changes on every refetch, so it is read
    // from the ref (the effect above has already updated it in this commit).
    fitTo(renderer, [...visibleIds(visibleRef.current).entities], true)
  }, [fitKey])

  useEffect(() => {
    if (!focusRequest || focusRequest.seq === focusSeqRef.current) return
    const g = graphRef.current
    const renderer = rendererRef.current
    // Not served while the first layout is pending: `laidOut` (a dependency) runs this again after it.
    if (!g || !renderer || modelRef.current === null) return
    focusSeqRef.current = focusRequest.seq
    const id = focusRequest.entityId
    if (!g.hasNode(id) || !visibleIds(visibleRef.current).entities.has(id)) return
    const display = renderer.getNodeDisplayData(id)
    if (!display) return
    const camera = renderer.getCamera()
    // The camera works in the framed (normalised) space, which is where a node's display data is.
    void camera.animate(
      { x: display.x, y: display.y, ratio: Math.min(camera.ratio, FOCUS_RATIO) },
      { duration: FOCUS_DURATION_MS },
    )
  }, [focusRequest, laidOut])

  useEffect(() => {
    colorsRef.current = colors
    const container = containerRef.current
    if (container) container.style.background = colors.background
    rendererRef.current?.refresh()
  }, [colors])

  return (
    <div className="relative">
      <div ref={containerRef} role="img" aria-label={label} className="h-[60vh] min-h-80 w-full overflow-hidden rounded-lg" />
      {!laidOut && (
        <div role="status" className="absolute inset-0 flex items-center justify-center">
          <Spinner />
          <span className="sr-only">{t('memories.graph.layingOut')}</span>
        </div>
      )}
    </div>
  )
}
