import { createElement, useEffect, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import type { NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { Spinner } from '@/components/ui/Spinner'
import { NEEDS_YOU_KEY, useAgentSession, useLoomSettings, useNeedsYou } from '@/hooks/useAgentSession'
import { useWaitingChats } from '@/hooks/useAssistant'
import { useDockHalves } from '@/hooks/useDock'
import { useNamespaces } from '@/hooks/useNamespaces'
import { getLocalizedError } from '@/utils/apiError'
import { formatDuration } from '@/utils/duration'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import { AGENT_POLL_OPEN_MS } from '@/utils/agentSession'
import { itemAgentTabPath, itemChatPath, stillWaiting } from '@/utils/needsYou'
import { AgentStatusBadge } from './AgentStatusBadge'
import { NeedsYouAnswer } from './NeedsYouAnswer'

const MUTED_TEXT = 'text-xs text-gray-500 dark:text-gray-400'

/** waitedFor is how long the session has waited, as a bare duration ("5m", "1h 30m"), "< 1m" under a minute. */
function waitedFor(since: string): string {
  const seconds = Math.floor((Date.now() - new Date(since).getTime()) / 1000)
  return seconds < 60 ? '< 1m' : formatDuration(seconds)
}

/**
 * NeedsYouFeedEntry is one waiting session on the Feed: its header, why it waits, and the way to
 * answer. It reads the live session and hides itself, refreshing the list, once the session stops waiting.
 */
export function NeedsYouFeedEntry({ row }: { row: NeedsYouSession }): ReactElement | null {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const { data: view, isError: readFailed } = useAgentSession(row.project_key, row.item_number, {
    enabled: true,
    tabOpen: true,
    namespace: row.namespace_slug,
    // Poll even before a first read lands, so an entry whose first read failed recovers.
    refetchMs: AGENT_POLL_OPEN_MS,
  })
  const waiting = stillWaiting(view)

  useEffect(() => {
    if (!waiting) void queryClient.invalidateQueries({ queryKey: NEEDS_YOU_KEY })
  }, [waiting, queryClient])

  if (!waiting) return null

  const path = itemAgentTabPath(row.namespace_slug, row.project_key, row.item_number)
  const since = view?.loom?.since

  return (
    <article
      data-testid="needs-you-entry"
      className="flex flex-col gap-3 rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-700 dark:bg-gray-900"
    >
      <div className="flex flex-col gap-1">
        <div className={MUTED_TEXT}>
          {row.namespace_name} · {row.project_key}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <Link
            to={path}
            className="min-w-0 text-sm font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
          >
            {row.project_key}-{row.item_number} {row.item_title}
          </Link>
          <AgentStatusBadge session={view?.session ?? row} />
        </div>
        <div className={`flex flex-wrap gap-x-3 ${MUTED_TEXT}`}>
          <span className="break-all">{row.repository_name ?? '—'}</span>
          {since ? (
            <span className="relative group/waiting cursor-default">
              {t('feed.needsYou.waiting', { when: waitedFor(since) })}
              <span className="pointer-events-none absolute left-0 top-full mt-1 z-10 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/waiting:opacity-100 transition-opacity">
                {new Date(since).toLocaleString(i18n.language)}
              </span>
            </span>
          ) : (
            <span>—</span>
          )}
        </div>
      </div>

      <NeedsYouAnswer row={row} view={view} readFailed={readFailed} namespace={row.namespace_slug} />

      <Link to={path} className="text-sm text-indigo-600 hover:underline dark:text-indigo-400">
        {t('feed.needsYou.openSession')}
      </Link>
    </article>
  )
}

/** AgentMark is an agent's icon, as its dock tab draws it. */
function AgentMark({ icon }: { icon: string | undefined }): ReactElement {
  // createElement, not <Icon />: the icon is a lookup's result, which the compiler lint takes for a component made during render.
  return createElement(agentIcon(icon), { className: 'h-3.5 w-3.5', 'aria-hidden': true })
}

/** WaitingChatFeedEntry is one item chat waiting on the user: why it waits and the way into the chat. */
export function WaitingChatFeedEntry({ tab }: { tab: AssistantTab }): ReactElement | null {
  const { t, i18n } = useTranslation()
  const { data: namespaces } = useNamespaces()
  const item = tab.item
  if (!item) return null

  const namespaceName = namespaces?.find((n) => n.slug === item.namespace)?.display_name ?? item.namespace
  const path = itemChatPath(item.namespace, item.project_key, item.number, tab.agent.key)
  // A pending approval is what the user can act on now, so it shows over a verdict's gist and carries no time.
  const verdict = !tab.awaiting_approval && tab.attention?.verdict === 'needs_you' && !tab.turn_in_flight ? tab.attention : null
  const reason = verdict ? verdict.gist || t('feed.chat.waiting') : t('feed.chat.approval')

  return (
    <article
      data-testid="waiting-chat-entry"
      className="flex flex-col gap-3 rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-700 dark:bg-gray-900"
    >
      <div className="flex flex-col gap-1">
        <div className={MUTED_TEXT}>
          {namespaceName} · {item.project_key}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <Link
            to={path}
            className="min-w-0 text-sm font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
          >
            {item.display_id} {item.title}
          </Link>
          <span className="inline-flex items-center gap-1 rounded-full bg-indigo-50 px-2 py-0.5 text-xs font-medium text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300">
            <AgentMark icon={tab.agent.icon} />
            {agentLabel(tab.agent, t('assistant.title'))}
          </span>
        </div>
        <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>
        {verdict && (
          <div className={MUTED_TEXT}>
            <span className="relative group/waiting cursor-default">
              {t('feed.needsYou.waiting', { when: waitedFor(verdict.at) })}
              <span className="pointer-events-none absolute left-0 top-full mt-1 z-10 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/waiting:opacity-100 transition-opacity">
                {new Date(verdict.at).toLocaleString(i18n.language)}
              </span>
            </span>
          </div>
        )}
      </div>

      <Link to={path} className="text-sm text-indigo-600 hover:underline dark:text-indigo-400">
        {t('feed.chat.openChat')}
      </Link>
    </article>
  )
}

/**
 * NeedsYouFeed lists what waits on the user: the agent sessions loom reports (while loom is on), then
 * the item chats that wait (with the assistant half). Nothing when the user has neither.
 */
export function NeedsYouFeed(): ReactElement | null {
  const { t, i18n } = useTranslation()
  const { enabled } = useLoomSettings()
  const { assistant } = useDockHalves()
  const { data: rows, isLoading, error } = useNeedsYou()
  const { data: chats, isLoading: chatsLoading, error: chatsError } = useWaitingChats(assistant)
  if (!enabled && !assistant) return null

  const sessionRows = enabled ? (rows ?? []) : []
  const chatRows = assistant ? (chats ?? []) : []
  const total = sessionRows.length + chatRows.length
  const loading = (enabled && isLoading) || (assistant && chatsLoading)
  const listError = (enabled ? error : null) || (assistant ? chatsError : null)

  return (
    <section aria-labelledby="needs-you-heading" className="flex flex-col gap-3">
      <div className="sticky-page-header [--page-header-gap:0.5rem] flex items-baseline gap-2">
        <h2 id="needs-you-heading" className="text-lg font-semibold text-gray-900 dark:text-gray-100">
          {t('feed.needsYou.title')}
        </h2>
        {total > 0 && (
          <span className="text-sm text-gray-500 dark:text-gray-400">{total.toLocaleString(i18n.language)}</span>
        )}
      </div>
      {loading && total === 0 ? (
        <div className="flex items-center justify-center py-8">
          <Spinner />
        </div>
      ) : total > 0 ? (
        <>
          {listError && (
            <p className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(listError, t, 'feed.needsYou.failed')}</p>
          )}
          {sessionRows.map((row) => (
            <NeedsYouFeedEntry key={row.id} row={row} />
          ))}
          {chatRows.map((tab) => (
            <WaitingChatFeedEntry key={tab.id} tab={tab} />
          ))}
        </>
      ) : listError ? (
        <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(listError, t, 'feed.needsYou.failed')}</p>
      ) : (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('feed.needsYou.empty')}</p>
      )}
    </section>
  )
}
