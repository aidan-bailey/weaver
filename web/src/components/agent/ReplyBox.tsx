// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { MessageBox, type MessageDraft } from '@/components/chat/MessageBox'
import type { AgentSends } from '@/hooks/useAgentSends'
import { useSendMode } from '@/hooks/useSendMode'
import { canReply } from '@/utils/agentSession'
import { MAX_MESSAGE_BYTES } from '@/utils/loomAsks'
import { CHAT_SEND_MODES, defaultSendMode, type ChatSendMode } from '@/utils/sendMode'
import { MUTED } from '@/components/ui/styles'

interface ReplyBoxProps {
  /** Weaver's agent session id: the box, like its sends, belongs to one session. */
  sessionKey: string
  session: Session
  /** The host's sends, which draw each message's row. */
  sends: AgentSends
  /** The kept draft, when the host stores one (the dock does, so a switch of item loses nothing). */
  draft?: MessageDraft
}

/**
 * ReplyBox sends a reply to the session from the shared message box, held to loom's message limit. Where the
 * session's loom has send modes it offers them, and Stop while a turn runs.
 */
export function ReplyBox({ sessionKey, session, sends, draft }: ReplyBoxProps): ReactElement | null {
  const { t } = useTranslation()
  // Without the host's draft, this one keeps the text while the box gives way to the paused line (or to
  // nothing while loom loads or deletes the session) and comes back.
  const [ownText, setOwnText] = useState('')
  const sendMode = useSendMode()
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  // The message's row is drawn at once, so the box is done with it: how the POST goes shows on the row.
  async function reply(text: string, _tags: unknown, mode: ChatSendMode | null): Promise<boolean> {
    sends.send(text, mode)
    return true
  }
  const working = session.status === 'Running'
  return (
    <div>
      <MessageBox
        key={sessionKey}
        look="agent"
        label={t('agent.reply.label')}
        placeholder={t('agent.reply.placeholder')}
        sendLabel={t('agent.reply.send')}
        onSend={reply}
        clearOnSend
        sendMenu={
          sends.modes
            ? {
                modes: CHAT_SEND_MODES,
                defaultMode: defaultSendMode(sendMode.mode, CHAT_SEND_MODES),
                onDefaultChange: sendMode.setMode,
                // Not `!working`: with a dialog open no turn runs, yet the message waits.
                idle: session.status === 'Ready',
              }
            : undefined
        }
        stop={sends.modes && working ? { onStop: sends.stop, busy: sends.stopping } : undefined}
        limit={{ bytes: MAX_MESSAGE_BYTES, message: t('agent.reply.tooLong') }}
        draft={draft ?? { initialText: ownText, onTextChange: setOwnText }}
      />
      {/* Always there, so a screen reader hears what appears in it. */}
      <p role="status" className={sends.notice === null ? 'sr-only' : `mt-2 text-xs ${MUTED}`}>
        {sends.notice}
      </p>
    </div>
  )
}
