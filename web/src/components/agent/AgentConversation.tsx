// Ported from loom internal/web/ui/src/panels/turns/Conversation.tsx @ e68262ec.
import { useCallback, useEffect, useLayoutEffect, useRef, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import type { MessageBoxHandle } from '@/components/chat/MessageBox'
import { WaitingRows } from '@/components/chat/WaitingRows'
import { Button } from '@/components/ui/Button'
import { useAgentSends } from '@/hooks/useAgentSends'
import { useAgentTurns } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import type { MessageDraft } from '@/utils/boxDraft'
import type { HeldTurns } from '@/utils/loomTurns'
import { measure, shrankFromEnd, type Metrics } from '@/utils/scrollEnd'
import { NeedsYou } from './NeedsYou'
import { ReplyBox } from './ReplyBox'
import { TurnList } from './TurnList'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

/**
 * The conversation of a live session: its turns, the needs-you box and the reply box. Key it by the
 * loom session ID. `readOnly` (a close is under way) disables the asks and the reply box; `canAnswer`
 * false (the user's role can't answer the agent) drops them for the Inbox's read-only line.
 */
interface AgentConversationProps {
  /** Weaver's agent session id, which the sends are kept by. */
  sessionKey: string
  projectKey: string
  itemNumber: number
  namespace?: string
  session: Session
  readOnly?: boolean
  canAnswer?: boolean
  /** The reply box's kept draft, when the host stores one. */
  replyDraft?: MessageDraft
  /** Shown in the turns' place, above the asks and the reply box; the turns stay mounted, hidden. */
  cover?: ReactNode
}

export function AgentConversation({ sessionKey, projectKey, itemNumber, namespace, session, readOnly = false, canAnswer = true, replyDraft, cover }: AgentConversationProps): ReactElement {
  const { t } = useTranslation()
  const working = session.status === 'Running'
  const { held, landed, readAt, error, load } = useAgentTurns(projectKey, itemNumber, working, namespace)
  const refresh = useCallback(() => load('refresh'), [load])
  const sends = useAgentSends({ sessionKey, projectKey, itemNumber, namespace, session, turns: { held, readAt, refresh }, replyDraft })
  const home = { projectKey, itemNumber, namespace }
  const box = useRef<MessageBoxHandle>(null)

  // A change of status or last message reads the newest turn again (never on mount).
  const signature = `${session.status}\n${session.last_message}`
  const seenSignature = useRef(signature)
  useEffect(() => {
    if (signature === seenSignature.current) return
    seenSignature.current = signature
    if (held !== undefined) load('refresh')
  }, [signature, held, load])

  const pane = useRef<HTMLDivElement>(null)
  const metrics = useRef<Metrics>({ atBottom: true, fromBottom: 0, top: 0, height: 0 })
  const anchored = useRef<HeldTurns | undefined>(undefined)
  // While a cover hides the list it has no size: it is not measured, anchored or scrolled then, and the offset the
  // reader last left it at (`metrics.top`) is put back when the cover goes.
  const covered = cover != null
  const wasCovered = useRef(false)
  useLayoutEffect(() => {
    if (covered) {
      wasCovered.current = true
      return
    }
    if (pane.current !== null && wasCovered.current) pane.current.scrollTop = metrics.current.top
    wasCovered.current = false
  }, [covered])
  useLayoutEffect(() => {
    const el = pane.current
    if (el === null || covered || held === anchored.current) return
    anchored.current = held
    if (landed === 'newest' || (landed === 'refresh' && metrics.current.atBottom)) {
      el.scrollTop = el.scrollHeight
    } else if (landed === 'earlier') {
      el.scrollTop = el.scrollHeight - metrics.current.fromBottom
    }
    metrics.current = measure(el)
  }, [held, landed, covered])
  // A send shows its row at the end, wherever the reader was; under a cover, once the cover goes.
  const seenSent = useRef(sends.sent)
  useLayoutEffect(() => {
    if (sends.sent === seenSent.current) return
    seenSent.current = sends.sent
    const el = pane.current
    if (el === null || covered) {
      metrics.current = { atBottom: true, fromBottom: 0, top: Number.MAX_SAFE_INTEGER, height: 0 }
      return
    }
    el.scrollTop = el.scrollHeight
    metrics.current = measure(el)
  }, [sends.sent, covered])
  // Opening a fold changes the pane's height with no scroll event, and a reader at the end would still be taken for one
  // at the next refresh, which scrolls past what they opened. Every fold opens by a click (a key press makes one too),
  // and has its height by the next frame. A fold's `toggle` event won't do: it also comes when a turn opens or closes
  // its own folds, and a reader at the end must go on following then.
  // A click may also change the box below (Edit puts a message back in it), which this frame would take for a reader who
  // left the end.
  const measureAfterClick = () =>
    requestAnimationFrame(() => {
      const el = pane.current
      if (el === null || el.hidden) return
      if (shrankFromEnd(metrics.current, el)) el.scrollTop = el.scrollHeight
      metrics.current = measure(el)
    })
  // The box grows by chips, a warning or an error, and the pane shrinks from below with no scroll event: a reader at the
  // end is put back there, and one who scrolled up stays. Scrolling changes no size, so this can't call itself again.
  useEffect(() => {
    const el = pane.current
    if (el === null) return
    const observer = new ResizeObserver(() => {
      // Hidden, by a cover or by the host, it has no height.
      if (el.clientHeight === 0 || !metrics.current.atBottom) return
      el.scrollTop = el.scrollHeight
      metrics.current = measure(el)
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  // A row grows when its send fails, by the reason and its buttons: a reader at the end stays there.
  // So does the transcript when a message or the stop line is added to it.
  const drawnRows = [
    ...sends.rows.map((row) => `${row.key} ${row.kind} ${row.why}`),
    ...Array.from(sends.steered.values(), (list) => list.map((m) => m.id).join(' ')),
    `stopped ${sends.stopAfter}`,
  ].join('\n')
  const seenRows = useRef(drawnRows)
  useLayoutEffect(() => {
    const el = pane.current
    if (el === null || covered || drawnRows === seenRows.current) return
    seenRows.current = drawnRows
    if (metrics.current.atBottom) el.scrollTop = el.scrollHeight
    metrics.current = measure(el)
  }, [drawnRows, covered])

  return (
    <section className="flex min-h-0 flex-1 flex-col gap-3">
      <div
        ref={pane}
        data-testid="agent-turns"
        onScroll={() => {
          const el = pane.current
          // The event of a scroll made here comes a frame later, when the box may have grown: it is no move of the reader's.
          if (el !== null && el.scrollTop !== metrics.current.top) metrics.current = measure(el)
        }}
        onClick={measureAfterClick}
        hidden={covered}
        className="min-h-24 flex-1 overflow-y-auto overscroll-contain pr-1 [@media(max-height:719px)]:min-h-11 [@media(max-height:719px)]:[&_article:last-child]:mb-0"
      >
        {held !== undefined && held.skipped > 0 && <p className={`text-xs ${MUTED}`}>{t('agent.turns.skipped')}</p>}
        {held !== undefined && held.earlier !== null && (
          <Button variant="ghost" size="sm" onClick={() => load('earlier')}>{t('agent.turns.earlier')}</Button>
        )}
        {held === undefined &&
          (error != null ? (
            <div className="space-y-2">
              <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agent.turns.loadFailed')}</p>
              <Button variant="secondary" size="sm" onClick={() => load('newest')}>{t('agent.turns.retry')}</Button>
            </div>
          ) : (
            <p className={`text-sm ${MUTED}`}>{t('agent.turns.loading')}</p>
          ))}
        {held !== undefined && held.turns.length === 0 && <p className={`text-sm ${MUTED}`}>{t('agent.turns.empty')}</p>}
        <TurnList
          turns={held?.turns ?? []}
          live={working}
          remote={session.remote_url}
          home={home}
          steered={sends.steered}
          stopAfter={sends.stopAfter}
        />
        <WaitingRows
          rows={sends.rows}
          actions={
            canAnswer
              ? {
                  onRetry: sends.retry,
                  onDismiss: sends.dismiss,
                  onCancel: sends.cancel,
                  onSendNow: sends.sendNow,
                  onEdit: sends.edit,
                  canEdit: sends.canEdit,
                }
              : undefined
          }
          working={working}
          disabled={readOnly}
          acting={sends.acting}
          errorFallback="agent.reply.failed"
          home={home}
          takeFocus={() => box.current?.takeFocus()}
        />
        {held !== undefined && error != null && (
          <p className={`text-xs ${MUTED}`}>
            {t('agent.turns.refreshFailed')}{' '}
            <Button variant="ghost" size="sm" onClick={() => load('refresh')}>{t('agent.turns.retry')}</Button>
          </p>
        )}
      </div>
      {cover}
      {/* A disabled fieldset disables every button and field inside it. It shrinks before the turns above lose
          their minimum height (their last two lines on a short window, so the question gets the room): the needs-you box
          scrolls inside itself, and the reply box always shows whole. */}
      <fieldset disabled={readOnly} className="m-0 flex min-h-0 min-w-0 flex-col gap-3 border-0 p-0">
        {session.group === 'needs_you' && (
          <div className="min-h-0 overflow-y-auto overscroll-contain">
            <NeedsYou projectKey={projectKey} itemNumber={itemNumber} namespace={namespace} session={session} answerable={canAnswer} />
          </div>
        )}
        {canAnswer ? (
          <ReplyBox boxRef={box} sessionKey={sessionKey} session={session} sends={sends} home={home} />
        ) : (
          <p className={`text-xs ${MUTED}`}>{t('feed.needsYou.readOnly')}</p>
        )}
      </fieldset>
    </section>
  )
}
