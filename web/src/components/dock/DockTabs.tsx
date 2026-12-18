import { createElement, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Bot, Plus, X } from 'lucide-react'
import { AGENT_DOT } from '@/components/agent/styles'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import type { AgentSession } from '@/api/agentSessions'
import { MEANING_COLOR, sessionMeaning, sessionWord } from '@/utils/agentStatus'
import type { DockTabsModel } from '@/utils/dockTabs'
import { MARKER_CLASS, MARKER_LABEL } from './chatMarkers'

/** The shown chat's screens control: a `Screen N` button, or below lg a Chat / Screen switch. */
export interface DockScreenControl {
  /** The chat's newest screen number, which the button names. */
  number: number
  /** The screen shows: the panel is open, or below lg the Screen side of the switch is chosen. */
  open: boolean
  /** Below lg, where the screen takes the chat's place in the dock. */
  narrow: boolean
  onOpen: () => void
  onChat: () => void
}

interface DockTabsProps {
  model: DockTabsModel
  /** The item's active session, for its tab's dot and screen-reader word; null with no active agent. */
  session: AgentSession | null
  onChooseChat: (agent: string) => void
  onChooseLoom: () => void
  /** A chat tab's close control; Dock asks first when the chat is busy. */
  onCloseChat: (chatId: string) => void
  /** The shown chat's screens; absent for a chat with none. */
  screen?: DockScreenControl
}

function tabClass(pressed: boolean): string {
  return `flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium ${
    pressed
      ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
      : 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
  }`
}

/**
 * The item view's tab row, under the top line: a tab per chat on the item (the Assistant's first),
 * `+` for the agents without one, and, on the right, the loom agent's tab. A chat tab's marker and
 * the loom tab's status are descriptions, so each button's name stays the agent's.
 */
