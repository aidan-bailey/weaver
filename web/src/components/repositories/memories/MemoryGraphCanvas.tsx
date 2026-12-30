// A `CanvasGraph` (the memory graph's, or any other) drawn by Sigma.js (WebGL2) over a Graphology
// graph. This module is the only one that imports `sigma`, `graphology`, `@sigma/node-border` and
// `@sigma/utils`, and a view loads it with React.lazy, so none of them reach the main bundle. The
// layout and the clustering run in the layout worker; this module imports only types from the layout
// module, so ForceAtlas2, Louvain and Noverlap stay out of this chunk too. From the packing module,
// which imports no library, it takes the geometry of a filled stage.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MultiDirectedGraph } from 'graphology'
import Sigma from 'sigma'
import { extremityArrow, layerDashed, layerFill, layerPlain, pathCurved, pathLine, pathLoop } from 'sigma/rendering'
import { layerBorder } from '@sigma/node-border'
import { fitViewportToNodes } from '@sigma/utils'
import { Spinner } from '@/components/ui/Spinner'
import {
  graphColors,
  LINK_WIDTH,
  linkKind,
  linkPaint,
  nodePaint,
  type GraphColors,
  type LinkPaint,
  type NodePaint,
} from '@/utils/memoryGraph'
import { adoptCluster, assignClusterSlots, clusterSizes } from '@/utils/memoryGraphClusters'
import type { LayoutPositions, LayoutRequest, LayoutResponse } from '@/utils/memoryGraphLayout'
import {
  activeFocus,
  diffModels,
  focusAnchors,
  focusSet,
  graphModel,
  placeNear,
  placementScales,
  seedPosition,
  visibleIds,
  type CanvasGraph,
  type CanvasView,
  type EntityAttrs,
  type FactAttrs,
  type FactStatus,
  type Focus,
  type GraphModel,
  type IdSets,
  type Point,
} from '@/utils/memoryGraphModel'
import { boxAround, cameraToFill, nameSide, unitPerPixel, upright, type View } from '@/utils/memoryGraphPacking'

export interface MemoryGraphCanvasProps {
  graph: CanvasGraph
  visible: CanvasView
  colors: GraphColors
  selected: Focus
  /** Changes when the filters change; the camera refits to the visible nodes then. */
  fitKey: string
  /** A new `seq` moves the camera to the entity, if it is drawn (`null`: no request yet). */
  focusRequest: { entityId: string; seq: number } | null
  /** The canvas's accessible name; the detail panel is the text alternative. */
  label: string
  /** Whether links end in an arrowhead (by default they do). Read once, at mount. */
  arrowheads?: boolean
  /**
   * Draws over the whole stage, for graphs of any size: the camera fills it, a stage taller than wide
   * gets its layout upright, dots are sized by how many there are, small ones may be named, and a name
   * the right edge would cut goes left. Off by default. Read once, at mount.
   */
  fillStage?: boolean
  onFactClick: (factId: string) => void
  onEntityClick: (entityId: string) => void
  onBackgroundClick: () => void
}

/** Read-only, on the canvas container element as `memoryGraph`; for the E2E spec. */
export interface MemoryGraphTestHandle {
  /** The first layout has been applied and the camera is not animating. */
  ready(): boolean
  /** Canvases mounted in this page since it loaded: a filter or theme change must not remount the canvas. */
  mountCount(): number
  /** Layouts applied since mount (a dropped, stale result doesn't count). */
  layoutCount(): number
  /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
  viewportPoint(entityName: string): Point | null
  /** The node's position in graph space, or null if unknown. */
  graphPosition(entityName: string): Point | null
  /** The camera's ratio: 1 at the first layout's extent, smaller zoomed in. */
  cameraRatio(): number
  /** The colour the node is drawn in (a faded node's differs), or null if unknown or hidden. */
  nodeColor(entityName: string): string | null
  /** Whether the node's name is forced on (`visible`), left to Sigma's density rule (`auto`) or off, or null if unknown. */
  nodeLabelVisibility(entityName: string): 'auto' | 'visible' | 'hidden' | null
  /** The same for the relation label of the first drawn link from the source to the target, or null if none. */
  relationLabelVisibility(sourceName: string, targetName: string): 'auto' | 'visible' | 'hidden' | null
  /** Names of the focused entities (the hovered or selected one and its neighbours), sorted; [] with no focus. */
  focusedEntities(): string[]
}

