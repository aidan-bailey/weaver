import type { AssistantStoredPick } from '@/api/assistantTypes'
import type { MessagePart } from './agentMessage'
import type { ChatSendMode } from './sendMode'

/** One row under a chat's transcript: a message it was sent that the transcript does not show yet. */
export interface WaitingRow {
  key: string
  /** 'command': a slash command the server took, which runs once the agent is free; nothing can be done with it. */
  kind: 'sending' | 'failed' | 'waiting' | 'handed' | 'command'
  text: string
  /** What to draw, for a chat whose texts carry blocks; absent, `text` is drawn as it is. */
  parts?: MessagePart[]
  /** The screen picks it carries, which may be all it holds; the assistant's rows only. */
  picks?: AssistantStoredPick[]
  /** For 'waiting': the mode the server lists, or 'now' when this browser sent it as now. */
  mode: ChatSendMode | null
  /** The server's id, '' for none. */
  id: string
  /** The server still holds it, so it can be cancelled. */
  held: boolean
  /** Why the POST failed, for 'failed'. */
  error: unknown
  /** Why a waiting message failed, '' when it did not. */
  why: string
  retry: 'same' | 'when_finished' | null
  /** The person must change the message before it can go again: Edit stands in for Retry. */
  edit?: boolean
  /** This browser sent it. */
  mine: boolean
  /** Its POST is unanswered, so nothing may act on the message yet, though the server may already list it. */
  pending: boolean
  /** A next-step message that waits for an approval to be answered. */
  forApproval?: boolean
}
