import { useEffect, useRef, useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import type { AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
import type { Session } from '@/api/loomTypes'
import type { MessageBoxHandle } from '@/components/chat/MessageBox'
import { WaitingRows } from '@/components/chat/WaitingRows'
import { Button } from '@/components/ui/Button'
import { useAgentSends } from '@/hooks/useAgentSends'
import { useSendAgentReply, useSkipAgentWrapUp } from '@/hooks/useAgentSession'
import { agentBadge, isCloseFailed, isClosing, isLive } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import type { MessageDraft } from '@/utils/boxDraft'
import { APPROVE_TEXT, entryBody, entryReason } from '@/utils/needsYou'
import { CloseAgentButton } from './CloseAgentButton'
import { NeedsYou } from './NeedsYou'
import { ReplyBox } from './ReplyBox'

const MUTED_TEXT = 'text-xs text-gray-500 dark:text-gray-400'
const REASON_TEXT = 'text-sm text-gray-700 dark:text-gray-300'
const ERROR_TEXT = 'text-sm text-red-600 dark:text-red-400'

const SAVED_MS = 2000

interface NeedsYouAnswerProps {
  /** The waiting session's row: the Inbox's, or the dock's agent row (the same type). */
  row: NeedsYouSession
  /** The live session view; undefined while it loads. */
  view: AgentSessionView | null | undefined
  /** The live read failed, so a missing view means loom can't be reached rather than still loading. */
  readFailed: boolean
  /** The namespace every request passes: the Inbox passes the row's slug, the dock `paneNamespace`'s value. */
  namespace: string | undefined
  /** The dock's kept reply draft, shared with the agent view; the Inbox keeps none. */
  replyDraft?: MessageDraft
}

interface ReplyWithRowsProps {
  sessionKey: string
  projectKey: string
  itemNumber: number
  namespace: string | undefined
  session: Session
  replyDraft?: MessageDraft
}

/** The reply box of an answer, with the rows of its sends above it: there is no transcript to draw them in. */
function ReplyWithRows({ sessionKey, projectKey, itemNumber, namespace, session, replyDraft }: ReplyWithRowsProps): ReactElement {
  const sends = useAgentSends({ sessionKey, projectKey, itemNumber, namespace, session, replyDraft })
  const home = { projectKey, itemNumber, namespace }
  const box = useRef<MessageBoxHandle>(null)
  return (
    <>
      <WaitingRows
        rows={sends.rows}
        actions={{
          onRetry: sends.retry,
          onDismiss: sends.dismiss,
          onCancel: sends.cancel,
          onSendNow: sends.sendNow,
          onEdit: sends.edit,
          canEdit: sends.canEdit,
        }}
        working={session.status === 'Running'}
        acting={sends.acting}
        errorFallback="agent.reply.failed"
        home={home}
        takeFocus={() => box.current?.takeFocus()}
      />
      <ReplyBox boxRef={box} sessionKey={sessionKey} session={session} sends={sends} home={home} />
    </>
  )
}

/**
 * NeedsYouAnswer is what a waiting session shows under its header, in the Inbox and in the dock's pin:
 * why it waits and the way to answer, as `entryBody` picks. The asks with their controls; or the
 * reason, Approve and a reply box; or the reason with the read-only or can't-reach-loom line. A finished
 * agent's Approve row also holds its Close session button (Retry close after a failed one, with the failure above).
 * A close that waits on a question shows the step's text and Skip wrap-up (which asks to confirm first, as the
 * pane's does) in place of any reply: a closing session takes no reply or answer.
 */
export function NeedsYouAnswer({ row, view, readFailed, namespace, replyDraft }: NeedsYouAnswerProps): ReactElement {
  const { t } = useTranslation()
  const send = useSendAgentReply(row.project_key, row.item_number, namespace)
  const skipWrapUp = useSkipAgentWrapUp(row.project_key, row.item_number, namespace)
  const [confirmingSkip, setConfirmingSkip] = useState(false)
  const [approved, setApproved] = useState(false)
  const approvedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => () => clearTimeout(approvedTimer.current), [])

  const body = entryBody(view, row.can_answer, readFailed)
  const reason = entryReason(row, view?.loom ?? null)
  const reasonLine = reason !== '' && <p className={REASON_TEXT}>{reason}</p>
  // A finished agent can be closed from here; the session that asks closes from its pane.
  const session = view?.session ?? row
  const finished = agentBadge(session) === 'done'
  const closeFailed = isCloseFailed(session)

  function approve() {
    send.mutate(APPROVE_TEXT, {
      onSuccess: () => {
        setApproved(true)
        clearTimeout(approvedTimer.current)
        approvedTimer.current = setTimeout(() => setApproved(false), SAVED_MS)
      },
    })
  }

  return (
    <>
      {body === 'loading' && reasonLine}
      {body === 'closing' && (
        <div className="flex flex-col gap-2">
          <p className={REASON_TEXT}>{t('agent.close.step.wrapping_up_prompting')}</p>
          {row.can_answer &&
            (confirmingSkip ? (
              <div className="flex flex-col gap-2">
                <p className={REASON_TEXT}>{t('agent.close.skipWrapUpConfirm')}</p>
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    disabled={skipWrapUp.isPending}
                    onClick={() => skipWrapUp.mutate(undefined, { onSuccess: () => setConfirmingSkip(false) })}
                  >
                    {t('common.confirm')}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => { setConfirmingSkip(false); skipWrapUp.reset() }}>
                    {t('common.cancel')}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="flex items-center gap-2">
                <Button size="sm" variant="secondary" onClick={() => setConfirmingSkip(true)}>
                  {t('agent.close.skipWrapUp')}
                </Button>
              </div>
            ))}
          {skipWrapUp.isError && <p className={ERROR_TEXT}>{getLocalizedError(skipWrapUp.error, t, 'agent.close.requestFailed')}</p>}
        </div>
      )}
      {body === 'unreachable' && (
        <>
          {reasonLine}
          <p className={MUTED_TEXT}>{t('feed.needsYou.unreachable')}</p>
        </>
      )}
      {body === 'readOnly' && (
        <>
          {reasonLine}
          <p className={MUTED_TEXT}>{t('feed.needsYou.readOnly')}</p>
        </>
      )}
      {body === 'asks' && view?.loom && (
        <NeedsYou projectKey={row.project_key} itemNumber={row.item_number} session={view.loom} namespace={namespace} />
      )}
      {body === 'reply' && view?.loom && (
        <>
          {reasonLine}
          <div className="flex flex-col gap-2">
            {finished && closeFailed && session.close_error && (
              // A close_error's key may carry a {{message}} placeholder (loom_rejected) it has no value for.
              <p className={ERROR_TEXT}>
                {t('agent.close.failed', { reason: t(`errors.${session.close_error}`, { message: '' }) })}
              </p>
            )}
            <div className="flex items-center gap-2">
              <Button size="sm" disabled={send.isPending || approved} onClick={approve}>
                {t('feed.needsYou.approve')}
              </Button>
              {approved && <Check className="h-4 w-4 text-green-600 dark:text-green-400" aria-hidden="true" />}
              {finished && (
                <CloseAgentButton
                  projectKey={row.project_key}
                  itemNumber={row.item_number}
                  namespace={row.namespace_slug}
                  displayId={`${row.project_key}-${row.item_number}`}
                  show={row.can_answer && isLive(session) && !isClosing(session)}
                  variant="text"
                  label={closeFailed ? t('agent.close.retry') : undefined}
                />
              )}
            </div>
            {send.isError && (
              <p className={ERROR_TEXT}>
                {getLocalizedError(send.error, t, 'agent.reply.failed')}
              </p>
            )}
          </div>
          <ReplyWithRows
            key={view.session?.id ?? row.id}
            sessionKey={view.session?.id ?? row.id}
            projectKey={row.project_key}
            itemNumber={row.item_number}
            session={view.loom}
            namespace={namespace}
            replyDraft={replyDraft}
          />
        </>
      )}
    </>
  )
}
