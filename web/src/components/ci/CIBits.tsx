import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Ban, CircleCheck, CircleDashed, CircleDot, CircleX } from 'lucide-react'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Tooltip } from '@/components/ui/Tooltip'
import type { CIRepo, CIRun } from '@/api/ciRuns'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { formatRelativeTime } from '@/utils/duration'
import { ciDurationSeconds, ciJobDurationSeconds, ciStateLabelKey, formatCIDuration } from '@/utils/ciRuns'
import { safeImageSrc } from '@/utils/githubIssues'

/** The browser's clock, re-read every `ms` while `ticking`; times from the server are UTC and compared with it here. */
function useNow(ms: number, ticking: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!ticking) return
    setNow(Date.now())
    const timer = setInterval(() => setNow(Date.now()), ms)
    return () => clearInterval(timer)
  }, [ms, ticking])
  return now
}

const MARKS = {
  running: { Icon: CircleDot, color: 'text-amber-500 dark:text-amber-400' },
  succeeded: { Icon: CircleCheck, color: 'text-green-600 dark:text-green-400' },
  failed: { Icon: CircleX, color: 'text-red-600 dark:text-red-400' },
  cancelled: { Icon: Ban, color: 'text-gray-500 dark:text-gray-400' },
  other: { Icon: CircleDashed, color: 'text-gray-400 dark:text-gray-500' },
} as const

/** A run's, job's or step's state as an icon, named for screen readers and in a tooltip. */
export function CIStateMark({ state, conclusion, size = 'h-4 w-4' }: { state: string; conclusion: string | null; size?: string }) {
  const { t } = useTranslation()
  const { Icon, color } = MARKS[state as keyof typeof MARKS] ?? MARKS.other
  const label = t(ciStateLabelKey(state, conclusion))
  return (
    <Tooltip content={label}>
      <span role="img" aria-label={label} data-ci-state={state} className={`inline-flex shrink-0 ${color}`}>
        <Icon className={`${size} ${state === 'running' ? 'animate-pulse' : ''}`} aria-hidden="true" />
      </span>
    </Tooltip>
  )
}

/** A relative time ("14m ago") that keeps up with the clock; its tooltip is the absolute time in the user's timezone. */
export function CITime({ iso }: { iso: string }) {
  useNow(30000, true)
  return (
    <Tooltip content={new Date(iso).toLocaleString()} position="bottom">
      <span className="whitespace-nowrap">{formatRelativeTime(iso)}</span>
    </Tooltip>
  )
}

/** How long a run took, or has taken so far while it runs (ticking each second). */
export function CIDuration({ run }: { run: Pick<CIRun, 'started_at' | 'updated_at' | 'state'> }) {
  const now = useNow(1000, run.state === 'running')
  return <span className="whitespace-nowrap tabular-nums">{formatCIDuration(ciDurationSeconds(run, now))}</span>
}

/** How long a job or step took, or has taken so far while it runs. */
export function CIJobDuration({ job }: { job: { started_at: string | null; completed_at: string | null; state: string } }) {
  const now = useNow(1000, job.state === 'running')
  return <span className="whitespace-nowrap tabular-nums">{formatCIDuration(ciJobDurationSeconds(job, now))}</span>
}

/** Who triggered a run: the avatar, only from an https URL and with no referrer, then the login as text. */
export function CIActor({ actor }: { actor: CIRun['actor'] }) {
  const { t } = useTranslation()
  const [broken, setBroken] = useState(false)
  if (!actor) return <span className="text-gray-500 dark:text-gray-400">{t('ci.run.unknownActor')}</span>
  const src = broken ? null : safeImageSrc(actor.avatar_url ?? undefined)
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      {src && (
        <img
          src={src}
          alt=""
          referrerPolicy="no-referrer"
          onError={() => setBroken(true)}
          className="h-4.5 w-4.5 shrink-0 rounded-full object-cover"
        />
      )}
      <span className="truncate">{actor.login}</span>
    </span>
  )
}

/** The namespace a repository lives in, drawn as the global lists draw it; the icon and colour come from the caller's namespaces. */
export function CINamespaceBadge({ repo }: { repo: Pick<CIRepo, 'namespace_slug' | 'namespace_name'> }) {
  const { namespaces } = useNamespaceContext()
  const ns = namespaces.find((n) => n.slug === repo.namespace_slug)
  return <NamespaceBadge slug={repo.namespace_slug} name={repo.namespace_name} icon={ns?.icon ?? ''} color={ns?.color ?? ''} />
}
