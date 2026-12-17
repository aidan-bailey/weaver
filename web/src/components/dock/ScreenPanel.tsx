import { useEffect, useMemo, useRef } from 'react'
import type { ReactElement } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { ChevronLeft, ChevronRight, Maximize2, Minimize2 } from 'lucide-react'
import type { AssistantScreen } from '@/api/assistantTypes'
import { Spinner } from '@/components/ui/Spinner'
import { useTheme } from '@/contexts/ThemeContext'
import { useAppSidebarEdge } from '@/hooks/useAppSidebarEdge'
import { useAssistantScreen } from '@/hooks/useAssistantScreens'
import { mockupFrameProps } from '@/utils/agentMockup'
import { getLocalizedError } from '@/utils/apiError'
import { composeScreen, pickFromMessage } from '@/utils/screenFrame'
import { closePanel, step, toggleWiden, type PanelState } from '@/utils/screenPanel'
import type { HeldPick } from '@/utils/screenPicks'

interface ScreenPanelProps {
  /** The chat whose screens these are; a pick the frame reports is held for it. */
  conv: string
  /** The chat's screens, oldest first, without their HTML. */
  screens: AssistantScreen[]
  state: PanelState
  onState: (f: (s: PanelState) => PanelState) => void
  /** Holds a pick on a chat: the listener calls it with the chat and the screen it was bound for. */
  onPick: (conv: string, p: HeldPick) => void
  /** The dock's width in CSS pixels: the panel's right edge, unless widened; clamped as the dock's own CSS clamps it. */
  dockWidth: number
  /** The narrow-window form: it fills the dock's body, and the dock's Chat / Screen switch is the way back. */
  inline: boolean
}

const BUTTON_CLASS =
  'inline-flex items-center gap-1 rounded-md p-1.5 text-xs font-medium text-gray-600 hover:bg-gray-100 disabled:opacity-40 disabled:hover:bg-transparent dark:text-gray-300 dark:hover:bg-gray-800'

/** True when an Escape belongs to a modal: its target is inside a dialog, or a modal dialog is open (focus may sit outside it). */
function forDialog(e: KeyboardEvent): boolean {
  return (e.target instanceof Element && e.target.closest('[role="dialog"]') !== null) || document.querySelector('[role="dialog"][aria-modal="true"]') !== null
}

/**
 * The screen an assistant agent shows beside its chat (design: docs/superpowers/specs/2026-12-15-assistant-screens-design.md,
 * "The panel"). At lg and up it is fixed over the page, from the app sidebar's right edge to the dock's left
 * edge below the top bar; `inline` fills the dock's body instead. The page is session-written HTML, so it is
 * drawn only through mockupFrameProps (docs/claude/session-written-html.md). Mount it only while the panel
 * shows: the frame lives and dies with it.
 */
export function ScreenPanel({ conv, screens, state, onState, onPick, dockWidth, inline }: ScreenPanelProps): ReactElement | null {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const sidebarEdge = useAppSidebarEdge()
  const { data, error } = useAssistantScreen(conv, state.shown)
  const frameRef = useRef<HTMLIFrameElement>(null)

  const shown = screens.find((s) => s.id === state.shown) ?? null
  const shownId = shown?.id ?? null
  const shownNumber = shown?.number ?? 0
  const shownTitle = shown?.title ?? ''
  const html = data && data.id === shownId ? (data.html ?? '') : null
  const page = useMemo(() => (html === null ? null : composeScreen(html, resolvedTheme)), [html, resolvedTheme])

  // A pick the frame reports is held on this chat and this screen: the effect captures both, so a pick
  // lands on the chat and screen its listener was bound for, whatever the page renders next, and a message
  // from any other window (the frame is the one this screen's `key` mounts, and a gone one has no window) is
  // ignored.
  useEffect(() => {
    if (shownId === null) return
    const onMessage = (e: MessageEvent) => {
      const pick = pickFromMessage(e, frameRef.current?.contentWindow)
      if (pick) onPick(conv, { screen: shownId, screenNumber: shownNumber, title: shownTitle, ...pick })
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [conv, shownId, shownNumber, shownTitle, onPick])

  // While widened, Esc brings the chat back, unless it was meant for a modal.
  const widened = state.widened && !inline
  useEffect(() => {
    if (!widened) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || forDialog(e)) return
      onState(toggleWiden)
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [widened, onState])

  if (!shown) return null

  const total = screens.reduce((n, s) => Math.max(n, s.number), 0)
  const previous = step(state, screens, -1)
  const next = step(state, screens, 1)

  const section = (
    <section
      role="complementary"
      aria-label={t('assistant.screens.label')}
      data-testid="screen-panel"
      className={
        inline
          ? 'flex min-h-0 flex-1 flex-col bg-white dark:bg-gray-900'
          : 'fixed bottom-0 z-35 flex flex-col pb-(--safe-bottom) border-r border-gray-200 bg-white dark:border-gray-700 dark:bg-gray-900'
      }
      style={inline ? undefined : { top: 'var(--app-header-h)', left: sidebarEdge, right: widened ? 0 : `min(${dockWidth}px, max(60vw, 420px))` }}
    >
      <header className="flex shrink-0 items-center gap-1 border-b border-gray-200 px-2 py-1.5 dark:border-gray-700">
        <button type="button" aria-label={t('assistant.screens.previous')} disabled={previous === state} onClick={() => onState((s) => step(s, screens, -1))} className={BUTTON_CLASS}>
          <ChevronLeft className="h-4 w-4" aria-hidden />
        </button>
        <button type="button" aria-label={t('assistant.screens.next')} disabled={next === state} onClick={() => onState((s) => step(s, screens, 1))} className={BUTTON_CLASS}>
          <ChevronRight className="h-4 w-4" aria-hidden />
        </button>
        <h2 className="min-w-0 flex-1 truncate px-1 text-sm font-medium text-gray-800 dark:text-gray-100" data-testid="screen-panel-header">
          {t('assistant.screens.header', { number: shown.number, total, title: shown.title })}
        </h2>
        {!inline && (
          <>
            <button type="button" onClick={() => onState(toggleWiden)} className={BUTTON_CLASS}>
              {state.widened ? <Minimize2 className="h-4 w-4" aria-hidden /> : <Maximize2 className="h-4 w-4" aria-hidden />}
              {state.widened ? t('assistant.screens.unwiden') : t('assistant.screens.widen')}
            </button>
            <button type="button" onClick={() => onState(closePanel)} className={BUTTON_CLASS}>
              {t('assistant.screens.showPage')}
            </button>
          </>
        )}
      </header>
      <div className="relative flex min-h-0 flex-1 flex-col">
        {error ? (
          <p className="px-4 py-3 text-sm text-red-600 dark:text-red-400" role="alert">
            {getLocalizedError(error, t, 'assistant.screens.loadFailed')}
          </p>
        ) : page !== null ? (
          <iframe
            {...mockupFrameProps(page)}
            ref={frameRef}
            key={shown.id}
            title={t('assistant.screens.frameTitle', { number: shown.number, title: shown.title })}
            data-testid="screen-frame"
            className="block h-full w-full flex-1 border-0"
          />
        ) : (
          <div className="flex flex-1 items-center justify-center">
            <Spinner />
          </div>
        )}
      </div>
    </section>
  )

  // Over the page, outside the dock's column, so the dock's own stacking and clipping don't reach it. Its z-35
  // is above what sticky-below-header (z-30) holds, the page's properties column and the dock, and below the
  // app sidebar's z-36 (so its tooltips show over the panel), the top bar (z-40) and modals (z-50).
  return inline ? section : createPortal(section, document.body)
}
