import type { ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft, ChevronRight, ExternalLink } from 'lucide-react'
import { Spinner } from '@/components/ui/Spinner'
import { CIActor, CIDuration, CIJobDuration, CINamespaceBadge, CIStateMark, CITime } from '@/components/ci/CIBits'
import type { CIJob } from '@/api/ciRuns'
import type { GlobalScope } from '@/api/global'
import { useCIRun, useCISummary, useRefreshCIOnChange } from '@/hooks/useCIRuns'
import { getLocalizedError, isNotFound } from '@/utils/apiError'
import { ciBackSearch, ciJobsNoteKey, ciLogNoteKeys, ciRunBranch, ciRunLabel, shortSha } from '@/utils/ciRuns'
import { safeLinkHref } from '@/utils/githubIssues'

const NOTE_CLASS = 'text-sm text-gray-500 dark:text-gray-400'
const GITHUB_LINK_CLASS =
  'inline-flex items-center gap-1 text-sm text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'

/** The back link and the column every state of the run page draws in. */
function RunFrame({ backTo, children }: { backTo: string; children: ReactNode }) {
  const { t } = useTranslation()
  const location = useLocation()
  return (
    <div className="max-w-5xl mx-auto space-y-6">
      <Link
        to={`${backTo}${ciBackSearch((location.state as { ciSearch?: unknown } | null)?.ciSearch)}`}
        className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100"
      >
        <ArrowLeft className="h-4 w-4" aria-hidden="true" />
        {t('ci.back')}
      </Link>
      {children}
    </div>
  )
}

/** What a malformed address, an unknown run and a run out of scope all show. */
export function CIRunNotFound({ backTo }: { backTo: string }) {
  const { t } = useTranslation()
  return (
    <RunFrame backTo={backTo}>
      <p className="text-sm text-gray-500 dark:text-gray-400">{t('ci.notFound')}</p>
    </RunFrame>
  )
}

function GitHubLink({ href, label }: { href: string; label: string }) {
  const safe = safeLinkHref(href)
  if (!safe) return null
  return (
    <a href={safe} target="_blank" rel="noopener noreferrer" className={GITHUB_LINK_CLASS}>
      {label}
      <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
    </a>
  )
}

/** One job: its state and duration, its steps, and for a failed job its failed steps marked and its log excerpt. Open by default when it failed. */
function JobSection({ job }: { job: CIJob }) {
  const { t } = useTranslation()
  const failed = job.state === 'failed'
  const notes = ciLogNoteKeys(job.log)
  return (
    <details
      open={failed}
      data-ci-job={job.job_id}
      className="group rounded-lg border border-gray-200 bg-white dark:border-gray-700 dark:bg-gray-900"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-3 text-sm [&::-webkit-details-marker]:hidden">
        <ChevronRight className="h-4 w-4 shrink-0 text-gray-400 transition-transform group-open:rotate-90" aria-hidden="true" />
        <CIStateMark state={job.state} conclusion={job.conclusion} />
        <span className="min-w-0 flex-1 truncate font-medium text-gray-900 dark:text-gray-100">{job.name}</span>
        <span className="shrink-0 text-gray-500 dark:text-gray-400">
          <CIJobDuration job={job} />
        </span>
      </summary>
      <div className="space-y-3 border-t border-gray-200 px-4 py-3 dark:border-gray-700">
        <div className="flex justify-end">
          <GitHubLink href={job.html_url} label={t('ci.run.openJobOnGitHub')} />
        </div>
        {job.steps.length === 0 ? (
          <p className={NOTE_CLASS}>{t('ci.run.noSteps')}</p>
        ) : (
          <ol className="space-y-1 text-sm">
            {job.steps.map((step) => {
              const stepFailed = step.state === 'failed'
              return (
                <li
                  key={step.number}
                  data-ci-step-failed={stepFailed || undefined}
                  className={`flex items-center gap-2 rounded px-2 py-1 ${stepFailed ? 'bg-red-50 dark:bg-red-900/20' : ''}`}
                >
                  <CIStateMark state={step.state} conclusion={step.conclusion} size="h-3.5 w-3.5" />
                  <span className="shrink-0 tabular-nums text-xs text-gray-400 dark:text-gray-500">{step.number}</span>
                  <span
                    className={`min-w-0 flex-1 truncate ${stepFailed ? 'font-medium text-red-700 dark:text-red-300' : 'text-gray-700 dark:text-gray-300'}`}
                  >
                    {step.name}
                  </span>
                  {stepFailed && (
                    <span className="shrink-0 text-xs font-medium text-red-700 dark:text-red-300">{t('ci.run.failedStep')}</span>
                  )}
                  <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                    <CIJobDuration job={step} />
                  </span>
                </li>
              )
            })}
          </ol>
        )}
        {notes.map((key) => (
          <p key={key} className={NOTE_CLASS}>
            {t(key)}
          </p>
        ))}
        {job.log.excerpt && (
          <section aria-label={t('ci.log.label')} className="space-y-1">
            <h3 className="text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-gray-400">{t('ci.log.label')}</h3>
            <pre className="max-h-[60dvh] overflow-auto overscroll-contain whitespace-pre-wrap break-words rounded-md bg-gray-50 p-3 font-mono text-xs text-gray-800 dark:bg-gray-950 dark:text-gray-200">
              {job.log.excerpt}
            </pre>
          </section>
        )}
      </div>
    </details>
  )
}

