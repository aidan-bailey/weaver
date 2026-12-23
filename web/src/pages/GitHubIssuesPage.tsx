import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { LayoutGrid, LayoutList } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { IssueBoard } from '@/components/issues/IssueBoard'
import { IssueFilters } from '@/components/issues/IssueFilters'
import { IssueLabelChips, IssueStateBadge, IssueTime, IssueUsers } from '@/components/issues/IssueBits'
import { IssueSyncLine } from '@/components/issues/IssueSyncLine'
import { BOARD_PAGE_CLASS } from '@/components/workitems/WorkItemBoard'
import type { GitHubIssue, IssueFilter } from '@/api/githubIssues'
import { useAuth } from '@/contexts/AuthContext'
import { useDebounce } from '@/hooks/useDebounce'
import { useIssueList, useIssueSummary, useRefreshIssuesOnSync } from '@/hooks/useGitHubIssues'
import { useMembers } from '@/hooks/useProjects'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError, isNotFound } from '@/utils/apiError'
import {
  issueFilterFromParams,
  issueFilterToParams,
  issuePagePath,
  issueRef,
  issuesViewFromParams,
  uniqueIssues,
  type IssuesView,
} from '@/utils/githubIssues'

const MANAGE_LINK_CLASS =
  'inline-flex items-center justify-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700 dark:focus:ring-offset-gray-900'

const VIEW_BUTTONS = [
  { view: 'list', labelKey: 'workitems.view.list', Icon: LayoutList },
  { view: 'board', labelKey: 'workitems.view.board', Icon: LayoutGrid },
] as const

/** Linked items a row names; the rest are counted. */
const MAX_ROW_ITEMS = 3

function EmptyBox({ children }: { children: React.ReactNode }) {
  return (
    <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">{children}</div>
  )
}

