// The work item graph drawn by Sigma.js (WebGL2) over a Graphology graph. This module is the only one
// of the Graph view that imports `sigma`, `graphology`, `@sigma/node-border` and `@sigma/utils`, and
// the view loads it with React.lazy, so none of them reach the main bundle. The layout runs in the
// memory graph's layout worker; this module imports only types from the layout module, so
// ForceAtlas2, Louvain and Noverlap stay out of this chunk too.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MultiDirectedGraph } from 'graphology'
import Sigma from 'sigma'
import { extremityArrow, layerDashed, layerPlain, pathCurved, pathLine } from 'sigma/rendering'
import { layerBorder } from '@sigma/node-border'
import { fitViewportToNodes } from '@sigma/utils'
import { Spinner } from '@/components/ui/Spinner'
import type { LayoutRequest, LayoutResponse } from '@/utils/memoryGraphLayout'
import { placeNear, placementScales, seedPosition, type Point } from '@/utils/memoryGraphModel'
import type { GraphEdge, GraphNode, WorkItemGraph } from '@/utils/workItemGraph'
import {
  edgePaint,
  GAP_PX,
  HALO_PX,
  nodePaint,
  RING_PX,
  type EdgePaint,
  type NodePaint,
  type WorkItemGraphColors,
} from '@/utils/workItemGraphPaint'

export interface WorkItemGraphCanvasProps {
  graph: WorkItemGraph
  colors: WorkItemGraphColors
  /** Whether the nodes with no line show; the camera refits to what shows when it changes. */
  showUnlinked: boolean
  /** A new `seq` moves the camera to the node and highlights it (`null`: no request yet). */
  focusRequest: { nodeId: string; seq: number } | null
  /** A new value refits the camera to the shown nodes. */
  fitSeq: number
  /** The canvas's accessible name. */
  label: string
  /** The node under the pointer with its position in pixels from the canvas's top-left; null when it leaves or the camera moves. */
  onHover: (hover: { node: GraphNode; point: Point } | null) => void
  /** `newTab` is set by Ctrl or Cmd with a click, and by a middle click. */
  onOpen: (node: GraphNode, newTab: boolean) => void
  /** From `lg` up, take the parent's full height instead of 60% of the window; below `lg` nothing changes. */
  fill?: boolean
}

/** Read-only, on the canvas container element as `workItemGraph`; for the E2E spec. */
export interface WorkItemGraphTestHandle {
  /** The first layout has been applied and the camera is not animating. */
  ready(): boolean
  /** Layouts applied since mount (a dropped, stale result doesn't count). */
  layoutCount(): number
  /** Nodes that are not hidden. */
  visibleNodeCount(): number
  /** What a node is drawn with, by display ID (the first node with it), or null if unknown. */
  node(displayId: string): {
    canStart: boolean
    blocked: boolean
    readyToClose: boolean
    standIn: boolean
    /** The colour the node is drawn in: a faded node's differs. */
    fill: string
    visible: boolean
  } | null
  /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
  viewportPoint(displayId: string): Point | null
  /** Display IDs of the highlighted nodes (the hovered or focused one and its neighbours), sorted; [] with no highlight. */
  highlightedNodes(): string[]
}

// Graphology's attribute types need index-signature-compatible object types, which interfaces are not.
// Every node and line also carries its colours for the theme (see `paint`).
type Flat<T> = { [K in keyof T]: T[K] }
interface NodeExtras {
  /** What the fill, ring and halo fade to: a ring or halo that is not drawn stays the canvas colour. */
  fadedColor: string
  fadedRingColor: string
  fadedHaloColor: string
}
interface EdgeExtras {
  /** The plain layer's colour: transparent on a dashed line, whose dashes carry `color`. */
  solidColor: string
  fadedColor: string
  fadedSolidColor: string
}
type NodeAttrs = Flat<GraphNode & Point & NodePaint & NodeExtras>
type EdgeAttrs = Flat<GraphEdge & EdgePaint & EdgeExtras>
type Graph = MultiDirectedGraph<NodeAttrs, EdgeAttrs>
type Handlers = Pick<WorkItemGraphCanvasProps, 'onHover' | 'onOpen'>

const NO_COLOR = 'transparent'

/** How far apart the seed positions spread: wider for bigger graphs, so the layout starts untangled. */
const seedScale = (nodeCount: number) => 10 * Math.sqrt(nodeCount)

