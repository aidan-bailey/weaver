import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { CIDuration, CINamespaceBadge, CIStateMark, CITime } from '@/components/ci/CIBits'
import { CIGateStrip } from '@/components/ci/CIGateStrip'
import { CISyncLine } from '@/components/ci/CISyncLine'
import type { CIFilter, CIRun } from '@/api/ciRuns'
import type { GlobalScope } from '@/api/global'
import { useDebounce } from '@/hooks/useDebounce'
import { useCIRunList, useCISummary, useRefreshCIOnChange } from '@/hooks/useCIRuns'
import { getLocalizedError } from '@/utils/apiError'
import { ciFilterFromParams, ciFilterToParams, ciRunLabel, ciRunPath, shortSha } from '@/utils/ciRuns'
import { repoLabel } from '@/utils/githubIssues'

const MANAGE_LINK_CLASS =
  'inline-flex items-center justify-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700 dark:focus:ring-offset-gray-900'

const STATES = ['running', 'failed', 'succeeded', 'cancelled'] as const

function EmptyBox({ children }: { children: ReactNode }) {
  return (
    <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">{children}</div>
  )
}

function Centered() {
  return (
    <div className="flex justify-center py-12">
      <Spinner size="lg" />
    </div>
  )
}

interface CIRunsViewProps {
  scope: GlobalScope
  /** The CI page's path with no trailing slash; a run's page is `<basePath>/<repoId>/<runId>`. */
  basePath: string
  /** Under Project = All: each repository carries its namespace. */
  showNamespace: boolean
  /** Where a user who may assign repositories goes from the empty state; null shows no link. */
  canManageHref: string | null
  /** The page's title row, replacing the plain "CI" row: the global pages pass `GlobalPageHeader`. */
  header?: ReactNode
}

/**
 * The CI page at every level: the sync line, the default branches' gate, and the recent runs of every branch,
 * filtered by repository, branch and state through the URL. The route pages only supply the scope.
 */