export function GitHubIssuesPage() {
  const { t, i18n } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  const { p } = useNamespacePath()
  const navigate = useNavigate()
  const location = useLocation()
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey)
  const [params, setParams] = useSearchParams()

  const filter = useMemo(() => issueFilterFromParams(params), [params])
  const view = issuesViewFromParams(params)
  const board = view === 'board'
  const [search, setSearch] = useState(filter.q ?? '')
  const debouncedSearch = useDebounce(search, 300)

  function updateFilter(patch: Partial<IssueFilter>) {
    setParams(issueFilterToParams({ ...filter, ...patch }, view), { replace: true })
  }

  function showView(next: IssuesView) {
    setParams(issueFilterToParams(filter, next), { replace: true })
  }

  // The debounced search box writes the q param, and a q that changes from outside (a link to this page)
  // rewrites the box. `knownQ` is the q both sides have accounted for, so neither echoes the other.
  const knownQ = useRef(filter.q ?? '')
  useEffect(() => {
    const q = debouncedSearch.trim()
    if (q === knownQ.current) return
    knownQ.current = q
    setParams(
      (prev) => issueFilterToParams({ ...issueFilterFromParams(prev), q: q || undefined }, issuesViewFromParams(prev)),
      { replace: true },
    )
  }, [debouncedSearch, setParams])
  useEffect(() => {
    const q = filter.q ?? ''
    if (q === knownQ.current) return
    knownQ.current = q
    setSearch(q)
  }, [filter.q])

  // The list leaves out the state: its counts and repositories ignore it, so they stay put when it toggles.
  // The board sends the state, which its column counts follow, and leaves out the work its columns split on.
  const summaryFilter = useMemo<IssueFilter>(
    () => (board ? { ...filter, work: undefined } : { ...filter, state: undefined }),
    [filter, board],
  )
  const { data: summary, error: summaryError, isPlaceholderData } = useIssueSummary(projectKey, summaryFilter)
  useRefreshIssuesOnSync(projectKey, summary?.repositories)

  // A repository in the address that is not one of the project's makes the summary answer 404: drop it.
  const unknownRepository = isNotFound(summaryError) && !!filter.repository
  useEffect(() => {
    if (!unknownRepository) return
    setParams(
      (prev) => issueFilterToParams({ ...issueFilterFromParams(prev), repository: undefined }, issuesViewFromParams(prev)),
      { replace: true },
    )
  }, [unknownRepository, setParams])

  // Nothing to list until the summary says the project has a repository.
  const hasRepository = (summary?.repositories.length ?? 0) > 0
  const list = useIssueList(projectKey, filter, { enabled: hasRepository && !board })

  const currentUserRole = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'

  const repositories = summary?.repositories ?? []
  const noRepository = summary !== undefined && repositories.length === 0
  const issues = uniqueIssues(list.data?.pages)
  const projectBase = p(`/projects/${projectKey}`)
  const pagePath = (issue: GitHubIssue) => issuePagePath(projectBase, issue.repository.id, issue.number)
  const itemPath = (itemNumber: number) => p(`/projects/${projectKey}/items/${itemNumber}`)
  // The issue page's back link restores the filters from this.
  const linkState = { issuesSearch: location.search }

  const columns: Column<GitHubIssue>[] = [
    {
      key: 'issue',
      header: t('issues.column.issue'),
      className: '@max-[17rem]:!px-3',
      // The title has a line of its own until the table (not the window: the dock takes its room from the table) is wide
      // enough: beside a reference like "acme-storefront#214" it had no width left.
      render: (issue) => (
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 @min-[38rem]:flex-nowrap">
          <span className="min-w-0 whitespace-normal wrap-anywhere text-gray-500 dark:text-gray-400 @min-[38rem]:shrink-0 @min-[38rem]:whitespace-nowrap">{issueRef(issue, repositories)}</span>
          <Link
            to={pagePath(issue)}
            state={linkState}
            onClick={(e) => e.stopPropagation()}
            className="line-clamp-3 basis-full whitespace-normal break-words font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400 @min-[38rem]:block @min-[38rem]:basis-auto @min-[38rem]:truncate"
          >
            {issue.title}
          </Link>
          {/* The chips give way first: a huge shrink factor takes the line's overflow from them before the title. */}
          <span className="flex min-w-0 shrink-[1000] flex-wrap items-center gap-1 overflow-hidden empty:hidden @min-[38rem]:flex-nowrap">
            <IssueLabelChips labels={issue.labels} />
          </span>
        </div>
      ),
    },
    { key: 'state', header: t('issues.column.state'), className: 'w-28', render: (issue) => <IssueStateBadge issue={issue} /> },
    {
      key: 'assignees',
      header: t('issues.column.assignees'),
      className: 'w-28',
      hiddenBelow: 'xl/52rem',
      render: (issue) => <IssueUsers users={issue.assignees} />,
    },
    {
      key: 'items',
      header: t('issues.column.items'),
      // As wide as Comments, whose place it takes below 2xl. On a narrower table it and State would leave the title
      // no width.
      className: 'w-28',
      hiddenBelow: 'xl/46rem',
      render: (issue) => (
        // The IDs may use the cell's end padding; one longer than that wraps instead of being clipped.
        <div className="-me-6 flex flex-wrap items-center gap-x-2 whitespace-normal">
          {issue.items.slice(0, MAX_ROW_ITEMS).map((item) => (
            <Link
              key={item.item_number}
              to={itemPath(item.item_number)}
              onClick={(e) => e.stopPropagation()}
              className="min-w-0 break-words text-indigo-600 hover:underline dark:text-indigo-400"
            >
              {item.display_id}
            </Link>
          ))}
          {issue.items.length > MAX_ROW_ITEMS && (
            <span className="text-gray-500 dark:text-gray-400">+{issue.items.length - MAX_ROW_ITEMS}</span>
          )}
        </div>
      ),
    },
    {
      key: 'comments',
      header: t('issues.column.comments'),
      className: 'w-28',
      hiddenBelow: '2xl/59rem',
      render: (issue) => issue.comment_count,
    },
    {
      key: 'updated',
      header: t('issues.column.updated'),
      // German months ("vor 11 Monaten") need more than the 112px that hold every English time.
      className: i18n.resolvedLanguage === 'en' ? 'w-28' : 'w-40',
      hiddenBelow: 'xl/52rem',
      render: (issue) => <IssueTime iso={issue.updated_at} />,
    },
  ]

  function renderBody() {
    // The summary decides what the page is: no body until it has data, and none when it failed (its alert shows above).
    if (summary === undefined) {
      if (summaryError) return null
      return (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      )
    }
    if (noRepository) {
      return (
        <EmptyBox>
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.empty.noRepository')}</p>
          {canManage && (
            <Link to={p(`/projects/${projectKey}/settings?tab=repositories`)} className={`${MANAGE_LINK_CLASS} mt-3`}>
              {t('issues.empty.manage')}
            </Link>
          )}
        </EmptyBox>
      )
    }
    if (board) {
      return (
        <IssueBoard
          projectKey={projectKey}
          filter={filter}
          // The previous filter's counts would not match the cards.
          counts={isPlaceholderData ? undefined : summary.work_counts}
          repositories={repositories}
          issueHref={pagePath}
          itemHref={itemPath}
          linkState={linkState}
        />
      )
    }
    if (list.isPending) {
      return (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      )
    }
    const listError = list.error ? (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(list.error, t, 'issues.loadFailed')}
      </p>
    ) : null
    if (issues.length === 0) {
      return listError ?? (
        <EmptyBox>
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('issues.empty.noMatch')}</p>
        </EmptyBox>
      )
    }
    // A failed "Load more" or refetch keeps the loaded rows, and the button to try again.
    return (
      <>
        {listError}
        <DataTable columns={columns} data={issues} onRowClick={(issue) => navigate(pagePath(issue), { state: linkState })} />
        {list.hasNextPage && (
          <div className="flex justify-center pt-2">
            <Button variant="secondary" disabled={list.isFetchingNextPage} onClick={() => list.fetchNextPage()}>
              {t('common.loadMore')}
            </Button>
          </div>
        )}
      </>
    )
  }

  return (
    <div className={board ? BOARD_PAGE_CLASS : 'space-y-4'}>
      <div className="sticky-page-header flex items-center gap-4">
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">{t('issues.title')}</h2>
        <div role="group" aria-label={t('issues.view.label')} className="inline-flex shrink-0 rounded-md shadow-sm">
          {VIEW_BUTTONS.map(({ view: value, labelKey, Icon }) => (
            <button
              key={value}
              type="button"
              aria-pressed={view === value}
              onClick={() => showView(value)}
              className={`-ml-px flex items-center gap-1.5 border px-3 py-2 text-sm font-medium first:ml-0 first:rounded-l-md last:rounded-r-md focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:z-10 ${
                view === value
                  ? 'z-10 border-indigo-300 bg-indigo-50 text-indigo-700 dark:border-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                  : 'border-gray-300 bg-white text-gray-700 hover:bg-gray-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700'
              }`}
            >
              <Icon className="h-4 w-4" />
              <span className="sr-only sm:not-sr-only">{t(labelKey)}</span>
            </button>
          ))}
        </div>
        <div className="w-full min-w-0 max-w-sm">
          <Input
            type="text"
            aria-label={t('issues.search')}
            placeholder={t('issues.search')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>
      {summary === undefined && summaryError ? (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(summaryError, t, 'issues.loadFailed')}
        </p>
      ) : (
        <>
          <IssueFilters projectKey={projectKey} filter={filter} summary={summary} onChange={updateFilter} showWork={!board} />
          {repositories.length > 0 && <IssueSyncLine projectKey={projectKey} repositories={repositories} syncEnabled={summary?.sync_enabled ?? true} />}
        </>
      )}
      {renderBody()}
    </div>
  )
}
