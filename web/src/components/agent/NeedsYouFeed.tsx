import { useEffect, type ReactElement, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import type { NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { Spinner } from '@/components/ui/Spinner'
import { NEEDS_YOU_KEY, useAgentSession, useLoomSettings, useNeedsYou } from '@/hooks/useAgentSession'
import { useFinishedChats, useWaitingChats } from '@/hooks/useAssistant'
import { useDockHalves } from '@/hooks/useDock'
import { useNamespaces } from '@/hooks/useNamespaces'
import { useNow } from '@/hooks/useNow'
import { getLocalizedError } from '@/utils/apiError'
import { AGENT_POLL_OPEN_MS } from '@/utils/agentSession'
import { chatWait, feedErrors, itemAgentTabPath, itemChatPath, stillWaiting, waitKind, waitedFor, type WaitKind } from '@/utils/needsYou'
import { AgentMark } from './AgentMark'
import { AgentStatusBadge } from './AgentStatusBadge'
import { NeedsYouAnswer } from './NeedsYouAnswer'

const MUTED_TEXT = 'text-xs text-gray-500 dark:text-gray-400'

/** How often the entries' waits are read again, as in the dock's list. */
const CLOCK_TICK_MS = 30_000

/** The time of a wait with its full date on hover, worded by the kind: "Waiting 5m" for an answer, "Finished 5m ago" for a review; nothing when `since` is unknown. */
function WaitTime({ since, kind, now }: { since: string | null | undefined; kind: WaitKind; now: number }): ReactElement | null {
  const { t, i18n } = useTranslation()
  const when = waitedFor(since, now)
  if (!since || when === null) return null
  return (
    <span className="relative group/waiting cursor-default">
      {t(kind === 'answer' ? 'feed.needsYou.waiting' : 'agent.wait.finished', { when })}
      <span className="pointer-events-none absolute left-0 top-full mt-1 z-10 hidden can-hover:block px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/waiting:opacity-100 transition-opacity">
        {new Date(since).toLocaleString(i18n.language)}
      </span>
    </span>
  )
}

/**
 * NeedsYouFeedEntry is one waiting session on the Feed: its header, why it waits, and the way to
 * answer. It reads the live session and hides itself, refreshing the list, once the session stops waiting.
 */
export function NeedsYouFeedEntry({ row, now }: { row: NeedsYouSession; now: number }): ReactElement | null {
  const { t } = useTranslation()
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
  // Loom's own time while the view has it, else the one the row stored at its last sync.
  const since = view?.loom?.since ?? row.status_since
  const kind = waitKind(row) ?? 'answer'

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
          {row.agent && (
            <AgentMark
              agent={row.agent}
              className="rounded-full bg-indigo-50 px-2 py-0.5 text-xs font-medium text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300"
            />
          )}
        </div>
        <div className={`flex flex-wrap gap-x-3 ${MUTED_TEXT}`}>
          <span className="break-all">{row.repository_name ?? '—'}</span>
          <WaitTime since={since} kind={kind} now={now} />
        </div>
      </div>

      <NeedsYouAnswer row={row} view={view} readFailed={readFailed} namespace={row.namespace_slug} />

      <Link to={path} className="text-sm text-indigo-600 hover:underline dark:text-indigo-400">
        {t('feed.needsYou.openSession')}
      </Link>
    </article>
  )
}

/**
 * WaitingChatFeedEntry is one item chat waiting on the user: why it waits and the way into the chat. A chat
 * that needs an answer says what it asks (or that an approval waits), a finished one its gist or "Finished".
 */
export function WaitingChatFeedEntry({ tab, now }: { tab: AssistantTab; now: number }): ReactElement | null {
  const { t } = useTranslation()
  const { data: namespaces } = useNamespaces()
  const item = tab.item
  if (!item) return null

  const namespaceName = namespaces?.find((n) => n.slug === item.namespace)?.display_name ?? item.namespace
  const path = itemChatPath(item.namespace, item.project_key, item.number, tab.agent.key)
  // A pending approval is what the user can act on now, so it shows over a verdict's gist and carries no time.
  const wait = chatWait(tab)
  const fallback = wait?.kind === 'review' ? t('feed.chat.finished') : t('feed.chat.waiting')
  const reason = wait?.approval ? t('feed.chat.approval') : wait?.reason || fallback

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
          <AgentMark
            agent={tab.agent}
            className="rounded-full bg-indigo-50 px-2 py-0.5 text-xs font-medium text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300"
          />
        </div>
        <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>
        {wait && waitedFor(wait.since, now) !== null && (
          <div className={MUTED_TEXT}>
            <WaitTime since={wait.since} kind={wait.kind} now={now} />
          </div>
        )}
      </div>

      <Link to={path} className="text-sm text-indigo-600 hover:underline dark:text-indigo-400">
        {t('feed.chat.openChat')}
      </Link>
    </article>
  )
}

