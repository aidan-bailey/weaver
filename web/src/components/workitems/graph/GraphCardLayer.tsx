import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  type FocusEvent,
  type MouseEvent,
  type PointerEvent,
  type Ref,
  type RefObject,
} from 'react'
import type { WorkflowStatus } from '@/api/workflows'
import type { GraphItemAssign } from '@/hooks/useGraphItemAssign'
import type { GraphItemMove } from '@/hooks/useGraphItemMove'
import type { Point } from '@/utils/memoryGraphModel'
import type { GraphNode, WorkItemGraph } from '@/utils/workItemGraph'
import type { NodeAgent } from '@/utils/workItemGraphAgents'
import {
  activateCard,
  clampPosition,
  closeCard,
  hangPosition,
  moveCard,
  nearestOnRect,
  pinCard,
  raiseCard,
  setCardDetails,
  toggleShiftCard,
  unpinCard,
  type GraphCards,
  type NodeAt,
  type NodeLocator,
  type Size,
} from '@/utils/workItemGraphCards'
import { DOUBLE_CLICK_SLOP_PX, DOUBLE_CLICK_WINDOW_MS, inPlacePosition, ZOOM_CARD, zoomCardSize } from '@/utils/workItemGraphZoom'
import { GraphSelectionCard } from './GraphSelectionCard'
import type { GraphCanvasControls } from './WorkItemGraphCanvas'
import { GraphZoomCard } from './GraphZoomCard'

export interface GraphCardLayerHandle {
  /** The canvas's frame: moves the small cards, the current card, the ring and the tie lines. */
  place(locate: NodeLocator | null): void
  /** A Shift-click on a dot: `toggleShiftCard` at the place a card would hang beside it. */
  shiftToggle(node: GraphNode): void
}

export interface GraphCardLayerProps {
  ref?: Ref<GraphCardLayerHandle>
  graph: WorkItemGraph
  /** Already synced by the view. */
  cards: GraphCards
  /**
   * The node IDs the canvas draws as cards (zoomed in), each a small card on its node; the current
   * item's unpinned card stands in place of its own, and the ring hides.
   */
  zoomed: readonly string[]
  /** The project's statuses, for the small cards' badges; none at the All level. */
  statuses?: WorkflowStatus[]
  /** The small cards' agent mark colour. */
  markInk: string
  /** A click on a small card: its item becomes current, as a click on its dot makes it. */
  onSelect: (node: GraphNode) => void
  /** The canvas, which takes the wheel turns, presses and clicks that land on a small card instead of its node. */
  canvas: RefObject<GraphCanvasControls | null>
  update: (fn: (s: GraphCards) => GraphCards) => void
  agents: ReadonlyMap<string, NodeAgent>
  move: GraphItemMove
  assign: GraphItemAssign
  hrefFor: (node: GraphNode) => string
  stageRef: RefObject<HTMLDivElement | null>
  onOpen: (node: GraphNode) => void
  onStartAgent: (node: GraphNode) => void
  /** A card became current by a click on it: the dock shows its item. */
  onActivate: (node: GraphNode) => void
  /** Whether a new card (a Shift-click's) opens with its Details. */
  detailsDefault: boolean
  /** A card's Details were opened or closed: the next new card starts that way. */
  onDetailsChange: (open: boolean) => void
}

/** How far a press on a pinned card's header, or on a small card, must move to be a drag, not a click. */
const DRAG_SLOP_PX = 4
/** The ring's gap outside the node's edge. */
const RING_GAP_PX = 3
/** A new card's size before any closed card has been measured. */
const FALLBACK_CARD: Size = { w: 320, h: 180 }

/** A drag of a pinned card's header in progress. */
interface Drag {
  id: string
  pointerId: number
  start: Point
  from: Point
  at: Point
  moved: boolean
}

/** The card that holds the focus: a small card, or a full one. */
interface Focused {
  id: string
  small: boolean
}

/** A pointer click on a small card, which a second click within the double-click window pairs with. */
interface CardClick {
  id: string
  x: number
  y: number
  /** The event's `timeStamp`, on `performance.now()`'s clock. */
  at: number
  shift: boolean
}

