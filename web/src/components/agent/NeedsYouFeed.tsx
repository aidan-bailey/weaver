import { useEffect, useRef, useState, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import type { NeedsYouSession } from '@/api/agentSessions'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { NEEDS_YOU_KEY, useAgentSession, useLoomSettings, useNeedsYou, useSendAgentReply } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import { formatDuration } from '@/utils/duration'
import { AGENT_POLL_OPEN_MS } from '@/utils/agentSession'
import { APPROVE_TEXT, entryBody, entryReason, itemAgentTabPath, stillWaiting } from '@/utils/needsYou'
import { AgentStatusBadge } from './AgentStatusBadge'
import { NeedsYou } from './NeedsYou'
import { ReplyBox } from './ReplyBox'

const MUTED_TEXT = 'text-xs text-gray-500 dark:text-gray-400'

const SAVED_MS = 2000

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
  const send = useSendAgentReply(row.project_key, row.item_number, row.namespace_slug)
  const [approved, setApproved] = useState(false)
  const approvedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const waiting = stillWaiting(view)

  useEffect(() => {
    if (!waiting) void queryClient.invalidateQueries({ queryKey: NEEDS_YOU_KEY })
  }, [waiting, queryClient])

  useEffect(() => () => clearTimeout(approvedTimer.current), [])

  if (!waiting) return null

  const path = itemAgentTabPath(row.namespace_slug, row.project_key, row.item_number)
  const since = view?.loom?.since
  const body = entryBody(view, row.can_answer, readFailed)
  const reason = entryReason(row, view?.loom ?? null)

  function approve() {
    send.mutate(APPROVE_TEXT, {
      onSuccess: () => {
        setApproved(true)
        clearTimeout(approvedTimer.current)
        approvedTimer.current = setTimeout(() => setApproved(false), SAVED_MS)
      },
    })
  }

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

      {body === 'loading' && reason !== '' && <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>}
      {body === 'unreachable' && (
        <>
          {reason !== '' && <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>}
          <p className={MUTED_TEXT}>{t('feed.needsYou.unreachable')}</p>
        </>
      )}
      {body === 'readOnly' && (
        <>
          {reason !== '' && <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>}
          <p className={MUTED_TEXT}>{t('feed.needsYou.readOnly')}</p>
        </>
      )}
      {body === 'asks' && view?.loom && (
        <NeedsYou
          projectKey={row.project_key}
          itemNumber={row.item_number}
          session={view.loom}
          namespace={row.namespace_slug}
        />
      )}
      {body === 'reply' && view?.loom && (
        <>
          {reason !== '' && <p className="text-sm text-gray-700 dark:text-gray-300">{reason}</p>}
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <Button size="sm" disabled={send.isPending || approved} onClick={approve}>
                {t('feed.needsYou.approve')}
              </Button>
              {approved && <Check className="h-4 w-4 text-green-600 dark:text-green-400" aria-hidden="true" />}
            </div>
            {send.isError && (
              <p className="text-sm text-red-600 dark:text-red-400">
                {getLocalizedError(send.error, t, 'agent.reply.failed')}
              </p>
            )}
          </div>
          <ReplyBox
            projectKey={row.project_key}
            itemNumber={row.item_number}
            session={view.loom}
            namespace={row.namespace_slug}
          />
        </>
      )}

      <Link to={path} className="text-sm text-indigo-600 hover:underline dark:text-indigo-400">
        {t('feed.needsYou.openSession')}
      </Link>
    </article>
  )
}

/** NeedsYouFeed lists the agent sessions waiting on the user across their projects; nothing while loom is off. */
export function NeedsYouFeed(): ReactElement | null {
  const { t, i18n } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data: rows, isLoading, error } = useNeedsYou()
  if (!enabled) return null
  return (
    <section aria-labelledby="needs-you-heading" className="flex flex-col gap-3">
      <div className="sticky-page-header [--page-header-gap:0.5rem] flex items-baseline gap-2">
        <h2 id="needs-you-heading" className="text-lg font-semibold text-gray-900 dark:text-gray-100">
          {t('feed.needsYou.title')}
        </h2>
        {rows && rows.length > 0 && (
          <span className="text-sm text-gray-500 dark:text-gray-400">{rows.length.toLocaleString(i18n.language)}</span>
        )}
      </div>
      {isLoading ? (
        <div className="flex items-center justify-center py-8">
          <Spinner />
        </div>
      ) : rows && rows.length > 0 ? (
        <>
          {error && (
            <p className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'feed.needsYou.failed')}</p>
          )}
          {rows.map((row) => (
            <NeedsYouFeedEntry key={row.id} row={row} />
          ))}
        </>
      ) : error ? (
        <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'feed.needsYou.failed')}</p>
      ) : (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('feed.needsYou.empty')}</p>
      )}
    </section>
  )
}
