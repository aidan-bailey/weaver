import { useId } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { LoadMoreButton } from '@/components/ui/LoadMoreButton'
import { Spinner } from '@/components/ui/Spinner'
import { IssueLabelChips, IssueStateBadge } from '@/components/issues/IssueBits'
import { BoardScroller } from '@/components/workitems/BoardScroller'
import { BOARD_ROOT_CLASS } from '@/components/workitems/WorkItemBoard'
import type { GitHubIssue, IssueFilter, IssueRepo, IssueWork } from '@/api/githubIssues'
import { issueKeys, useIssueList } from '@/hooks/useGitHubIssues'
import { useLoadMore } from '@/hooks/useItemPages'
import { getLocalizedError } from '@/utils/apiError'
import { ISSUE_WORK_VALUES, issueRef, issueWorkKey, uniqueIssues } from '@/utils/githubIssues'

/** How often each column rereads its loaded pages: a linked item's status changes outside this page. */
const COLUMN_REFETCH_MS = 60000

const WORK_DOTS: Record<IssueWork, string> = {
  none: 'border border-gray-400',
  todo: 'bg-gray-400',
  in_progress: 'bg-blue-400',
  done: 'bg-green-400',
}

interface CardLinks {
  issueHref: (issue: GitHubIssue) => string
  itemHref: (itemNumber: number) => string
  /** The router state of a card's link to its issue, for that page's back link. */
  linkState: unknown
  /** The project's repositories, which decide how an issue is named (`issueRef`). */
  repositories: IssueRepo[]
}

interface IssueBoardProps extends CardLinks {
  projectKey: string
  /** Its `work` is ignored: each column asks for its own. */
  filter: IssueFilter
  counts: Record<IssueWork, number> | undefined
}

/**
 * The issues in one column per `work` value, read-only: an issue moves when its linked items do.
 * Its root must be a direct child of a `BOARD_PAGE_CLASS` element.
 */
export function IssueBoard({ projectKey, filter, counts, ...links }: IssueBoardProps) {
  return (
    <div className={BOARD_ROOT_CLASS}>
      <BoardScroller columnCount={ISSUE_WORK_VALUES.length}>
        {ISSUE_WORK_VALUES.map((work) => (
          <IssueColumn key={work} projectKey={projectKey} filter={filter} work={work} count={counts?.[work]} {...links} />
        ))}
      </BoardScroller>
    </div>
  )
}

function IssueColumn({
  projectKey,
  filter,
  work,
  count,
  ...links
}: CardLinks & { projectKey: string; filter: IssueFilter; work: IssueWork; count: number | undefined }) {
  const { t } = useTranslation()
  const headingId = useId()
  const columnFilter = { ...filter, work }
  const list = useIssueList(projectKey, columnFilter, { refetchInterval: COLUMN_REFETCH_MS })
  const { loadMore, isLoadingMore } = useLoadMore(list, issueKeys.list(projectKey, columnFilter))
  const issues = uniqueIssues(list.data?.pages)

  return (
    <section aria-labelledby={headingId} className="min-w-[280px] w-72 shrink-0 p-2">
      {/* Pinned to the top of the board while its cards scroll under it, as on the work item board. */}
      <div className="sticky top-0 z-10 -mx-2 -mt-2 mb-1 flex items-center gap-2 bg-gray-50 px-3 pt-2 pb-2 dark:bg-gray-900">
        <span className={`w-2.5 h-2.5 rounded-full ${WORK_DOTS[work]}`} />
        <h3 id={headingId} className="text-sm font-medium text-gray-700 dark:text-gray-300">{t(issueWorkKey(work))}</h3>
        <span className="text-xs text-gray-400 dark:text-gray-500">{count}</span>
      </div>
      {/* A failed "Load more" or refetch keeps the loaded cards, and the button to try again. */}
      {list.error && (
        <p role="alert" className="mb-2 text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(list.error, t, 'issues.loadFailed')}
        </p>
      )}
      {list.isPending && (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )}
      <ul className="space-y-2">
        {issues.map((issue) => (
          <IssueCard key={issue.id} issue={issue} {...links} />
        ))}
      </ul>
      {list.hasNextPage && (
        <div className="flex justify-center pt-2">
          <LoadMoreButton loading={isLoadingMore} onClick={() => void loadMore()} />
        </div>
      )}
    </section>
  )
}

function IssueCard({ issue, repositories, issueHref, itemHref, linkState }: CardLinks & { issue: GitHubIssue }) {
  return (
    <li className="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-3 shadow-sm">
      <div className="mb-1 flex flex-wrap items-center gap-1.5">
        <span className="min-w-0 break-words text-xs font-bold font-mono text-gray-600 dark:text-gray-400">
          {issueRef(issue, repositories)}
        </span>
        {issue.state !== 'open' && <IssueStateBadge issue={issue} />}
      </div>
      <p className="text-sm font-medium line-clamp-2 break-words">
        <Link
          to={issueHref(issue)}
          state={linkState}
          className="text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
        >
          {issue.title}
        </Link>
      </p>
      {issue.labels.length > 0 && (
        <div className="mt-1.5 flex flex-wrap items-center gap-1 overflow-hidden">
          <IssueLabelChips labels={issue.labels} />
        </div>
      )}
      {issue.items.length > 0 && (
        <div className="mt-1.5 flex flex-wrap items-center gap-x-2 text-xs">
          {issue.items.map((item) => (
            <Link key={item.item_number} to={itemHref(item.item_number)} className="text-indigo-600 hover:underline dark:text-indigo-400">
              <span aria-hidden="true" className="inline-block rtl:-scale-x-100">→</span> {item.display_id}
            </Link>
          ))}
        </div>
      )}
    </li>
  )
}
