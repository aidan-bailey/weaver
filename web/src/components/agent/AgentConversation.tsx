// Ported from loom internal/web/ui/src/panels/turns/Conversation.tsx @ e68262ec.
import { useEffect, useLayoutEffect, useRef, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { useAgentTurns } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import type { HeldTurns } from '@/utils/loomTurns'
import { NeedsYou } from './NeedsYou'
import { ReplyBox } from './ReplyBox'
import { TurnList } from './TurnList'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

// A reader this close to the bottom (px) follows a refreshed conversation down.
const BOTTOM_MARGIN = 48

interface Metrics {
  atBottom: boolean
  fromBottom: number
  top: number
}

function measure(el: HTMLElement): Metrics {
  return {
    atBottom: el.scrollTop + el.clientHeight >= el.scrollHeight - BOTTOM_MARGIN,
    fromBottom: el.scrollHeight - el.scrollTop,
    top: el.scrollTop,
  }
}

/**
 * The conversation of a live session: its turns, the needs-you box and the reply box. Key it by the
 * loom session ID. `readOnly` (a close is under way) disables the asks and the reply box; `canAnswer`
 * false (the user's role can't answer the agent) drops them for the Inbox's read-only line.
 */
interface AgentConversationProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  session: Session
  readOnly?: boolean
  canAnswer?: boolean
  /** The reply box's kept draft, when the host stores one. */
  replyDraft?: { initialText: string; onTextChange: (text: string) => void }
  /** Shown in the turns' place, above the asks and the reply box; the turns stay mounted, hidden. */
  cover?: ReactNode
}

export function AgentConversation({ projectKey, itemNumber, namespace, session, readOnly = false, canAnswer = true, replyDraft, cover }: AgentConversationProps): ReactElement {
  const { t } = useTranslation()
  const working = session.status === 'Running'
  const { held, landed, error, load } = useAgentTurns(projectKey, itemNumber, working, namespace)

  // A change of status or last message reads the newest turn again (never on mount).
  const signature = `${session.status}\n${session.last_message}`
  const seenSignature = useRef(signature)
  useEffect(() => {
    if (signature === seenSignature.current) return
    seenSignature.current = signature
    if (held !== undefined) load('refresh')
  }, [signature, held, load])

  const pane = useRef<HTMLDivElement>(null)
  const metrics = useRef<Metrics>({ atBottom: true, fromBottom: 0, top: 0 })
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

  return (
    <section className="flex min-h-0 flex-1 flex-col gap-3">
      <div
        ref={pane}
        data-testid="agent-turns"
        onScroll={() => {
          if (pane.current !== null) metrics.current = measure(pane.current)
        }}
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
        <TurnList turns={held?.turns ?? []} live={working} remote={session.remote_url} />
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
          <ReplyBox
            projectKey={projectKey}
            itemNumber={itemNumber}
            namespace={namespace}
            session={session}
            draft={replyDraft}
          />
        ) : (
          <p className={`text-xs ${MUTED}`}>{t('feed.needsYou.readOnly')}</p>
        )}
      </fieldset>
    </section>
  )
}
