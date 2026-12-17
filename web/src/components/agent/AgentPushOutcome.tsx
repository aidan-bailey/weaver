import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { getLocalizedError } from '@/utils/apiError'
import { pushedText, pushFailureShown, type BranchFacts, type PushOutcome } from '@/utils/agentPush'
import { AgentNotices } from './AgentNotices'
import { ERROR_TEXT } from '@/components/ui/styles'

/**
 * How the last push ended: a status line (with loom's notices) for a pushed branch, an alert for a failure. `branch` is
 * the session's, empty when loom names none. With push state in `facts` (a loom whose status line already says what
 * was pushed) it leaves only the notices of a push that went through, and drops a failure once that line has moved on
 * (`pushFailureShown`).
 */
export function AgentPushOutcome({ outcome, branch, facts }: { outcome: PushOutcome; branch: string; facts: BranchFacts }): ReactElement | null {
  const { t } = useTranslation()
  const quiet = facts.push !== null
  if (outcome.kind === 'failed') {
    if (!pushFailureShown(outcome, facts)) return null
    return <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(outcome.error, t, 'agentPush.failed')}</p>
  }
  if (quiet) return outcome.notices.length > 0 ? <AgentNotices notices={outcome.notices} /> : null
  const { key, params } = pushedText(branch)
  return (
    <div role="status" className="space-y-1">
      <p className="flex items-start gap-1.5 text-sm text-gray-700 dark:text-gray-300">
        <Check className="mt-0.5 h-4 w-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden />
        <span className="min-w-0 break-words">{t(key, params)}</span>
      </p>
      <AgentNotices notices={outcome.notices} />
    </div>
  )
}