/**
 * A node's attributes. The paint module leaves the halo, gap and ring `transparent` where a node has
 * none, but the canvas draws those bands in its own colour instead. A transparent band mixes with its
 * neighbour in the shader's antialiasing and leaves a dark fringe, and a line that ends at the
 * node's edge would show through it.
 */
function nodeColors(colors: WorkItemGraphColors, node: GraphNode): NodePaint & NodeExtras {
  const paint = nodePaint(colors, node)
  const band = (color: string, whenDrawn = color) => (color === NO_COLOR ? colors.background : whenDrawn)
  return {
    ...paint,
    haloColor: band(paint.haloColor),
    gapColor: band(paint.gapColor),
    ringColor: band(paint.ringColor),
    fadedColor: colors.faded,
    fadedRingColor: band(paint.ringColor, colors.faded),
    fadedHaloColor: band(paint.haloColor, colors.faded),
  }
}

function edgeColors(colors: WorkItemGraphColors, edge: GraphEdge): EdgePaint & EdgeExtras {
  const paint = edgePaint(colors, edge.kind)
  const dashed = paint.dashSize > 0
  return {
    ...paint,
    solidColor: dashed ? NO_COLOR : paint.color,
    fadedColor: colors.faded,
    fadedSolidColor: dashed ? NO_COLOR : colors.faded,
  }
}

/** Gives every node and line its colours for the theme as attributes (one pass over each). */
function paint(graph: Graph, model: WorkItemGraph, colors: WorkItemGraphColors) {
  graph.updateEachNodeAttributes((id, a) => {
    const node = model.nodes.get(id)
    return node ? { ...a, ...nodeColors(colors, node) } : a
  })
  const edges = new Map(model.edges.map((e) => [e.key, e]))
  graph.updateEachEdgeAttributes((id, a) => {
    const edge = edges.get(id)
    return edge ? { ...a, ...edgeColors(colors, edge) } : a
  })
}

/**
 * The renderer: a node is a disc in its status colour inside, from the outside, a halo (ready to
 * close), a gap in the canvas colour and a ring (can start, blocked), all in pixels. A line is
 * straight and directed with an arrowhead where `head` says, curved when parallel, dashed when it
 * relates items. A node or line with the `faded` state takes the faded colour and loses its label; a
 * `highlighted` one draws on the top depth layer.
 *
 * No style value is a function: colours come from the attributes `paint` sets, and the rest from
 * item state (`whenState`). Sigma then classes the styles as depending on item state only, so a
 * state change restyles just the items whose state changed, and graph-state flips (its own
 * `hasHovered`, `isPanning`, `isZooming`) restyle nothing.
 */
