import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Trash2 } from 'lucide-react'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { IssueLabelChips, IssueStateBadge, IssueTime } from '@/components/issues/IssueBits'
import { IssuePicker } from '@/components/issues/IssuePicker'
import type { GitHubIssue, ItemIssue } from '@/api/githubIssues'
import { useIssueSummary, useItemIssues, useLinkItemIssue, useUnlinkItemIssue } from '@/hooks/useGitHubIssues'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError } from '@/utils/apiError'
import { issuePagePath, issueRef, mergeIssueRepos } from '@/utils/githubIssues'

interface ItemIssueListProps {
  projectKey: string
  itemNumber: number
  readOnly?: boolean
}

/** The GitHub issues linked to a work item, and the means to link and unlink them. */
export function ItemIssueList({ projectKey, itemNumber, readOnly = false }: ItemIssueListProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { data: links, isPending, error: loadError } = useItemIssues(projectKey, itemNumber)
  const { data: summary } = useIssueSummary(projectKey, {}, { poll: false })
  const linkMutation = useLinkItemIssue(projectKey)
  const unlinkMutation = useUnlinkItemIssue(projectKey)
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'issues.link.failed'))
  // A link's repository may have left the project, so the summary's list alone can miss it.
  const repositories = mergeIssueRepos(summary?.repositories ?? [], (links ?? []).map((link) => link.repository))
  const noRepository = summary !== undefined && summary.repositories.length === 0

  if (isPending) return <Spinner size="sm" />

  function link(issue: GitHubIssue) {
    // One link at a time. The picker stays enabled, so it keeps the keyboard focus.
    if (linkMutation.isPending) return
    setError('')
    linkMutation.mutate({ itemNumber, repositoryId: issue.repository.id, number: issue.number }, { onError })
  }

  function unlink(row: ItemIssue) {
    setError('')
    unlinkMutation.mutate({ itemNumber, repositoryId: row.repository.id, number: row.number }, { onError })
  }

  function renderIssue(row: ItemIssue) {
    const reference = issueRef(row, repositories)
    if (!row.assigned) {
      return (
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="text-gray-500 dark:text-gray-400">{reference}</span>
          <span className="italic text-gray-500 dark:text-gray-400">{t('repositories.notAssigned')}</span>
        </div>
      )
    }
    return (
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        {row.state && <IssueStateBadge issue={{ state: row.state, state_reason: row.state_reason }} />}
        <Link
          to={issuePagePath(p(`/projects/${projectKey}`), row.repository.id, row.number)}
          className="group/issue flex min-w-0 max-w-full items-baseline gap-1.5"
        >
          <span className="shrink-0 text-gray-500 dark:text-gray-400">{reference}</span>
          <span className="min-w-0 break-words font-medium text-gray-900 group-hover/issue:text-indigo-600 dark:text-gray-100 dark:group-hover/issue:text-indigo-400">
            {row.title}
          </span>
        </Link>
        <IssueLabelChips labels={row.labels} />
        {row.updated_at && (
          <span className="text-xs text-gray-500 dark:text-gray-400">
            <IssueTime iso={row.updated_at} />
          </span>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      {!readOnly && (
        <div className="pb-3 border-b border-gray-100 dark:border-gray-700">
          {noRepository ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.link.noRepository')}</p>
          ) : (
            <IssuePicker
              projectKey={projectKey}
              repositories={repositories}
              exclude={new Set((links ?? []).map((row) => row.id))}
              onSelect={link}
            />
          )}
        </div>
      )}

      {error && <p role="alert" className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {loadError && (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(loadError, t, 'issues.loadFailed')}
        </p>
      )}

      {links && links.length === 0 && <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.link.itemEmpty')}</p>}
      {links && links.length > 0 && (
        <ul aria-label={t('issues.link.listLabel')} className="space-y-2 text-sm">
          {links.map((row) => {
            const unlinkLabel = t('issues.link.unlink', { issue: issueRef(row, repositories) })
            return (
              <li key={row.id} className="flex items-start justify-between gap-2 py-1.5">
                {renderIssue(row)}
                {!readOnly && (
                  <Tooltip content={unlinkLabel} className="relative inline-flex shrink-0">
                    <button
                      type="button"
                      aria-label={unlinkLabel}
                      disabled={unlinkMutation.isPending}
                      onClick={() => unlink(row)}
                      className="inline-flex h-7 w-7 items-center justify-center rounded-md text-red-400 transition-colors hover:bg-red-50 hover:text-red-600 disabled:opacity-50 dark:hover:bg-red-900/30 dark:hover:text-red-300"
                    >
                      <Trash2 className="h-4 w-4" aria-hidden="true" />
                    </button>
                  </Tooltip>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
