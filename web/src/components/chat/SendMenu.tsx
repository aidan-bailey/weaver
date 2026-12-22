import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactElement } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { Check, ChevronDown } from 'lucide-react'
import { BORDER, MUTED } from '@/components/ui/styles'
import { placePopover, type PopoverPlacement } from '@/utils/popoverPlacement'
import type { ChatSendMode } from '@/utils/sendMode'

interface SendMenuProps {
  /** The modes the chat offers, in the order listed. */
  modes: ChatSendMode[]
  /** The mode Send and Enter use. */
  defaultMode: ChatSendMode
  onDefaultChange: (mode: ChatSendMode) => void
  /** No turn runs, so every mode sends at once. */
  idle: boolean
  /** The chat cannot take messages: the menu stays shut. */
  disabled: boolean
  /** The box holds something to send. */
  canSend: boolean
  onPick: (mode: ChatSendMode) => void
}

const ITEM = 'w-full px-3 text-left hover:bg-gray-100 focus:bg-gray-100 focus:outline-none dark:hover:bg-gray-800 dark:focus:bg-gray-800'

/** 18rem wide, 0.25rem off the caret; upward, since the box usually sits at the bottom. */
const POPOVER = { minWidth: 288, gap: 4, inset: 8, above: true }

/** The caret beside Send: send in a chosen mode, or choose the mode Enter sends in. */
export function SendMenu({
  modes,
  defaultMode,
  onDefaultChange,
  idle,
  disabled,
  canSend,
  onPick,
}: SendMenuProps): ReactElement {
  const { t } = useTranslation()
  const baseId = useId()
  const menuId = `${baseId}-menu`
  const enterId = `${baseId}-enter`
  const [open, setOpen] = useState(false)
  // A box that stops taking messages shuts the menu for good: it must not come back, and take focus, by itself.
  if (open && disabled) setOpen(false)
  const shown = open && !disabled
  const caretRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const [placement, setPlacement] = useState<PopoverPlacement | null>(null)
  const ctrlEnter = /Mac|iPhone|iPad/.test(navigator.userAgent) ? '⌘+Enter' : 'Ctrl+Enter'

  const menuItems = (): HTMLElement[] =>
    Array.from(
      menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled), [role="menuitemradio"]') ?? [],
    )

  // The menu is portalled to the body and fixed against the caret: a box may sit in a scroller (the dock's pin),
  // which would clip it. It follows the caret as anything scrolls, and is placed before the first paint.
  useLayoutEffect(() => {
    const caret = caretRef.current
    const menu = menuRef.current
    if (!shown || !caret || !menu) return
    const place = () => {
      // A box hidden by an ancestor takes its menu with it.
      if (caret.getClientRects().length === 0) {
        setOpen(false)
        return
      }
      const viewport = document.documentElement
      const bounds = { top: 0, bottom: viewport.clientHeight, left: 0, right: viewport.clientWidth }
      // The natural height: the content's, though capped, plus the borders.
      const height = menu.scrollHeight + menu.offsetHeight - menu.clientHeight
      setPlacement(placePopover(caret.getBoundingClientRect(), height, bounds, POPOVER))
    }
    // Scrolling inside the menu moves nothing.
    const onScroll = (e: Event) => {
      if (!menu.contains(e.target as Node)) place()
    }
    place()
    const resize = new ResizeObserver(place)
    resize.observe(caret)
    window.addEventListener('resize', place)
    window.addEventListener('scroll', onScroll, true)
    return () => {
      resize.disconnect()
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', onScroll, true)
      setPlacement(null)
    }
    // What changes the menu's height: the idle line and the modes listed.
  }, [shown, idle, modes.length])

  // The menu opens with focus on its first item.
  useEffect(() => {
    if (shown) menuItems()[0]?.focus()
  }, [shown])

  // An outside press closes it, and leaves focus where the press put it.
  useEffect(() => {
    if (!shown) return
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node
      if (menuRef.current?.contains(target) || caretRef.current?.contains(target)) return
      setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  }, [shown])

  const closeMenu = (restoreFocus: boolean) => {
    setOpen(false)
    if (restoreFocus) caretRef.current?.focus()
  }

  const onMenuKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const items = menuItems()
    const at = items.indexOf(document.activeElement as HTMLElement)
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      items[(at + 1) % items.length]?.focus()
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      items[at > 0 ? at - 1 : items.length - 1]?.focus()
    } else if (e.key === 'Escape') {
      e.preventDefault()
      // A <Modal> around the box (the temp chat) closes on a document-level Escape; this one is the menu's alone.
      e.stopPropagation()
      closeMenu(true)
    } else if (e.key === 'Tab') {
      // The menu sits at the end of the body: Tab leaves it as if it followed the caret. Forward, the browser's
      // own Tab then moves on from the caret; back, the caret is the stop.
      closeMenu(true)
      if (e.shiftKey) e.preventDefault()
    }
  }

  const pick = (mode: ChatSendMode) => {
    // A disabled fieldset around the box (a close under way) reaches the caret, not the portalled menu.
    const off = caretRef.current?.matches(':disabled')
    closeMenu(true)
    if (!off) onPick(mode)
  }

  return (
    // The caret stretches to the height of the Send button beside it, whichever that is.
    <div className="relative flex">
      <button
        ref={caretRef}
        type="button"
        aria-label={t('chat.send.options')}
        aria-haspopup="menu"
        aria-expanded={shown}
        aria-controls={shown ? menuId : undefined}
        disabled={disabled}
        onClick={() => setOpen(!shown)}
        className="flex items-center rounded-md bg-indigo-600 px-1 text-white hover:bg-indigo-700 disabled:opacity-50"
      >
        <ChevronDown className="h-4 w-4" aria-hidden />
      </button>
      {shown &&
        createPortal(
          <div
            ref={menuRef}
            id={menuId}
            role="menu"
            aria-label={t('chat.send.options')}
            // A press on the menu's own text keeps focus in it, so its keys still work.
            tabIndex={-1}
            onKeyDown={onMenuKeyDown}
            style={placement ?? { top: 0, left: 0 }}
            className={`fixed z-[60] w-72 overflow-y-auto overscroll-contain rounded-md border ${BORDER} bg-white py-1 shadow-lg focus:outline-none dark:bg-gray-900`}
          >
            {idle && <p className={`px-3 py-1 text-xs ${MUTED}`}>{t('chat.send.idle')}</p>}
            {modes.map((mode) => {
              const nameId = `${baseId}-${mode}-name`
              const hintId = `${baseId}-${mode}-hint`
              const keyId = `${baseId}-${mode}-key`
              const keys = mode === defaultMode ? 'Enter' : mode === 'now' ? ctrlEnter : null
              return (
                <button
                  key={mode}
                  type="button"
                  role="menuitem"
                  tabIndex={-1}
                  disabled={!canSend}
                  aria-labelledby={nameId}
                  aria-describedby={keys ? `${hintId} ${keyId}` : hintId}
                  onClick={() => pick(mode)}
                  className={`${ITEM} flex items-start gap-3 py-1.5 disabled:opacity-50`}
                >
                  <span className="min-w-0 flex-1">
                    <span id={nameId} className="block text-sm font-medium text-gray-800 dark:text-gray-100">
                      {t(`chat.send.mode.${mode}`)}
                    </span>
                    <span id={hintId} className={`block text-xs ${MUTED}`}>
                      {t(`chat.send.hint.${mode}`)}
                    </span>
                  </span>
                  {keys && (
                    <kbd id={keyId} className={`shrink-0 font-sans text-xs ${MUTED}`}>
                      {keys}
                    </kbd>
                  )}
                </button>
              )
            })}
            <div role="separator" className={`my-1 border-t ${BORDER}`} />
            <div role="group" aria-labelledby={enterId}>
              <p id={enterId} aria-hidden className={`px-3 py-1 text-xs font-medium ${MUTED}`}>
                {t('chat.send.enterSends')}
              </p>
              {modes.map((mode) => (
                <button
                  key={mode}
                  type="button"
                  role="menuitemradio"
                  aria-checked={mode === defaultMode}
                  tabIndex={-1}
                  onClick={() => onDefaultChange(mode)}
                  className={`${ITEM} flex items-center gap-2 py-1 text-sm text-gray-800 dark:text-gray-100`}
                >
                  <Check
                    className={`h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400 ${mode === defaultMode ? '' : 'invisible'}`}
                    aria-hidden
                  />
                  {t(`chat.send.mode.${mode}`)}
                </button>
              ))}
            </div>
          </div>,
          document.body,
        )}
    </div>
  )
}