/** What failed to load, one line for each distinct message; the sessions' and the chats' errors both show. */
function FeedErrors({ errors, className }: { errors: unknown[]; className: string }): ReactElement | null {
  const { t } = useTranslation()
  const lines = [...new Set(errors.map((e) => getLocalizedError(e, t, 'feed.needsYou.failed')))]
  if (lines.length === 0) return null
  return (
    <div className="flex flex-col gap-1">
      {lines.map((line) => (
        <p key={line} data-testid="feed-error" className={`${className} text-red-600 dark:text-red-400`}>
          {line}
        </p>
      ))}
    </div>
  )
}

/** One of the Feed's two sections: its heading and count, then its entries. */
function FeedSection({ id, label, count, children }: { id: 'answer' | 'review'; label: string; count: number; children: ReactNode }): ReactElement {
  const { i18n } = useTranslation()
  return (
    <section data-testid={`feed-${id}`} aria-labelledby={`feed-${id}-heading`} className="flex flex-col gap-3">
      <div className="sticky-page-header [--page-header-gap:0.5rem] flex items-baseline gap-2">
        <h2 id={`feed-${id}-heading`} className="text-lg font-semibold text-gray-900 dark:text-gray-100">
          {label}
        </h2>
        <span data-testid="feed-count" className="text-sm text-gray-500 dark:text-gray-400">
          {count.toLocaleString(i18n.language)}
        </span>
      </div>
      {children}
    </section>
  )
}

/**
 * NeedsYouFeed lists what waits on the user in two sections: "Needs your answer" (the agent sessions that ask,
 * then the chats that wait) and "Finished, to review" (the sessions and chats judged done). A section is left
 * out when empty. Nothing when the user has neither loom nor the assistant.
 */
export function NeedsYouFeed(): ReactElement | null {
  const { t } = useTranslation()
  const { enabled } = useLoomSettings()
  const { assistant } = useDockHalves()
  const now = useNow(CLOCK_TICK_MS)
  const { data: rows, isLoading, error } = useNeedsYou()
  const { data: waiting, isLoading: waitingLoading, error: waitingError } = useWaitingChats(assistant)
  const { data: finished, isLoading: finishedLoading, error: finishedError } = useFinishedChats(assistant)
  if (!enabled && !assistant) return null

  // A closing session is in neither section, but for a close that waits on a question: that one is in the first.
  const sessionRows = enabled ? (rows ?? []) : []
  const answerRows = sessionRows.filter((r) => waitKind(r) === 'answer')
  const reviewRows = sessionRows.filter((r) => waitKind(r) === 'review')
  const answerChats = assistant ? (waiting ?? []) : []
  const reviewChats = assistant ? (finished ?? []) : []
  const answerCount = answerRows.length + answerChats.length
  const reviewCount = reviewRows.length + reviewChats.length
  const total = answerCount + reviewCount
  const loading = (enabled && isLoading) || (assistant && (waitingLoading || finishedLoading))
  const errors = feedErrors(enabled ? error : null, assistant ? waitingError || finishedError : null)

  if (loading && total === 0) {
    return (
      <div className="flex items-center justify-center py-8">
        <Spinner />
      </div>
    )
  }
  if (total === 0) {
    return errors.length > 0 ? (
      <FeedErrors errors={errors} className="text-sm" />
    ) : (
      <p className="text-sm text-gray-500 dark:text-gray-400">{t('feed.needsYou.empty')}</p>
    )
  }
  return (
    <div className="flex flex-col gap-6">
      <FeedErrors errors={errors} className="text-xs" />
      {answerCount > 0 && (
        <FeedSection id="answer" label={t('assistant.list.answer')} count={answerCount}>
          {answerRows.map((row) => (
            <NeedsYouFeedEntry key={row.id} row={row} now={now} />
          ))}
          {answerChats.map((tab) => (
            <WaitingChatFeedEntry key={tab.id} tab={tab} now={now} />
          ))}
        </FeedSection>
      )}
      {reviewCount > 0 && (
        <FeedSection id="review" label={t('assistant.list.review')} count={reviewCount}>
          {reviewRows.map((row) => (
            <NeedsYouFeedEntry key={row.id} row={row} now={now} />
          ))}
          {reviewChats.map((tab) => (
            <WaitingChatFeedEntry key={tab.id} tab={tab} now={now} />
          ))}
        </FeedSection>
      )}
    </div>
  )
}
