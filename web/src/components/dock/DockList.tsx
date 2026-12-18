import { useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Sparkles, X } from 'lucide-react'
import { ASSISTANT_AGENT_KEY } from '@/api/assistantTypes'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import { CloseAgentIcon } from '@/components/agent/CloseAgentButton'
import { AGENT_DOT, CLOSE_FINISHED_TEXT_CLASS } from '@/components/agent/styles'
import { useNow } from '@/hooks/useNow'
import { MEANING_COLOR, sessionMeaning, sessionWord } from '@/utils/agentStatus'
import { filterList, type ListGroup, type ListModel, type ListRow } from '@/utils/assistantList'
import { waitedFor, type Wait } from '@/utils/needsYou'
import { MARKER_CLASS, MARKER_LABEL } from './chatMarkers'

interface DockListProps {
  id: string
  /** The whole list; the filter box narrows it here. */
  model: ListModel
  /** The list's accessible name and its filter's, for what the user has of the dock. */
  label: string
  filterLabel: string
  /** What an empty list says before any filter (a user with agents alone and none running); null for "Nothing matches". */
  emptyText: string | null
  /** A namespace's name from its slug, for rows with no agent row to name it. */
  namespaceName: (slug: string) => string
  onPickGeneral: () => void
  onPick: (row: ListRow) => void
  /** The row's chats' ✕ was used (the row has chats and no agent the user may close). */
  onCloseChat: (row: ListRow) => void
  /** The row's agent session close control was used (the row has no chats); the owner draws the confirm. */
  onCloseAgent: (row: ListRow) => void
  /** The row's one ✕ was used (the row has chats and an agent the user may close); the owner draws the dialog. */
  onCloseItem: (row: ListRow) => void
  /** "Close finished agents" was used: the rows of the Finished, to review group the filter leaves, finished and closable; the owner draws the dialog. */
  onCloseFinished: (rows: ListRow[]) => void
  /** Escape: close the list without picking. */
  onDismiss: () => void
}

const GROUP_LABEL: Record<ListGroup, string> = {
  answer: 'assistant.list.answer',
  review: 'assistant.list.review',
  agents: 'assistant.list.agents',
  chats: 'assistant.list.chats',
}

/** How often the waits' durations are read again. */
const CLOCK_TICK_MS = 30_000

/** The pick button's right padding without and with the row's one close control over its end. */
const PICK_PADDING = ['pr-2', 'pr-8']

/** Every row's pick button carries this, so the arrow keys can walk them in order. */
const PICK_ATTR = 'data-list-pick'

function rowClass(active: boolean): string {
  return active
    ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
    : 'text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-gray-800'
}

/** The second line of a waiting row: what is asked (or that an approval waits) and for how long; no time when unknown, no line when neither is. */
function WaitLine({ wait, now }: { wait: Wait; now: number }): ReactElement | null {
  const { t } = useTranslation()
  const reason = wait.approval ? t('feed.chat.approval') : wait.reason
  const when = waitedFor(wait.since, now)
  if (reason === '' && when === null) return null
  const key = wait.kind === 'answer' ? 'feed.needsYou.waiting' : 'agent.wait.finished'
  return (
    <span data-testid="dock-row-wait" className="flex min-w-0 gap-1 pl-4 text-xs text-gray-500 dark:text-gray-400">
      {reason !== '' && <span className="min-w-0 truncate">{reason}</span>}{' '}
      {when !== null && <span className="shrink-0">{t(key, { when })}</span>}
    </span>
  )
}

/**
 * The dock's list of chats and agents, over the item view: a filter box, General (with the
 * assistant), then the rows grouped by what their agent is doing. Rows are buttons that switch the
 * dock and never navigate; ArrowUp and ArrowDown walk them, Enter in the filter picks the first,
 * Escape closes.
 */
