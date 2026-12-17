// The busy-close dialog's copy. Pure so Vitest can run it without a DOM.

import type { AssistantAgentRef } from '@/api/assistantTypes'
import { agentLabel } from './agentIcons'

/** A translation key and the params its text takes. */
export interface CloseBusyCopy {
  key: 'assistant.closeBusyConfirm' | 'assistant.closeBusyConfirmMany'
  params: { name: string } | { count: number }
}

/**
 * The text that tells what closing stops: the one agent's name when one busy chat closes, the number of
 * busy chats when several do. `busyAgents` holds one agent name per busy chat being closed.
 */
export function closeBusyCopy(busyAgents: readonly string[]): CloseBusyCopy {
  if (busyAgents.length === 1) return { key: 'assistant.closeBusyConfirm', params: { name: busyAgents[0] } }
  return { key: 'assistant.closeBusyConfirmMany', params: { count: busyAgents.length } }
}

/**
 * One name per busy chat, as every other dock surface labels its agent (`agentLabel`): the built-in Assistant
 * under its default name reads `assistantTitle` (t('assistant.title')), so a translated UI names it in its own
 * language.
 */
export function busyAgentNames(
  busy: readonly { agent: Pick<AssistantAgentRef, 'key' | 'name'> }[],
  assistantTitle: string,
): string[] {
  return busy.map((x) => agentLabel(x.agent, assistantTitle))
}
