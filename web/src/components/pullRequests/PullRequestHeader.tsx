import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { ArrowLeft, ExternalLink } from 'lucide-react'
import type { PullRequestAuthor, PullRequestDetail } from '@/api/pullRequests'
import { Avatar } from '@/components/ui/Avatar'
import { UserName } from '@/components/ui/UserName'
import { Button } from '@/components/ui/Button'
import { ConfirmCheck } from '@/components/ui/ConfirmCheck'
import { GuardedLink, PullRequestStateBadge } from '@/components/pullRequests/PullRequestBits'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { safeLinkHref } from '@/utils/githubIssues'
import { pullRef, type MergeBlock } from '@/utils/pullRequests'

interface PullRequestHeaderProps {
  pr: PullRequestDetail
  /** The project's pull request list. */
  backTo: string
  guard: (action: () => void) => void
  /** A viewer: Edit, Close, Merge and Reopen are hidden. */
  readOnly: boolean
  onEdit: () => void
  onClose: () => void
  onReopen: () => void
  /** Merge was pressed: the page opens its confirm dialog. */
  onMerge: () => void
  /** Why Merge is disabled, or null when it is not. */
  mergeBlocked: MergeBlock | null
  pending: boolean
  /** The localized text of the last Close, Reopen or Merge failure, or ''. */
  error: string
  /** The title or description was just saved: shows the green check. */
  saved: boolean
}

/** The link back to the project's pull requests, which the header and the page's not-found and loading states share. */
export function PullRequestBackLink({ to, guard }: { to: string; guard: PullRequestHeaderProps['guard'] }) {
  const { t } = useTranslation()
  return (
    <GuardedLink
      to={to}
      guard={guard}
      className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100"
    >
      <ArrowLeft className="h-4 w-4" aria-hidden="true" />
      {t('pullRequests.back')}
    </GuardedLink>
  )
}

/** The author's name inside the header's sentence, which `Trans` hands in as children. */
function HeaderAuthor({ user, children }: { user: PullRequestAuthor | null; children?: ReactNode }) {
  return <UserName name={children} user={user} />
}

/** The title row, pinned from lg up: the back link, the reference and title with Edit and Close or Reopen, the state and the branches. */
export function PullRequestHeader({ pr, backTo, guard, readOnly, onEdit, onClose, onReopen, onMerge, mergeBlocked, pending, error, saved }: PullRequestHeaderProps) {
  const { t } = useTranslation()
  const author = pr.author?.display_name ?? t('pullRequests.deletedUser')
  // The URL is GitHub's: only an absolute http(s) one becomes a link, and the text is Weaver's, never GitHub's.
  const githubHref = safeLinkHref(pr.github?.url ?? undefined)
  return (
    <div className="lg:sticky-page-header [--page-header-gap:1.5rem] space-y-2">
      <PullRequestBackLink to={backTo} guard={guard} />
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <h1 className="min-w-0 basis-full break-words text-xl font-semibold text-gray-900 dark:text-gray-100 lg:flex-1">
          <span className={`mr-2 font-normal ${MUTED}`}>{pullRef(pr)}</span>
          <span data-testid="pull-request-title">{pr.title}</span>
        </h1>
        {!readOnly && (
          <div className="flex shrink-0 items-center gap-2">
            <ConfirmCheck visible={saved} />
            <Button variant="secondary" size="sm" onClick={onEdit}>
              {t('common.edit')}
            </Button>
            {pr.state === 'open' && (
              <Button variant="secondary" size="sm" onClick={onClose} disabled={pending}>
                {t('pullRequests.close')}
              </Button>
            )}
            {pr.state === 'open' && (
              // The hover group is the wrapper: a disabled button gets no hover events in some browsers.
              <div className="relative group/merge">
                <Button
                  size="sm"
                  data-testid="pull-request-merge"
                  onClick={onMerge}
                  disabled={pending || mergeBlocked !== null}
                  aria-describedby={mergeBlocked !== null ? 'pull-request-merge-blocked' : undefined}
                >
                  {t('pullRequests.merge.button')}
                </Button>
                {mergeBlocked !== null && (
                  <span
                    id="pull-request-merge-blocked"
                    className="pointer-events-none absolute z-30 top-full end-0 mt-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded w-64 whitespace-normal opacity-0 group-hover/merge:opacity-100 transition-opacity"
                  >
                    {t(`pullRequests.merge.blocked.${mergeBlocked}`)}
                  </span>
                )}
              </div>
            )}
            {pr.state === 'closed' && (
              <Button variant="secondary" size="sm" onClick={onReopen} disabled={pending}>
                {t('pullRequests.reopen')}
              </Button>
            )}
          </div>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
        <PullRequestStateBadge state={pr.state} />
        {githubHref && pr.github?.number != null && (
          <a
            href={githubHref}
            target="_blank"
            rel="noopener noreferrer"
            data-testid="pull-request-github-link"
            className="inline-flex items-center gap-1 text-indigo-600 hover:underline dark:text-indigo-400"
          >
            {t('pullRequests.github.link', { number: pr.github.number })}
            <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
          </a>
        )}
        {pr.author && <Avatar name={pr.author.display_name} avatarUrl={pr.author.avatar_url ?? undefined} agentIcon={pr.author.agent_icon} size="xs" />}
        <span className="min-w-0 break-words">
          <Trans
            i18nKey="pullRequests.header.wantsToLand"
            values={{ author, head: pr.head_branch, base: pr.base_branch }}
            components={{
              author: <HeaderAuthor user={pr.author} />,
              branch: <code className="rounded bg-gray-100 px-1 py-0.5 font-mono text-xs dark:bg-gray-800" />,
            }}
          />
        </span>
      </div>
      {error && (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {error}
        </p>
      )}
    </div>
  )
}
