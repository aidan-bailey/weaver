// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import type { ReactElement, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { searchAgentTags } from '@/api/agentSessions'
import type { AssistantStoredTag } from '@/api/assistantTypes'
import { getNamespaceSlug } from '@/api/client'
import type { Session } from '@/api/loomTypes'
import { MessageBox, type MessageBoxHandle } from '@/components/chat/MessageBox'
import type { MessageHome } from '@/components/chat/SentMessage'
import type { AgentSends } from '@/hooks/useAgentSends'
import { useSendMode } from '@/hooks/useSendMode'
import { canReply } from '@/utils/agentSession'
import { MAX_MESSAGE_BYTES } from '@/utils/loomAsks'
import { isLoomCommand } from '@/utils/loomCommands'
import { namespacedKey } from '@/utils/namespacedKey'
import { CHAT_SEND_MODES, defaultSendMode, type ChatSendMode } from '@/utils/sendMode'
import { MUTED } from '@/components/ui/styles'

interface ReplyBoxProps {
  boxRef?: Ref<MessageBoxHandle>
  /** Weaver's agent session id: the box, like its sends, belongs to one session. */
  sessionKey: string
  session: Session
  /** The host's sends, which draw each message's row and keep what the box holds. */
  sends: AgentSends
  /** The session's item, whose namespace and project the `@` search ranks for. */
  home: MessageHome
}

/**
 * ReplyBox sends a reply to the session from the shared message box, held to loom's message limit. Where the
 * session's loom has send modes it offers them, and Stop while a turn runs.
 */
export function ReplyBox({ boxRef, sessionKey, session, sends, home }: ReplyBoxProps): ReactElement | null {
  const { t } = useTranslation()
  const sendMode = useSendMode()
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  // The message's row is drawn at once, so the box is done with it: how the POST goes shows on the row.
  async function reply(text: string, tags: AssistantStoredTag[], mode: ChatSendMode | null): Promise<boolean> {
    sends.send(text, mode, { tags, files: [] })
    return true
  }
  const working = session.status === 'Running'
  const { projectKey, itemNumber } = home
  // Named also when it is the active one: the key's root is none that a switch of namespace resets.
  const namespace = home.namespace ?? getNamespaceSlug() ?? 'default'
  return (
    <MessageBox
      key={sessionKey}
      ref={boxRef}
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
      notice={sends.notice}
      limit={{ bytes: MAX_MESSAGE_BYTES, message: t('agent.reply.tooLong') }}
      tagPicker={{
        search: (q, signal) => searchAgentTags(projectKey, itemNumber, q, namespace, signal),
        searchKey: (q) => namespacedKey(['agent-tags', projectKey, itemNumber, q], namespace),
      }}
      plainCommand={isLoomCommand}
      draft={sends.box.draft}
      restore={sends.box.restore}
      onRestored={sends.box.onRestored}
    />
  )
}