export function CIRunsView({ scope, basePath, showNamespace, canManageHref, header }: CIRunsViewProps) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const location = useLocation()
  const [params, setParams] = useSearchParams()
  const filter = useMemo(() => ciFilterFromParams(params), [params])

  // Writes only the CI filters and keeps every other param (the Global page's namespace filter).
  function updateFilter(patch: Partial<CIFilter>) {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        for (const key of ['repository', 'branch', 'state']) next.delete(key)
        for (const [key, value] of ciFilterToParams({ ...ciFilterFromParams(prev), ...patch })) next.set(key, value)
        return next
      },
      { replace: true },
    )
  }

  // The debounced branch field writes the branch param, and a branch that changes from outside (a link, Back)
  // rewrites the field. `knownBranch` is the value both sides have accounted for, so neither echoes the other.
  const [branch, setBranch] = useState(filter.branch ?? '')
  const debouncedBranch = useDebounce(branch, 300)
  const knownBranch = useRef(filter.branch ?? '')
  const updateRef = useRef(updateFilter)
  updateRef.current = updateFilter
  useEffect(() => {
    const value = debouncedBranch.trim()
    if (value === knownBranch.current) return
    knownBranch.current = value
    updateRef.current({ branch: value || undefined })
  }, [debouncedBranch])
  useEffect(() => {
    const value = filter.branch ?? ''
    if (value === knownBranch.current) return
    knownBranch.current = value
    setBranch(value)
  }, [filter.branch])

  // The summary is the whole scope's, whatever the filters: the gate, the sync line and the repository choices
  // stay put while the list narrows.
  const summaryQuery = useCISummary(scope)
  const summary = summaryQuery.data
  const ownSummary = summaryQuery.isPlaceholderData ? undefined : summary
  useRefreshCIOnChange(scope, undefined, ownSummary)
  const repositories = useMemo(() => summary?.repositories ?? [], [summary])
  const repos = repositories.map((r) => r.repository)

  // A repository in the address that is not in the scope (the summary has no such repository; asked for it alone,
  // the API answers 404) is dropped.
  const unknownRepository =
    !!filter.repository && ownSummary !== undefined && !ownSummary.repositories.some((r) => r.repository.id === filter.repository)
  useEffect(() => {
    if (unknownRepository) updateRef.current({ repository: undefined })
  }, [unknownRepository])

  // Nothing to list until the summary says the scope has a repository.
  const hasRepository = repositories.length > 0
  // With a repository filter, wait for the scope's own summary: the previous scope's placeholder could hold the
  // repository, and a list sent under it would flash "No CI runs match these filters" until the drop below.
  const list = useCIRunList(scope, filter, hasRepository && !unknownRepository && (!filter.repository || ownSummary !== undefined))
  const runs = list.data?.pages.flatMap((page) => page.data) ?? []

  // The run page's back link restores the filters from this.
  const linkState = { ciSearch: location.search }
  const runPath = (run: CIRun) => ciRunPath(basePath, run.repository.id, run.run_id)
  const filtered = !!(filter.repository || filter.branch || filter.state)

  const columns: Column<CIRun>[] = [
    {
      key: 'state',
      header: t('ci.column.state'),
      className: 'w-10 sm:w-16',
      render: (run) => <CIStateMark state={run.state} conclusion={run.conclusion} />,
    },
    {
      key: 'run',
      header: t('ci.column.run'),
      // The title has a line of its own and wraps (the cell is nowrap): beside the label it was cut at every width.
      // Below xl the repository, branch and duration columns would leave this one nothing, so they are a line here.
      render: (run) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <Link
              to={runPath(run)}
              state={linkState}
              onClick={(e) => e.stopPropagation()}
              className="shrink-0 font-medium text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
            >
              {ciRunLabel(run)}
            </Link>
            {run.run_attempt > 1 && (
              <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">{t('ci.run.attemptShort', { attempt: run.run_attempt })}</span>
            )}
          </div>
          {run.title && <p className="line-clamp-3 whitespace-normal break-words text-gray-600 dark:text-gray-300">{run.title}</p>}
          <div className="mt-0.5 flex flex-wrap items-center gap-x-2 whitespace-normal text-xs text-gray-500 dark:text-gray-400 xl:hidden">
            <span className="min-w-0 break-words">{repoLabel(run.repository, repos)}</span>
            {run.head_branch && <span className="min-w-0 break-all font-mono">{run.head_branch}</span>}
            <span className="hidden sm:inline">
              <CIDuration run={run} />
            </span>
            {showNamespace && <CINamespaceBadge repo={run.repository} />}
          </div>
        </div>
      ),
    },
    {
      key: 'repository',
      header: t('ci.column.repository'),
      className: 'w-36',
      hiddenBelow: 'xl',
      render: (run) => (
        <div className="flex min-w-0 flex-col">
          <span className="whitespace-normal break-words">{repoLabel(run.repository, repos)}</span>
          {showNamespace && <CINamespaceBadge repo={run.repository} />}
        </div>
      ),
    },
    {
      key: 'branch',
      header: t('ci.column.branch'),
      className: 'w-40',
      hiddenBelow: 'xl',
      render: (run) => <span className="block truncate font-mono text-xs">{run.head_branch ?? ''}</span>,
    },
    {
      key: 'commit',
      header: t('ci.column.commit'),
      className: 'w-28',
      hiddenBelow: '2xl',
      render: (run) => <span className="font-mono text-xs">{shortSha(run.head_sha)}</span>,
    },
    {
      key: 'event',
      header: t('ci.column.event'),
      className: 'w-36',
      hiddenBelow: '2xl',
      render: (run) => <span className="block truncate text-xs">{run.event}</span>,
    },
    {
      key: 'age',
      header: t('ci.column.age'),
      // German months ("vor 11 Monaten") need more than the 112px that hold every English time.
      className: i18n.resolvedLanguage === 'en' ? 'w-28' : 'w-28 sm:w-32',
      render: (run) => <CITime iso={run.created_at} />,
    },
    {
      key: 'duration',
      header: t('ci.column.duration'),
      className: 'w-28',
      hiddenBelow: 'xl',
      render: (run) => <CIDuration run={run} />,
    },
  ]

  const summaryError = summaryQuery.error ? (
    <p role="alert" className="text-sm text-red-600 dark:text-red-400">
      {getLocalizedError(summaryQuery.error, t, 'ci.loadFailed')}
    </p>
  ) : null

  function renderRuns() {
    if (!hasRepository || unknownRepository) return null
    const listError = list.error ? (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(list.error, t, 'ci.loadFailed')}
      </p>
    ) : null
    if (list.isPending && !list.error) return <Centered />
    if (runs.length === 0) {
      return (
        listError ?? (
          <EmptyBox>
            <p className="text-sm text-gray-500 dark:text-gray-400">{t(filtered ? 'ci.empty.noMatch' : 'ci.empty.noRuns')}</p>
          </EmptyBox>
        )
      )
    }
    // A failed "Load more" or refetch keeps the loaded rows, and the button to try again.
    return (
      <>
        {listError}
        <DataTable columns={columns} data={runs} onRowClick={(run) => navigate(runPath(run), { state: linkState })} />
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

  function renderBody() {
    // The summary decides what the page is: nothing until it has data, and only its alert when it failed first.
    if (summary === undefined) return summaryError ? null : <Centered />
    if (!hasRepository) {
      return (
        <EmptyBox>
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('ci.empty.noRepository')}</p>
          {canManageHref && (
            <Link to={canManageHref} className={`${MANAGE_LINK_CLASS} mt-3`}>
              {t('ci.empty.manage')}
            </Link>
          )}
        </EmptyBox>
      )
    }
    return (
      <>
        <CISyncLine scope={scope} repositories={repositories} syncEnabled={summary.sync_enabled} />
        <CIGateStrip repositories={repositories} basePath={basePath} linkState={linkState} showNamespace={showNamespace} />
        <div className="flex flex-wrap items-center gap-2">
          {(repositories.length > 1 || filter.repository) && (
            <div className="w-full sm:w-48">
              <Select
                aria-label={t('ci.filter.repository')}
                value={filter.repository ?? ''}
                onChange={(e) => updateFilter({ repository: e.target.value || undefined })}
              >
                <option value="">{t('ci.filter.anyRepository')}</option>
                {repositories.map(({ repository }) => (
                  <option key={repository.id} value={repository.id}>
                    {showNamespace ? `${repoLabel(repository, repos)} · ${repository.namespace_name}` : repoLabel(repository, repos)}
                  </option>
                ))}
              </Select>
            </div>
          )}
          <div className="min-w-0 flex-1 sm:w-48 sm:flex-none">
            <Input
              type="text"
              aria-label={t('ci.filter.branch')}
              placeholder={t('ci.filter.branch')}
              autoComplete="off"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
            />
          </div>
          <div className="min-w-0 flex-1 sm:w-40 sm:flex-none">
            <Select
              aria-label={t('ci.filter.state')}
              value={filter.state ?? ''}
              onChange={(e) => updateFilter({ state: (e.target.value || undefined) as CIFilter['state'] })}
            >
              <option value="">{t('ci.filter.anyState')}</option>
              {STATES.map((state) => (
                <option key={state} value={state}>
                  {t(`ci.state.${state}`)}
                </option>
              ))}
            </Select>
          </div>
        </div>
        {renderRuns()}
      </>
    )
  }

  return (
    <div className="space-y-4">
      {header ?? (
        <div className="sticky-page-header flex items-center gap-4">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">{t('ci.title')}</h2>
        </div>
      )}
      {summaryError}
      {renderBody()}
    </div>
  )
}