/** The element of `els` that holds `target`, by item ID. */
function cardOf(els: ReadonlyMap<string, HTMLElement>, target: EventTarget | null): string | null {
  if (!(target instanceof Node)) return null
  for (const [id, el] of els) if (el.contains(target)) return id
  return null
}

const translate = (p: Point) => `translate(${p.x}px, ${p.y}px)`

/** Centres a small card on its node, or hides it while the node isn't drawn. */
function placeZoomCard(el: HTMLElement, at: NodeAt | null) {
  if (!at) {
    el.style.visibility = 'hidden'
    return
  }
  el.style.transform = `${translate(at.point)} translate(-50%, -50%)`
  el.style.visibility = ''
}

/**
 * The open cards over the canvas: the current item's unpinned card hanging beside its dot, pinned
 * cards where they were put, the ring around the current dot, and a tie line from each pinned card to
 * its dot. It sits in the stage beside the canvas's container, so Sigma never sees a press on a card,
 * except what a small card hands it (`canvas`): its wheel turns, its left presses (a drag pans) and its
 * plain clicks (for a double-click that lands on the canvas).
 * While the canvas is zoomed in (`zoomed`), each node in view has a small card centred on it
 * (`GraphZoomCard`), and the current item's unpinned card stands in place of its small card instead of
 * hanging beside it; the small cards and that card share one stack, under the pinned cards.
 *
 * Cards render in item-ID order, so raising one never moves its element (a press stays on its target);
 * the order of `cards` sets their `zIndex`. Positions are written straight to styles: the canvas's frame
 * (`place`) moves the current card, the ring and the lines with arithmetic on cached sizes and never a
 * layout read, and leaves pinned cards alone. One `ResizeObserver` caches the stage's size (through the
 * layer's root, which fills the stage) and every card's, and places everything again.
 */
