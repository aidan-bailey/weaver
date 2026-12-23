import { useMemo } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowRight, MessageSquare } from 'lucide-react'
import { Avatar } from '@/components/ui/Avatar'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { PullRequestStateBadge, PullRequestTime } from '@/components/pullRequests/PullRequestBits'
import type { PullRequest, PullRequestFilter } from '@/api/pullRequests'
import { usePullRequestList } from '@/hooks/usePullRequests'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useProjectRepos } from '@/hooks/useRepositories'
import { getLocalizedError } from '@/utils/apiError'
import { pullFilterFromParams, pullFilterToParams, pullRef, pullRequestPath, repositoryFilterView } from '@/utils/pullRequests'

const STATES: PullRequestFilter['state'][] = ['open', 'closed', 'merged', 'all']

/**
 * A project's pull requests, or with `repositoryId` one repository's. The state and, for the project,
 * the repository live in the address (`pullFilterFromParams`); the default list has a clean URL.
 */
export function PullRequestList({ projectKey, repositoryId }: { projectKey: string; repositoryId?: string }) {
  const { t, i18n } = useTranslation()
  const { p } = useNamespacePath()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()

  const urlFilter = useMemo(() => pullFilterFromParams(params), [params])
  // On a repository's page the repository is the page's, whatever the address says.
  const filter = useMemo<PullRequestFilter>(
    () => (repositoryId ? { state: urlFilter.state, repository: repositoryId } : urlFilter),
    [urlFilter, repositoryId],
  )

  function updateFilter(patch: Partial<PullRequestFilter>) {
    const next = { ...urlFilter, ...patch }
    setParams(pullFilterToParams(repositoryId ? { state: next.state } : next), { replace: true })
  }

  const { data: repos } = useProjectRepos(projectKey)
  const list = usePullRequestList(projectKey, filter)

  // A repository in the address that is not one of the project's lists nothing; the filter stays, with an option
  // for it, so it can be cleared. The option also holds the place of one the project's repositories have not yet loaded.
  const repoFilter = repositoryFilterView(repos, urlFilter.repository)

  const pullRequests = list.data?.pages.flatMap((page) => page.data) ?? []
  const projectBase = p(`/projects/${projectKey}`)
  const pagePath = (pr: PullRequest) => pullRequestPath(projectBase, pr.repository.id, pr.number)

  const stateLabels: Record<PullRequestFilter['state'], string> = {
    open: t('pullRequests.state.open'),
    closed: t('pullRequests.state.closed'),
    merged: t('pullRequests.state.merged'),
    all: t('pullRequests.filter.all'),
  }

  // Fixed widths: state 112 + author 112 + opened 112 + comments 128 = 464px, which leaves Title
  // ~484px of the ~948px content area at 1280px with the namespace sidebar open. Below xl the author, opened
  // and comments columns would leave Title nothing, so the title cell shows them on a line of its own. The
  // branches column (160px) shows from 2xl up, and is last because DataTable's hidden <col> shifts the widths
  // after it.
  // German months ("vor 11 Monaten") need more than the 112px that hold every English time.
  const timeWidth = i18n.resolvedLanguage === 'en' ? 'w-28' : 'w-32'
  const columns: Column<PullRequest>[] = [
    {
      key: 'title',
      header: t('pullRequests.column.pullRequest'),
      render: (pr) => (
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 xl:flex-nowrap">
          <span className="min-w-0 truncate text-gray-500 dark:text-gray-400 xl:shrink-0">{pullRef(pr)}</span>
          <Link
            to={pagePath(pr)}
            onClick={(e) => e.stopPropagation()}
            className="order-1 line-clamp-3 basis-full whitespace-normal break-words font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400 xl:order-none xl:block xl:basis-auto xl:truncate"
          >
            {pr.title}
          </Link>
          {pr.github?.number != null && (
            <span data-testid="pull-request-github-number" className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
              {t('pullRequests.github.number', { number: pr.github.number })}
            </span>
          )}
          <span className="order-2 flex min-w-0 basis-full flex-wrap items-center gap-x-1.5 text-xs text-gray-500 dark:text-gray-400 xl:hidden">
            {/* Each part carries the dot after it, so no line begins with one. */}
            {pr.author && (
              <span className="flex min-w-0 items-center gap-x-1.5">
                <AgentAvatar name={pr.author.display_name} user={pr.author} />
                <span className="min-w-0 truncate"><UserName name={pr.author.display_name} user={pr.author} /></span>
                <span aria-hidden="true">·</span>
              </span>
            )}
            <span className="flex shrink-0 gap-x-1.5">
              <PullRequestTime iso={pr.created_at} />
              {pr.comment_count > 0 && <span aria-hidden="true">·</span>}
            </span>
            {pr.comment_count > 0 && (
              <span className="inline-flex shrink-0 items-center gap-1">
                <MessageSquare className="h-3 w-3" aria-hidden="true" />
                <span className="sr-only">{t('pullRequests.column.comments')}</span>
                {pr.comment_count}
              </span>
            )}
          </span>
        </div>
      ),
    },
    { key: 'state', header: t('pullRequests.column.state'), className: 'w-28', render: (pr) => <PullRequestStateBadge state={pr.state} /> },
    {
      key: 'author',
      header: t('pullRequests.column.author'),
      className: 'w-28',
      hiddenBelow: 'xl',
      render: (pr) =>
        pr.author ? (
          <span className="flex items-center gap-1.5 min-w-0">
            <Avatar name={pr.author.display_name} avatarUrl={pr.author.avatar_url ?? undefined} agentIcon={pr.author.agent_icon} size="xs" />
            <span className="truncate"><UserName name={pr.author.display_name} user={pr.author} /></span>
          </span>
        ) : (
          <span className="text-gray-400 dark:text-gray-500">&mdash;</span>
        ),
    },
    { key: 'opened', header: t('pullRequests.column.opened'), className: timeWidth, hiddenBelow: 'xl', render: (pr) => <PullRequestTime iso={pr.created_at} /> },
    {
      key: 'comments',
      header: t('pullRequests.column.comments'),
      className: 'w-32',
      hiddenBelow: 'xl',
      render: (pr) => (
        <span className="inline-flex items-center gap-1 text-gray-600 dark:text-gray-300">
          <MessageSquare className="h-3.5 w-3.5" aria-hidden="true" />
          {pr.comment_count}
        </span>
      ),
    },
    {
      key: 'branches',
      header: t('pullRequests.column.branches'),
      className: 'w-40',
      hiddenBelow: '2xl',
      render: (pr) => (
        <span className="flex items-center gap-1 min-w-0 font-mono text-xs text-gray-600 dark:text-gray-300">
          <span className="truncate">{pr.head_branch}</span>
          <ArrowRight className="h-3 w-3 shrink-0" aria-hidden="true" />
          <span className="truncate">{pr.base_branch}</span>
        </span>
      ),
    },
  ]

  function renderBody() {
    if (list.isPending && !list.error) {
      return (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      )
    }
    const listError = list.error ? (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(list.error, t, 'pullRequests.loadFailed')}
      </p>
    ) : null
    if (pullRequests.length === 0) {
      return (
        listError ?? (
          <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('pullRequests.empty')}</p>
          </div>
        )
      )
    }
    // A failed "Load more" or refetch keeps the loaded rows, and the button to try again.
    return (
      <>
        {listError}
        <DataTable columns={columns} data={pullRequests} onRowClick={(pr) => navigate(pagePath(pr))} />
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
      <div className="flex flex-wrap items-center gap-2">
        {/* The padding keeps the buttons' shadow and focus ring inside the box that scrolls. */}
        <ScrollableRow className="-m-1 max-w-full" contentClassName="p-1" gradientFrom="from-gray-50 dark:from-gray-900">
          <div role="group" aria-label={t('pullRequests.filter.state')} className="inline-flex shrink-0 rounded-md shadow-sm">
            {STATES.map((value) => (
              <button
                key={value}
                type="button"
                aria-pressed={filter.state === value}
                onClick={() => updateFilter({ state: value })}
                className={`inline-flex items-center border px-3 py-1.5 text-sm font-medium first:rounded-s-md last:rounded-e-md -ms-px first:ms-0 focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:z-10 ${
                  filter.state === value
                    ? 'border-indigo-600 bg-indigo-600 text-white z-10'
                    : 'border-gray-300 bg-white text-gray-700 hover:bg-gray-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700'
                }`}
              >
                {stateLabels[value]}
              </button>
            ))}
          </div>
        </ScrollableRow>
        {!repositoryId && repoFilter.shown && (
          <div className="w-48">
            <Select
              aria-label={t('pullRequests.filter.repository')}
              value={filter.repository ?? ''}
              onChange={(e) => updateFilter({ repository: e.target.value || undefined })}
            >
              <option value="">{t('pullRequests.filter.anyRepository')}</option>
              {repoFilter.pending && <option value={filter.repository}>{t('pullRequests.filter.loadingRepositories')}</option>}
              {repoFilter.unknown && <option value={filter.repository}>{t('pullRequests.filter.otherRepository')}</option>}
              {repos?.map((repo) => (
                <option key={repo.id} value={repo.id}>
                  {repo.name}
                </option>
              ))}
            </Select>
          </div>
        )}
      </div>
      {renderBody()}
    </div>
  )
}
