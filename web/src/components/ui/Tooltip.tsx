import { useState, useRef, useEffect, useLayoutEffect, useCallback, useId, type ReactNode } from 'react'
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

// What a tap already answers: a dialog, a menu, a page, a tick. A tap there opens no tooltip, which would lie over the
// answer with no mouse to leave it. A tap anywhere else (a badge, a date, a disabled button) does open it: that is a
// phone's only way to read it.
const ANSWERS_TAP = 'a[href], button:enabled:not([aria-disabled="true"]), [role="button"]:not([aria-disabled="true"])'

// --arrow-x points the arrow at the trigger where a window's edge keeps the box from centring on it.
const arrowStyle: Record<string, React.CSSProperties> = {
  top: { position: 'absolute', top: '100%', left: 'var(--arrow-x, 50%)', transform: 'translateX(-50%)' },
  bottom: { position: 'absolute', bottom: '100%', left: 'var(--arrow-x, 50%)', transform: 'translateX(-50%)' },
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
  // From the pointer, a tap or focus arriving to it leaving: the show delay, then the tooltip itself.
  const [armed, setArmed] = useState(false)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const triggerRef = useRef<HTMLSpanElement>(null)
  const tooltipRef = useRef<HTMLSpanElement>(null)
  const pointerType = useRef('')
  const [style, setStyle] = useState<React.CSSProperties | null>(null)
  // The shown tooltip describes its trigger, so a screen reader on a focused trigger reads it too.
  const tooltipId = useId()

  const updatePosition = useCallback(() => {
    if (!triggerRef.current || !tooltipRef.current) return
    const rect = triggerRef.current.getBoundingClientRect()
    const box = tooltipRef.current
    // The page's own width leaves out the scrollbar's gutter, where nothing is drawn. innerWidth counts it, and so does
    // clientWidth on a page too short to scroll.
    const at = tooltipPlacement(rect, { width: box.offsetWidth, height: box.offsetHeight }, position,
      { width: document.documentElement.offsetWidth, height: window.innerHeight }, maxWidth)
    // The arrow is 8 px wide and stays clear of the box's round corners.
    const arrowX = Math.max(8, Math.min(rect.left + rect.width / 2 - at.left, box.offsetWidth - 8))
    setStyle({ position: 'fixed', ...at, '--arrow-x': `${arrowX}px` } as React.CSSProperties)
  }, [position, maxWidth])

  // The content can change while the tooltip shows (a copy button's "Copied!"), and the box's width with it.
  useLayoutEffect(() => {
    if (visible) updatePosition()
  }, [visible, content, updatePosition])

  const hide = useCallback(() => {
    if (timerRef.current) clearTimeout(timerRef.current)
    timerRef.current = null
    setVisible(false)
    setArmed(false)
    setStyle(null)
  }, [])

  useEffect(() => {
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current)
    }
  }, [])

  // A wheel or a finger (a zoom or a scroll the user makes) can move the trigger out from under a
  // still pointer, which fires no mouseleave, and the fixed tooltip would stay where the trigger was.
  // Either during the show delay cancels the show too. Scroll events are not listened to: a
  // page's own scrolling (a chat following its replies) would hide every tooltip under a
  // resting pointer. A press elsewhere closes what a tap opened: no mouse leaves, and iOS sends no
  // mouse events at all for a tap on plain content.
  useEffect(() => {
    if (!armed) return
    const onPress = (e: PointerEvent) => {
      if (!triggerRef.current?.contains(e.target as Node)) hide()
    }
    const options = { capture: true, passive: true }
    window.addEventListener('wheel', hide, options)
    window.addEventListener('touchmove', hide, options)
    window.addEventListener('pointerdown', onPress, options)
    return () => {
      window.removeEventListener('wheel', hide, options)
      window.removeEventListener('touchmove', hide, options)
      window.removeEventListener('pointerdown', onPress, options)
    }
  }, [armed, hide])

  if (!content) return <>{children}</>

  function show() {
    // Hover and focus can both arm it; the later arming replaces the earlier timer, which would otherwise outlive hide().
    if (timerRef.current) clearTimeout(timerRef.current)
    setArmed(true)
    timerRef.current = setTimeout(() => setVisible(true), 300)
  }

  function handleTap(e: React.PointerEvent) {
    if (e.pointerType !== 'touch' || (e.target as Element).closest(ANSWERS_TAP)) return
    if (armed) hide()
    else show()
  }

  return (
    <span
      ref={triggerRef}
      className={`${className ?? 'relative inline-flex'}${focusable ? ` ${FOCUS_RING}` : ''}`}
      tabIndex={focusable ? 0 : undefined}
      aria-describedby={visible ? tooltipId : undefined}
      style={wrapperStyle}
      onPointerEnter={(e) => { pointerType.current = e.pointerType }}
      onPointerUp={handleTap}
      // A tap sends mouse events of its own after the finger lifts; handleTap has dealt with it.
      onMouseEnter={() => { if (pointerType.current !== 'touch') show() }}
      onMouseLeave={hide}
      // A press focuses the control too: only the keyboard's focus asks for its tooltip.
      onFocus={(e) => { if (e.target.matches(':focus-visible')) show() }}
      onBlur={hide}
    >
      {children}
      {visible && createPortal(
        <span
          ref={tooltipRef}
          id={tooltipId}
          className={`z-50 pointer-events-none w-max break-words rounded bg-gray-600 dark:bg-gray-600 px-2 py-1 text-xs text-white shadow-lg ${maxWidth ? 'whitespace-pre-line' : 'whitespace-normal'}`}
          role="tooltip"
          // One line where it fits, never wider than the window less the 4 px tooltipPlacement keeps on each side.
          style={{ ...(style ?? UNPLACED), maxWidth: maxWidth ? `min(${maxWidth}px, 100% - 8px)` : 'calc(100% - 8px)' }}
        >
          {content}
          <span className={`absolute border-4 ${arrowClasses[position]}`} style={arrowStyle[position]} />
        </span>,
        document.body,
      )}
    </span>
  )
}
