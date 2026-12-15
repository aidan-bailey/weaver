import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Trash2 } from 'lucide-react'
import type { PullRequestDetail } from '@/api/pullRequests'
import { Button } from '@/components/ui/Button'
import { ConfirmCheck } from '@/components/ui/ConfirmCheck'
import { WorkItemPicker } from '@/components/ui/WorkItemPicker'
import { ERROR_TEXT, MUTED } from '@/components/agent/styles'
import { GuardedLink, PullRequestTime } from '@/components/pullRequests/PullRequestBits'
import { useDockHalves } from '@/hooks/useDock'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useLinkPullRequestItem, useUnlinkPullRequestItem } from '@/hooks/usePullRequests'
import { useConfirmFeedback } from '@/hooks/useConfirmFeedback'
import { workspacePath } from '@/utils/agentWorkspace'
import { getLocalizedError } from '@/utils/apiError'
import { shortHash } from '@/utils/pullRequests'

const BOX = 'rounded-lg border border-gray-200 bg-white p-4 space-y-2 dark:border-gray-700 dark:bg-gray-800'
const HEADING = 'text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400'

interface PullRequestSidebarProps {
  projectKey: string
  pr: PullRequestDetail
  guard: (action: () => void) => void
  readOnly: boolean
}

/** The `ADEVT-23` form: a prefix and a number, or null. */
function parseDisplayId(displayId: string): { key: string; number: number } | null {
  const m = /^([A-Za-z][A-Za-z0-9]*)-([1-9][0-9]*)$/.exec(displayId.trim())
  return m ? { key: m[1].toUpperCase(), number: Number(m[2]) } : null
}

