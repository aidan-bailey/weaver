// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { MessageBox, type MessageDraft } from '@/components/chat/MessageBox'
import type { AgentSends } from '@/hooks/useAgentSends'
import { canReply } from '@/utils/agentSession'
import { MAX_MESSAGE_BYTES } from '@/utils/loomAsks'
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

/** ReplyBox sends a reply to the session from the shared message box, held to loom's message limit. */
export function ReplyBox({ sessionKey, session, sends, draft }: ReplyBoxProps): ReactElement | null {
  const { t } = useTranslation()
  // Without the host's draft, this one keeps the text while the box gives way to the paused line (or to
  // nothing while loom loads or deletes the session) and comes back.
  const [ownText, setOwnText] = useState('')
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  // The message's row is drawn at once, so the box is done with it: how the POST goes shows on the row.
  async function reply(text: string): Promise<boolean> {
    sends.send(text, null)
    return true
  }
  return (
    <MessageBox
      key={sessionKey}
      look="agent"
      label={t('agent.reply.label')}
      placeholder={t('agent.reply.placeholder')}
      sendLabel={t('agent.reply.send')}
      onSend={reply}
      clearOnSend
      limit={{ bytes: MAX_MESSAGE_BYTES, message: t('agent.reply.tooLong') }}
      draft={draft ?? { initialText: ownText, onTextChange: setOwnText }}
    />
  )
}
