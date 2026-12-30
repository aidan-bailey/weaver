import { useCallback } from 'react'
import type { ReactElement, ReactNode, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssistantSkillsInEffect } from '@/api/assistantSkillTypes'
import type { AssistantStoredTag } from '@/api/assistantTypes'
import { searchAssistantTags } from '@/api/assistant'
import type { CommandEntry } from '@/components/chat/CommandPicker'
import { MessageBox, type MessageBoxHandle, type MessageBoxProps } from '@/components/chat/MessageBox'
import type { AssistantPrefill } from '@/contexts/dockContext'
import { pickerEntries, SKILL_CHARS } from '@/utils/assistantSkills'
import type { ChatSendMode } from '@/utils/sendMode'

/** The namespace and project an `@` search is scoped to. */
interface TagContext {
  namespace?: string
  projectKey?: string
}

interface AssistantInputProps {
  boxRef?: Ref<MessageBoxHandle>
  /** The box is locked: a turn runs in a chat that takes no message meanwhile, or the chat is being made. */
  busy: boolean
  /** The assistant cannot take messages (not signed in, unreachable). */
  disabled: boolean
  /**
   * Resolves true once the message was accepted; on false the box puts the text back. `mode` is null without
   * `sendMenu`. It comes in an object, so a host's third parameter of another meaning is a type error.
   */
  onSend: (text: string, tags: AssistantStoredTag[], opts: { mode: ChatSendMode | null }) => Promise<boolean>
  /** The send modes, in a chat that takes messages while it replies. */
  sendMenu?: MessageBoxProps['sendMenu']
  /** Stop, while a turn runs that can be stopped. */
  stop?: MessageBoxProps['stop']
  /** What the last stop, or action on a waiting message, has to say. */
  notice: string | null
  /** Why the last send failed, shown under the box. */
  error: string | null
  /** The text changed: the panel drops the error. */
  onEdit: () => void
  /** The skills the `/` picker offers; undefined while they load. */
  skills: AssistantSkillsInEffect | undefined
  /** A request to put in the box (it replaces the text and is never sent); applied once per seq. */
  prefill?: AssistantPrefill | null
  /** The prefill is in the box: the panel drops it. */
  onPrefillApplied?: (seq: number) => void
  /** The namespace and project the `@` search is scoped to (the chat's or the page's). */
  tagContext: TagContext
  /** The agent's name when it is not the Assistant: the box and its busy state name it. Unset, the Assistant's strings. */
  agentName?: string
  /** The chips of what the next message carries besides text (held screen picks), drawn above the field. */
  extraChips?: ReactNode
  /** Send accepts an empty text: the next message carries picks. */
  allowEmpty?: boolean
}

/** The assistant's message box (the panel's and the temp chat's): the shared box with the `/` and `@` pickers. */
export function AssistantInput({
  boxRef,
  busy,
  disabled,
  onSend,
  sendMenu,
  stop,
  notice,
  error,
  onEdit,
  skills,
  prefill,
  onPrefillApplied,
  tagContext,
  agentName,
  extraChips,
  allowEmpty,
}: AssistantInputProps): ReactElement {
  const { t } = useTranslation()
  const idle = agentName === undefined ? t('assistant.placeholder') : t('assistant.agentPlaceholder', { agent: agentName })
  const working = agentName === undefined ? t('assistant.thinking') : t('assistant.agentThinking', { agent: agentName })
  // Shared before personal, each under its heading. While the skills load, the picker says that none match.
  const commands = useCallback(
    (query: string): CommandEntry[] => {
      const all = pickerEntries(skills ?? { shared: [], personal: [] }, query)
      return [
        ...all
          .filter((e) => e.group === 'shared')
          .map(({ command, description, scope }) => ({
            command,
            description,
            group: t('assistant.skills.shared'),
            badge: t(`assistantSkills.scope.${scope}`),
          })),
        ...all
          .filter((e) => e.group === 'personal')
          .map(({ command, description }) => ({ command, description, group: t('assistant.skills.personal') })),
      ]
    },
    [skills, t],
  )
  return (
    <MessageBox
      ref={boxRef}
      look="assistant"
      label={idle}
      placeholder={busy ? working : idle}
      sendLabel={t('assistant.send')}
      busy={busy}
      disabled={disabled}
      onSend={(text, tags, mode) => onSend(text, tags, { mode })}
      sendMenu={sendMenu}
      stop={stop}
      error={error}
      notice={notice}
      onEdit={onEdit}
      commandPicker={{
        entries: commands,
        chars: SKILL_CHARS,
        label: t('assistant.skills.picker'),
        none: t('assistant.skills.none'),
      }}
      tagPicker={{
        search: (q, signal) => searchAssistantTags(q, tagContext, signal),
        searchKey: (q) => ['assistant-tags', q, tagContext.namespace ?? '', tagContext.projectKey ?? ''],
      }}
      prefill={prefill}
      onPrefillApplied={onPrefillApplied}
      clearOnSend
      extraChips={extraChips}
      allowEmpty={allowEmpty}
    />
  )
}