/** Linked items, the session, and the commits the page has stored. */
export function PullRequestSidebar({ projectKey, pr, guard, readOnly }: PullRequestSidebarProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { activeNamespace } = useNamespaceContext()
  const agentsAvailable = useDockHalves().agents
  const link = useLinkPullRequestItem(projectKey, pr.repository.id, pr.number)
  const unlink = useUnlinkPullRequestItem(projectKey, pr.repository.id, pr.number)
  const { confirmed, showConfirm } = useConfirmFeedback(2000)
  const [picking, setPicking] = useState(false)
  const [target, setTarget] = useState('')
  const [error, setError] = useState('')

  async function linkItem(displayId: string) {
    const parsed = parseDisplayId(displayId)
    if (!parsed) return
    if (parsed.key !== projectKey.toUpperCase()) {
      setError(t('pullRequests.linkOtherProject', { project: projectKey }))
      return
    }
    setError('')
    try {
      await link.mutateAsync(parsed.number)
      setPicking(false)
      setTarget('')
      showConfirm()
    } catch (err) {
      setError(getLocalizedError(err, t, 'pullRequests.linkFailed'))
    }
  }

  async function unlinkItem(itemNumber: number) {
    setError('')
    try {
      await unlink.mutateAsync(itemNumber)
    } catch (err) {
      setError(getLocalizedError(err, t, 'pullRequests.unlinkFailed'))
    }
  }

  const session = pr.session
  const sessionItem = pr.items.find((i) => i.session_item)
  const live = !!session && session.ended_at === null
  const workspaceTo = workspacePath(
    sessionItem
      ? { namespace: activeNamespace?.slug ?? 'default', projectKey, itemNumber: sessionItem.item_number }
      : null,
  )

  const commitRows: { label: string; hash: string | null }[] = [
    { label: t('pullRequests.sidebar.openedAt'), hash: pr.opened_commit },
    { label: t('pullRequests.sidebar.head'), hash: pr.head_commit },
    { label: t('pullRequests.sidebar.mergeBase'), hash: pr.merge_base },
  ]
  if (pr.landed_commit) commitRows.push({ label: t('pullRequests.sidebar.landed'), hash: pr.landed_commit })

  return (
    <aside className="space-y-4">
      <section className={BOX} aria-label={t('pullRequests.sidebar.items')}>
        <div className="flex items-center justify-between gap-2">
          <h2 className={HEADING}>{t('pullRequests.sidebar.items')}</h2>
          <ConfirmCheck visible={confirmed} />
        </div>
        {pr.items.length === 0 ? (
          <p className={`text-sm ${MUTED}`}>{t('pullRequests.sidebar.noItems')}</p>
        ) : (
          <ul className="space-y-1">
            {pr.items.map((item) => (
              <li key={item.item_number} className="flex items-center gap-2 text-sm" data-testid="pull-request-linked-item">
                <GuardedLink
                  to={p(`/projects/${projectKey}/items/${item.item_number}`)}
                  guard={guard}
                  className="min-w-0 flex-1 truncate text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
                >
                  <span className={`mr-1.5 ${MUTED}`}>{item.display_id}</span>
                  {item.title}
                </GuardedLink>
                {item.session_item ? (
                  <span className={`shrink-0 text-xs ${MUTED}`}>{t('pullRequests.sidebar.sessionItem')}</span>
                ) : (
                  !readOnly && (
                    <span className="relative group/unlink shrink-0">
                      <button
                        type="button"
                        aria-label={t('pullRequests.sidebar.unlink', { item: item.display_id })}
                        disabled={unlink.isPending}
                        onClick={() => void unlinkItem(item.item_number)}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-md text-red-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-50 dark:text-red-400 dark:hover:bg-red-900/30 dark:hover:text-red-300"
                      >
                        <Trash2 className="h-4 w-4" aria-hidden="true" />
                      </button>
                      <span className="pointer-events-none absolute bottom-full right-0 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/unlink:opacity-100 transition-opacity">
                        {t('pullRequests.sidebar.unlinkTooltip')}
                      </span>
                    </span>
                  )
                )}
              </li>
            ))}
          </ul>
        )}
        {!readOnly &&
          (picking ? (
            <div className="space-y-2">
              <WorkItemPicker
                value={target}
                onChange={(v) => {
                  setTarget(v)
                  setError('')
                }}
                onSelect={(displayId) => void linkItem(displayId)}
                placeholder={t('pullRequests.sidebar.linkPlaceholder')}
              />
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => {
                  setPicking(false)
                  setTarget('')
                  setError('')
                }}
              >
                {t('common.cancel')}
              </Button>
            </div>
          ) : (
            <Button type="button" variant="secondary" size="sm" onClick={() => setPicking(true)}>
              {t('pullRequests.sidebar.linkItem')}
            </Button>
          ))}
        {error && (
          <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
            {error}
          </p>
        )}
      </section>

      <section className={BOX} aria-label={t('pullRequests.sidebar.session')}>
        <h2 className={HEADING}>{t('pullRequests.sidebar.session')}</h2>
        {session ? (
          <div className="space-y-1 text-sm">
            <p className="break-words font-medium text-gray-900 dark:text-gray-100">{session.title}</p>
            <p className={MUTED}>
              {live ? (
                t('pullRequests.sidebar.sessionLive')
              ) : (
                <>
                  {t('agent.status.ended')} <PullRequestTime iso={session.ended_at!} />
                </>
              )}
            </p>
            {live && agentsAvailable && (
              <GuardedLink
                to={workspaceTo}
                guard={guard}
                className="inline-block text-indigo-600 hover:underline dark:text-indigo-400"
              >
                {t('agentWorkspace.title')}
              </GuardedLink>
            )}
          </div>
        ) : (
          <p className={`text-sm ${MUTED}`}>{t('pullRequests.sidebar.noSession')}</p>
        )}
      </section>

      <section className={BOX} aria-label={t('pullRequests.sidebar.commits')}>
        <h2 className={HEADING}>{t('pullRequests.sidebar.commits')}</h2>
        <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
          {commitRows.map((row) => (
            <div key={row.label} className="contents">
              <dt className={MUTED}>{row.label}</dt>
              <dd className="font-mono text-xs leading-5 text-gray-900 dark:text-gray-100">{shortHash(row.hash) || '—'}</dd>
            </div>
          ))}
        </dl>
      </section>
    </aside>
  )
}