export function DockTabs({ model, session, onChooseChat, onChooseLoom, onCloseChat, screen }: DockTabsProps): ReactElement {
  const { t } = useTranslation()
  const baseId = useId()
  const loomStatusId = `${baseId}-loom`
  const menuId = `${baseId}-menu`
  const [menuOpen, setMenuOpen] = useState(false)
  const plusRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const selectedRef = useRef<HTMLDivElement>(null)
  const selectedButtonRef = useRef<HTMLButtonElement>(null)
  const focusAfterPick = useRef(false)
  const selectedKey = model.chats.find((c) => c.selected)?.agent.key ?? null
  const menuShown = menuOpen && model.plus.length > 0

  // A selection made elsewhere (the list, a send) may sit off the visible part of the row. Keyed on
  // the selected agent alone, not on the model: the model is rebuilt with every chat-list poll, and
  // a scroll back to the selected tab on each would undo the user scrolling the row.
  useEffect(() => {
    selectedRef.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [selectedKey])

  // A pick with the keyboard leaves focus on the chat it chose, once its tab is the selected one (`+`
  // may be gone by then, so focus can't wait on it). Keyed on the selected agent alone: only a change
  // of selection can be the pick's, and a poll that rebuilds the model must not move focus. Any change
  // ends the pick's claim, so a later selection made elsewhere never takes focus from where it is.
  useEffect(() => {
    if (!focusAfterPick.current) return
    focusAfterPick.current = false
    if (selectedKey !== null) selectedButtonRef.current?.focus()
  }, [selectedKey])

  const menuItems = (): HTMLElement[] => Array.from(menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])

  // The menu opens with focus on its first item.
  useEffect(() => {
    if (menuShown) menuItems()[0]?.focus()
  }, [menuShown])

  // An outside click closes it, and leaves focus where the click put it.
  useEffect(() => {
    if (!menuShown) return
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node
      if (menuRef.current?.contains(target) || plusRef.current?.contains(target)) return
      setMenuOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  }, [menuShown])

  const closeMenu = (restoreFocus: boolean) => {
    setMenuOpen(false)
    if (restoreFocus) plusRef.current?.focus()
  }

  const onMenuKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const items = menuItems()
    const at = items.indexOf(document.activeElement as HTMLElement)
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      items[(at + 1) % items.length]?.focus()
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      items[(at - 1 + items.length) % items.length]?.focus()
    } else if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      closeMenu(true)
    } else if (e.key === 'Tab') {
      // Focus moves on by itself; the menu has no business staying open behind it.
      closeMenu(false)
    }
  }

  const pickAgent = (key: string) => {
    closeMenu(false)
    focusAfterPick.current = true
    onChooseChat(key)
  }

  return (
    <div
      role="group"
      aria-label={t('dock.tabs.label')}
      data-testid="dock-tabs"
      className="relative flex items-center gap-1 border-b border-gray-200 px-3 py-1.5 dark:border-gray-700"
    >
      <ScrollableRow className="min-w-0" gradientFrom="from-white dark:from-gray-900" contentClassName="gap-1">
        {model.chats.map((chat) => {
          const Icon = agentIcon(chat.agent.icon)
          const label = agentLabel(chat.agent, t('assistant.title'))
          const markerId = `${baseId}-marker-${chat.agent.key}`
          const chatId = chat.chatId
          return (
            <div key={chat.agent.key} ref={chat.selected ? selectedRef : undefined} className="relative group/tab shrink-0">
              <button
                ref={chat.selected ? selectedButtonRef : undefined}
                type="button"
                aria-pressed={chat.selected}
                aria-describedby={chat.marker ? markerId : undefined}
                onClick={() => onChooseChat(chat.agent.key)}
                className={`${tabClass(chat.selected)} ${chatId ? 'pr-7' : ''}`}
              >
                <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden />
                <span className="max-w-[9rem] truncate">{label}</span>
                {chat.marker && <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${MARKER_CLASS[chat.marker]}`} />}
              </button>
              {chat.marker && (
                <span id={markerId} className="sr-only">
                  {t(MARKER_LABEL[chat.marker])}
                </span>
              )}
              {chatId && (
                <button
                  type="button"
                  aria-label={t('dock.tabs.close', { agent: label })}
                  onClick={() => onCloseChat(chatId)}
                  className={`absolute right-1 top-1/2 -translate-y-1/2 rounded p-0.5 text-gray-500 hover:bg-gray-200 hover:text-gray-700 focus:opacity-100 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-gray-200 ${
                    chat.selected ? 'opacity-100' : 'can-hover:opacity-0 group-hover/tab:opacity-100'
                  }`}
                >
                  <X className="h-3 w-3" aria-hidden />
                </button>
              )}
            </div>
          )
        })}
      </ScrollableRow>

      {model.plus.length > 0 && (
        <button
          ref={plusRef}
          type="button"
          aria-label={t('dock.tabs.add')}
          aria-haspopup="menu"
          aria-expanded={menuShown}
          aria-controls={menuShown ? menuId : undefined}
          onClick={() => setMenuOpen(!menuShown)}
          className="shrink-0 rounded-md p-1 text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800"
        >
          <Plus className="h-3.5 w-3.5" aria-hidden />
        </button>
      )}

      {screen && (
        <div className="flex shrink-0 items-center gap-1">
          {screen.narrow && (
            <button type="button" aria-pressed={!screen.open} onClick={screen.onChat} className={tabClass(!screen.open)}>
              {t('assistant.screens.chat')}
            </button>
          )}
          <button
            type="button"
            aria-pressed={screen.narrow ? screen.open : undefined}
            onClick={screen.onOpen}
            className={tabClass(screen.narrow && screen.open)}
            data-testid="screen-button"
          >
            {t('assistant.screens.button', { number: screen.number })}
          </button>
        </div>
      )}

      {model.loom && (
        <div className="ml-auto flex shrink-0 items-center border-l border-gray-200 pl-1 dark:border-gray-700">
          <button
            type="button"
            aria-pressed={model.loomSelected}
            aria-describedby={session ? loomStatusId : undefined}
            onClick={onChooseLoom}
            className={tabClass(model.loomSelected)}
          >
            {model.loomAgent ? (
              <>
                {/* createElement, not <Icon />: the icon is a lookup's result, which the compiler lint takes for a component made during render. */}
                {createElement(agentIcon(model.loomAgent.icon), { className: 'h-3.5 w-3.5 shrink-0', 'aria-hidden': true })}
                <span className="max-w-[9rem] truncate">{model.loomAgent.name}</span>
              </>
            ) : (
              <>
                <Bot className="h-3.5 w-3.5" aria-hidden />
                {t('dock.tabs.agent')}
              </>
            )}
            {session && <span aria-hidden className={`h-2 w-2 rounded-full ${AGENT_DOT[MEANING_COLOR[sessionMeaning(session)]]}`} />}
          </button>
          {session && (
            <span id={loomStatusId} className="sr-only">
              {sessionWord(session, t)}
            </span>
          )}
        </div>
      )}

      {menuShown && (
        // Laid over the content under the row, outside the scroller so nothing clips it.
        <div
          ref={menuRef}
          id={menuId}
          role="menu"
          aria-label={t('dock.tabs.addMenu')}
          onKeyDown={onMenuKeyDown}
          className="absolute left-3 right-3 top-full z-30 mt-1 max-h-[50dvh] overflow-y-auto overscroll-contain rounded-md border border-gray-200 bg-white py-1 shadow-lg dark:border-gray-700 dark:bg-gray-900"
        >
          {model.plus.map((agent) => {
            const Icon = agentIcon(agent.icon)
            return (
              <button
                key={agent.key}
                type="button"
                role="menuitem"
                tabIndex={-1}
                onClick={() => pickAgent(agent.key)}
                className="flex w-full items-start gap-2 px-3 py-2 text-left hover:bg-gray-100 focus:bg-gray-100 focus:outline-none dark:hover:bg-gray-800 dark:focus:bg-gray-800"
              >
                <Icon className="mt-0.5 h-4 w-4 shrink-0 text-indigo-500 dark:text-indigo-400" aria-hidden />
                <span className="min-w-0">
                  <span className="block truncate text-sm font-medium text-gray-800 dark:text-gray-100">
                    {agentLabel(agent, t('assistant.title'))}
                  </span>
                  {agent.description && (
                    <span className="block text-xs text-gray-500 dark:text-gray-400">{agent.description}</span>
                  )}
                </span>
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