// Graphology's attribute types need index-signature-compatible object types, which interfaces are not.
// Every node and link also carries its colours for the theme (see `paint`); a node also carries its
// cluster and the palette slot that cluster was given (both null while it has none).
type Flat<T> = { [K in keyof T]: T[K] }
type NameSide = ReturnType<typeof nameSide>
type NodeAttrs = Flat<EntityAttrs & Point & NodePaint & { cluster: number | null; slot: number | null; labelPosition?: NameSide }>
type EdgeAttrs = Flat<FactAttrs & LinkPaint>
type Graph = MultiDirectedGraph<NodeAttrs, EdgeAttrs>
type Handlers = Pick<MemoryGraphCanvasProps, 'onFactClick' | 'onEntityClick' | 'onBackgroundClick'>

/** Canvases mounted so far; `mountCount` on the test handle. */
let mounts = 0

/** How far apart the seed positions spread: wider for bigger graphs, so the layout starts untangled. */
const seedScale = (nodeCount: number) => 10 * Math.sqrt(nodeCount)

/** The camera ratio below which relation labels may show: zoomed in past 2x of the first layout's frame. */
const RELATION_LABEL_RATIO = 0.5

/** The attributes `paint` writes onto every node and link (the same in any theme). */
const PAINT_KEYS = {
  nodes: Object.keys(nodePaint(graphColors('light'), null)) as (keyof NodePaint)[],
  edges: Object.keys(linkPaint(graphColors('light'), 'cross', null)) as (keyof LinkPaint)[],
}

/** A link's colours: its status and its two ends' slots give its kind, and a cluster link takes the cluster's hue. */
function edgePaint(colors: GraphColors, status: FactStatus, sourceSlot: number | null, targetSlot: number | null): LinkPaint {
  const kind = linkKind(status, sourceSlot, targetSlot)
  return linkPaint(colors, kind, kind === 'cluster' && sourceSlot !== null ? (colors.palette[sourceSlot] ?? null) : null)
}

/** The colours of a link between two nodes already in the graph. */
function edgePaintBetween(graph: Graph, colors: GraphColors, e: FactAttrs): LinkPaint {
  return edgePaint(colors, e.status, graph.getNodeAttribute(e.source, 'slot'), graph.getNodeAttribute(e.target, 'slot'))
}

/**
 * Gives every node and link its colours for the theme as attributes (one pass over the graph). A
 * node's hue follows its cluster's slot, and each link is painted by its own kind, so a link's colours
 * depend on its two ends. An attribute binding is the only way a style reads a value chosen at
 * runtime without being a function, and a function value would make Sigma restyle everything on
 * every graph-state change.
 */
function paint(graph: Graph, colors: GraphColors) {
  graph.updateEachNodeAttributes((_, a) => ({ ...a, ...nodePaint(colors, a.slot) }), { attributes: PAINT_KEYS.nodes })
  graph.updateEachEdgeAttributes((_, a, __, ___, source, target) => ({ ...a, ...edgePaint(colors, a.status, source.slot, target.slot) }), {
    attributes: PAINT_KEYS.edges,
  })
}

