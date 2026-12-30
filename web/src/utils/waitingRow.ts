import type { AssistantStoredPick } from '@/api/assistantTypes'
import type { ChatSendMode } from './sendMode'

/** One row under a chat's transcript: a message it was sent that the transcript does not show yet. */
export interface WaitingRow {
  key: string
  kind: 'sending' | 'failed' | 'waiting' | 'handed'
  text: string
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
  /** This browser sent it. */
  mine: boolean
  /** Its POST is unanswered, so nothing may act on the message yet, though the server may already list it. */
  pending: boolean
  /** A next-step message that waits for an approval to be answered. */
  forApproval?: boolean
}