function createRenderer(graph: Graph, container: HTMLElement) {
  const fontFamily = getComputedStyle(document.body).fontFamily
  return new Sigma(graph, container, {
    settings: {
      allowInvalidContainer: true,
      renderEdgeLabels: false,
      // Sizes in pixels, as `size` means: v4's default measures them in graph units.
      itemSizesReference: 'screen',
      labelDensity: 0.6,
      labelGridCellSize: 120,
    },
    primitives: {
      nodes: {
        // The borders run from the outside in, the `fill` one last. There is no `layerFill`: it would
        // paint the whole disc, margin included, under the bands. A band is solid beyond its first
        // 2 px (the shader blends it with the band outside it there), and a band of 2 px or less is
        // not drawn at all, so every band is wider than that.
        variables: {
          fillColor: { type: 'color', default: NO_COLOR },
          haloColor: { type: 'color', default: NO_COLOR },
          gapColor: { type: 'color', default: NO_COLOR },
          ringColor: { type: 'color', default: NO_COLOR },
        },
        layers: [
          layerBorder({
            borders: [
              { size: HALO_PX, mode: 'pixels', color: { attribute: 'haloColor' } },
              { size: GAP_PX, mode: 'pixels', color: { attribute: 'gapColor' } },
              { size: RING_PX, mode: 'pixels', color: { attribute: 'ringColor' } },
              { size: 0, fill: true, color: { attribute: 'fillColor' } },
            ],
          }),
        ],
      },
      edges: {
        paths: [pathLine(), pathCurved()],
        extremities: [extremityArrow({ lengthRatio: 6, widthRatio: 5 })],
        // Both layers blend over each other: a solid line draws the plain layer and no dashes (a zero
        // dash size draws nothing); a dashed one a transparent plain layer under the dashes.
        variables: {
          solidColor: { type: 'color', default: NO_COLOR },
          dashSize: { type: 'number', default: 0 },
        },
        layers: [
          layerPlain({ color: { attribute: 'solidColor' } }),
          layerDashed({ dashSize: { attribute: 'dashSize', default: 0 }, gapSize: { value: 4 }, solidExtremities: 'head' }),
        ],
      },
    },
    customNodeState: { hidden: false, highlighted: false, faded: false },
    customEdgeState: { highlighted: false, faded: false },
    styles: {
      nodes: {
        x: { attribute: 'x' },
        y: { attribute: 'y' },
        size: { attribute: 'size' },
        color: { whenState: 'faded', then: { attribute: 'fadedColor' }, else: { attribute: 'color' } },
        fillColor: { whenState: 'faded', then: { attribute: 'fadedColor' }, else: { attribute: 'color' } },
        haloColor: { whenState: 'faded', then: { attribute: 'fadedHaloColor' }, else: { attribute: 'haloColor' } },
        gapColor: { attribute: 'gapColor' },
        ringColor: { whenState: 'faded', then: { attribute: 'fadedRingColor' }, else: { attribute: 'ringColor' } },
        depth: { whenState: 'highlighted', then: 'topNodes', else: 'nodes' },
        label: { attribute: 'label' },
        labelColor: { attribute: 'labelColor' },
        labelSize: 11,
        labelFont: fontFamily,
        labelDepth: { whenState: 'highlighted', then: 'topNodes', else: 'nodes' },
        labelVisibility: { whenState: 'faded', then: 'hidden', else: 'auto' },
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
      },
      edges: {
        path: 'straight',
        parallelPath: 'curved',
        head: { attribute: 'head' },
        size: { attribute: 'size' },
        color: { whenState: 'faded', then: { attribute: 'fadedColor' }, else: { attribute: 'color' } },
        solidColor: { whenState: 'faded', then: { attribute: 'fadedSolidColor' }, else: { attribute: 'solidColor' } },
        dashSize: { attribute: 'dashSize' },
        depth: { whenState: 'highlighted', then: 'topEdges', else: 'edges' },
      },
    },
  })
}

type Renderer = ReturnType<typeof createRenderer>

/**
 * Frames the camera on the nodes (none: no move). `@sigma/utils` types its renderer parameter as a
 * bare `Sigma`, which a renderer with typed attributes and states is not assignable to. The fit is
 * async: `onError` takes its failure, and without one a failure is ignored (the camera just stays).
 */
function fitTo(renderer: Renderer, nodes: string[], animate: boolean, onError?: (err: Error) => void) {
  if (nodes.length === 0) return
  fitViewportToNodes(renderer as unknown as Sigma, nodes, { animate }).catch((err: unknown) => {
    onError?.(err instanceof Error ? err : new Error(String(err)))
  })
}

/** The closest the camera zooms for a found node (a smaller ratio is closer); it never zooms back out. */
const FOCUS_RATIO = 0.3
const FOCUS_DURATION_MS = 500

/** The IDs of the nodes that show: every node, or only the linked ones. */
function shownIds(model: WorkItemGraph, showUnlinked: boolean): string[] {
  return showUnlinked ? [...model.nodes.keys()] : [...model.linked]
}

/** Hides the unlinked nodes unless `showUnlinked`, through the `hidden` state; the graph itself is untouched. */
function applyVisibility(graph: Graph, renderer: Renderer, model: WorkItemGraph, showUnlinked: boolean) {
  graph.forEachNode((id) => renderer.setNodeState(id, { hidden: !showUnlinked && model.unlinked.has(id) }))
  renderer.refresh({ skipIndexation: true })
}

/** What a focus has lit, with the hovered node and the pinned (found) one that drive it. */
interface FocusTracker {
  hovered: string | null
  /** A node a Find request highlights until the next hover ends or the stage is clicked. */
  pinned: string | null
  lit: { nodes: Set<string>; edges: Set<string> } | null
}

/** A node, its neighbours and the lines between them, or null if the node is not drawn. */
function litAround(graph: Graph, id: string): FocusTracker['lit'] {
  if (!graph.hasNode(id)) return null
  const lit = { nodes: new Set([id]), edges: new Set<string>() }
  graph.forEachEdge(id, (edge, _attrs, source, target) => {
    lit.edges.add(edge)
    lit.nodes.add(source)
    lit.nodes.add(target)
  })
  return lit
}

