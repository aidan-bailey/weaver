import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentQueuedStart as QueuedStart } from '@/api/agentSessions'
import { ATTENTION, ERROR_TEXT } from './styles'

interface AgentQueuedStartProps {
  queuedStart: QueuedStart | null | undefined
  /** Whether the item's session is still live: a queued start waits for it to close until it has. */
  live: boolean
}

/**
 * The next session's start, as a status move queued it behind the closing session: waiting for the
 * close, starting, or failed (with the reason). Nothing when the item has none to show.
 */
export function AgentQueuedStart({ queuedStart, live }: AgentQueuedStartProps): ReactElement | null {
  const { t } = useTranslation()
  if (!queuedStart) return null
  if (queuedStart.state === 'failed') {
    // The key may carry a {{message}} placeholder (loom_rejected) that it has no value for.
    const reason = queuedStart.error ? t(`errors.${queuedStart.error}`, { message: '' }) : ''
    return <p className={`text-sm ${ERROR_TEXT}`}>{t('agent.queuedStart.failed', { reason })}</p>
  }
  const waiting = queuedStart.state === 'queued' && live
  return (
    <p className={`rounded-md border p-3 text-sm ${ATTENTION}`} aria-live="polite">
      {t(waiting ? 'agent.queuedStart.waiting' : 'agent.queuedStart.starting')}
    </p>
  )
}
