// Ported from loom internal/web/ui/src/panels/job/JobBody.tsx @ 98abe3b7.
import { useEffect, useLayoutEffect, useRef, useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Job } from '@/api/loomTypes'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentJobLog } from '@/hooks/useAgentSession'
import { atFollowEdge, clockTickMs, isLiveJob, jobGlyph, jobLine, jobStateText, jobTitle, jobTone, shownJob } from '@/utils/agentJobs'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface JobLogBodyProps {
  item: DockItem
  job: Job
}

/**
 * The shown job's log in a `<pre>` that follows the bottom while the reader is within 40 px of it. It calls the
 * log's hook, so it stays mounted through every error of the read (a failed later read keeps the held log), and the
 * caller keys it by the job so a switch starts clean (an empty log, following). The log is a React text child.
 */
function JobLogBody({ item, job }: JobLogBodyProps): ReactElement {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const live = isLiveJob(job)
  const { log, error } = useAgentJobLog(item.projectKey, item.itemNumber, job.id, live, ns)

  const box = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  const text = log?.text
  useLayoutEffect(() => {
    const el = box.current
    if (el && following.current) el.scrollTop = el.scrollHeight
  }, [text])

  const gone = getErrorKey(error) === 'agent_job_log_gone'
  if (log === undefined) {
    if (gone) return <p className={`text-sm ${MUTED}`}>{t('agentJobs.log.gone')}</p>
    if (error) return <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agentJobs.loadFailed')}</p>
    return (
      <div className="flex justify-center py-4">
        <Spinner />
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-1">
      {gone && <p className={`text-xs ${MUTED}`}>{t('agentJobs.log.gone')}</p>}
      {error && !gone && (
        <p className={`text-xs ${ERROR_TEXT}`}>{t('agentJobs.refreshFailed', { reason: getLocalizedError(error, t, 'agentJobs.loadFailed') })}</p>
      )}
      {log.cut && <p className={`text-xs ${MUTED}`}>{t('agentJobs.log.cut')}</p>}
      {log.text === '' ? (
        <p className={`text-sm ${MUTED}`}>{t(live ? 'agentJobs.log.emptyLive' : 'agentJobs.log.empty')}</p>
      ) : (
        <div
          ref={box}
          onScroll={(e) => {
            const el = e.currentTarget
            following.current = atFollowEdge(el.scrollTop, el.clientHeight, el.scrollHeight)
          }}
          className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
        >
          <pre className="whitespace-pre-wrap break-words font-mono text-[11px] leading-[1.45] text-gray-800 dark:text-gray-200">{log.text}</pre>
        </div>
      )}
    </div>
  )
}

interface AgentJobsProps {
  item: DockItem
  jobs: Job[]
  /** Loom's `jobs_focus` (the lowest running job, 0 for none); absent from an older loom. */
  focus: number | undefined
  /** The job the user picked, null for none. */
  pick: number | null
  /** The job shown last, null for none. */
  last: number | null
  onPick: (id: number) => void
  /** Called with the job that shows whenever it changes, to keep it as `last`; it must be stable. */
  onShown: (id: number) => void
}

/**
 * The Jobs tab's body: the session's jobs in a list, the facts of the shown job and its followed log. The job that
 * shows is the pick, else loom's focus, else the one shown last, else the first (see `shownJob`). The tab redraws its
 * times every second while a job runs and every 5 s otherwise (see `clockTickMs`), a display tick that makes no
 * request. Loom's text (descriptions, commands, failures, the log) is drawn as React text only, never as HTML or Markdown.
 */
export function AgentJobs({ item, jobs, focus, pick, last, onPick, onShown }: AgentJobsProps): ReactElement {
  const { t, i18n } = useTranslation()
  const [now, setNow] = useState(() => Date.now())
  const running = jobs.some((j) => j.state === 'running')
  useEffect(() => {
    setNow(Date.now())
    const timer = setInterval(() => setNow(Date.now()), clockTickMs(running))
    return () => clearInterval(timer)
  }, [running])

  const shownId = shownJob(jobs, pick, focus, last)
  useEffect(() => {
    if (shownId !== null) onShown(shownId)
  }, [shownId, onShown])

  const shown = shownId === null ? undefined : jobs.find((j) => j.id === shownId)
  if (!shown) return <p className={`text-sm ${MUTED}`}>{t('agentJobs.none')}</p>

  const stateText = [t('agentJobs.job', { id: shown.id }), jobStateText(shown, now, t, i18n.language)].filter((p) => p !== '').join(' · ')
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <ul aria-label={t('agentJobs.listLabel')} className={`max-h-[33%] shrink-0 divide-y overflow-y-auto overscroll-contain rounded-md border text-sm ${BORDER} divide-gray-200 dark:divide-gray-700`}>
        {jobs.map((job) => {
          const title = jobTitle(job)
          const isShown = job.id === shown.id
          return (
            <li key={job.id}>
              <button
                type="button"
                onClick={() => onPick(job.id)}
                aria-current={isShown ? 'true' : undefined}
                className={`flex w-full items-start gap-2 px-2 py-1.5 text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500 ${
                  isShown ? 'bg-gray-100 dark:bg-gray-700' : 'hover:bg-gray-50 dark:hover:bg-gray-800'
                }`}
              >
                <span aria-hidden className={`w-4 shrink-0 text-center font-mono ${jobTone(job)}`}>{jobGlyph(job)}</span>
                <span className="min-w-0 flex-1">
                  <span className={`line-clamp-2 break-words text-gray-900 dark:text-gray-100 ${title.mono ? 'font-mono text-xs' : ''}`}>{title.text}</span>
                  <span className={`block truncate text-xs ${MUTED}`}>{jobLine(job, now, t, i18n.language)}</span>
                </span>
              </button>
            </li>
          )
        })}
      </ul>
      <div className="shrink-0 text-xs">
        <p className="flex items-baseline gap-1.5 font-medium text-gray-900 dark:text-gray-100">
          <span aria-hidden className={`font-mono ${jobTone(shown)}`}>{jobGlyph(shown)}</span>
          <span className="min-w-0 break-words">{stateText}</span>
        </p>
        {shown.description !== '' && (
          <p className="mt-1 max-h-20 overflow-y-auto overscroll-contain whitespace-pre-wrap break-words font-mono text-gray-700 dark:text-gray-300">{shown.command}</p>
        )}
        {shown.agent !== '' && <p className={`mt-1 ${MUTED}`}>{t('agentJobs.submittedBy', { agent: shown.agent })}</p>}
      </div>
      <JobLogBody key={shown.id} item={item} job={shown} />
    </div>
  )
}
