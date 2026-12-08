import { useRef } from 'react'
import type { KeyboardEvent, PointerEvent, ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ASSISTANT_MIN_WIDTH, assistantMaxWidth, clampAssistantWidth, dragAssistantWidth } from '@/utils/assistantWidth'

const KEY_STEP = 16

interface Props {
  width: number
  /** Called on every move while dragging, to show the new width. */
  onResize: (width: number) => void
  /** Called once the user lets go (or presses an arrow key), to keep the width. */
  onCommit: (width: number) => void
  /** Called on a double-click, to go back to the default width. */
  onReset: () => void
  /** The separator's accessible name; the assistant's by default. */
  label?: string
  /** The separator's `data-testid`; the assistant's by default. */
  testId?: string
}

/**
 * The draggable left edge of a right-hand dock (the assistant panel, the Agents dock). It is a focusable
 * separator, so the arrow keys resize the dock too. Hidden on phones, where
 * the dock fills the screen.
 */
export function AssistantResizeHandle({ width, onResize, onCommit, onReset, label, testId = 'assistant-resize' }: Props): ReactElement {
  const { t } = useTranslation()
  const drag = useRef<{ startX: number; startWidth: number; width: number } | null>(null)

  const end = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d) return
    drag.current = null
    if (e.currentTarget.hasPointerCapture(e.pointerId)) e.currentTarget.releasePointerCapture(e.pointerId)
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    if (d.width !== d.startWidth) onCommit(d.width)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.key === 'ArrowLeft' ? KEY_STEP : e.key === 'ArrowRight' ? -KEY_STEP : 0
    if (step === 0) return
    e.preventDefault()
    const next = clampAssistantWidth(width + step, window.innerWidth)
    onResize(next)
    onCommit(next)
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={label ?? t('assistant.resize')}
      aria-valuenow={width}
      aria-valuemin={ASSISTANT_MIN_WIDTH}
      aria-valuemax={assistantMaxWidth(window.innerWidth)}
      tabIndex={0}
      data-testid={testId}
      className="absolute inset-y-0 left-0 z-10 hidden w-1.5 -translate-x-1/2 cursor-col-resize touch-none transition-colors hover:bg-indigo-400/50 focus-visible:bg-indigo-500/60 focus-visible:outline-none active:bg-indigo-500/60 sm:block dark:hover:bg-indigo-400/40"
      onPointerDown={(e) => {
        if (e.button !== 0) return
        e.preventDefault()
        e.currentTarget.setPointerCapture(e.pointerId)
        drag.current = { startX: e.clientX, startWidth: width, width }
        document.body.style.cursor = 'col-resize'
        document.body.style.userSelect = 'none'
      }}
      onPointerMove={(e) => {
        const d = drag.current
        if (!d) return
        d.width = dragAssistantWidth(d.startWidth, d.startX, e.clientX, window.innerWidth)
        onResize(d.width)
      }}
      onPointerUp={end}
      onPointerCancel={end}
      onDoubleClick={onReset}
      onKeyDown={onKeyDown}
    />
  )
}
