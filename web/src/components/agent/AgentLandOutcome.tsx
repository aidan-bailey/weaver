import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { shortBase } from '@/utils/agentChanges'
import { getLocalizedError } from '@/utils/apiError'
import type { LandOutcome } from '@/utils/agentLand'
import { ERROR_TEXT, MUTED } from './styles'

/** How the last land ended: a status line (with loom's notices) for a landed or already-landed branch, an alert for a failure. Notice text is a React text child. */
export function AgentLandOutcome({ outcome }: { outcome: LandOutcome }): ReactElement {
  const { t } = useTranslation()
  if (outcome.kind === 'failed') {
    return <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(outcome.error, t, 'agentLand.failed')}</p>
  }
  const params = { base: outcome.base, head: shortBase(outcome.head) }
  return (
    <div role="status" className="space-y-1">
      <p className="flex items-start gap-1.5 text-sm text-gray-700 dark:text-gray-300">
        <Check className="mt-0.5 h-4 w-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden />
        <span className="min-w-0 break-words">{t(outcome.kind === 'landed' ? 'agentLand.landed' : 'agentLand.already', params)}</span>
      </p>
      {outcome.notices.map((notice, i) => (
        <p key={i} className={`whitespace-pre-wrap break-words text-xs ${notice.error ? ERROR_TEXT : MUTED}`}>{notice.text}</p>
      ))}
    </div>
  )
}
