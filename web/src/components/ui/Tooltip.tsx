import { useState, useRef, useEffect, useCallback, useId, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { tooltipPlacement } from '@/utils/tooltipPlacement'

interface TooltipProps {
  content: string | undefined
  children: ReactNode
  position?: 'top' | 'bottom' | 'left' | 'right'
  className?: string
  style?: React.CSSProperties
  maxWidth?: number
  /**
   * Makes the trigger a tab stop, so the tooltip shows for keyboard focus as it does for hover. Leave it off when the
   * children are focusable themselves (a button): their focus already bubbles to the trigger, and a second stop around
   * them would double every tab.
   */
  focusable?: boolean
}

const FOCUS_RING = 'rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500'

// Until it is placed, the tooltip is drawn fixed, capped and hidden at the window's corner, so it is measured at the
// size it draws: an unplaced inline box ignores maxWidth and measures its unwrapped width.
const UNPLACED: React.CSSProperties = { position: 'fixed', top: 0, left: 0, visibility: 'hidden' }

const arrowStyle: Record<string, React.CSSProperties> = {
  top: { position: 'absolute', top: '100%', left: '50%', transform: 'translateX(-50%)' },
  bottom: { position: 'absolute', bottom: '100%', left: '50%', transform: 'translateX(-50%)' },
  left: { position: 'absolute', left: '100%', top: '50%', transform: 'translateY(-50%)' },
  right: { position: 'absolute', right: '100%', top: '50%', transform: 'translateY(-50%)' },
}

const arrowClasses = {
  top: 'border-t-gray-600 dark:border-t-gray-600 border-x-transparent border-b-transparent',
  bottom: 'border-b-gray-600 dark:border-b-gray-600 border-x-transparent border-t-transparent',
  left: 'border-l-gray-600 dark:border-l-gray-600 border-y-transparent border-r-transparent',
  right: 'border-r-gray-600 dark:border-r-gray-600 border-y-transparent border-l-transparent',
}

export function Tooltip({ content, children, position = 'top', className, style: wrapperStyle, maxWidth, focusable }: TooltipProps) {
  const [visible, setVisible] = useState(false)
  // From the pointer or focus arriving to it leaving: the show delay, then the tooltip itself.
  const [armed, setArmed] = useState(false)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const triggerRef = useRef<HTMLSpanElement>(null)
  const tooltipRef = useRef<HTMLSpanElement>(null)
  const [style, setStyle] = useState<React.CSSProperties | null>(null)
  // The shown tooltip describes its trigger, so a screen reader on a focused trigger reads it too.
  const tooltipId = useId()

  const updatePosition = useCallback(() => {
    if (!triggerRef.current || !tooltipRef.current) return
    const rect = triggerRef.current.getBoundingClientRect()
    const box = tooltipRef.current
    const at = tooltipPlacement(rect, { width: box.offsetWidth, height: box.offsetHeight }, position,
      { width: window.innerWidth, height: window.innerHeight }, maxWidth)
    setStyle({ position: 'fixed', ...at })
  }, [position, maxWidth])

  useEffect(() => {
    if (visible) {
      // Use rAF to measure after the portal renders
      requestAnimationFrame(updatePosition)
    }
  }, [visible, updatePosition])

  useEffect(() => {
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current)
    }
  }, [])

  // A wheel (a zoom or a scroll the user makes) can move the trigger out from under a still
  // pointer, which fires no mouseleave, and the fixed tooltip would stay where the trigger was.
  // A wheel during the show delay cancels the show too. Scroll events are not listened to: a
  // page's own scrolling (a chat following its replies) would hide every tooltip under a
  // resting pointer.
  useEffect(() => {
    if (!armed) return
    const dismiss = () => {
      if (timerRef.current) clearTimeout(timerRef.current)
      timerRef.current = null
      setVisible(false)
      setArmed(false)
      setStyle(null)
    }
    const options = { capture: true, passive: true }
    window.addEventListener('wheel', dismiss, options)
    return () => window.removeEventListener('wheel', dismiss, options)
  }, [armed])

  if (!content) return <>{children}</>

  function show() {
    // Hover and focus can both arm it; the later arming replaces the earlier timer, which would otherwise outlive hide().
    if (timerRef.current) clearTimeout(timerRef.current)
    setArmed(true)
    timerRef.current = setTimeout(() => setVisible(true), 300)
  }

  function hide() {
    if (timerRef.current) clearTimeout(timerRef.current)
    timerRef.current = null
    setVisible(false)
    setArmed(false)
    setStyle(null)
  }

  return (
    <span
      ref={triggerRef}
      className={`${className ?? 'relative inline-flex'}${focusable ? ` ${FOCUS_RING}` : ''}`}
      tabIndex={focusable ? 0 : undefined}
      aria-describedby={visible ? tooltipId : undefined}
      style={wrapperStyle}
      onMouseEnter={show}
      onMouseLeave={hide}
      onFocus={show}
      onBlur={hide}
    >
      {children}
      {visible && createPortal(
        <span
          ref={tooltipRef}
          id={tooltipId}
          className={`z-50 pointer-events-none rounded bg-gray-600 dark:bg-gray-600 px-2 py-1 text-xs text-white shadow-lg animate-in fade-in duration-100 ${maxWidth ? 'whitespace-pre-line' : 'whitespace-nowrap'}`}
          role="tooltip"
          style={{ ...(style ?? UNPLACED), ...(maxWidth ? { maxWidth } : {}) }}
        >
          {content}
          <span className={`absolute border-4 ${arrowClasses[position]}`} style={arrowStyle[position]} />
        </span>,
        document.body,
      )}
    </span>
  )
}
