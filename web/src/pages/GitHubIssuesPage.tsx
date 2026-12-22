import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { IssueFilters } from '@/components/issues/IssueFilters'
import { IssueLabelChips, IssueStateBadge, IssueTime, IssueUsers } from '@/components/issues/IssueBits'
import { IssueSyncLine } from '@/components/issues/IssueSyncLine'
import type { GitHubIssue, IssueFilter } from '@/api/githubIssues'
import { useAuth } from '@/contexts/AuthContext'
import { useDebounce } from '@/hooks/useDebounce'
import { useIssueList, useIssueSummary, useRefreshIssuesOnSync } from '@/hooks/useGitHubIssues'
import { useMembers } from '@/hooks/useProjects'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError, isNotFound } from '@/utils/apiError'
import { issueFilterFromParams, issueFilterToParams, issuePagePath, issueRef } from '@/utils/githubIssues'

const MANAGE_LINK_CLASS =
  'inline-flex items-center justify-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700 dark:focus:ring-offset-gray-900'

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
  const [search, setSearch] = useState(filter.q ?? '')
  const debouncedSearch = useDebounce(search, 300)

  function updateFilter(patch: Partial<IssueFilter>) {
    setParams(issueFilterToParams({ ...filter, ...patch }), { replace: true })
  }

  // The debounced search box writes the q param, and a q that changes from outside (a link to this page)
  // rewrites the box. `knownQ` is the q both sides have accounted for, so neither echoes the other.
  const knownQ = useRef(filter.q ?? '')
  useEffect(() => {
    const q = debouncedSearch.trim()
    if (q === knownQ.current) return
    knownQ.current = q
    setParams((prev) => issueFilterToParams({ ...issueFilterFromParams(prev), q: q || undefined }), { replace: true })
  }, [debouncedSearch, setParams])
  useEffect(() => {
    const q = filter.q ?? ''
    if (q === knownQ.current) return
    knownQ.current = q
    setSearch(q)
  }, [filter.q])

  // The counts and the repositories ignore the state, so they stay put when it toggles.
  const summaryFilter = useMemo<IssueFilter>(() => ({ ...filter, state: undefined }), [filter])
  const { data: summary, error: summaryError } = useIssueSummary(projectKey, summaryFilter)
  useRefreshIssuesOnSync(projectKey, summary?.repositories)

  // A repository in the address that is not one of the project's makes the summary answer 404: drop it.
  const unknownRepository = isNotFound(summaryError) && !!filter.repository
  useEffect(() => {
    if (!unknownRepository) return
    setParams((prev) => issueFilterToParams({ ...issueFilterFromParams(prev), repository: undefined }), { replace: true })
  }, [unknownRepository, setParams])

  // Nothing to list until the summary says the project has a repository.
  const hasRepository = (summary?.repositories.length ?? 0) > 0
  const list = useIssueList(projectKey, filter, { enabled: hasRepository })

  const currentUserRole = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'

  const repositories = summary?.repositories ?? []
  const noRepository = summary !== undefined && repositories.length === 0
  const issues = list.data?.pages.flatMap((page) => page.data) ?? []
  const projectBase = p(`/projects/${projectKey}`)
  const pagePath = (issue: GitHubIssue) => issuePagePath(projectBase, issue.repository.id, issue.number)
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
      key: 'comments',
      header: t('issues.column.comments'),
      className: 'w-28',
      hiddenBelow: 'xl/52rem',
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
    <div className="space-y-4">
      <div className="sticky-page-header flex items-center gap-4">
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">{t('issues.title')}</h2>
        <div className="w-full max-w-sm">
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
          <IssueFilters projectKey={projectKey} filter={filter} summary={summary} onChange={updateFilter} />
          {repositories.length > 0 && <IssueSyncLine projectKey={projectKey} repositories={repositories} syncEnabled={summary?.sync_enabled ?? true} />}
        </>
      )}
      {renderBody()}
    </div>
  )
}
