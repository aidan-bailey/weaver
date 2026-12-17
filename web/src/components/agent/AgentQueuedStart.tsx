import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentQueuedStart as QueuedStart } from '@/api/agentSessions'
import { queuedStartLine } from '@/utils/agentSession'
import { localTimeFormatter } from '@/utils/localTime'
import { ATTENTION, ERROR_TEXT } from '@/components/ui/styles'

interface AgentQueuedStartProps {
  queuedStart: QueuedStart | null | undefined
  /** Whether the item's session is still live: a queued start waits for it to close until it has. */
  live: boolean
}

/**
 * The next session's start, as a status move queued it: waiting for the closing session's close or
 * for a session to be ready, retrying while loom can't be reached, starting, or failed (with the
 * reason). Nothing when the item has none to show. What it says comes from `queuedStartLine`.
 */
export function AgentQueuedStart({ queuedStart, live }: AgentQueuedStartProps): ReactElement | null {
  const { t, i18n } = useTranslation()
  if (!queuedStart) return null
  const line = queuedStartLine(queuedStart, live, localTimeFormatter(i18n.language))
  const params = line.reasonKey ? { reason: t(line.reasonKey, { message: '', ...line.reasonParams }) } : line.params
  if (line.tone === 'error') return <p className={`text-sm ${ERROR_TEXT}`}>{t(line.key, params)}</p>
  return (
    <p className={`rounded-md border p-3 text-sm ${ATTENTION}`} aria-live="polite">
      {t(line.key, params)}
    </p>
  )
}
