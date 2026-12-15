import { useEffect, useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { pushNowOffered, pushStatusParts, type PushStatus } from '@/utils/agentPush'
import { relativeTime } from '@/utils/relativeTime'
import { ERROR_TEXT, MUTED } from './styles'

// The relative time ("2 minutes ago") is worded again this often while the line shows.
const CLOCK_TICK_MS = 30_000

/**
 * The push status line, from loom's push state (see `pushStatus`), with "Push now" when the status offers it and
 * `offerPushNow` allows it. Push now has no dialog: this push never commits. Loom's words (a failure) are a React text
 * child only.
 */
export function AgentPushStatus({ status, offerPushNow, busy, onPushNow }: {
  status: PushStatus
  /** The user may push (manages the agent, role known) and no close is under way. */
  offerPushNow: boolean
  /** A land or a push is running. */
  busy: boolean
  onPushNow: () => void
}): ReactElement | null {
  const { t, i18n } = useTranslation()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), CLOCK_TICK_MS)
    return () => clearInterval(timer)
  }, [])

  const parts = pushStatusParts(status, (iso) => relativeTime(iso, now, i18n.language))
  const offered = offerPushNow && pushNowOffered(status)
  if (parts.length === 0 && !offered) return null
  const text = parts.map((p) => t(p.key, p.params)).join(' ')

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      {status.kind === 'failed' ? (
        <p role="alert" className={`min-w-0 break-words text-sm ${ERROR_TEXT}`}>{text}</p>
      ) : status.kind === 'pushed' ? (
        <p role="status" className="flex min-w-0 items-start gap-1.5 text-sm text-gray-700 dark:text-gray-300">
          <Check className="mt-0.5 h-4 w-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden />
          <span className="min-w-0 break-words">{text}</span>
        </p>
      ) : (
        text && <p role="status" className={`min-w-0 break-words text-sm ${MUTED}`}>{text}</p>
      )}
      {offered && (
        <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={onPushNow}>
          {t('agentPush.now')}
        </Button>
      )}
    </div>
  )
}