/**
 * Lights the neighbourhood of the hovered node, else of the pinned one, and fades the rest, through
 * the `highlighted` and `faded` states. With a focus every node and line is one or the other (hidden
 * nodes included, so a toggle needs no pass); without one, neither. A move from one focus to another
 * touches only the items that enter or leave it. Lighting a focus from nothing, or clearing it,
 * touches every item once; so does `all`, which a change of the graph needs, since the diff can't
 * know about new items.
 */
function syncFocus(graph: Graph, renderer: Renderer, tracker: FocusTracker, all = false) {
  const id = tracker.hovered ?? tracker.pinned
  const next = id === null ? null : litAround(graph, id)
  const prev = tracker.lit
  tracker.lit = next
  if (all || prev === null || next === null) {
    if (prev === null && next === null && !all) return
    const lit = { nodes: [] as string[], edges: [] as string[] }
    const dim = { nodes: [] as string[], edges: [] as string[] }
    graph.forEachNode((n) => (next?.nodes.has(n) ? lit : dim).nodes.push(n))
    graph.forEachEdge((e) => (next?.edges.has(e) ? lit : dim).edges.push(e))
    const dimmed = { highlighted: false, faded: next !== null }
    renderer.setNodesState(lit.nodes, { highlighted: true, faded: false })
    renderer.setEdgesState(lit.edges, { highlighted: true, faded: false })
    renderer.setNodesState(dim.nodes, dimmed)
    renderer.setEdgesState(dim.edges, dimmed)
    return
  }
  // The drawn IDs in `a` and not in `b`.
  const nodesOnlyIn = (a: Set<string>, b: Set<string>) => [...a].filter((n) => !b.has(n) && graph.hasNode(n))
  const edgesOnlyIn = (a: Set<string>, b: Set<string>) => [...a].filter((e) => !b.has(e) && graph.hasEdge(e))
  renderer.setNodesState(nodesOnlyIn(prev.nodes, next.nodes), { highlighted: false, faded: true })
  renderer.setEdgesState(edgesOnlyIn(prev.edges, next.edges), { highlighted: false, faded: true })
  renderer.setNodesState(nodesOnlyIn(next.nodes, prev.nodes), { highlighted: true, faded: false })
  renderer.setEdgesState(edgesOnlyIn(next.edges, prev.edges), { highlighted: true, faded: false })
}

/**
 * Turns the graph into `next` in place: positions stay, and a new node starts near its placed
 * neighbours (or, with none, inside the frozen `frame`). Every node and line that stays takes its
 * data and its colours for the theme again.
 */
function mergeGraph(
  graph: Graph,
  next: WorkItemGraph,
  colors: WorkItemGraphColors,
  frame: { x: [number, number]; y: [number, number] },
) {
  const edges = new Map(next.edges.map((e) => [e.key, e]))
  graph.forEachEdge((key, _attrs, source, target) => {
    const edge = edges.get(key)
    if (!edge || edge.source !== source || edge.target !== target) graph.dropEdge(key)
  })
  graph.forEachNode((id) => {
    if (!next.nodes.has(id)) graph.dropNode(id)
  })

  // Update what stays first: Sigma indexes an addition on its next render, and throws ("can't be
  // repaint") if a bulk attribute update reaches an item it has not indexed yet.
  graph.updateEachNodeAttributes((id, a) => {
    const node = next.nodes.get(id)
    return node ? { ...a, ...node, ...nodeColors(colors, node) } : a
  })
  graph.updateEachEdgeAttributes((id, a) => {
    const edge = edges.get(id)
    return edge ? { ...a, ...edge, ...edgeColors(colors, edge) } : a
  })

  const { jitter, fallbackScale } = placementScales(frame)
  const neighbours = new Map<string, string[]>()
  const link = (from: string, to: string) => {
    if (from === to) return
    const list = neighbours.get(from)
    if (list) list.push(to)
    else neighbours.set(from, [to])
  }
  for (const e of next.edges) {
    link(e.source, e.target)
    link(e.target, e.source)
  }
  for (const [id, node] of next.nodes) {
    if (graph.hasNode(id)) continue
    const placed = (neighbours.get(id) ?? []).filter((n) => graph.hasNode(n)).map((n) => graph.getNodeAttributes(n))
    graph.addNode(id, { ...node, ...placeNear(id, placed, jitter, fallbackScale), ...nodeColors(colors, node) })
  }
  for (const e of next.edges) {
    if (e.source === e.target || graph.hasEdge(e.key)) continue
    graph.addEdgeWithKey(e.key, e.source, e.target, { ...e, ...edgeColors(colors, e) })
  }
}

