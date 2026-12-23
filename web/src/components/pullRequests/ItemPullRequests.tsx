import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowRight } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { OpenPullRequestModal } from '@/components/pullRequests/OpenPullRequestModal'
import { PullRequestStateBadge } from '@/components/pullRequests/PullRequestBits'
import { useItemPullRequests } from '@/hooks/usePullRequests'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError } from '@/utils/apiError'
import { pullRef, pullRequestPath } from '@/utils/pullRequests'

interface ItemPullRequestsProps {
  projectKey: string
  itemNumber: number
  itemTitle: string
  readOnly: boolean
}

/** The item's linked pull requests, and for those who can edit, the button that opens one from a session. */
export function ItemPullRequests({ projectKey, itemNumber, itemTitle, readOnly }: ItemPullRequestsProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { data: pullRequests, error, isPending } = useItemPullRequests(projectKey, itemNumber)
  const [opening, setOpening] = useState(false)
  const projectBase = p(`/projects/${projectKey}`)

  // The query's observer stays mounted while it is in error: the list's place shows the error, never a spinner.
  function renderList() {
    if (error && !pullRequests) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'pullRequests.loadFailed')}
        </p>
      )
    }
    if (isPending) return <Spinner size="sm" />
    if (!pullRequests || pullRequests.length === 0) {
      return <p className="text-sm text-gray-500 dark:text-gray-400">{t('pullRequests.item.empty')}</p>
    }
    return (
      <ul className="space-y-2">
        {pullRequests.map((pr) => (
          <li
            key={pr.id}
            className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-gray-200 px-3 py-2 dark:border-gray-700"
          >
            <div className="flex min-w-0 grow basis-60 items-center gap-1.5 text-sm">
              <span className="shrink-0 text-gray-500 dark:text-gray-400">{pullRef(pr)}</span>
              <Link
                to={pullRequestPath(projectBase, pr.repository.id, pr.number)}
                className="truncate font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
              >
                {pr.title}
              </Link>
            </div>
            <PullRequestStateBadge state={pr.state} />
            <span className="flex min-w-0 items-center gap-1 font-mono text-xs text-gray-500 dark:text-gray-400">
              <span className="truncate">{pr.head_branch}</span>
              <ArrowRight className="h-3 w-3 shrink-0" aria-hidden="true" />
              <span className="truncate">{pr.base_branch}</span>
            </span>
          </li>
        ))}
      </ul>
    )
  }

  return (
    <div className="space-y-4">
      {!readOnly && (
        <div className="flex justify-end">
          <Button onClick={() => setOpening(true)}>{t('pullRequests.item.open')}</Button>
        </div>
      )}
      {error && pullRequests && (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'pullRequests.loadFailed')}
        </p>
      )}
      {renderList()}
      {opening && (
        <OpenPullRequestModal
          projectKey={projectKey}
          itemNumber={itemNumber}
          defaultTitle={itemTitle}
          onClose={() => setOpening(false)}
        />
      )}
    </div>
  )
}
