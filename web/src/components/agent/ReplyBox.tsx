// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import { useCallback, type ReactElement, type Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { searchAgentTags } from '@/api/agentSessions'
import type { AssistantStoredTag } from '@/api/assistantTypes'
import { getNamespaceSlug } from '@/api/client'
import type { Session } from '@/api/loomTypes'
import { MessageBox, type MessageBoxHandle } from '@/components/chat/MessageBox'
import type { MessageHome } from '@/components/chat/SentMessage'
import { useAgentCommands } from '@/hooks/useAgentCommands'
import type { AgentSends } from '@/hooks/useAgentSends'
import { useSendMode } from '@/hooks/useSendMode'
import { useStagedFiles } from '@/hooks/useStagedFiles'
import { useWorkItem } from '@/hooks/useWorkItems'
import { canReply } from '@/utils/agentSession'
import { MAX_MESSAGE_BYTES } from '@/utils/loomAsks'
import { commandEntries, isLoomCommand, LOOM_COMMAND_CHARS } from '@/utils/loomCommands'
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
 * session's loom has send modes it offers them, and Stop while a turn runs. `/` offers the session's commands. Files
 * upload to the item as their message is sent.
 */
export function ReplyBox({ boxRef, sessionKey, session, sends, home }: ReplyBoxProps): ReactElement | null {
  const { t } = useTranslation()
  const sendMode = useSendMode()
  const { projectKey, itemNumber } = home
  // Named also when it is the active one: the keys' roots are none that a switch of namespace resets.
  const namespace = home.namespace ?? getNamespaceSlug() ?? 'default'
  const { commands, load: loadCommands } = useAgentCommands({ sessionKey, projectKey, itemNumber, namespace })
  const entries = useCallback(
    (query: string) => commands && commandEntries(commands, query, t('agent.commands.needsArgument')),
    [commands, t],
  )
  const staged = useStagedFiles(sessionKey, home)
  const { data: item } = useWorkItem(projectKey, itemNumber, home.namespace, staged.attach.files.length > 0)
  const seenInPortal = staged.attach.files.length > 0 && item !== undefined && item.visibility !== 'internal'
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  // The message's row is drawn at once, so the box is done with it: how the POST goes shows on the row.
  async function reply(text: string, tags: AssistantStoredTag[], mode: ChatSendMode | null): Promise<boolean> {
    const { files, namespace: slug } = staged.take(text)
    sends.send(text, mode, { tags, files }, slug)
    return true
  }
  const working = session.status === 'Running'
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
      commandPicker={{
        entries,
        chars: LOOM_COMMAND_CHARS,
        label: t('agent.commands.picker'),
        none: t('agent.commands.none'),
        onOpen: loadCommands,
      }}
      tagPicker={{
        search: (q, signal) => searchAgentTags(projectKey, itemNumber, q, namespace, signal),
        searchKey: (q) => namespacedKey(['agent-tags', projectKey, itemNumber, q], namespace),
      }}
      plainCommand={isLoomCommand}
      attach={{
        ...staged.attach,
        // A draft that is kept has the words itself: a second copy could go out from another box of the session.
        beforeSend: (left) => staged.attach.beforeSend(sends.box.kept ? () => null : left),
        warning: seenInPortal ? t('chat.files.portalWarning') : null,
      }}
      draft={sends.box.draft}
      restore={sends.box.restore}
      onRestored={sends.box.onRestored}
    />
  )
}