/** The canvas container: 60% of the window high, and never under 20rem. */
const CONTAINER_CLASS = 'h-[60vh] min-h-80 w-full overflow-hidden rounded-lg'

/**
 * Draws the graph. The first data is laid out once in a worker, with a spinner meanwhile; later data
 * is merged in place without a new layout or a camera move. The unlinked nodes are laid out with the
 * rest and hidden through state, so showing them moves nothing; the camera refits to what shows.
 */
export default function WorkItemGraphCanvas({
  graph,
  colors,
  showUnlinked,
  focusRequest,
  fitSeq,
  label,
  onHover,
  onOpen,
  fill = false,
}: WorkItemGraphCanvasProps) {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const graphRef = useRef<Graph | null>(null)
  const rendererRef = useRef<Renderer | null>(null)
  const workerRef = useRef<Worker | null>(null)
  // Replaces the layout worker with a fresh one, dropping whatever it was computing.
  const respawnRef = useRef<(() => void) | null>(null)
  // The model drawn, or null until the first layout lands; the latest layout request.
  const drawnRef = useRef<WorkItemGraph | null>(null)
  const pendingRef = useRef<{ id: number; model: WorkItemGraph } | null>(null)
  const nextRequestRef = useRef(1)
  const layoutCountRef = useRef(0)
  const fitSeqRef = useRef(fitSeq)
  // The request already served, so a re-render doesn't repeat it. One present at mount is served after
  // the first layout: the view passes only a request made for this load, and one that mounts the canvas
  // (a Find on an unlinked item while nothing was drawn) is waiting for it.
  const focusSeqRef = useRef(0)
  // The latest props, for the handlers given to Sigma and the worker once.
  const handlers = useRef<Handlers>({ onHover, onOpen })
  const colorsRef = useRef(colors)
  const showUnlinkedRef = useRef(showUnlinked)
  const shownUnlinkedRef = useRef(showUnlinked)
  const focusRef = useRef<FocusTracker>({ hovered: null, pinned: null, lit: null })
  const [laidOut, setLaidOut] = useState(false)
  // A failed layout is rethrown during render, so the view's error boundary shows Retry.
  const [layoutError, setLayoutError] = useState<Error | null>(null)
  if (layoutError) throw layoutError

  useEffect(() => {
    handlers.current = { onHover, onOpen }
    showUnlinkedRef.current = showUnlinked
  })

  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    let live = true
    const g: Graph = new MultiDirectedGraph<NodeAttrs, EdgeAttrs>()
    const renderer = createRenderer(g, container)
    container.style.background = colorsRef.current.background
    const fail = (err: Error) => {
      if (live) setLayoutError(err)
    }
    // A worker with its handlers. A superseded first-layout request is not worth its run, so the
    // data effect has `respawn` replace the worker instead of letting it finish stale work.
    const spawn = () => {
      const w = new Worker(new URL('../../../workers/memoryGraphLayout.worker.ts', import.meta.url), { type: 'module' })
      w.onerror = (e) => fail(new Error(`work item graph layout failed: ${e.message}`))
      w.onmessageerror = () => fail(new Error('work item graph layout sent an unreadable result'))
      w.onmessage = (e: MessageEvent<LayoutResponse>) => {
        const pending = pendingRef.current
        if (!live || !pending || e.data.id !== pending.id) return
        pendingRef.current = null
        try {
          const { model } = pending
          const scale = seedScale(model.nodes.size)
          for (const [id, node] of model.nodes) {
            g.addNode(id, { ...node, ...(e.data.positions[id] ?? seedPosition(id, scale)), ...nodeColors(colorsRef.current, node) })
          }
          for (const edge of model.edges) {
            if (edge.source === edge.target) continue
            g.addEdgeWithKey(edge.key, edge.source, edge.target, { ...edge, ...edgeColors(colorsRef.current, edge) })
          }
          drawnRef.current = model
          applyVisibility(g, renderer, model, showUnlinkedRef.current)
          shownUnlinkedRef.current = showUnlinkedRef.current
          syncFocus(g, renderer, focusRef.current, true)
          renderer.refresh()
          // Freeze the normalisation frame at the laid-out graph's extent: otherwise a merged node
          // outside it rescales the frame, and the whole picture shifts under a still camera.
          const { x, y } = renderer.getBBox()
          renderer.setCustomBBox({ x: [x[0], x[1]], y: [y[0], y[1]] })
          fitTo(renderer, shownIds(model, showUnlinkedRef.current), false, fail)
          layoutCountRef.current += 1
          setLaidOut(true)
        } catch (err) {
          fail(err instanceof Error ? err : new Error(String(err)))
        }
      }
      return w
    }
    let worker: Worker
    try {
      worker = spawn()
    } catch (err) {
      renderer.kill()
      throw err
    }
    respawnRef.current = () => {
      worker.terminate()
      worker = spawn()
      workerRef.current = worker
    }

    const nodeOf = (id: string) => drawnRef.current?.nodes.get(id)
    const viewportOf = (id: string): Point | null => {
      if (!g.hasNode(id) || renderer.getNodeState(id).hidden) return null
      const display = renderer.getNodeDisplayData(id)
      if (!display) return null
      // v4's display position is in the framed (normalised) space the camera works in.
      const p = renderer.framedGraphToViewport({ x: display.x, y: display.y })
      return { x: p.x, y: p.y }
    }

    // Whether the last `onHover` call named a node, so a camera move clears it once.
    let hoverShown = false
    const showHover = (id: string | null) => {
      const node = id === null ? undefined : nodeOf(id)
      const point = id === null ? null : viewportOf(id)
      if (node && point) {
        hoverShown = true
        handlers.current.onHover({ node, point })
      } else if (hoverShown) {
        hoverShown = false
        handlers.current.onHover(null)
      }
    }

    const camera = renderer.getCamera()
    camera.on('updated', () => {
      if (!live || !hoverShown) return
      hoverShown = false
      handlers.current.onHover(null)
    })

    // Sigma reports a move from one node to the next as a leave then an enter in one task: the focus
    // follows once, after both, so the move restyles only what differs between the two neighbourhoods
    // instead of clearing the focus and lighting it again.
    let focusQueued = false
    const followFocus = () => {
      focusQueued = false
      if (live) syncFocus(g, renderer, focusRef.current)
    }
    const queueFocus = () => {
      if (focusQueued) return
      focusQueued = true
      queueMicrotask(followFocus)
    }
    renderer.on('enterNode', ({ node }) => {
      focusRef.current.hovered = node
      queueFocus()
      showHover(node)
    })
    renderer.on('leaveNode', () => {
      // The end of a hover also ends the highlight a Find request left.
      focusRef.current.hovered = null
      focusRef.current.pinned = null
      queueFocus()
      showHover(null)
    })
    renderer.on('clickStage', () => {
      focusRef.current.pinned = null
      queueFocus()
    })
    renderer.on('clickNode', ({ node, event }) => {
      const original = event.original
      if ('button' in original && original.button !== 0) return
      const item = nodeOf(node)
      if (item) handlers.current.onOpen(item, original.ctrlKey || original.metaKey)
    })
    renderer.on('downNode', ({ node, event }) => {
      const original = event.original
      // A middle press opens the item in a new tab; the default would start the browser's autoscroll.
      if (!('button' in original) || original.button !== 1) return
      original.preventDefault()
      const item = nodeOf(node)
      if (item) handlers.current.onOpen(item, true)
    })

    const observer = new ResizeObserver(() => {
      renderer.resize()
      renderer.refresh({ skipIndexation: true })
    })
    observer.observe(container)

    const nodeByDisplayId = (displayId: string) => g.findNode((_, a) => a.displayId === displayId)
    const handle: WorkItemGraphTestHandle = {
      ready: () => drawnRef.current !== null && !camera.isAnimating(),
      layoutCount: () => layoutCountRef.current,
      visibleNodeCount: () => g.filterNodes((id) => !renderer.getNodeState(id).hidden).length,
      node: (displayId) => {
        const id = nodeByDisplayId(displayId)
        if (id === undefined) return null
        const a = g.getNodeAttributes(id)
        const hidden = renderer.getNodeState(id).hidden
        return {
          canStart: a.canStart,
          blocked: a.blocked,
          readyToClose: a.readyToClose,
          standIn: a.standIn,
          fill: renderer.getNodeDisplayData(id)?.color ?? a.color,
          visible: !hidden,
        }
      },
      viewportPoint: (displayId) => {
        const id = nodeByDisplayId(displayId)
        return id === undefined ? null : viewportOf(id)
      },
      highlightedNodes: () =>
        [...(focusRef.current.lit?.nodes ?? [])].flatMap((id) => (g.hasNode(id) ? [g.getNodeAttribute(id, 'displayId')] : [])).sort(),
    }
    const host = container as HTMLDivElement & { workItemGraph?: WorkItemGraphTestHandle }
    host.workItemGraph = handle

    graphRef.current = g
    rendererRef.current = renderer
    workerRef.current = worker
    drawnRef.current = null
    pendingRef.current = null
    layoutCountRef.current = 0
    focusRef.current = { hovered: null, pinned: null, lit: null }
    return () => {
      live = false
      respawnRef.current = null
      worker.terminate()
      renderer.kill()
      observer.disconnect()
      delete host.workItemGraph
      graphRef.current = null
      rendererRef.current = null
      workerRef.current = null
      drawnRef.current = null
      pendingRef.current = null
    }
  }, [])

  // New data: the first is laid out (a newer graph replaces a request still running), later ones merged.
  useEffect(() => {
    const g = graphRef.current
    const renderer = rendererRef.current
    if (!g || !renderer || !workerRef.current) return
    if (drawnRef.current === null) {
      // A request still running is stale now: restart the worker so only the latest request runs.
      if (pendingRef.current !== null) respawnRef.current?.()
      const scale = seedScale(graph.nodes.size)
      const request: LayoutRequest = {
        id: nextRequestRef.current++,
        input: {
          nodes: [...graph.nodes].map(([id, node]) => ({
            id,
            ...seedPosition(id, scale),
            radius: nodePaint(colorsRef.current, node).size,
          })),
          edges: graph.edges.map((e): [string, string] => [e.source, e.target]),
          view: { width: containerRef.current?.clientWidth ?? 0, height: containerRef.current?.clientHeight ?? 0 },
        },
      }
      pendingRef.current = { id: request.id, model: graph }
      workerRef.current.postMessage(request)
      return
    }
    mergeGraph(g, graph, colorsRef.current, renderer.getCustomBBox() ?? renderer.getBBox())
    drawnRef.current = graph
    applyVisibility(g, renderer, graph, showUnlinkedRef.current)
    syncFocus(g, renderer, focusRef.current, true)
  }, [graph])

  useEffect(() => {
    if (shownUnlinkedRef.current === showUnlinked) return
    shownUnlinkedRef.current = showUnlinked
    const g = graphRef.current
    const renderer = rendererRef.current
    const model = drawnRef.current
    if (!g || !renderer || !model) return
    applyVisibility(g, renderer, model, showUnlinked)
    fitTo(renderer, shownIds(model, showUnlinked), true)
  }, [showUnlinked])

  useEffect(() => {
    if (fitSeqRef.current === fitSeq) return
    fitSeqRef.current = fitSeq
    const renderer = rendererRef.current
    const model = drawnRef.current
    if (!renderer || !model) return
    fitTo(renderer, shownIds(model, showUnlinkedRef.current), true)
  }, [fitSeq])

  useEffect(() => {
    if (!focusRequest || focusRequest.seq === focusSeqRef.current) return
    const g = graphRef.current
    const renderer = rendererRef.current
    // Not served while the first layout is pending: `laidOut` (a dependency) runs this again after it.
    if (!g || !renderer || drawnRef.current === null) return
    focusSeqRef.current = focusRequest.seq
    const id = focusRequest.nodeId
    if (!g.hasNode(id) || renderer.getNodeState(id).hidden) return
    const display = renderer.getNodeDisplayData(id)
    if (!display) return
    focusRef.current.pinned = id
    syncFocus(g, renderer, focusRef.current)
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
    // A theme change repaints every node and line once; nothing moves or is laid out again.
    const g = graphRef.current
    const model = drawnRef.current
    if (g && model) paint(g, model, colors)
  }, [colors])

  return (
    <div className={fill ? 'relative lg:h-full' : 'relative'}>
      <div
        ref={containerRef}
        role="img"
        aria-label={label}
        className={fill ? `${CONTAINER_CLASS} lg:h-full lg:min-h-0` : CONTAINER_CLASS}
      />
      {!laidOut && (
        <div role="status" className="absolute inset-0 flex items-center justify-center">
          <Spinner />
          <span className="sr-only">{t('workitems.graph.layingOut')}</span>
        </div>
      )}
    </div>
  )
}
