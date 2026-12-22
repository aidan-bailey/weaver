import type { MouseEvent, ReactElement, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight, Bot, ChevronDown, Maximize2, PanelRightClose, Pin, Sparkles, Unlink, type LucideIcon } from 'lucide-react'
import { AGENT_DOT } from '@/components/agent/styles'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { MEANING_COLOR, type AgentMeaning } from '@/utils/agentStatus'
import { keepToggleShown } from '@/utils/dock'

/** What the dock shows: an item, with its page's path and the pull request whose page it is, if any; General; or the agent view with no item. */
export type DockTopLineShown =
  | { kind: 'item'; displayId: string; title: string | null; path: string; pullRequest: number | null }
  | { kind: 'general' }
  | { kind: 'agents' }

/** Who the dock is with and what they are doing: an agent's icon and name, and its status as a word with the colour of its meaning. */
export interface DockTopLineWho {
  icon: LucideIcon
  name: string
  /** The status word; null when there is nothing to say (a chat at rest). */
  word: string | null
  meaning: AgentMeaning
}

interface DockTopLineProps {
  shown: DockTopLineShown
  /** The line under the row; null draws none (the view shows no chat and no session). */
  who: DockTopLineWho | null
  listId: string
  listOpen: boolean
  onToggleList: () => void
  /** The hide button's accessible name, for what the user has of the dock. */
  hideLabel: string
  /** The shortcut that hides the view shown, for the button's tooltip. */
  hideKeys: string
  onHide: () => void
  /** The agent workspace's path for what the dock shows, on either view; null (on the workspace itself) hides the expand button. */
  expandPath: string | null
  /** Runs before the expand button navigates. */
  onExpand: () => void
  /** The dock keeps its chat while the user browses: the toggle reads pressed, and the page-less mark is not drawn. */
  keep: boolean
  /** Presses the toggle, which turns the pin on or off. */
  onKeep: () => void
  /** The page has no item of its own, so the item shown is not "of" this page: draws a mark between the heading and the open-item link. */
  elsewhere: boolean
  /** The line's button, so the list can hand focus back when it closes. */
  buttonRef: Ref<HTMLButtonElement>
}

/** A click the browser should handle itself: another button, or a modifier (new tab, new window). */
function isModifiedClick(e: MouseEvent): boolean {
  return e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey
}

const ICON_BUTTON = 'shrink-0 rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800'

/**
 * The dock's first line: what it shows (the item's ID and title, General, or the agents), which opens
 * the list of chats and agents; ↗ to the item's page through the navigation guard; the agent workspace
 * (not shown on the workspace itself); and hide, which only hides the panel (a ✕ elsewhere in the dock closes a chat or an agent).
 */