export function GraphCardLayer({
  ref,
  graph,
  cards,
  zoomed,
  statuses,
  markInk,
  onSelect,
  canvas,
  update,
  agents,
  move,
  assign,
  hrefFor,
  stageRef,
  onOpen,
  onStartAgent,
  onActivate,
  detailsDefault,
  onDetailsChange,
}: GraphCardLayerProps) {
  const rootRef = useRef<HTMLDivElement>(null)
  const ringRef = useRef<HTMLDivElement>(null)
  const cardEls = useRef(new Map<string, HTMLDivElement>())
  const lineEls = useRef(new Map<string, SVGLineElement>())
  // The small cards on their nodes, by item ID.
  const zoomEls = useRef(new Map<string, HTMLAnchorElement>())
  // Measured by the observer only: the stage's size and each card's, by item ID.
  const stageSize = useRef<Size>({ w: 0, h: 0 })
  const sizes = useRef(new Map<string, Size>())
  // The last closed card (Details shut) measured: a Shift-click's new card is placed as if it were this size.
  const closedSize = useRef<Size>(FALLBACK_CARD)
  // Where each card is drawn now (its top-left in the stage), for Pin and the tie lines.
  const drawnAt = useRef(new Map<string, Point>())
  // The canvas's last frame, and the cards as last committed: `place` runs between renders.
  const locateRef = useRef<NodeLocator | null>(null)
  const cardsRef = useRef(cards)
  // The nodes' agents as last committed: whether a small card has an agent row sets its height.
  const agentsRef = useRef(agents)
  // The root font size in pixels, which the small cards' rem sizes follow; read at each layout, not each frame.
  const remPx = useRef(16)
  // The zoomed set as last committed.
  const zoomedRef = useRef<ReadonlySet<string>>(new Set())
  const observerRef = useRef<ResizeObserver | null>(null)
  const dragRef = useRef<Drag | null>(null)
  // A drag just ended: the click that follows its release is not a click on the card.
  const swallowClick = useRef(false)
  // The card that last held the focus, so the focus can go back to the canvas when it closes, or into the
  // full card that replaces a small one.
  const focusedRef = useRef<Focused | null>(null)
  // The current card that takes the focus once it is placed, from the small card it replaced.
  const focusNextRef = useRef<string | null>(null)
  // Where a small card was last pressed, so its click can tell a pan from a click.
  const pressRef = useRef<{ id: string; x: number; y: number } | null>(null)
  // The last pointer click on a small card, so the second click of a double-click opens its item.
  const cardClickRef = useRef<CardClick | null>(null)
  // One ref callback per item for its card and its line, kept while the card is open: a new callback each
  // render would detach and attach the element again.
  const cardRefs = useRef(new Map<string, (el: HTMLDivElement | null) => (() => void) | undefined>())
  const lineRefs = useRef(new Map<string, (el: SVGLineElement | null) => (() => void) | undefined>())
  const zoomRefs = useRef(new Map<string, (el: HTMLAnchorElement | null) => void>())

  /**
   * Moves the small cards, the current unpinned card (onto its node while it has a small card's place,
   * else beside its dot), the ring and the tie lines to the frame. Style and attribute writes only.
   */
  const place = useCallback((locate: NodeLocator | null) => {
    locateRef.current = locate
    const s = cardsRef.current
    const stage = stageSize.current
    const current = s.current === null ? null : s.cards.find((c) => c.id === s.current)
    const at = current ? (locate?.(current.id) ?? null) : null

    for (const [id, el] of zoomEls.current) placeZoomCard(el, locate?.(id) ?? null)

    if (current && !current.pinned) {
      const el = cardEls.current.get(current.id)
      const size = sizes.current.get(current.id)
      if (el) {
        if (at && size) {
          const p = zoomedRef.current.has(current.id)
            ? inPlacePosition(at.point, size, stage, zoomCardSize(agentsRef.current.has(current.id), remPx.current))
            : hangPosition(at, size, stage)
          drawnAt.current.set(current.id, p)
          el.style.transform = translate(p)
          el.style.visibility = ''
          // Visible now, so it can take the focus from the small card it replaced.
          if (focusNextRef.current === current.id) {
            focusNextRef.current = null
            const active = document.activeElement
            if (!active || active === document.body) el.querySelector<HTMLElement>('button, a[href]')?.focus({ preventScroll: true })
          }
        } else {
          el.style.visibility = 'hidden'
        }
      }
    }

    // While the current item has a card in place of its dot, the card shows the selection.
    const ring = ringRef.current
    if (ring) {
      if (at && current && !zoomedRef.current.has(current.id)) {
        const d = 2 * (at.radius + RING_GAP_PX)
        ring.style.width = `${d}px`
        ring.style.height = `${d}px`
        ring.style.transform = translate({ x: at.point.x - d / 2, y: at.point.y - d / 2 })
        ring.style.display = ''
      } else {
        ring.style.display = 'none'
      }
    }

    for (const card of s.cards) {
      if (!card.pinned) continue
      const line = lineEls.current.get(card.id)
      if (!line) continue
      const dot = locate?.(card.id) ?? null
      const from = drawnAt.current.get(card.id)
      const size = sizes.current.get(card.id)
      const inside = dot !== null && dot.point.x >= 0 && dot.point.y >= 0 && dot.point.x <= stage.w && dot.point.y <= stage.h
      if (!inside || !from || !size) {
        line.style.display = 'none'
        continue
      }
      const end = nearestOnRect(dot.point, { ...from, ...size })
      line.setAttribute('x1', String(dot.point.x))
      line.setAttribute('y1', String(dot.point.y))
      line.setAttribute('x2', String(end.x))
      line.setAttribute('y2', String(end.y))
      line.style.display = ''
    }
  }, [])

  /**
   * Stacks the full cards in their order above the small cards (`z-[1]` to `z-[3]`), except the current
   * unpinned card while it stands in place of its small card: it shares their stack, at the selected
   * card's level, under a hovered small card.
   */
  const stack = useCallback(() => {
    const s = cardsRef.current
    s.cards.forEach((card, i) => {
      const el = cardEls.current.get(card.id)
      if (!el) return
      const inPlace = !card.pinned && card.id === s.current && zoomedRef.current.has(card.id)
      el.style.zIndex = String(inPlace ? 2 : 10 + i)
    })
  }, [])

  /** Writes every pinned card's transform, kept inside the stage, then places the rest. */
  const layout = useCallback(() => {
    remPx.current = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
    const stage = stageSize.current
    rootRef.current?.style.setProperty('--card-max-h', `${stage.h}px`)
    const drag = dragRef.current
    for (const card of cardsRef.current.cards) {
      if (!card.pinned || !card.at) continue
      const el = cardEls.current.get(card.id)
      const size = sizes.current.get(card.id)
      if (!el || !size) continue
      const p = drag?.id === card.id && drag.moved ? drag.at : clampPosition(card.at, size, stage)
      drawnAt.current.set(card.id, p)
      el.style.transform = translate(p)
      el.style.visibility = ''
    }
    place(locateRef.current)
  }, [place])

  // One observer for the stage and every card; a card's ref adds it. The stage is measured through the
  // root, which fills it: in the commit that mounts both, this effect runs before the stage's own ref is
  // attached. A layout effect: an observer reports each element once when it starts, before the first paint.
  useLayoutEffect(() => {
    const root = rootRef.current
    if (!root) return
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const box = entry.borderBoxSize[0]
        const size = { w: box.inlineSize, h: box.blockSize }
        if (entry.target === root) {
          stageSize.current = size
          continue
        }
        const id = cardOf(cardEls.current, entry.target)
        if (id === null) continue
        sizes.current.set(id, size)
        if (cardsRef.current.cards.find((c) => c.id === id)?.details === false) closedSize.current = size
      }
      layout()
    })
    observer.observe(root)
    for (const el of cardEls.current.values()) observer.observe(el)
    observerRef.current = observer
    return () => {
      observer.disconnect()
      observerRef.current = null
    }
  }, [layout])

  // A commit: the cards as they are now, stacked in their order and placed with the cached sizes (a new
  // card waits for its first measure, hidden).
  useLayoutEffect(() => {
    cardsRef.current = cards
    agentsRef.current = agents
    // The ref callbacks of items whose card (or line) has gone; their elements were detached in this commit.
    for (const id of cardRefs.current.keys()) if (!cards.cards.some((c) => c.id === id)) cardRefs.current.delete(id)
    for (const id of lineRefs.current.keys()) if (!cards.cards.some((c) => c.id === id && c.pinned)) lineRefs.current.delete(id)
    stack()
    layout()
  }, [cards, agents, layout, stack])

  // A new zoomed set: the ring shows or hides, and the current card moves onto its node or off it, at
  // once, not at the next frame.
  useLayoutEffect(() => {
    zoomedRef.current = new Set(zoomed)
    // The ref callbacks of small cards whose node left the set; their elements were detached in this commit.
    for (const id of zoomRefs.current.keys()) if (!zoomedRef.current.has(id)) zoomRefs.current.delete(id)
    stack()
    place(locateRef.current)
  }, [zoomed, place, stack])

  // After both commits above: a card with the focus that is gone hands the focus on, if the focus fell to
  // nowhere. A small card's goes to the full card now standing in its place, once that card is placed
  // (`place`; a card hidden until measured takes no focus); any other's to the canvas.
  useLayoutEffect(() => {
    const current = cards.cards.find((c) => c.id === cards.current && !c.pinned)
    const inPlace = current && zoomedRef.current.has(current.id) ? current.id : null
    const lost = () => {
      const active = document.activeElement
      return !active || active === document.body
    }
    // The card due to take the focus closed before it was placed.
    if (focusNextRef.current !== null && focusNextRef.current !== inPlace) {
      focusNextRef.current = null
      if (lost()) stageRef.current?.focus({ preventScroll: true })
    }
    const focused = focusedRef.current
    if (focused === null) return
    const gone = focused.small ? !zoomEls.current.has(focused.id) : !cards.cards.some((c) => c.id === focused.id)
    if (!gone) return
    focusedRef.current = null
    if (!lost()) return
    if (focused.small && focused.id === inPlace) {
      focusNextRef.current = focused.id
      place(locateRef.current)
    } else {
      stageRef.current?.focus({ preventScroll: true })
    }
  }, [cards, zoomed, place, stageRef])

  // A wheel turn over a small card zooms the canvas under it. Native and not passive (React's `onWheel`
  // is), so the page doesn't scroll; a full card keeps the wheel for its own content.
  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    const onWheel = (e: WheelEvent) => {
      if (cardOf(zoomEls.current, e.target) === null) return
      e.preventDefault()
      canvas.current?.wheel(e)
    }
    root.addEventListener('wheel', onWheel, { passive: false })
    return () => root.removeEventListener('wheel', onWheel)
  }, [canvas])

  /**
   * A Shift-click on a dot or a small card: the current item's card pins where it is drawn; a new card
   * where it would hang beside the dot, or beside the small card while the node has one, sized as the
   * last closed card measured (it has no size of its own yet).
   */
  const shiftToggle = useCallback(
    (node: GraphNode) => {
      const dot = locateRef.current?.(node.id) ?? null
      const beside = dot && zoomedRef.current.has(node.id) ? { point: dot.point, radius: ZOOM_CARD.w / 2 } : dot
      const at = drawnAt.current.get(node.id) ?? (beside ? hangPosition(beside, closedSize.current, stageSize.current) : { x: 0, y: 0 })
      update((s) => toggleShiftCard(s, node.id, detailsDefault, at))
    },
    [update, detailsDefault],
  )

  useImperativeHandle(ref, () => ({ place, shiftToggle }), [place, shiftToggle])

  /** Holds a card's root while it is mounted, measured by the observer. */
  const cardRef = (id: string) => {
    let fn = cardRefs.current.get(id)
    if (!fn) {
      fn = (el) => {
        if (!el) return
        cardEls.current.set(id, el)
        // Hidden until it is measured and placed.
        el.style.visibility = 'hidden'
        observerRef.current?.observe(el)
        return () => {
          observerRef.current?.unobserve(el)
          cardEls.current.delete(id)
          sizes.current.delete(id)
          drawnAt.current.delete(id)
        }
      }
      cardRefs.current.set(id, fn)
    }
    return fn
  }

  const lineRef = (id: string) => {
    let fn = lineRefs.current.get(id)
    if (!fn) {
      fn = (el) => {
        if (!el) return
        lineEls.current.set(id, el)
        return () => {
          lineEls.current.delete(id)
        }
      }
      lineRefs.current.set(id, fn)
    }
    return fn
  }

  /** Holds a small card while it is mounted, and centres it on its node from the last frame at once. */
  const zoomRef = (id: string) => {
    let fn = zoomRefs.current.get(id)
    if (!fn) {
      fn = (el) => {
        // A null, not a returned cleanup: `Link` merges this ref with its own, calls the merged one with
        // null on detach and drops what it returns, and detaches and attaches it again at every render.
        if (!el) {
          zoomEls.current.delete(id)
          return
        }
        zoomEls.current.set(id, el)
        placeZoomCard(el, locateRef.current?.(id) ?? null)
      }
      zoomRefs.current.set(id, fn)
    }
    return fn
  }

  /**
   * A left mouse or pen press on a small card is Sigma's too, so a drag from it pans the canvas. Any
   * press forgets the last one first, so a tap is never measured against an older mouse press.
   */
  const onZoomPointerDown = (node: GraphNode) => (e: PointerEvent<HTMLAnchorElement>) => {
    pressRef.current = null
    if (e.button !== 0 || e.pointerType === 'touch') return
    pressRef.current = { id: node.id, x: e.clientX, y: e.clientY }
    canvas.current?.press(e.nativeEvent)
  }

  /**
   * A small card's click, as a click on its dot: the end of a pan is nothing; a Ctrl or Cmd click is the
   * browser's (a new tab); Shift toggles its pinned card; otherwise its item becomes current. A pointer
   * click is recorded, here and on the canvas, as the first half of a double-click.
   */
  const onZoomClick = (node: GraphNode) => (e: MouseEvent<HTMLAnchorElement>) => {
    const pointer = e.detail !== 0
    const press = pressRef.current
    pressRef.current = null
    if (pointer && press?.id === node.id && Math.hypot(e.clientX - press.x, e.clientY - press.y) > DRAG_SLOP_PX) {
      e.preventDefault()
      return
    }
    if (e.ctrlKey || e.metaKey) return
    e.preventDefault()
    if (pointer) cardClickRef.current = { id: node.id, x: e.clientX, y: e.clientY, at: e.timeStamp, shift: e.shiftKey }
    if (e.shiftKey) {
      shiftToggle(node)
      return
    }
    onSelect(node)
    if (pointer) canvas.current?.noteClick(node.id, e.clientX, e.clientY, e.timeStamp)
  }

  /**
   * The first click of a double-click on a small card, when `e` is its second: a pointer click within the
   * window and the slop of it, wherever it lands (the first click may have put the item's full card there).
   */
  const secondClick = (e: MouseEvent) => {
    const first = cardClickRef.current
    if (!first || e.detail === 0 || e.timeStamp - first.at > DOUBLE_CLICK_WINDOW_MS) return null
    if (Math.hypot(e.clientX - first.x, e.clientY - first.y) > DOUBLE_CLICK_SLOP_PX) return null
    return first
  }

  // A press anywhere on a card brings it to the front.
  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    swallowClick.current = false
    const id = cardOf(cardEls.current, e.target)
    if (id !== null) update((s) => raiseCard(s, id))
  }

  // The second click of a double-click on a small card opens its item, and reaches nothing under it (a
  // control of the full card that replaced the small one). A click on a pinned card that isn't current
  // makes its item current, unless it is on Close or Pin or ends a drag. Captured, so these clicks stop here.
  const onClickCapture = (e: MouseEvent<HTMLDivElement>) => {
    const first = secondClick(e)
    if (first) {
      cardClickRef.current = null
      e.stopPropagation()
      e.preventDefault()
      const node = graph.nodes.get(first.id)
      if (node && !first.shift && !e.shiftKey && !e.ctrlKey && !e.metaKey) onOpen(node)
      return
    }
    if (swallowClick.current) {
      swallowClick.current = false
      e.stopPropagation()
      e.preventDefault()
      return
    }
    const id = cardOf(cardEls.current, e.target)
    const s = cardsRef.current
    const card = id === null ? undefined : s.cards.find((c) => c.id === id)
    if (!card?.pinned || card.id === s.current) return
    if (e.target instanceof Element && e.target.closest('[data-card-control]')) return
    const node = graph.nodes.get(card.id)
    if (!node) return
    update((x) => activateCard(x, card.id))
    onActivate(node)
  }

  /** The small or full card that holds `target`. */
  const focusedCard = (target: EventTarget | null): Focused | null => {
    const small = cardOf(zoomEls.current, target)
    if (small !== null) return { id: small, small: true }
    const id = cardOf(cardEls.current, target)
    return id === null ? null : { id, small: false }
  }
  const isFocused = (card: Focused) => focusedRef.current?.id === card.id && focusedRef.current.small === card.small

  const onFocus = (e: FocusEvent<HTMLDivElement>) => {
    const card = focusedCard(e.target)
    if (card !== null) focusedRef.current = card
  }
  // The focus left the cards, for another element or for nowhere: closing a card no longer takes it.
  // Removing the focused card can fire this with no `relatedTarget` too, so a move to nowhere is judged
  // once the task ends, and only while the card is still in the document.
  const onBlur = (e: FocusEvent<HTMLDivElement>) => {
    const card = focusedCard(e.target)
    if (card === null) return
    if (e.relatedTarget !== null) {
      if (focusedCard(e.relatedTarget) === null && isFocused(card)) focusedRef.current = null
      return
    }
    setTimeout(() => {
      const el = (card.small ? zoomEls : cardEls).current.get(card.id)
      if (isFocused(card) && el?.isConnected && !el.contains(document.activeElement)) focusedRef.current = null
    }, 0)
  }

  /**
   * Opens or shuts a card's Details from the state as it is now (the last committed cards, which a
   * second quick click reads after the first's render), and tells the view, which remembers the choice.
   */
  const toggleDetails = (id: string) => {
    const card = cardsRef.current.cards.find((c) => c.id === id)
    if (!card) return
    const open = !card.details
    update((s) => setCardDetails(s, id, open))
    onDetailsChange(open)
  }

  /** The drag handle's listeners for a pinned card's header. */
  const dragHandle = (id: string) => ({
    onPointerDown: (e: PointerEvent<HTMLDivElement>) => {
      if (e.button !== 0 || (e.target instanceof Element && e.target.closest('button'))) return
      const from = drawnAt.current.get(id)
      if (!from) return
      e.currentTarget.setPointerCapture(e.pointerId)
      const start = { x: e.clientX, y: e.clientY }
      dragRef.current = { id, pointerId: e.pointerId, start, from, at: from, moved: false }
    },
    onPointerMove: (e: PointerEvent<HTMLDivElement>) => {
      const drag = dragRef.current
      if (!drag || drag.id !== id || drag.pointerId !== e.pointerId) return
      const dx = e.clientX - drag.start.x
      const dy = e.clientY - drag.start.y
      if (!drag.moved && Math.hypot(dx, dy) < DRAG_SLOP_PX) return
      drag.moved = true
      const size = sizes.current.get(id)
      const el = cardEls.current.get(id)
      if (!size || !el) return
      drag.at = clampPosition({ x: drag.from.x + dx, y: drag.from.y + dy }, size, stageSize.current)
      drawnAt.current.set(id, drag.at)
      el.style.transform = translate(drag.at)
      place(locateRef.current)
    },
    onPointerUp: (e: PointerEvent<HTMLDivElement>) => {
      const drag = dragRef.current
      if (!drag || drag.id !== id || drag.pointerId !== e.pointerId) return
      dragRef.current = null
      if (!drag.moved) return
      // Only the click this release fires (dispatched in the same task) is the drag's.
      swallowClick.current = true
      setTimeout(() => {
        swallowClick.current = false
      }, 0)
      update((s) => moveCard(s, id, drag.at))
    },
    onPointerCancel: (e: PointerEvent<HTMLDivElement>) => {
      const drag = dragRef.current
      if (!drag || drag.id !== id || drag.pointerId !== e.pointerId) return
      dragRef.current = null
      layout()
    },
  })

  const shown = [...cards.cards].sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
  const pinned = shown.filter((c) => c.pinned)
  // The current item's unpinned card stands in place of its small card.
  const inPlace = cards.cards.find((c) => c.id === cards.current && !c.pinned)?.id ?? null
  const small = zoomed.flatMap((id) => {
    const node = id === inPlace ? undefined : graph.nodes.get(id)
    return node ? [node] : []
  })

  return (
    <div
      ref={rootRef}
      data-graph-cards
      className="pointer-events-none absolute inset-0 z-10"
      onPointerDown={onPointerDown}
      onClickCapture={onClickCapture}
      onFocus={onFocus}
      onBlur={onBlur}
    >
      {small.map((node) => (
        <GraphZoomCard
          key={node.id}
          ref={zoomRef(node.id)}
          node={node}
          agent={agents.get(node.id)}
          statuses={statuses}
          href={hrefFor(node)}
          current={node.id === cards.current}
          markInk={markInk}
          onClick={onZoomClick(node)}
          onPointerDown={onZoomPointerDown(node)}
        />
      ))}
      {shown.map((card) => {
        const node = graph.nodes.get(card.id)
        if (!node) return null
        return (
          <GraphSelectionCard
            key={card.id}
            ref={cardRef(card.id)}
            node={node}
            graph={graph}
            href={hrefFor(node)}
            move={move}
            assign={assign}
            agent={agents.get(node.id)}
            pinned={card.pinned}
            current={card.id === cards.current}
            headerProps={card.pinned ? dragHandle(card.id) : undefined}
            onPinToggle={() =>
              update((s) => (card.pinned ? unpinCard(s, card.id) : pinCard(s, card.id, drawnAt.current.get(card.id) ?? { x: 0, y: 0 })))
            }
            details={card.details}
            onDetailsToggle={() => toggleDetails(card.id)}
            onClose={() => update((s) => closeCard(s, card.id))}
            onOpen={() => onOpen(node)}
            onStartAgent={() => onStartAgent(node)}
          />
        )
      })}
      <div
        ref={ringRef}
        data-testid="work-item-graph-ring"
        className="pointer-events-none absolute left-0 top-0 rounded-full border-2 border-indigo-500"
        style={{ display: 'none' }}
      />
      <svg data-testid="work-item-graph-ties" aria-hidden="true" className="pointer-events-none absolute inset-0 h-full w-full overflow-visible">
        {pinned.map((card) => (
          <line
            key={card.id}
            ref={lineRef(card.id)}
            data-item={graph.nodes.get(card.id)?.displayId}
            className="stroke-indigo-400 dark:stroke-indigo-500"
            strokeWidth={1.5}
            style={{ display: 'none' }}
          />
        ))}
      </svg>
    </div>
  )
}
