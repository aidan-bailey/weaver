import { useTranslation } from 'react-i18next'
import { AlertTriangle, Loader2, XCircle } from 'lucide-react'
import type { PullRequestDetail } from '@/api/pullRequests'
import { Button } from '@/components/ui/Button'
import { ATTENTION } from '@/components/ui/styles'
import { githubFailureText, type GitHubNotice } from '@/utils/pullRequests'

interface PullRequestGitHubNoticeProps {
  pr: PullRequestDetail
  /** What `githubNotice(pr)` says; the page renders nothing for null. */
  notice: GitHubNotice
  /** A viewer: no Try again. */
  readOnly: boolean
  retrying: boolean
  onRetry: () => void
}

const FAILED_STYLE = 'border-red-300 bg-red-50 text-red-800 dark:border-red-700 dark:bg-red-900/20 dark:text-red-300'
const PROGRESS_STYLE = 'border-gray-200 bg-gray-50 text-gray-700 dark:border-gray-700 dark:bg-gray-800/40 dark:text-gray-300'

/**
 * The one line about the pull request's GitHub side: the branch on its way, a conflict or a block GitHub reports, or the
 * step that failed with its reason and, for a writer, a Try again button. The error's detail is GitHub's own words and
 * is drawn as a plain text child, never as Markdown or a link.
 */
export function PullRequestGitHubNotice({ pr, notice, readOnly, retrying, onRetry }: PullRequestGitHubNoticeProps) {
  const { t } = useTranslation()
  const gh = pr.github
  const failure = notice === 'failed' && gh?.error ? githubFailureText(t, gh.error, gh.detail) : null
  const style = notice === 'failed' ? FAILED_STYLE : notice === 'sending' || notice === 'head_pending' ? PROGRESS_STYLE : ATTENTION
  const Icon = notice === 'failed' ? XCircle : notice === 'sending' || notice === 'head_pending' ? Loader2 : AlertTriangle
  return (
    <p
      role="status"
      data-testid={`pull-request-github-notice-${notice}`}
      className={`flex flex-wrap items-start gap-2 rounded-md border px-3 py-2 text-sm ${style}`}
    >
      <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${notice === 'sending' || notice === 'head_pending' ? 'animate-spin' : ''}`} aria-hidden="true" />
      <span className="min-w-0 grow basis-[calc(100%-2rem)] break-words sm:basis-0">
        {failure ? (
          <>
            {failure.text}
            {failure.detail !== null && <> {failure.detail}</>}
          </>
        ) : (
          t(`pullRequests.github.notice.${notice}`, { base: pr.base_branch })
        )}
      </span>
      {failure && !readOnly && (
        <Button
          type="button"
          size="sm"
          variant="secondary"
          className="ml-6 sm:ml-0"
          data-testid="pull-request-github-retry"
          onClick={onRetry}
          disabled={retrying}
        >
          {t('pullRequests.github.retry')}
        </Button>
      )}
    </p>
  )
}
