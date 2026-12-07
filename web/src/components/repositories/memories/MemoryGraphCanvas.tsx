// The memory graph drawn by `@falkordb/canvas`. This module is the package's only importer, and the
// Graph view loads it with React.lazy, so the canvas, force-graph and d3 stay out of the main
// bundle; three.js loads only on a switch to 3D, which this component never makes.
import { useEffect, useRef } from 'react'
import '@falkordb/canvas'
import type { Data, FalkorDBCanvas, GraphLink, GraphNode } from '@falkordb/canvas'
import type { GraphColors } from '@/utils/memoryGraph'

interface MemoryGraphCanvasProps {
  data: Data
  colors: GraphColors
  selectedFactId: string | null
  selectedEntityId: string | null
  /** The canvas's accessible name; the detail panel is the text alternative. */
  label: string
  onFactClick: (factId: string) => void
  onEntityClick: (entityId: string) => void
  onBackgroundClick: () => void
}

type Handlers = Pick<MemoryGraphCanvasProps, 'onFactClick' | 'onEntityClick' | 'onBackgroundClick'>

/**
 * Mounts `<falkordb-canvas>` imperatively: the package types it in the global `JSX` namespace,
 * which @types/react 19 no longer reads. The canvas gets its data when `data` changes and its
 * colours and selection through `setConfig`; clicks are reported with the fact's or entity's ID.
 */
export default function MemoryGraphCanvas({
  data,
  colors,
  selectedFactId,
  selectedEntityId,
  label,
  onFactClick,
  onEntityClick,
  onBackgroundClick,
}: MemoryGraphCanvasProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<FalkorDBCanvas | null>(null)
  // The latest click callbacks, so the handlers given to the canvas once never go stale.
  const handlers = useRef<Handlers>({ onFactClick, onEntityClick, onBackgroundClick })
  useEffect(() => {
    handlers.current = { onFactClick, onEntityClick, onBackgroundClick }
  })

  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    const canvas = document.createElement('falkordb-canvas')
    canvas.style.display = 'block'
    canvas.style.width = '100%'
    canvas.style.height = '100%'
    container.appendChild(canvas)
    canvasRef.current = canvas
    const { width, height } = container.getBoundingClientRect()
    if (width > 0) canvas.setWidth(Math.floor(width))
    if (height > 0) canvas.setHeight(Math.floor(height))
    canvas.setConfig({
      captionsKeys: ['name'],
      // A repository's graph is many small components, which the default forces push far apart; the
      // fit then zooms out below the library's label threshold (zoom 1) and no caption is drawn.
      // Pull the components together and pack nodes closer (the default collision padding and link
      // distance dominate the spacing), and keep captions until the graph is far zoomed out. A
      // ~200-fact graph then fits a 280px-wide canvas at zoom ~0.38, and a 920px one at ~0.96.
      simulation: { centerStrength: 0.2, chargeStrength: -80 },
      layoutOptions: { force: { collisionPadding: 8, linkDistance: 20 } },
      largeGraph: { lowZoomThreshold: 0.25 },
      linkLineDash: (l: GraphLink) => (l.data.dashed ? [4, 4] : []),
      eventHandlers: {
        onNodeClick: (node: GraphNode) => handlers.current.onEntityClick(String(node.data.entityId)),
        onLinkClick: (link: GraphLink) => handlers.current.onFactClick(String(link.data.factId)),
        onBackgroundClick: () => handlers.current.onBackgroundClick(),
      },
    })
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const { width: w, height: h } = entry.contentRect
        if (w > 0) canvas.setWidth(Math.floor(w))
        if (h > 0) canvas.setHeight(Math.floor(h))
      }
    })
    observer.observe(container)
    return () => {
      observer.disconnect()
      canvas.remove()
      canvasRef.current = null
    }
  }, [])

  useEffect(() => {
    canvasRef.current?.setData(data)
  }, [data])

  useEffect(() => {
    const fontFamily = getComputedStyle(document.body).fontFamily
    canvasRef.current?.setConfig({
      backgroundColor: colors.background,
      foregroundColor: colors.foreground,
      isLinkSelected: (l: GraphLink) => selectedFactId !== null && l.data.factId === selectedFactId,
      isNodeSelected: (n: GraphNode) => selectedEntityId !== null && n.data.entityId === selectedEntityId,
      nodeStyle: { fontFamily },
      linkStyle: { fontFamily },
    })
  }, [colors, selectedFactId, selectedEntityId])

  return <div ref={containerRef} role="img" aria-label={label} className="h-[60vh] min-h-80 w-full overflow-hidden rounded-lg" />
}