export function DockList({ id, model, label, filterLabel, emptyText, namespaceName, onPickGeneral, onPick, onCloseChat, onCloseAgent, onCloseItem, onCloseFinished, onDismiss }: DockListProps): ReactElement {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const shown = useMemo(() => filterList(model, query, t('assistant.list.general')), [model, query, t])

  useEffect(() => inputRef.current?.focus(), [])
  // One clock for every row's wait, moved on while the list is open so "5m" does not stand still.
  const now = useNow(CLOCK_TICK_MS)

  const picks = () => Array.from(listRef.current?.querySelectorAll<HTMLButtonElement>(`[${PICK_ATTR}]`) ?? [])

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      onDismiss()
      return
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    const all = picks()
    if (all.length === 0) return
    e.preventDefault()
    // From a row's close control, move as from its row; General has no close control and no li.
    const active = document.activeElement as HTMLElement | null
    const from = active?.hasAttribute(PICK_ATTR)
      ? active
      : active?.closest('li')?.querySelector<HTMLButtonElement>(`[${PICK_ATTR}]`)
    const at = from ? all.indexOf(from as HTMLButtonElement) : -1
    const next = e.key === 'ArrowDown' ? Math.min(at + 1, all.length - 1) : at - 1
    if (next < 0) inputRef.current?.focus()
    else all[next].focus()
  }

  const empty = shown.general === null && shown.groups.length === 0

  return (
    <div
      id={id}
      onKeyDown={onKeyDown}
      data-testid="dock-list"
      className="absolute inset-0 z-20 flex flex-col bg-white dark:bg-gray-900"
    >
      <div className="border-b border-gray-200 px-3 py-2 dark:border-gray-700">
        <input
          ref={inputRef}
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              picks()[0]?.click()
            }
          }}
          aria-label={filterLabel}
          placeholder={t('assistant.list.filterPlaceholder')}
          className="w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm text-gray-900 placeholder:text-gray-400 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100"
        />
      </div>
      <nav ref={listRef} aria-label={label} className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-contain px-2 py-2">
        {shown.general && (
          <button
            type="button"
            {...{ [PICK_ATTR]: '' }}
            onClick={onPickGeneral}
            aria-current={shown.general.active ? 'true' : undefined}
            data-testid="dock-row"
            data-row-key="general"
            className={`flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm ${rowClass(shown.general.active)}`}
          >
            <Sparkles className="h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden />
            <span className="shrink-0 font-medium">{t('assistant.list.general')}</span>{' '}
            <span className="min-w-0 flex-1 truncate text-xs text-gray-500 dark:text-gray-400">{t('assistant.list.generalHint')}</span>
            {shown.general.marker && (
              <>
                <span className={`h-2 w-2 shrink-0 rounded-full ${MARKER_CLASS[shown.general.marker]}`} aria-hidden />
                <span className="sr-only">{t(MARKER_LABEL[shown.general.marker])}</span>
              </>
            )}
          </button>
        )}
        {shown.groups.map((g) => {
          const labelId = `${id}-${g.group}`
          // The rows "Close finished agents" covers: the group as the filter leaves it, so it never closes an agent the list is not showing.
          const finished = g.group === 'review' ? g.rows.filter((r) => r.badge === 'done' && r.closable) : []
          return (
            <div key={g.group} role="group" aria-labelledby={labelId} className="mt-2">
              {/* Wraps rather than widens: at the dock's smallest width the button goes under the name. */}
              <div className="flex flex-wrap items-center gap-x-1 gap-y-0.5 px-2 pb-1 pt-1.5 text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400">
                <span id={labelId}>{t(GROUP_LABEL[g.group])}</span>
                <span aria-hidden>·</span>
                <span data-testid="dock-group-count">{g.rows.length}</span>
                {finished.length >= 2 && (
                  <button
                    type="button"
                    data-testid="close-finished"
                    onClick={() => onCloseFinished(finished)}
                    className={`ml-auto ${CLOSE_FINISHED_TEXT_CLASS}`}
                  >
                    {t('agent.closeFinished.button')}
                  </button>
                )}
              </div>
              <ul>
                {g.rows.map((row) => {
                  // One control per row, never two: both kinds open one dialog, and a row whose agent cannot be closed
                  // closes its chats alone.
                  const control = row.chats.length > 0 ? (row.closable ? 'item' : 'chats') : row.closable ? 'agent' : null
                  return (
                  <li key={row.key} className="group/row relative flex min-w-0 items-center">
                    <button
                      type="button"
                      {...{ [PICK_ATTR]: '' }}
                      onClick={() => onPick(row)}
                      aria-current={row.active ? 'true' : undefined}
                      data-testid="dock-row"
                      data-row-key={row.key}
                      className={`flex w-full min-w-0 flex-col gap-0.5 rounded-md py-1.5 pl-2 text-left text-sm ${PICK_PADDING[control ? 1 : 0]} ${rowClass(row.active)}`}
                    >
                      {/* The ID and title lead the row's name; the status word follows them. */}
                      <span className="flex min-w-0 items-center gap-2">
                        <span
                          aria-hidden
                          className={`h-2 w-2 shrink-0 rounded-full ${row.session ? AGENT_DOT[MEANING_COLOR[sessionMeaning(row.session)]] : ''}`}
                        />
                        <span className="shrink-0 font-medium">{row.displayId}</span>{' '}
                        <span className="min-w-0 flex-1 truncate">{row.title}</span>{' '}
                        {model.labelled && (
                          <>
                            <span className="max-w-24 shrink-0 truncate text-xs text-gray-500 dark:text-gray-400">
                              {row.namespaceName ?? namespaceName(row.item.namespace)}
                            </span>{' '}
                          </>
                        )}
                        {row.session && (
                          <>
                            <span
                              data-testid="dock-row-status"
                              data-agent-meaning={sessionMeaning(row.session)}
                              className="shrink-0 text-xs text-gray-500 dark:text-gray-400"
                            >
                              {sessionWord(row.session, t)}
                            </span>{' '}
                            {row.agent && (
                              <>
                                <span className="sr-only">{row.agent.name}</span>{' '}
                              </>
                            )}
                          </>
                        )}
                        {row.chats.length > 0 && (
                          <span className="flex shrink-0 items-center gap-1">
                            {row.chats.map((chat) => {
                              // One mark per open chat of the item: its agent's icon and the chat's marker.
                              // A non-Assistant agent is named for screen readers.
                              const Icon = agentIcon(chat.agent.icon)
                              return (
                                <span key={chat.id} className="flex shrink-0 items-center gap-0.5">
                                  <Icon className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" aria-hidden />
                                  {chat.agent.key !== ASSISTANT_AGENT_KEY && (
                                    <span className="sr-only">{agentLabel(chat.agent, t('assistant.title'))}</span>
                                  )}
                                  {chat.marker && (
                                    <>
                                      <span className={`h-2 w-2 rounded-full ${MARKER_CLASS[chat.marker]}`} aria-hidden />
                                      <span className="sr-only">{t(MARKER_LABEL[chat.marker])}</span>
                                    </>
                                  )}
                                </span>
                              )
                            })}
                          </span>
                        )}
                      </span>
                      {row.wait && <WaitLine wait={row.wait} now={now} />}
                    </button>
                    {/* Shown on hover and on focus anywhere in the row (its pick button included), and always for the active row. */}
                    {control === 'agent' && (
                      <CloseAgentIcon
                        displayId={row.displayId}
                        onClick={() => onCloseAgent(row)}
                        className={`absolute right-1 group-hover/row:opacity-100 group-focus-within/row:opacity-100 ${row.active ? 'opacity-100' : 'can-hover:opacity-0'}`}
                      />
                    )}
                    {(control === 'chats' || control === 'item') && (
                      <button
                        type="button"
                        data-testid={control === 'item' ? 'close-item' : undefined}
                        onClick={() => (control === 'item' ? onCloseItem(row) : onCloseChat(row))}
                        aria-label={
                          control === 'item'
                            ? t('assistant.list.closeItem', { item: row.displayId })
                            : t(row.chats.length > 1 ? 'assistant.list.closeChats' : 'assistant.list.closeChat', { item: row.displayId })
                        }
                        className={`absolute right-1 rounded p-1 text-gray-500 hover:bg-gray-200 focus:opacity-100 group-hover/row:opacity-100 dark:text-gray-400 dark:hover:bg-gray-700 ${row.active ? 'opacity-100' : 'can-hover:opacity-0'}`}
                      >
                        <X className="h-3.5 w-3.5" />
                      </button>
                    )}
                  </li>
                  )
                })}
              </ul>
            </div>
          )
        })}
        {empty && (
          <p className="px-2 py-3 text-sm text-gray-500 dark:text-gray-400">
            {query.trim() === '' && emptyText !== null ? emptyText : t('assistant.list.noMatches')}
          </p>
        )}
      </nav>
    </div>
  )
}
