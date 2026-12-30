import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { CISummaryRepo } from '@/api/ciRuns'
import { CINamespaceBadge, CIStateMark, CITime } from '@/components/ci/CIBits'
import { ciGateRowSync, ciRunPath, latestCISync } from '@/utils/ciRuns'
import { formatRelativeTime } from '@/utils/duration'
import { repoLabel } from '@/utils/githubIssues'

interface CIGateStripProps {
  repositories: CISummaryRepo[]
  /** The CI page's path, which a run's address extends. */
  basePath: string
  /** Router state for the run links, so the run page's back link restores the list's filters. */
  linkState: { ciSearch: string }
  showNamespace: boolean
}

/**
 * Is each repository's default branch green: per repository, the default branch's latest run of each GitHub
 * workflow, a failed one naming its failed jobs. Every run links to its page. A row whose own sync trails the newest
 * (which the sync line shows) by more than a minute, or that was never synced, says so.
 */
export function CIGateStrip({ repositories, basePath, linkState, showNamespace }: CIGateStripProps) {
  const { t } = useTranslation()
  if (repositories.length === 0) return null
  const repos = repositories.map((r) => r.repository)
  const newestSync = latestCISync(repositories)

  return (
    <section
      aria-label={t('ci.gate.label')}
      className="@container divide-y divide-gray-200 rounded-lg border border-gray-200 bg-white text-sm dark:divide-gray-700 dark:border-gray-700 dark:bg-gray-900"
    >
      {repositories.map(({ repository, gate, sync }) => {
        const rowSync = ciGateRowSync(sync, newestSync)
        return (
          // One line per repository only where the strip itself has room: beside the sidebar a tablet has little.
          <div
            key={repository.id}
            data-ci-gate-repo={repository.id}
            className="flex flex-col gap-1 px-4 py-2 @min-[44rem]:flex-row @min-[44rem]:items-start @min-[44rem]:gap-4"
          >
            <div className="flex min-w-0 items-center gap-2 @min-[44rem]:w-56 @min-[44rem]:shrink-0">
              <span className="min-w-0 truncate font-medium text-gray-900 dark:text-gray-100">{repoLabel(repository, repos)}</span>
              {repository.default_branch && (
                <span className="min-w-0 truncate font-mono text-xs text-gray-500 dark:text-gray-400">{repository.default_branch}</span>
              )}
              {showNamespace && (
                <span className="ms-auto shrink-0 @min-[44rem]:hidden">
                  <CINamespaceBadge repo={repository} />
                </span>
              )}
            </div>
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-5 gap-y-1">
              {!repository.default_branch ? (
                <span className="text-gray-500 dark:text-gray-400">{t('ci.gate.noBranch')}</span>
              ) : gate.length === 0 ? (
                <span className="text-gray-500 dark:text-gray-400">{t('ci.gate.noRuns', { branch: repository.default_branch })}</span>
              ) : (
                gate.map((run) => (
                  <Link
                    key={run.run_id}
                    to={ciRunPath(basePath, repository.id, run.run_id)}
                    state={linkState}
                    className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded text-gray-700 hover:text-indigo-600 dark:text-gray-300 dark:hover:text-indigo-400"
                  >
                    <CIStateMark state={run.state} conclusion={run.conclusion} />
                    <span className="min-w-0 truncate font-medium">{run.name || `#${run.run_number}`}</span>
                    <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                      <CITime iso={run.created_at} />
                    </span>
                    {run.state === 'failed' && run.failed_jobs.length > 0 && (
                      <span className="min-w-0 truncate text-xs text-red-600 dark:text-red-400">{run.failed_jobs.join(', ')}</span>
                    )}
                  </Link>
                ))
              )}
            </div>
            {rowSync && (
              <span data-ci-gate-sync className="shrink-0 whitespace-nowrap text-xs text-gray-500 dark:text-gray-400 @min-[44rem]:py-0.5">
                {rowSync.syncedAt ? t('ci.gate.syncedAgo', { time: formatRelativeTime(rowSync.syncedAt) }) : t('ci.gate.notSynced')}
              </span>
            )}
            {showNamespace && (
              <span className="hidden shrink-0 @min-[44rem]:inline-flex">
                <CINamespaceBadge repo={repository} />
              </span>
            )}
          </div>
        )
      })}
    </section>
  )
}
