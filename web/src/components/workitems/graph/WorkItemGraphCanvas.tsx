// The work item graph drawn by Sigma.js (WebGL2) over a Graphology graph. This module is the only one
// of the Graph view that imports `sigma`, `graphology`, `@sigma/node-border` and `@sigma/utils`, and
// the view loads it with React.lazy, so none of them reach the main bundle. The layout runs in the
// memory graph's layout worker; this module imports only types from the layout module, so
// ForceAtlas2, Louvain and Noverlap stay out of this chunk too.
import { useEffect, useImperativeHandle, useRef, useState, type Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { MultiDirectedGraph } from 'graphology'
import Sigma from 'sigma'
import { extremityArrow, layerDashed, layerPlain, pathCurved, pathLine } from 'sigma/rendering'
import { layerBorder } from '@sigma/node-border'
import { getCameraStateToFitViewportToNodes } from '@sigma/utils'
import { Spinner } from '@/components/ui/Spinner'
import type { LayoutRequest, LayoutResponse } from '@/utils/memoryGraphLayout'
import { placeNear, placementScales, seedPosition, type Point } from '@/utils/memoryGraphModel'
import type { GraphEdge, GraphNode, WorkItemGraph } from '@/utils/workItemGraph'
import type { AgentMark, ReadyRule } from '@/utils/workItemGraphAgents'
import type { NodeLocator } from '@/utils/workItemGraphCards'
import { layerAgentMark } from '@/utils/workItemGraphAgentLayer'
import { nodeShapes } from '@/utils/workItemGraphShapes'
import {
  AGENT_MARK_BOX,
  agentInk,
  edgePaint,
  GAP_PX,
  HALO_PX,
  nodeNeedsRestyle,
  nodePaint,
  RING_PX,
  type EdgePaint,
  type NodePaint,
  type NodeShape,
  type WorkItemGraphColors,
} from '@/utils/workItemGraphPaint'
import { CARDS_CAP, cardsShow, DOUBLE_CLICK_SLOP_PX, DOUBLE_CLICK_WINDOW_MS, inView, needsInView } from '@/utils/workItemGraphZoom'

/**
 * What the card layer hands the canvas: a small card covers its node, so the wheel, a drag and a
 * double-click that start on one reach Sigma through these.
 */
export interface GraphCanvasControls {
  /** A wheel turn over a card: zooms as the same turn over the canvas would. */
  wheel(e: WheelEvent): void
  /** A left press over a card: Sigma's own press, so a drag from it pans the canvas. */
  press(e: PointerEvent): void
  /** A plain click on a node's card, `at` its `timeStamp`: a second click within the double-click window opens that node. */
  noteClick(nodeId: string, clientX: number, clientY: number, at: number): void
}

export interface WorkItemGraphCanvasProps {
  ref?: Ref<GraphCanvasControls>
  graph: WorkItemGraph
  colors: WorkItemGraphColors
  /** Whether the nodes with no line show; the camera refits to what shows when it changes. */
  showUnlinked: boolean
  /** A new `seq` moves the camera to the node (`null`: no request yet); the view selects it. */
  focusRequest: { nodeId: string; seq: number } | null
  /** A new value refits the camera to the shown nodes. */
  fitSeq: number
  /** The canvas's accessible name. */
  label: string
  /** The node under the pointer with its position in pixels from the canvas's top-left; null when it leaves or the camera moves. */
  onHover: (hover: { node: GraphNode; point: Point } | null) => void
  /** A double-click opens the item here; Ctrl or Cmd with a click, and a middle click, in a new tab (`newTab`). */
  onOpen: (node: GraphNode, newTab: boolean) => void
  /** The selected node's ID (the view owns the selection), or null. */
  selectedId: string | null
  /** A left click on a node (no Shift, Ctrl or Cmd) gives that node; a click on the empty canvas gives null. */
  onSelect: (node: GraphNode | null) => void
  /** A left click on a node with Shift held and no Ctrl or Cmd. */
  onPinToggle: (node: GraphNode) => void
  /**
   * The canvas's frame: where any node is drawn now (`NodeLocator`, in pixels from the canvas's
   * top-left, with its full radius). Called synchronously, never through React state: with the locator
   * when the renderer starts, on every camera move, and after a resize, a merge, a visibility change and
   * a selection change; with null when the renderer stops. Only a camera move judges again whether cards
   * show; every other frame keeps the answer, past the cap aside (`cardsShow`'s `hold`).
   */
  onFrame: (locate: NodeLocator | null) => void
  /**
   * The node IDs with a card, sorted: the nodes in view while the camera is zoomed in past the fit far
   * enough for cards (`cardsShow`), else `[]`. Called only when the set changes, before that frame's
   * `onFrame`, and with `[]` when the renderer stops.
   */
  onCards: (ids: readonly string[]) => void
  /** From `lg` up, take the parent's full height instead of 60% of the window; below `lg` nothing changes. */
  fill?: boolean
  /** The agent mark of each node that has one, by node ID; a change restyles only the nodes whose mark changed. */
  agentMarks: ReadonlyMap<string, AgentMark>
  /** The nodes only the merged rule makes ready to close (`mergedReadyNodes`); a change restyles only the nodes it touches. */
  mergedReady: ReadonlySet<string>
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
    /** Which rule makes the node ready to close (it is drawn with the halo), or null. */
    readyRule: ReadyRule | null
    standIn: boolean
    /** The colour the node is drawn in: a faded node's differs. */
    fill: string
    visible: boolean
    /** The label attribute. */
    label: string
    /** The node has the `selected` state, which always draws its label. */
    labelForced: boolean
    /** The agent mark drawn inside the dot, or null. */
    agentMark: AgentMark | null
    /** The node's shape, from its item type. */
    shape: NodeShape
    /** The node's drawn size in viewport pixels at the current camera; the pill's long half-extent. */
    size: number
  } | null
  /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
  viewportPoint(displayId: string): Point | null
  /** Display IDs of the highlighted nodes (the hovered or selected one and its neighbours, and the selected one), sorted; [] with no highlight. */
  highlightedNodes(): string[]
  /** The selected node's display ID, or null when nothing drawn is selected. */
  selectedNode(): string | null
  /** Display IDs of the nodes with a card (the last set `onCards` reported), sorted; [] while dots show. */
  cards(): string[]
  /** Whether Sigma draws node labels (its `renderLabels` setting): off while cards show. */
  labels(): boolean
}

