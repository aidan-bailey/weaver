import type { ReactElement, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssistantSkillsInEffect } from '@/api/assistantSkillTypes'
import type { AssistantStoredTag } from '@/api/assistantTypes'
import { MessageBox, type TagContext } from '@/components/chat/MessageBox'
import type { AssistantPrefill } from '@/contexts/dockContext'

interface AssistantInputProps {
  /** A turn is running: the input waits for it. */
  busy: boolean
  /** The assistant cannot take messages (not signed in, unreachable). */
  disabled: boolean
  /** Resolves true once the message was accepted; on false the box puts the text back. */
  onSend: (text: string, tags: AssistantStoredTag[]) => Promise<boolean>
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
  busy,
  disabled,
  onSend,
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
  return (
    <MessageBox
      look="assistant"
      label={idle}
      placeholder={busy ? working : idle}
      sendLabel={t('assistant.send')}
      busy={busy}
      disabled={disabled}
      // Two arguments on purpose: the box also passes the send mode, and a host's function may have an optional
      // third parameter of its own (`AssistantChatPane`'s `doSend` has `withPicks`). Nothing type-checks the two
      // against each other.
      onSend={(text, tags) => onSend(text, tags)}
      error={error}
      onEdit={onEdit}
      skillPicker={{ skills }}
      tagPicker={{ context: tagContext }}
      prefill={prefill}
      onPrefillApplied={onPrefillApplied}
      clearOnSend
      extraChips={extraChips}
      allowEmpty={allowEmpty}
    />
  )
}