/**
 * The renderer: nodes are discs in their cluster's hue with a 1 px ring in the background colour;
 * links are straight, with an arrowhead showing their direction if `arrowheads`, curved when parallel
 * and looped when a fact names one entity twice, dashed when invalid. A node or link with the `faded`
 * state takes the faded colour and loses its label; a `focused` one draws on the top depth layer, and
 * a focused link is drawn wider and more opaque than a resting one with its label shown. A name is
 * forced on only for an `anchor`; a link's label shows when `focused`, or `zoomed` in (the camera past
 * `RELATION_LABEL_RATIO`).
 *
 * With `fillStage` the dots may be small, so the density rule alone chooses which are named.
 *
 * No style value is a function: colours come from the attributes `paint` sets, a name's side from the
 * node's `labelPosition` (the right without one), and the rest from item state (`whenState`). Sigma
 * then classes the styles as depending on item state only, so a state change restyles just the items
 * whose state changed, and graph-state flips (its own `hasHovered`, `isPanning`, `isZooming`) restyle
 * nothing. A link's colours by kind are worked out once per link, by `linkPaint`, so the styles only
 * choose among its resting, focused and faded ones.
 */
function createRenderer(graph: Graph, container: HTMLElement, { arrowheads, fillStage }: { arrowheads: boolean; fillStage: boolean }) {
  const fontFamily = getComputedStyle(document.body).fontFamily
  return new Sigma(graph, container, {
    settings: {
      allowInvalidContainer: true,
      renderEdgeLabels: true,
      enableEdgeEvents: true,
      // Sizes in pixels, as `size` means: v4's default measures them in graph units, where a hub drawn
      // at the layout's scale swallows its neighbours.
      itemSizesReference: 'screen',
      // Lets the 0.6 px faded links draw (the default minimum is 1 px).
      minEdgeThickness: 0.5,
      // At the overview the hubs are named; zooming in names more.
      labelRenderedSizeThreshold: fillStage ? 0 : 7,
      labelDensity: 0.6,
      labelGridCellSize: 120,
    },
    primitives: {
      nodes: {
        // A 1 px ring over the fill. The transparent fill border after it is needed: a lone border makes
        // the shader colour everything inside the ring with that border's colour, hiding `layerFill`.
        // With it the fill shows inside the ring and still follows the `color` style, so a faded node greys out.
        variables: { borderColor: { type: 'color', default: 'transparent' } },
        layers: [
          layerFill(),
          layerBorder({
            borders: [
              { size: 1, mode: 'pixels', color: { attribute: 'borderColor' } },
              { size: 0, fill: true, color: 'transparent' },
            ],
          }),
        ],
      },
      edges: {
        paths: [pathLine(), pathCurved(), pathLoop()],
        extremities: [extremityArrow({ lengthRatio: 6, widthRatio: 5 })],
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
    customNodeState: { hidden: false, focused: false, faded: false, anchor: false },
    customEdgeState: { hidden: false, focused: false, faded: false, zoomed: false },
    styles: {
      nodes: {
        x: { attribute: 'x' },
        y: { attribute: 'y' },
        size: { attribute: 'size' },
        color: { whenState: 'faded', then: { attribute: 'fadedColor' }, else: { attribute: 'color' } },
        borderColor: { attribute: 'borderColor' },
        depth: { whenState: 'focused', then: 'topNodes', else: 'nodes' },
        label: { attribute: 'label' },
        labelColor: { attribute: 'labelColor' },
        labelSize: { attribute: 'labelSize' },
        labelPosition: { attribute: 'labelPosition', defaultValue: 'right' },
        labelBackgroundColor: { attribute: 'labelBackgroundColor' },
        labelBackgroundPadding: 3,
        labelFont: fontFamily,
        labelDepth: { whenState: 'focused', then: 'topNodes', else: 'nodes' },
        // A focus names its anchors (the hovered entity, or a focused fact's two) for certain; its
        // other entities follow the density rule, so a hovered hub doesn't name every neighbour.
        labelVisibility: { whenState: 'anchor', then: 'visible', else: { whenState: 'faded', then: 'hidden', else: 'auto' } },
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
      },
      edges: {
        path: 'straight',
        parallelPath: 'curved',
        selfLoopPath: 'loop',
        ...(arrowheads ? { head: 'arrow' } : {}),
        size: { whenState: 'focused', then: LINK_WIDTH.focus, else: { whenState: 'faded', then: LINK_WIDTH.faded, else: LINK_WIDTH.rest } },
        color: {
          whenState: 'focused',
          then: { attribute: 'focusColor' },
          else: { whenState: 'faded', then: { attribute: 'fadedColor' }, else: { attribute: 'color' } },
        },
        solidColor: {
          whenState: 'focused',
          then: { attribute: 'focusSolidColor' },
          else: { whenState: 'faded', then: { attribute: 'fadedSolidColor' }, else: { attribute: 'solidColor' } },
        },
        dashSize: { attribute: 'dashSize' },
        depth: { whenState: 'focused', then: 'topEdges', else: 'edges' },
        label: { attribute: 'label' },
        labelColor: { attribute: 'labelColor' },
        labelSize: 11,
        labelBackgroundColor: { attribute: 'labelBackgroundColor' },
        labelBackgroundPadding: 2,
        labelFont: fontFamily,
        labelDepth: { whenState: 'focused', then: 'topEdges', else: 'edges' },
        // Always on for a focused link, never for a faded one; otherwise only zoomed in, and then by
        // the density rule: shown when both ends' names are.
        labelVisibility: {
          whenState: 'focused',
          then: 'visible',
          else: { whenState: 'faded', then: 'hidden', else: { whenState: 'zoomed', then: 'auto', else: 'hidden' } },
        },
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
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

/**
 * `fitTo` for a canvas that fills its stage, which `fitTo` can't do: `fitViewportToNodes` applies a
 * correction for the graph's and the stage's shapes that Sigma's projection applies already, so a graph
 * flatter than a wide stage is drawn into the stage's shorter side.
 */
function fillTo(renderer: Renderer, nodes: string[], animate: boolean) {
  const points = nodes.flatMap((id) => renderer.getNodeDisplayData(id) ?? [])
  if (points.length === 0) return
  // What one framed unit measures at ratio 1, by Sigma's own projection.
  const cameraState = { x: 0, y: 0, angle: 0, ratio: 1 }
  const onStage = (x: number) => renderer.framedGraphToViewport({ x, y: 0 }, { cameraState }).x
  const fill = cameraToFill(boxAround(points), onStage(1) - onStage(0), renderer.getDimensions(), renderer.getStagePadding())
  const camera = renderer.getCamera()
  if (animate) void camera.animate({ ...fill, angle: 0 })
  else camera.setState({ ...fill, angle: 0 })
}

/**
 * The side of each laid-out dot's name on a stage the graph fills: `fillTo` puts the middle of the
 * positions' box in the middle of the stage, at the scale `unitPerPixel` gives.
 */
function nameSides(nodes: Map<string, EntityAttrs>, positions: LayoutPositions, stage: View): Map<string, NameSide> {
  const box = boxAround(Object.values(positions))
  const units = unitPerPixel(box, stage)
  const middle = (box.minX + box.maxX) / 2
  const sides = new Map<string, NameSide>()
  for (const [id, n] of nodes) {
    const p = positions[id]
    if (p) sides.set(id, nameSide(n.label, n.labelSize, n.size, stage.width / 2 + (p.x - middle) / units, stage.width))
  }
  return sides
}

/** The closest the camera zooms for a found entity (a smaller ratio is closer); it never zooms back out. */
const FOCUS_RATIO = 0.3
const FOCUS_DURATION_MS = 500

/** Hides what the filters leave out, through the `hidden` state; the graph itself is untouched. */
function applyVisibility(graph: Graph, renderer: Renderer, visible: CanvasView) {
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
  /** The entities lit with the `anchor` state: the focus's own entities, whose names always show. */
  anchors: Set<string> | null
}

/** Moves the `anchor` state to `next`, touching only the nodes that change (all of `next` when `all`). */
function syncAnchors(graph: Graph, renderer: Renderer, tracker: FocusTracker, next: Set<string> | null, all: boolean) {
  const prev = tracker.anchors
  tracker.anchors = next
  const drawn = (ids: Iterable<string>, keep: (id: string) => boolean) => [...ids].filter((id) => graph.hasNode(id) && keep(id))
  if (prev) renderer.setNodesState(drawn(prev, (id) => !next?.has(id)), { anchor: false })
  if (next) renderer.setNodesState(drawn(next, (id) => all || !prev?.has(id)), { anchor: true })
}

/**
 * Lights the neighbourhood of the hovered entity, else of the selection, and fades the rest, through
 * the `focused` and `faded` states. With a focus, every node and link is one or the other (hidden
 * ones included, so a filter change needs no pass); without one, neither. A move from one focus to
 * another touches only the items that enter or leave it, and Sigma restyles only those. Lighting a
 * focus from nothing, or clearing it, touches every item once; so does `all`, which a change of the
 * graph needs, since the diff can't know about new items.
 */
function syncFocus(graph: Graph, renderer: Renderer, visible: CanvasView, tracker: FocusTracker, all = false) {
  const focus = activeFocus(tracker.hovered, tracker.selected)
  const next = focusSet(visible, focus)
  const prev = tracker.lit
  tracker.lit = next
  syncAnchors(graph, renderer, tracker, focusAnchors(visible, focus), all)
  if (all || prev === null || next === null) {
    if (prev === null && next === null && !all) return
    const lit = { nodes: [] as string[], edges: [] as string[] }
    const dim = { nodes: [] as string[], edges: [] as string[] }
    graph.forEachNode((id) => (next?.entities.has(id) ? lit : dim).nodes.push(id))
    graph.forEachEdge((id) => (next?.facts.has(id) ? lit : dim).edges.push(id))
    const dimmed = { focused: false, faded: next !== null }
    renderer.setNodesState(lit.nodes, { focused: true, faded: false })
    renderer.setEdgesState(lit.edges, { focused: true, faded: false })
    renderer.setNodesState(dim.nodes, dimmed)
    renderer.setEdgesState(dim.edges, dimmed)
    return
  }
  // The drawn IDs in `a` and not in `b`.
  const nodesOnlyIn = (a: Set<string>, b: Set<string>) => [...a].filter((id) => !b.has(id) && graph.hasNode(id))
  const edgesOnlyIn = (a: Set<string>, b: Set<string>) => [...a].filter((id) => !b.has(id) && graph.hasEdge(id))
  renderer.setNodesState(nodesOnlyIn(prev.entities, next.entities), { focused: false, faded: true })
  renderer.setEdgesState(edgesOnlyIn(prev.facts, next.facts), { focused: false, faded: true })
  renderer.setNodesState(nodesOnlyIn(next.entities, prev.entities), { focused: true, faded: false })
  renderer.setEdgesState(edgesOnlyIn(next.facts, prev.facts), { focused: true, faded: false })
}

/** The first layout's clusters: each cluster's palette slot (a cluster with none is absent) and its entity count. */
interface ClusterState {
  slots: Map<number, number>
  sizes: Map<number, number>
}

/**
 * Turns the graph into `next` in place: positions stay, new nodes start near their placed neighbours
 * (or, with none, inside the frozen `frame`) and join the cluster most of those neighbours are in,
 * and new or changed nodes and links take their colours for the theme. Existing nodes keep their
 * cluster and slot. Returns the IDs of the links it added.
 */
function mergeModel(
  graph: Graph,
  prev: GraphModel,
  next: GraphModel,
  colors: GraphColors,
  frame: { x: [number, number]; y: [number, number] },
  clusters: ClusterState,
): string[] {
  const d = diffModels(prev, next)
  for (const id of d.dropEdges) if (graph.hasEdge(id)) graph.dropEdge(id)
  for (const id of d.dropNodes) if (graph.hasNode(id)) graph.dropNode(id)

  const { jitter, fallbackScale } = placementScales(frame)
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
    const placedNeighbours = (neighbours.get(id) ?? []).filter((n) => graph.hasNode(n)).map((n) => graph.getNodeAttributes(n))
    const cluster = adoptCluster(
      placedNeighbours.flatMap((a) => (a.cluster === null ? [] : [a.cluster])),
      clusters.sizes,
    )
    const slot = cluster === null ? null : (clusters.slots.get(cluster) ?? null)
    graph.addNode(id, {
      ...next.nodes.get(id)!,
      ...placeNear(id, placedNeighbours.map((a) => ({ x: a.x, y: a.y })), jitter, fallbackScale),
      ...nodePaint(colors, slot),
      cluster,
      slot,
    })
  }
  for (const id of d.updateNodes) graph.mergeNodeAttributes(id, next.nodes.get(id)!)
  for (const id of d.updateEdges) {
    const e = next.edges.get(id)!
    graph.mergeEdgeAttributes(id, { ...e, ...edgePaintBetween(graph, colors, e) })
  }
  for (const id of d.addEdges) {
    const e = next.edges.get(id)!
    graph.addEdgeWithKey(id, e.source, e.target, { ...e, ...edgePaintBetween(graph, colors, e) })
  }
  return d.addEdges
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
  arrowheads = true,
  fillStage = false,
}: MemoryGraphCanvasProps) {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const graphRef = useRef<Graph | null>(null)
  const rendererRef = useRef<Renderer | null>(null)
  const workerRef = useRef<Worker | null>(null)
  // Replaces the layout worker with a fresh one, dropping whatever it was computing.
  const respawnRef = useRef<(() => void) | null>(null)
  // The model drawn, or null until the first layout lands; the latest layout request, and whether its
  // answer is to be turned upright.
  const modelRef = useRef<GraphModel | null>(null)
  const pendingRef = useRef<{ id: number; model: GraphModel; turned: boolean } | null>(null)
  // The first layout's cluster slots and sizes, which a merge reads to place a new node in a cluster.
  const clustersRef = useRef<ClusterState>({ slots: new Map(), sizes: new Map() })
  const nextRequestRef = useRef(1)
  const layoutCountRef = useRef(0)
  const fitKeyRef = useRef(fitKey)
  // The request already served (or present at mount, which is stale), so a re-render doesn't repeat it.
  const focusSeqRef = useRef(focusRequest?.seq ?? 0)
  // The latest props, for the handlers given to Sigma and the worker once.
  const handlers = useRef<Handlers>({ onFactClick, onEntityClick, onBackgroundClick })
  const colorsRef = useRef(colors)
  const visibleRef = useRef(visible)
  // Never updated: the renderer is made once, at mount, so a later change of either does nothing.
  const lookRef = useRef({ arrowheads, fillStage })
  // The hovered entity, the selection and what they light, for the hover handlers and the effects.
  const focusRef = useRef<FocusTracker>({ hovered: null, selected, lit: null, anchors: null })
  // Whether the camera is zoomed in past `RELATION_LABEL_RATIO`, which every link's `zoomed` state follows.
  const zoomedRef = useRef(false)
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
    mounts += 1
    const g: Graph = new MultiDirectedGraph<NodeAttrs, EdgeAttrs>()
    const renderer = createRenderer(g, container, lookRef.current)
    container.style.background = colorsRef.current.background
    const fail = (err: Error) => {
      if (live) setLayoutError(err)
    }
    // A worker with its handlers. A superseded first-layout request is not worth its run, so the
    // data effect has `respawn` replace the worker instead of letting it finish stale work.
    const spawn = () => {
      const w = new Worker(new URL('../../../workers/memoryGraphLayout.worker.ts', import.meta.url), { type: 'module' })
      w.onerror = (e) => fail(new Error(`memory graph layout failed: ${e.message}`))
      w.onmessageerror = () => fail(new Error('memory graph layout sent an unreadable result'))
      w.onmessage = (e: MessageEvent<LayoutResponse>) => {
        const pending = pendingRef.current
        if (!live || !pending || e.data.id !== pending.id) return
        pendingRef.current = null
        try {
          const { model, turned } = pending
          const positions = turned ? upright(e.data.positions) : e.data.positions
          const sides = lookRef.current.fillStage ? nameSides(model.nodes, positions, renderer.getDimensions()) : null
          const scale = seedScale(model.nodes.size)
          const { clusters } = e.data
          const slots = assignClusterSlots(clusters, (id) => model.nodes.get(id)?.facts ?? 0)
          clustersRef.current = { slots, sizes: clusterSizes(clusters) }
          for (const [id, attrs] of model.nodes) {
            const cluster = clusters[id] ?? null
            const slot = cluster === null ? null : (slots.get(cluster) ?? null)
            const side = sides?.get(id)
            g.addNode(id, {
              ...attrs,
              ...(positions[id] ?? seedPosition(id, scale)),
              ...nodePaint(colorsRef.current, slot),
              cluster,
              slot,
              ...(side && { labelPosition: side }),
            })
          }
          for (const [id, attrs] of model.edges) g.addEdgeWithKey(id, attrs.source, attrs.target, { ...attrs, ...edgePaintBetween(g, colorsRef.current, attrs) })
          modelRef.current = model
          if (zoomedRef.current) renderer.setEdgesState(g.edges(), { zoomed: true })
          applyVisibility(g, renderer, visibleRef.current)
          syncFocus(g, renderer, visibleRef.current, focusRef.current, true)
          renderer.refresh()
          // Freeze the normalisation frame at the laid-out graph's extent: otherwise a merged node
          // outside it rescales the frame, and the whole picture shifts under a still camera.
          const { x, y } = renderer.getBBox()
          renderer.setCustomBBox({ x: [x[0], x[1]], y: [y[0], y[1]] })
          const fit = lookRef.current.fillStage ? fillTo : fitTo
          fit(renderer, [...visibleIds(visibleRef.current).entities], false, fail)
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

    const camera = renderer.getCamera()
    camera.on('updated', () => {
      if (!live) return
      const zoomed = camera.ratio < RELATION_LABEL_RATIO
      if (zoomed === zoomedRef.current) return
      zoomedRef.current = zoomed
      renderer.setEdgesState(g.edges(), { zoomed })
    })
    renderer.on('clickNode', ({ node }) => handlers.current.onEntityClick(node))
    renderer.on('clickEdge', ({ edge }) => handlers.current.onFactClick(edge))
    renderer.on('clickStage', () => handlers.current.onBackgroundClick())
    // Sigma reports a move from one node to the next as a leave then an enter in one task: the
    // focus follows once, after both, so the move restyles only what differs between the two
    // neighbourhoods instead of clearing the focus and lighting it again. While the pointer is
    // pressed (a drag pans the stage) the focus waits for the release, so a drag across nodes
    // changes no focus until then (Sigma's own hover still restyles the hovered item).
    let pressed = false
    let hoverQueued = false
    const followHover = () => {
      hoverQueued = false
      if (live && !pressed) syncFocus(g, renderer, visibleRef.current, focusRef.current)
    }
    const hover = (node: string | null) => {
      focusRef.current.hovered = node
      if (pressed || hoverQueued) return
      hoverQueued = true
      queueMicrotask(followHover)
    }
    renderer.on('enterNode', ({ node }) => hover(node))
    renderer.on('leaveNode', () => hover(null))
    const press = () => {
      pressed = true
    }
    const release = () => {
      if (!pressed) return
      pressed = false
      followHover()
    }
    container.addEventListener('pointerdown', press)
    document.addEventListener('pointerup', release)
    document.addEventListener('pointercancel', release)
    // A release outside the window may never reach the document, which would leave the focus waiting.
    window.addEventListener('blur', release)

    const observer = new ResizeObserver(() => {
      renderer.resize()
      renderer.refresh({ skipIndexation: true })
    })
    observer.observe(container)

    const nodeByName = (name: string) => g.findNode((_, a) => a.label === name)
    const shownNode = (name: string) => {
      const id = nodeByName(name)
      return id === undefined || renderer.getNodeState(id).hidden ? undefined : id
    }
    const handle: MemoryGraphTestHandle = {
      ready: () => modelRef.current !== null && !renderer.getCamera().isAnimating(),
      mountCount: () => mounts,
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
      cameraRatio: () => camera.ratio,
      nodeColor: (name) => {
        const id = shownNode(name)
        return id === undefined ? null : (renderer.getNodeDisplayData(id)?.color ?? null)
      },
      nodeLabelVisibility: (name) => {
        const id = nodeByName(name)
        return id === undefined ? null : (renderer.getNodeDisplayData(id)?.labelVisibility ?? null)
      },
      relationLabelVisibility: (sourceName, targetName) => {
        const source = nodeByName(sourceName)
        const target = nodeByName(targetName)
        if (source === undefined || target === undefined) return null
        const edge = g.findEdge(source, target, (e) => !renderer.getEdgeState(e).hidden)
        return edge === undefined ? null : (renderer.getEdgeDisplayData(edge)?.labelVisibility ?? null)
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
    clustersRef.current = { slots: new Map(), sizes: new Map() }
    layoutCountRef.current = 0
    focusRef.current.hovered = null
    focusRef.current.lit = null
    focusRef.current.anchors = null
    zoomedRef.current = false
    return () => {
      live = false
      container.removeEventListener('pointerdown', press)
      document.removeEventListener('pointerup', release)
      document.removeEventListener('pointercancel', release)
      window.removeEventListener('blur', release)
      respawnRef.current = null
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
    if (!g || !renderer || !workerRef.current) return
    const next = graphModel(graph, lookRef.current.fillStage)
    const prev = modelRef.current
    if (prev === null) {
      // A request still running is stale now: restart the worker so only the latest request runs.
      if (pendingRef.current !== null) respawnRef.current?.()
      const scale = seedScale(next.nodes.size)
      const stage = { width: containerRef.current?.clientWidth ?? 0, height: containerRef.current?.clientHeight ?? 0 }
      // A filled stage taller than wide is laid out on its side, and the answer turned upright.
      const turned = lookRef.current.fillStage && stage.height > stage.width
      const request: LayoutRequest = {
        id: nextRequestRef.current++,
        input: {
          // The radius that is drawn, which a weight and not the number of links may set.
          nodes: [...next.nodes].map(([id, n]) => ({ id, ...seedPosition(id, scale), radius: n.size })),
          edges: [...next.edges.values()].map((e): [string, string] => [e.source, e.target]),
          view: turned ? { width: stage.height, height: stage.width } : stage,
        },
      }
      pendingRef.current = { id: request.id, model: next, turned }
      workerRef.current?.postMessage(request)
      return
    }
    const added = mergeModel(g, prev, next, colorsRef.current, renderer.getCustomBBox() ?? renderer.getBBox(), clustersRef.current)
    if (zoomedRef.current) renderer.setEdgesState(added, { zoomed: true })
    modelRef.current = next
    applyVisibility(g, renderer, visibleRef.current)
    syncFocus(g, renderer, visibleRef.current, focusRef.current, true)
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
    const fit = lookRef.current.fillStage ? fillTo : fitTo
    fit(renderer, [...visibleIds(visibleRef.current).entities], true)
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
    // A theme change repaints every node and link once; nothing moves or is laid out again.
    const g = graphRef.current
    if (g) paint(g, colors)
  }, [colors])

  return (
    <div className="relative">
      <div ref={containerRef} role="img" aria-label={label} className="h-[60dvh] min-h-80 w-full overflow-hidden rounded-lg" />
      {!laidOut && (
        <div role="status" className="absolute inset-0 flex items-center justify-center">
          <Spinner />
          <span className="sr-only">{t('memories.graph.layingOut')}</span>
        </div>
      )}
    </div>
  )
}