// Graphology's attribute types need index-signature-compatible object types, which interfaces are not.
// Every node and line also carries its colours for the theme (see `paint`).
type Flat<T> = { [K in keyof T]: T[K] }
interface NodeExtras {
  /** What the fill, ring and halo fade to: a ring or halo that is not drawn stays the canvas colour. */
  fadedColor: string
  fadedRingColor: string
  fadedHaloColor: string
  /** The agent mark's ink on a faded node: muted against the faded colour, transparent with no mark. */
  fadedAgentInk: string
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
type Handlers = Pick<WorkItemGraphCanvasProps, 'onHover' | 'onOpen' | 'onSelect' | 'onPinToggle' | 'onFrame' | 'onCards'>

const NO_COLOR = 'transparent'

/** How far apart the seed positions spread: wider for bigger graphs, so the layout starts untangled. */
const seedScale = (nodeCount: number) => 10 * Math.sqrt(nodeCount)

/**
 * A node's attributes. The paint module leaves the halo, gap and ring `transparent` where a node has
 * none, but the canvas draws those bands in its own colour instead. A transparent band mixes with its
 * neighbour in the shader's antialiasing and leaves a dark fringe, and a line that ends at the
 * node's edge would show through it.
 */
function nodeColors(colors: WorkItemGraphColors, node: GraphNode, mark: AgentMark | null, merged: boolean): NodePaint & NodeExtras {
  const paint = nodePaint(colors, node, mark, merged)
  const band = (color: string, whenDrawn = color) => (color === NO_COLOR ? colors.background : whenDrawn)
  return {
    ...paint,
    haloColor: band(paint.haloColor),
    gapColor: band(paint.gapColor),
    ringColor: band(paint.ringColor),
    fadedColor: colors.faded,
    fadedRingColor: band(paint.ringColor, colors.faded),
    fadedHaloColor: band(paint.haloColor, colors.faded),
    fadedAgentInk: paint.agentMark === null ? NO_COLOR : agentInk(colors.faded, true),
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

/** The agent marks by node ID, and the nodes the merged rule makes ready to close. */
type Marks = ReadonlyMap<string, AgentMark>
type Merged = ReadonlySet<string>

/** Gives every node and line its colours for the theme as attributes (one pass over each). */
function paint(graph: Graph, model: WorkItemGraph, colors: WorkItemGraphColors, marks: Marks, merged: Merged) {
  graph.updateEachNodeAttributes((id, a) => {
    const node = model.nodes.get(id)
    return node ? { ...a, ...nodeColors(colors, node, marks.get(id) ?? null, merged.has(id)) } : a
  })
  const edges = new Map(model.edges.map((e) => [e.key, e]))
  graph.updateEachEdgeAttributes((id, a) => {
    const edge = edges.get(id)
    return edge ? { ...a, ...edgeColors(colors, edge) } : a
  })
}

/**
 * The renderer: a node is a disc in its status colour inside, from the outside, a halo (ready to
 * close), a gap in the canvas colour and a ring (can start, blocked), all in pixels, with its agent's
 * mark, a glyph in the ink `agentInk` chose, drawn over the disc by `layerAgentMark`. A line is
 * straight and directed with an arrowhead where `head` says, curved when parallel, dashed when it
 * relates items. A node or line with the `faded` state takes the faded colour and loses its label; a
 * `highlighted` one draws on the top depth layer. A `selected` node draws there too, and always with
 * its label.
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
          // The agent mark: its glyph code (0 draws nothing) and the colour the layer paints it in.
          agentGlyph: { type: 'number', default: 0 },
          agentInk: { type: 'color', default: NO_COLOR },
          agentBox: { type: 'number', default: AGENT_MARK_BOX },
        },
        // Each item type's shape (`nodeShape`); the bands below follow its outline.
        shapes: nodeShapes(),
        layers: [
          layerBorder({
            borders: [
              { size: HALO_PX, mode: 'pixels', color: { attribute: 'haloColor' } },
              { size: GAP_PX, mode: 'pixels', color: { attribute: 'gapColor' } },
              { size: RING_PX, mode: 'pixels', color: { attribute: 'ringColor' } },
              { size: 0, fill: true, color: { attribute: 'fillColor' } },
            ],
          }),
          // Drawn over the disc, in `agentInk`. Not `@sigma/node-image`: its texture breaks picking.
          layerAgentMark({ glyphAttribute: 'agentGlyph', inkAttribute: 'agentInk', boxAttribute: 'agentBox' }),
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
    customNodeState: { hidden: false, highlighted: false, faded: false, selected: false },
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
        agentGlyph: { attribute: 'agentGlyph' },
        agentBox: { attribute: 'agentBox' },
        shape: { attribute: 'shape' },
        agentInk: { whenState: 'faded', then: { attribute: 'fadedAgentInk' }, else: { attribute: 'agentInk' } },
        // Highlighted or selected: an array `whenState` would need both states (Sigma ANDs its names).
        depth: { whenState: 'highlighted', then: 'topNodes', else: { whenState: 'selected', then: 'topNodes', else: 'nodes' } },
        label: { attribute: 'label' },
        labelColor: { attribute: 'labelColor' },
        labelSize: 11,
        labelFont: fontFamily,
        labelDepth: { whenState: 'highlighted', then: 'topNodes', else: { whenState: 'selected', then: 'topNodes', else: 'nodes' } },
        labelVisibility: { whenState: 'selected', then: 'visible', else: { whenState: 'faded', then: 'hidden', else: 'auto' } },
        visibility: { whenState: 'hidden', then: 'hidden', else: 'visible' },
        // A node takes a click; the cursor also tells the E2E spec that a hover has been resolved.
        cursor: 'pointer',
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
 * Frames the camera on the nodes, as `fitViewportToNodes` does, and returns the camera ratio the fit
 * aims for, which cards measure zoom against; null with no nodes (no move) or on a failure, which
 * `onError` takes and is otherwise ignored (the camera just stays). `@sigma/utils` types its renderer
 * parameter as a bare `Sigma`, which a renderer with typed attributes and states is not assignable to.
 */
function fitTo(renderer: Renderer, nodes: string[], animate: boolean, onError?: (err: Error) => void): number | null {
  if (nodes.length === 0) return null
  let state: ReturnType<typeof getCameraStateToFitViewportToNodes>
  try {
    // It throws for a node with no display data yet (one a merge added before the next render).
    state = getCameraStateToFitViewportToNodes(renderer as unknown as Sigma, nodes)
  } catch (err) {
    onError?.(err instanceof Error ? err : new Error(String(err)))
    return null
  }
  const camera = renderer.getCamera()
  if (animate) void camera.animate(state)
  else camera.setState(state)
  return state.ratio
}

/** Whether two sorted ID lists hold the same IDs. */
function sameIds(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((id, i) => id === b[i])
}

/** The set reported while dots show. */
const NO_CARDS: readonly string[] = []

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

/** What a focus has lit, with the hovered node and the selected one that drive it. */
interface FocusTracker {
  hovered: string | null
  /** The selected node, as last applied to the renderer's `selected` state. */
  selected: string | null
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
 * The focus's lit set: the neighbourhood of the hovered node, else of the selected one, and the
 * selected node itself whatever is hovered (it is never faded). Null when neither is drawn.
 */
function litFor(graph: Graph, tracker: FocusTracker): FocusTracker['lit'] {
  const id = tracker.hovered ?? tracker.selected
  const lit = id === null ? null : litAround(graph, id)
  const selected = tracker.selected
  if (selected === null || !graph.hasNode(selected) || lit?.nodes.has(selected)) return lit
  const withSelected = lit ?? { nodes: new Set<string>(), edges: new Set<string>() }
  withSelected.nodes.add(selected)
  return withSelected
}

/**
 * Lights the focus (`litFor`) and fades the rest, through the `highlighted` and `faded` states. With
 * a focus every node and line is one or the other (hidden nodes included, so a toggle needs no pass);
 * without one, neither. A move from one focus to another
 * touches only the items that enter or leave it. Lighting a focus from nothing, or clearing it,
 * touches every item once; so does `all`, which a change of the graph needs, since the diff can't
 * know about new items.
 */
function syncFocus(graph: Graph, renderer: Renderer, tracker: FocusTracker, all = false) {
  const next = litFor(graph, tracker)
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
  marks: Marks,
  merged: Merged,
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
    return node ? { ...a, ...node, ...nodeColors(colors, node, marks.get(id) ?? null, merged.has(id)) } : a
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
    graph.addNode(id, { ...node, ...placeNear(id, placed, jitter, fallbackScale), ...nodeColors(colors, node, marks.get(id) ?? null, merged.has(id)) })
  }
  for (const e of next.edges) {
    if (e.source === e.target || graph.hasEdge(e.key)) continue
    graph.addEdgeWithKey(e.key, e.source, e.target, { ...e, ...edgeColors(colors, e) })
  }
}

/** The canvas container: 60% of the window high, and never under 20rem. */
const CONTAINER_CLASS = 'h-[60dvh] min-h-80 w-full overflow-hidden rounded-lg'

/**
 * Draws the graph. The first data is laid out once in a worker, with a spinner meanwhile; later data
 * is merged in place without a new layout or a camera move. The unlinked nodes are laid out with the
 * rest and hidden through state, so showing them moves nothing; the camera refits to what shows.
 */
export default function WorkItemGraphCanvas({
  ref,
  graph,
  colors,
  showUnlinked,
  focusRequest,
  fitSeq,
  label,
  onHover,
  onOpen,
  selectedId,
  onSelect,
  onPinToggle,
  onFrame,
  onCards,
  fill = false,
  agentMarks,
  mergedReady,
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
  const handlers = useRef<Handlers>({ onHover, onOpen, onSelect, onPinToggle, onFrame, onCards })
  const colorsRef = useRef(colors)
  // The latest agent marks and merged-ready nodes, which every paint of a node (first layout, merge, theme) reads.
  const marksRef = useRef(agentMarks)
  const mergedRef = useRef(mergedReady)
  const showUnlinkedRef = useRef(showUnlinked)
  const shownUnlinkedRef = useRef(showUnlinked)
  const focusRef = useRef<FocusTracker>({ hovered: null, selected: null, lit: null })
  // The camera ratio the last fit aimed for (the first layout's, the unlinked toggle's, Fit's), or
  // null before the first: cards measure zoom against it.
  const fitRatioRef = useRef<number | null>(null)
  // Gives the view the frame (`onCards`, then `onFrame`); set while the renderer lives.
  const reportFrameRef = useRef<((hold: boolean) => void) | null>(null)
  // Records a card's plain click as the first half of a double-click; set while the renderer lives.
  const noteClickRef = useRef<GraphCanvasControls['noteClick'] | null>(null)
  const [laidOut, setLaidOut] = useState(false)
  // A failed layout is rethrown during render, so the view's error boundary shows Retry.
  const [layoutError, setLayoutError] = useState<Error | null>(null)
  if (layoutError) throw layoutError

  useEffect(() => {
    handlers.current = { onHover, onOpen, onSelect, onPinToggle, onFrame, onCards }
    showUnlinkedRef.current = showUnlinked
  })

  // Copies of the card's events, dispatched on Sigma's mouse layer, where its own listeners take them.
  useImperativeHandle(
    ref,
    () => ({
      wheel: (e) => {
        rendererRef.current?.getMouseCaptor().container.dispatchEvent(
          new WheelEvent('wheel', {
            clientX: e.clientX,
            clientY: e.clientY,
            screenX: e.screenX,
            screenY: e.screenY,
            deltaX: e.deltaX,
            deltaY: e.deltaY,
            deltaZ: e.deltaZ,
            deltaMode: e.deltaMode,
            ctrlKey: e.ctrlKey,
            shiftKey: e.shiftKey,
            altKey: e.altKey,
            metaKey: e.metaKey,
            bubbles: true,
            cancelable: true,
          }),
        )
      },
      press: (e) => {
        rendererRef.current?.getMouseCaptor().container.dispatchEvent(
          new PointerEvent('pointerdown', {
            pointerId: e.pointerId,
            pointerType: e.pointerType,
            isPrimary: e.isPrimary,
            button: e.button,
            buttons: e.buttons,
            clientX: e.clientX,
            clientY: e.clientY,
            screenX: e.screenX,
            screenY: e.screenY,
            ctrlKey: e.ctrlKey,
            shiftKey: e.shiftKey,
            altKey: e.altKey,
            metaKey: e.metaKey,
          }),
        )
      },
      noteClick: (nodeId, clientX, clientY, at) => noteClickRef.current?.(nodeId, clientX, clientY, at),
    }),
    [],
  )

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
            g.addNode(id, {
              ...node,
              ...(e.data.positions[id] ?? seedPosition(id, scale)),
              ...nodeColors(colorsRef.current, node, marksRef.current.get(id) ?? null, mergedRef.current.has(id)),
            })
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
          fitRatioRef.current = fitTo(renderer, shownIds(model, showUnlinkedRef.current), false, fail) ?? fitRatioRef.current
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

    const locate: NodeLocator = (id) => {
      const point = viewportOf(id)
      return point ? { point, radius: g.getNodeAttribute(id, 'size') } : null
    }
    const camera = renderer.getCamera()

    // Whether cards show, and the set last reported through `onCards`.
    let cardsShown = false
    let reportedCards = NO_CARDS
    /**
     * Decides this frame's cards (`cardsShow`), switches Sigma's labels at a change of answer (and draws
     * then), and reports the set when it differs. Otherwise arithmetic and style writes only: the nodes
     * in view are collected only when they could change the answer or the set (`needsInView`), and the
     * canvas's size is Sigma's cached one.
     */
    const judgeCards = (hold: boolean) => {
      const fit = fitRatioRef.current
      const zoom = fit === null ? 0 : fit / camera.ratio
      const ids: string[] = []
      const points: Point[] = []
      if (needsInView(cardsShown, zoom, hold)) {
        const { width, height } = renderer.getDimensions()
        const stage = { w: width, h: height }
        // Past the cap the answer is no cards whatever the rest, so the walk stops there.
        g.someNode((id) => {
          const point = viewportOf(id)
          if (!point || !inView(point, stage)) return false
          ids.push(id)
          points.push(point)
          return points.length > CARDS_CAP
        })
      }
      const showing = cardsShow({ showing: cardsShown, zoom, points, hold })
      if (showing !== cardsShown) {
        cardsShown = showing
        renderer.setSetting('renderLabels', !showing)
        // A changed setting reloads every node at its raw coordinates and frames them only at the next
        // draw. This frame, and the commit that mounts the cards, read positions before that, and when a
        // zoom ends here nothing places them again: draw now.
        renderer.refresh()
        if (showing) {
          // A card replaces the hovered dot's tooltip and highlight.
          focusRef.current.hovered = null
          queueFocus()
          showHover(null)
        }
      }
      const next = showing ? ids.sort() : NO_CARDS
      if (sameIds(next, reportedCards)) return
      reportedCards = next
      handlers.current.onCards(next)
    }
    /** `hold` on every frame but a camera move's: only a camera move judges the cards again. */
    const reportFrame = (hold: boolean) => {
      judgeCards(hold)
      handlers.current.onFrame(locate)
    }
    reportFrameRef.current = reportFrame

    camera.on('updated', () => {
      if (!live) return
      reportFrame(false)
      if (!hoverShown) return
      hoverShown = false
      handlers.current.onHover(null)
    })

    renderer.on('enterNode', ({ node }) => {
      // A card stands over the dot while cards show: no tooltip, no highlight.
      if (cardsShown) return
      focusRef.current.hovered = node
      queueFocus()
      showHover(node)
    })
    renderer.on('leaveNode', () => {
      // The selection's highlight stays: the focus falls back to it.
      focusRef.current.hovered = null
      queueFocus()
      showHover(null)
    })
    // The node a plain click selected, and where and when: the selection can open the dock, which
    // narrows the canvas and moves every node before the second click of a double-click lands, so
    // Sigma resolves that click against the new positions (empty canvas, or another node). A second
    // click on the first one's screen point within the window opens the node the first one hit. A
    // click on a node's card, which Sigma never sees, is recorded here too (`noteClick`). `at` is the
    // click's own `timeStamp`: the page handles the second click late while it opens the dock.
    let lastClick: { node: string; x: number; y: number; at: number; onCard: boolean } | null = null
    noteClickRef.current = (node, x, y, at) => {
      lastClick = { node, x, y, at, onCard: true }
    }
    const pointOf = (original: MouseEvent | TouchEvent) =>
      'clientX' in original ? { x: original.clientX, y: original.clientY } : null
    const firstClickNode = (original: MouseEvent | TouchEvent) => {
      const first = lastClick
      lastClick = null
      const point = pointOf(original)
      if (!first || !point || original.timeStamp - first.at > DOUBLE_CLICK_WINDOW_MS) return null
      if (Math.hypot(point.x - first.x, point.y - first.y) > DOUBLE_CLICK_SLOP_PX) return null
      return nodeOf(first.node)
    }
    // The dock also pushes the canvas down (the filters wrap) and covers its end, so the second click of
    // a double-click can land outside the canvas, where Sigma never sees it: on the filters, on the dock
    // or on the item's own card. It opens the node and reaches nothing under it. A disabled button sends
    // no click, only its pointer events, so over one the release counts.
    const onClickOutside = (e: MouseEvent) => {
      const target = e.target instanceof Element ? e.target : null
      if (!target || container.contains(target)) return
      if (e.type === 'pointerup' ? e.button !== 0 || !target.closest(':disabled') : e.detail === 0) return
      // The card layer opens a small card's item itself when the second click lands on a card.
      if (e.type === 'click' && lastClick?.onCard && target.closest('[data-graph-cards]')) return
      const item = firstClickNode(e)
      if (!item || e.shiftKey || e.ctrlKey || e.metaKey) return
      e.stopPropagation()
      e.preventDefault()
      handlers.current.onOpen(item, false)
    }
    window.addEventListener('click', onClickOutside, true)
    window.addEventListener('pointerup', onClickOutside, true)
    // A click on the empty canvas clears the selection, unless it is the second half of a double-click
    // on a card that moved away under it (a dot's own first click never arrives here within the window:
    // Sigma reports the second as a double-click; Sigma never sees a card's).
    renderer.on('clickStage', ({ event }) => {
      const original = event.original
      const item = firstClickNode(original)
      if (item && !original.shiftKey && !original.ctrlKey && !original.metaKey) {
        handlers.current.onOpen(item, false)
        return
      }
      handlers.current.onSelect(null)
    })
    // A click on the empty canvas within the double-click window of a node click arrives as this
    // alone; it clears the selection too, and Sigma's zoom on it stays, unless it is the second
    // half of a double-click on a node that moved away under it.
    renderer.on('doubleClickStage', ({ event, preventSigmaDefault }) => {
      const original = event.original
      const item = firstClickNode(original)
      if (!item) {
        handlers.current.onSelect(null)
        return
      }
      // As on a node: no zoom, and nothing more with Shift, Ctrl or Cmd held.
      preventSigmaDefault()
      if (!original.ctrlKey && !original.metaKey && !original.shiftKey) handlers.current.onOpen(item, false)
    })
    // The first click of a double-click arrives here and selects (or with Shift, toggles the node's
    // pinned card); Sigma reports the second as a double-click only. A plain second click after a card's
    // first arrives here too, on the node under the card: the full card that replaced the small one is
    // hidden until it is measured, so the click can reach the canvas. It opens the card's node.
    renderer.on('clickNode', ({ node, event }) => {
      const original = event.original
      const first = firstClickNode(original)
      if ('button' in original && original.button !== 0) return
      const item = nodeOf(node)
      if (!item) return
      if (first && !original.ctrlKey && !original.metaKey && !original.shiftKey) {
        handlers.current.onOpen(first, false)
        return
      }
      if (original.ctrlKey || original.metaKey) {
        handlers.current.onOpen(item, true)
        return
      }
      const point = pointOf(original)
      if (point) lastClick = { node, ...point, at: original.timeStamp, onCard: false }
      if (original.shiftKey) handlers.current.onPinToggle(item)
      else handlers.current.onSelect(item)
    })
    renderer.on('doubleClickNode', ({ node, event, preventSigmaDefault }) => {
      // No zoom. With Ctrl or Cmd held, the first click has already opened a new tab; with Shift, it has
      // toggled the node's pinned card.
      preventSigmaDefault()
      const original = event.original
      const first = firstClickNode(original)
      if (original.ctrlKey || original.metaKey || original.shiftKey) return
      const item = first ?? nodeOf(node)
      if (item) handlers.current.onOpen(item, false)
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
      reportFrame(true)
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
          readyToClose: a.readyRule !== null,
          readyRule: a.readyRule,
          standIn: a.standIn,
          fill: renderer.getNodeDisplayData(id)?.color ?? a.color,
          visible: !hidden,
          label: a.label,
          labelForced: renderer.getNodeState(id).selected,
          agentMark: a.agentMark,
          // What Sigma draws (its `shape` style), not the attribute it reads, so a broken style shows.
          shape: (renderer.getNodeDisplayData(id)?.shape ?? 'circle') as NodeShape,
          size: renderer.scaleSize(a.size),
        }
      },
      viewportPoint: (displayId) => {
        const id = nodeByDisplayId(displayId)
        return id === undefined ? null : viewportOf(id)
      },
      highlightedNodes: () =>
        [...(focusRef.current.lit?.nodes ?? [])].flatMap((id) => (g.hasNode(id) ? [g.getNodeAttribute(id, 'displayId')] : [])).sort(),
      selectedNode: () => {
        const id = focusRef.current.selected
        return id !== null && g.hasNode(id) ? g.getNodeAttribute(id, 'displayId') : null
      },
      cards: () => reportedCards.flatMap((id) => (g.hasNode(id) ? [g.getNodeAttribute(id, 'displayId')] : [])).sort(),
      labels: () => renderer.getSetting('renderLabels'),
    }
    const host = container as HTMLDivElement & { workItemGraph?: WorkItemGraphTestHandle }
    host.workItemGraph = handle

    graphRef.current = g
    rendererRef.current = renderer
    workerRef.current = worker
    drawnRef.current = null
    pendingRef.current = null
    layoutCountRef.current = 0
    focusRef.current = { hovered: null, selected: null, lit: null }
    fitRatioRef.current = null
    reportFrame(true)
    return () => {
      live = false
      respawnRef.current = null
      reportFrameRef.current = null
      noteClickRef.current = null
      window.removeEventListener('click', onClickOutside, true)
      window.removeEventListener('pointerup', onClickOutside, true)
      handlers.current.onCards(NO_CARDS)
      handlers.current.onFrame(null)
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

  // New marks or a new merged-ready set restyle only the nodes whose mark or merged flag changed, one
  // node at a time: a single-node update repaints with indexation, so it is safe on a node a merge has
  // just added (a bulk update is not), and it lays nothing out. Declared before the data effect, so a
  // merge in the same commit adds its nodes with these marks and flags.
  useEffect(() => {
    marksRef.current = agentMarks
    mergedRef.current = mergedReady
    const g = graphRef.current
    const model = drawnRef.current
    if (!g || !model) return
    const changed: [string, GraphNode, AgentMark | null, boolean][] = []
    g.forEachNode((id, a) => {
      const mark = agentMarks.get(id) ?? null
      const merged = mergedReady.has(id)
      const node = model.nodes.get(id)
      if (node && nodeNeedsRestyle(a, mark, merged)) changed.push([id, node, mark, merged])
    })
    for (const [id, node, mark, merged] of changed) g.mergeNodeAttributes(id, nodeColors(colorsRef.current, node, mark, merged))
  }, [agentMarks, mergedReady])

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
    mergeGraph(g, graph, colorsRef.current, renderer.getCustomBBox() ?? renderer.getBBox(), marksRef.current, mergedRef.current)
    drawnRef.current = graph
    // A node the merge added may be the selected one, and it starts without the state.
    const selected = focusRef.current.selected
    if (selected !== null && g.hasNode(selected)) renderer.setNodeState(selected, { selected: true })
    applyVisibility(g, renderer, graph, showUnlinkedRef.current)
    syncFocus(g, renderer, focusRef.current, true)
    reportFrameRef.current?.(true)
  }, [graph])

  useEffect(() => {
    if (shownUnlinkedRef.current === showUnlinked) return
    shownUnlinkedRef.current = showUnlinked
    const g = graphRef.current
    const renderer = rendererRef.current
    const model = drawnRef.current
    if (!g || !renderer || !model) return
    applyVisibility(g, renderer, model, showUnlinked)
    reportFrameRef.current?.(true)
    fitRatioRef.current = fitTo(renderer, shownIds(model, showUnlinked), true) ?? fitRatioRef.current
  }, [showUnlinked])

  useEffect(() => {
    if (fitSeqRef.current === fitSeq) return
    fitSeqRef.current = fitSeq
    const renderer = rendererRef.current
    const model = drawnRef.current
    if (!renderer || !model) return
    fitRatioRef.current = fitTo(renderer, shownIds(model, showUnlinkedRef.current), true) ?? fitRatioRef.current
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
    const camera = renderer.getCamera()
    // The camera works in the framed (normalised) space, which is where a node's display data is.
    void camera.animate(
      { x: display.x, y: display.y, ratio: Math.min(camera.ratio, FOCUS_RATIO) },
      { duration: FOCUS_DURATION_MS },
    )
  }, [focusRequest, laidOut])

  // The selection: the `selected` state moves from the old node to the new one only. Not applied while
  // the first layout is pending: `laidOut` (a dependency) runs this again after it.
  useEffect(() => {
    const g = graphRef.current
    const renderer = rendererRef.current
    if (!g || !renderer || drawnRef.current === null) return
    const tracker = focusRef.current
    const prev = tracker.selected
    if (prev !== selectedId) {
      if (prev !== null && g.hasNode(prev)) renderer.setNodeState(prev, { selected: false })
      if (selectedId !== null && g.hasNode(selectedId)) renderer.setNodeState(selectedId, { selected: true })
      tracker.selected = selectedId
      syncFocus(g, renderer, tracker)
    }
    reportFrameRef.current?.(true)
  }, [selectedId, laidOut])

  useEffect(() => {
    colorsRef.current = colors
    const container = containerRef.current
    if (container) container.style.background = colors.background
    // A theme change repaints every node and line once; nothing moves or is laid out again.
    const g = graphRef.current
    const model = drawnRef.current
    if (g && model) paint(g, model, colors, marksRef.current, mergedRef.current)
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
