import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import type { Session } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { useCloseAgentSession, useCopyAgentNow, useSkipAgentWrapUp } from '@/hooks/useAgentSession'
import { closeStepKey, isCloseFailed, isClosing, liveJobCount } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { ATTENTION, ERROR_TEXT, MUTED } from '@/components/ui/styles'

// The close steps that have progress text; 'closed' and 'failed' end the progress.
const STEP_TEXT = new Set(['wrapping_up', 'pausing', 'waiting_jobs', 'copying', 'archiving', 'killing'])

interface AgentClosingProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  session: AgentSession
  loom: Session | null
  canManage: boolean
}

/**
 * The close's state under the badge: the step in progress (with Copy now while waiting on jobs),
 * or, for a live session whose close failed, the error and Retry close. Nothing otherwise.
 */
export function AgentClosing({ projectKey, itemNumber, namespace, session, loom, canManage }: AgentClosingProps): ReactElement | null {
  const { t } = useTranslation()
  const [confirmingCopy, setConfirmingCopy] = useState(false)
  const [confirmingSkip, setConfirmingSkip] = useState(false)
  const [actionError, setActionError] = useState('')
  const copyNow = useCopyAgentNow(projectKey, itemNumber, namespace)
  const skipWrapUp = useSkipAgentWrapUp(projectKey, itemNumber, namespace)
  const retry = useCloseAgentSession(projectKey, itemNumber, namespace)
  // A close_error's key may carry a {{message}} placeholder (loom_rejected) that it has no value for.
  const closeError = session.close_error ? t(`errors.${session.close_error}`, { message: '' }) : ''

  // Before the first read of loom's jobs the count is 0: say so without a number.
  const stepText = () => {
    const jobs = liveJobCount(loom)
    return session.close_step === 'waiting_jobs' && jobs === 0 ? t('agent.close.step.waiting_jobs_none') : t(closeStepKey(session, loom?.status), { count: jobs })
  }

  if (isClosing(session)) {
    const step = session.close_step
    return (
      <section className={`space-y-2 rounded-md border p-3 text-sm ${ATTENTION}`} aria-live="polite">
        {step && STEP_TEXT.has(step) && <p>{stepText()}</p>}
        {closeError && <p>{closeError}</p>}
        {step === 'waiting_jobs' && canManage && !session.close_skip_jobs && (
          confirmingCopy ? (
            <div className="space-y-2">
              <p>{t('agent.close.copyNowConfirm')}</p>
              <div className="flex gap-2">
                <Button
                  size="sm"
                  disabled={copyNow.isPending}
                  onClick={() => {
                    setActionError('')
                    copyNow.mutate(undefined, {
                      onSuccess: () => setConfirmingCopy(false),
                      onError: (err) => setActionError(getLocalizedError(err, t, 'agent.close.requestFailed')),
                    })
                  }}
                >
                  {t('common.confirm')}
                </Button>
                <Button size="sm" variant="secondary" onClick={() => setConfirmingCopy(false)}>{t('common.cancel')}</Button>
              </div>
            </div>
          ) : (
            <Button size="sm" variant="secondary" onClick={() => setConfirmingCopy(true)}>{t('agent.close.copyNow')}</Button>
          )
        )}
        {step === 'wrapping_up' && canManage && !session.close_skip_wrap_up && (
          confirmingSkip ? (
            <div className="space-y-2">
              <p>{t('agent.close.skipWrapUpConfirm')}</p>
              <div className="flex gap-2">
                <Button
                  size="sm"
                  disabled={skipWrapUp.isPending}
                  onClick={() => {
                    setActionError('')
                    skipWrapUp.mutate(undefined, {
                      onSuccess: () => setConfirmingSkip(false),
                      onError: (err) => setActionError(getLocalizedError(err, t, 'agent.close.requestFailed')),
                    })
                  }}
                >
                  {t('common.confirm')}
                </Button>
                <Button size="sm" variant="secondary" onClick={() => setConfirmingSkip(false)}>{t('common.cancel')}</Button>
              </div>
            </div>
          ) : (
            <Button size="sm" variant="secondary" onClick={() => setConfirmingSkip(true)}>{t('agent.close.skipWrapUp')}</Button>
          )
        )}
        {actionError && <p className={ERROR_TEXT}>{actionError}</p>}
      </section>
    )
  }

  if (!isCloseFailed(session)) return null
  return (
    <section className="space-y-2 rounded-md border border-red-300 p-3 text-sm dark:border-red-700">
      <p className={ERROR_TEXT}>{t('agent.close.failed', { reason: closeError })}</p>
      <p className={MUTED}>{t('agent.close.resumeInLoom')}</p>
      {canManage && (
        <Button
          size="sm"
          disabled={retry.isPending}
          onClick={() => {
            setActionError('')
            retry.mutate(undefined, { onError: (err) => setActionError(getLocalizedError(err, t, 'agent.close.requestFailed')) })
          }}
        >
          {t('agent.close.retry')}
        </Button>
      )}
      {actionError && <p className={ERROR_TEXT}>{actionError}</p>}
    </section>
  )
}
