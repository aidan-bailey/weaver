import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Trash2 } from 'lucide-react'
import { Tooltip } from '@/components/ui/Tooltip'
import { WorkItemPicker } from '@/components/ui/WorkItemPicker'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import type { GitHubIssue } from '@/api/githubIssues'
import { useLinkItemIssue, useUnlinkItemIssue } from '@/hooks/useGitHubIssues'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError } from '@/utils/apiError'
import { parseDisplayId } from '@/utils/displayId'

interface IssueWorkItemsProps {
  projectKey: string
  issue: GitHubIssue
  canLink: boolean
}

/** The project's work items linked to an issue, and the means to link and unlink them. */
export function IssueWorkItems({ projectKey, issue, canLink }: IssueWorkItemsProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const linkMutation = useLinkItemIssue(projectKey)
  const unlinkMutation = useUnlinkItemIssue(projectKey)
  const [value, setValue] = useState('')
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'issues.link.failed'))
  const target = { repositoryId: issue.repository.id, number: issue.number }

  function link(displayId: string) {
    // One link at a time. The picker stays enabled, so it keeps the keyboard focus.
    if (linkMutation.isPending) return
    const parsed = parseDisplayId(displayId)
    if (!parsed || parsed.key !== projectKey.toUpperCase()) return
    setValue('')
    setError('')
    linkMutation.mutate({ itemNumber: parsed.number, ...target }, { onError })
  }

  function unlink(itemNumber: number) {
    setError('')
    unlinkMutation.mutate({ itemNumber, ...target }, { onError })
  }

  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('issues.items.title')}</h2>
      {issue.items.length === 0 ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.items.empty')}</p>
      ) : (
        <ul aria-label={t('issues.items.title')} className="space-y-2 text-sm">
          {issue.items.map((item) => {
            const unlinkLabel = t('issues.items.unlink', { item: item.display_id })
            return (
              <li key={item.item_number} className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                  <Link
                    to={p(`/projects/${projectKey}/items/${item.item_number}`)}
                    className="shrink-0 text-indigo-600 hover:underline dark:text-indigo-400"
                  >
                    {item.display_id}
                  </Link>
                  <span className="min-w-0 break-words text-gray-900 dark:text-gray-100">{item.title}</span>
                  <StatusBadge status={item.status} category={item.status_category} />
                </div>
                {canLink && (
                  <Tooltip content={unlinkLabel} className="relative inline-flex shrink-0">
                    <button
                      type="button"
                      aria-label={unlinkLabel}
                      disabled={unlinkMutation.isPending}
                      onClick={() => unlink(item.item_number)}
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
      {canLink && (
        <WorkItemPicker
          projectKey={projectKey}
          label={t('issues.items.link')}
          placeholder={t('issues.items.link')}
          value={value}
          onChange={setValue}
          onSelect={link}
        />
      )}
      {error && <p role="alert" className="text-sm text-red-600 dark:text-red-400">{error}</p>}
    </section>
  )
}
