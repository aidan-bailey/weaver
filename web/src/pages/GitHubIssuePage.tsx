import { Link, useLocation, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { ArrowLeft, ExternalLink } from 'lucide-react'
import { Avatar } from '@/components/ui/Avatar'
import { Spinner } from '@/components/ui/Spinner'
import { IssueLabelChips, IssueStateBadge, IssueTime, IssueUsers } from '@/components/issues/IssueBits'
import { IssueMarkdown } from '@/components/issues/IssueMarkdown'
import { IssueWorkItems } from '@/components/issues/IssueWorkItems'
import { useAuth } from '@/contexts/AuthContext'
import { useIssue, useIssueSummary } from '@/hooks/useGitHubIssues'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useMembers } from '@/hooks/useProjects'
import { getLocalizedError } from '@/utils/apiError'
import { formatRelativeTime } from '@/utils/duration'
import { issueRef, issuesBackSearch, parseIssueRoute, safeImageSrc, safeLinkHref } from '@/utils/githubIssues'

export function GitHubIssuePage() {
  const { t } = useTranslation()
  const { projectKey = '', repoId, number } = useParams<{ projectKey: string; repoId: string; number: string }>()
  const { p } = useNamespacePath()
  const location = useLocation()
  const route = parseIssueRoute(repoId, number)
  const { data: issue, error, isLoading } = useIssue(projectKey, route)
  // Only for the reference: two repositories of one name show as owner/name.
  const { data: summary } = useIssueSummary(projectKey, {}, { poll: false })
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey)
  const role = members?.find((m) => m.user_id === user?.id)?.role
  const canLink = user?.global_role === 'admin' || role === 'owner' || role === 'admin' || role === 'member'

  const notFound = route === null || (isAxiosError(error) && error.response?.status === 404)

  function renderBody() {
    if (notFound) {
      return <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.notFound')}</p>
    }
    if (error) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'issues.loadFailed')}
        </p>
      )
    }
    if (isLoading || !issue) {
      return (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      )
    }

    const ghUrl = safeLinkHref(issue.html_url)
    const author = issue.author.login || t('issues.deletedUser')
    return (
      <>
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-gray-500 dark:text-gray-400">{issueRef(issue, summary?.repositories ?? [issue.repository])}</span>
            <IssueStateBadge issue={issue} />
            {ghUrl && (
              <a
                href={ghUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-sm text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
              >
                {t('issues.openOnGitHub')}
                <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
              </a>
            )}
          </div>
          <h1 className="text-2xl font-semibold text-gray-900 dark:text-gray-100 break-words">{issue.title}</h1>
          <p className="text-sm text-gray-500 dark:text-gray-400">
            {t('issues.opened', { time: formatRelativeTime(issue.created_at), author })} · {t('issues.updated', { time: formatRelativeTime(issue.updated_at) })}
          </p>
          <p className="text-xs text-gray-500 dark:text-gray-400">{t('issues.readOnly')}</p>
        </div>

        <dl className="grid grid-cols-[max-content_1fr] items-center gap-x-6 gap-y-2 text-sm">
          {issue.labels.length > 0 && (
            <>
              <dt className="text-gray-500 dark:text-gray-400">{t('issues.labels')}</dt>
              <dd className="flex flex-wrap items-center gap-1">
                <IssueLabelChips labels={issue.labels} />
              </dd>
            </>
          )}
          <dt className="text-gray-500 dark:text-gray-400">{t('issues.assignees')}</dt>
          <dd className="text-gray-900 dark:text-gray-100">
            {issue.assignees.length > 0 ? (
              <IssueUsers users={issue.assignees} withLogins />
            ) : (
              <span className="text-gray-500 dark:text-gray-400">{t('issues.noAssignees')}</span>
            )}
          </dd>
          {issue.milestone && (
            <>
              <dt className="text-gray-500 dark:text-gray-400">{t('issues.milestone')}</dt>
              <dd className="text-gray-900 dark:text-gray-100">{issue.milestone}</dd>
            </>
          )}
        </dl>

        <div className="rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-700 dark:bg-gray-800">
          {issue.body.trim() ? (
            <IssueMarkdown content={issue.body} />
          ) : (
            <p className="text-sm italic text-gray-500 dark:text-gray-400">{t('issues.noBody')}</p>
          )}
        </div>

        <IssueWorkItems key={issue.id} projectKey={projectKey} issue={issue} canLink={canLink} />

        <section className="space-y-4">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">
            {t('issues.commentCount', { count: issue.comments.length })}
          </h2>
          {issue.comments.length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.noComments')}</p>
          ) : (
            issue.comments.map((comment) => (
              <article
                key={comment.id}
                className="rounded-lg border border-gray-200 bg-white p-4 space-y-2 dark:border-gray-700 dark:bg-gray-800"
              >
                <div className="flex items-center gap-2 text-sm text-gray-500 dark:text-gray-400">
                  <Avatar
                    name={comment.author.login || t('issues.deletedUser')}
                    avatarUrl={safeImageSrc(comment.author.avatar_url) ?? undefined}
                    size="xs"
                  />
                  <span className="font-medium text-gray-900 dark:text-gray-100">
                    {comment.author.login || t('issues.deletedUser')}
                  </span>
                  <IssueTime iso={comment.created_at} />
                </div>
                <IssueMarkdown content={comment.body} />
              </article>
            ))
          )}
        </section>
      </>
    )
  }

  return (
    <div className="max-w-4xl mx-auto space-y-6">
      <Link
        to={`${p(`/projects/${projectKey}/issues`)}${issuesBackSearch(location.state)}`}
        className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100"
      >
        <ArrowLeft className="h-4 w-4" aria-hidden="true" />
        {t('issues.back')}
      </Link>
      {renderBody()}
    </div>
  )
}