export function DockTopLine({ shown, who, listId, listOpen, onToggleList, hideLabel, hideKeys, onHide, expandPath, onExpand, keep, onKeep, elsewhere, buttonRef }: DockTopLineProps): ReactElement {
  const { t } = useTranslation()
  const { guardedNavigate } = useNavigationGuard()
  return (
    <header className="border-b border-gray-200 dark:border-gray-700">
      <div className="flex items-center gap-1 px-2 py-1.5">
        <h2 className="min-w-0 flex-1">
          <button
            ref={buttonRef}
            type="button"
            onClick={onToggleList}
            aria-expanded={listOpen}
            aria-controls={listId}
            data-testid="dock-top-line"
            className="flex w-full min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-left text-sm text-gray-900 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-gray-800"
          >
            <ChevronDown className={`h-4 w-4 shrink-0 text-gray-500 transition-transform dark:text-gray-400 ${listOpen ? 'rotate-180' : ''}`} aria-hidden />
            {shown.kind === 'item' ? (
              <>
                <span className="shrink-0 font-semibold">{shown.displayId}</span>
                {shown.pullRequest !== null && (
                  <span className="shrink-0 text-gray-500 dark:text-gray-400">
                    {' · '}
                    {t('dock.topLine.pullRequest', { number: shown.pullRequest })}
                  </span>
                )}{' '}
                {shown.title && <span className="min-w-0 truncate text-gray-700 dark:text-gray-300">{shown.title}</span>}
              </>
            ) : shown.kind === 'general' ? (
              <>
                <Sparkles className="h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden />
                <span className="truncate font-semibold">{t('assistant.list.general')}</span>
              </>
            ) : (
              <>
                <Bot className="h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden />
                <span className="truncate font-semibold">{t('agentDock.title')}</span>
              </>
            )}
          </button>
        </h2>
        {elsewhere && !keep && (
          // Outside the heading button, so the button's name and text stay the item's.
          <span
            role="img"
            aria-label={t('dock.mismatch.elsewhere')}
            data-testid="dock-elsewhere"
            className="relative group/elsewhere shrink-0 p-1 text-amber-600 dark:text-amber-400"
          >
            <Unlink className="h-4 w-4" aria-hidden />
            <span
              aria-hidden
              className="pointer-events-none absolute right-0 top-full z-10 mt-1 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/elsewhere:opacity-100 transition-opacity"
            >
              {t('dock.mismatch.elsewhere')}
            </span>
          </span>
        )}
        {shown.kind === 'item' && (
          <a
            href={shown.path}
            onClick={(e) => {
              if (isModifiedClick(e)) return
              e.preventDefault()
              guardedNavigate(shown.path)
            }}
            aria-label={t('assistant.openItem', { item: shown.displayId })}
            data-testid="dock-open-item"
            className={ICON_BUTTON}
          >
            <ArrowUpRight className="h-4 w-4" aria-hidden />
          </a>
        )}
        {keepToggleShown(shown.kind, keep) && (
          <span className="relative group/keep inline-flex shrink-0">
            <button
              type="button"
              onClick={onKeep}
              aria-pressed={keep}
              aria-label={t('dock.keep.label')}
              data-testid="dock-keep"
              className={`shrink-0 rounded-md p-1 ${keep ? 'bg-indigo-100 text-indigo-700 hover:bg-indigo-200 dark:bg-indigo-900/40 dark:text-indigo-300 dark:hover:bg-indigo-900/60' : 'text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800'}`}
            >
              <Pin className={`h-4 w-4 ${keep ? 'fill-current' : ''}`} aria-hidden />
            </button>
            <span
              aria-hidden
              className="pointer-events-none absolute right-0 top-full z-10 mt-1 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/keep:opacity-100 group-focus-within/keep:opacity-100 transition-opacity"
            >
              {keep ? t('dock.keep.on') : t('dock.keep.label')}
            </span>
          </span>
        )}
        {expandPath !== null && (
          <button
            type="button"
            onClick={() => {
              onExpand()
              guardedNavigate(expandPath)
            }}
            aria-label={t('agentDock.expand')}
            data-testid="agent-dock-expand"
            className={ICON_BUTTON}
          >
            <Maximize2 className="h-4 w-4" aria-hidden />
          </button>
        )}
        <span className="relative group/hide inline-flex shrink-0">
          <button type="button" onClick={onHide} aria-label={hideLabel} data-testid="dock-hide" className={ICON_BUTTON}>
            <PanelRightClose className="h-4 w-4" aria-hidden />
          </button>
          <span
            aria-hidden
            className="pointer-events-none absolute right-0 top-full z-10 mt-1 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/hide:opacity-100 group-focus-within/hide:opacity-100 transition-opacity"
          >
            {t('dock.hideTip', { keys: hideKeys })}
          </span>
        </span>
      </div>
      {who && (
        // Text, not a control: its own row, so at the dock's narrowest the first row keeps its ID and icons.
        <div data-testid="dock-who" className="flex items-center gap-1.5 px-4 pb-1.5 text-xs text-gray-600 dark:text-gray-300">
          <who.icon className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden />
          <span data-testid="dock-who-name" className="min-w-0 truncate font-medium">
            {who.name}
          </span>
          {/* Mounted whatever the word, so a change of word is announced. */}
          <span aria-live="polite" data-testid="dock-who-word" className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap">
            {who.word !== null && (
              <>
                <span aria-hidden data-agent-meaning={who.meaning} className={`h-2 w-2 rounded-full ${AGENT_DOT[MEANING_COLOR[who.meaning]]}`} />
                {who.word}
              </>
            )}
          </span>
        </div>
      )}
    </header>
  )
}