/** Every repository the reader can see: the run page knows its repository, not the page or project that linked it. */
const ANY_SCOPE: GlobalScope = {}

/**
 * One CI run: its header, then each job with its steps and, for a failed job, the end of its log. Polls while the run,
 * its jobs or a log are still to arrive (ciRunPollMs), and refetches when its repository's summary reports a newer
 * change, so a settled run that is run again on GitHub does not stay stale.
 */
export function CIRunView({ repoId, runId, backTo }: { repoId: string; runId: number; backTo: string }) {
  const { t } = useTranslation()
  const { data: run, error, isLoading } = useCIRun(repoId, runId)
  // The summary of the run's own repository, at the summary's own poll (ciSummaryPollMs); a moved `changed_at` refetches the run.
  const summaryQuery = useCISummary(ANY_SCOPE, repoId)
  useRefreshCIOnChange(ANY_SCOPE, repoId, summaryQuery.isPlaceholderData ? undefined : summaryQuery.data)

  function renderBody() {
    if (isNotFound(error)) return <p className={NOTE_CLASS}>{t('ci.notFound')}</p>
    // A failed refetch keeps the run on screen, under the error.
    const errorLine = error ? (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(error, t, 'ci.run.loadFailed')}
      </p>
    ) : null
    if (!run) return errorLine ?? (isLoading ? <Spinner size="lg" /> : null)

    const jobsNote = ciJobsNoteKey(run)
    const branch = ciRunBranch(run)
    const fields: { label: string; value: ReactNode }[] = [
      {
        label: t('ci.run.repository'),
        value: (
          <span className="inline-flex flex-wrap items-center gap-x-2">
            <span>{run.repository.full_name ?? run.repository.name}</span>
            <CINamespaceBadge repo={run.repository} />
          </span>
        ),
      },
      // A run with no head branch has nothing to put beside the label.
      ...(branch !== null ? [{ label: t('ci.run.branch'), value: <span className="break-all font-mono text-xs">{branch}</span> }] : []),
      { label: t('ci.run.commit'), value: <span className="font-mono text-xs">{shortSha(run.head_sha)}</span> },
      { label: t('ci.run.event'), value: run.event },
      { label: t('ci.run.actor'), value: <CIActor actor={run.actor} /> },
      { label: t('ci.run.created'), value: <CITime iso={run.created_at} /> },
      { label: t('ci.run.duration'), value: <CIDuration run={run} /> },
      ...(run.run_attempt > 1 ? [{ label: t('ci.run.attempt'), value: String(run.run_attempt) }] : []),
    ]

    return (
      <>
        {errorLine}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-3">
            <CIStateMark state={run.state} conclusion={run.conclusion} size="h-5 w-5" />
            <span className="font-medium text-gray-700 dark:text-gray-300">{ciRunLabel(run)}</span>
            <GitHubLink href={run.html_url} label={t('ci.run.openOnGitHub')} />
          </div>
          <h1 className="text-2xl font-semibold text-gray-900 dark:text-gray-100 break-words">{run.title}</h1>
        </div>

        <dl className="grid grid-cols-[max-content_minmax(0,1fr)] items-center gap-x-6 gap-y-2 text-sm">
          {fields.map(({ label, value }) => (
            <div key={label} className="contents">
              <dt className="text-gray-500 dark:text-gray-400">{label}</dt>
              <dd className="min-w-0 text-gray-900 dark:text-gray-100">{value}</dd>
            </div>
          ))}
        </dl>

        <section className="space-y-3">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('ci.run.jobs')}</h2>
          {jobsNote && <p className={NOTE_CLASS}>{t(jobsNote)}</p>}
          {run.jobs_read && run.jobs.length === 0 && <p className={NOTE_CLASS}>{t('ci.run.noJobs')}</p>}
          {run.jobs.map((job) => (
            <JobSection key={job.job_id} job={job} />
          ))}
        </section>
      </>
    )
  }

  return <RunFrame backTo={backTo}>{renderBody()}</RunFrame>
}
