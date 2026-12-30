// What a message box holds and a host keeps for it: the text and what was picked from the `@` picker. The two are
// always kept together, or an `@label` would go out without what it names, and without a word.
import type { AssistantTagResult } from '@/api/assistantTypes'
import type { LocalSend } from './agentSends'
import { addTagPick } from './assistantTags'

export interface BoxDraft {
  text: string
  /** Also those whose label is not in the text now: it may be typed back. */
  picks: AssistantTagResult[]
}

export const EMPTY_DRAFT: BoxDraft = { text: '', picks: [] }

/** A kept draft: a box starts from `initial` and reports each change. */
export interface MessageDraft {
  initial: BoxDraft
  onChange: (draft: BoxDraft) => void
}

/** Whether the box shows something. A pick whose label is not in the text shows nowhere, and counts for nothing. */
export function draftHolds(draft: BoxDraft): boolean {
  return draft.text.trim() !== ''
}

/** Whether there is nothing to keep. */
export function isEmptyDraft(draft: BoxDraft): boolean {
  return draft.text === '' && draft.picks.length === 0
}

/** What Edit puts back in the box: the words and a pick for each tag; null while the box holds something. */
export function draftOfSend(send: Pick<LocalSend, 'text' | 'tags'>, current: BoxDraft, filesHeld: boolean): BoxDraft | null {
  if (filesHeld || draftHolds(current)) return null
  // A sent tag has no title any more.
  const picks = send.tags.map((tag): AssistantTagResult => ({ ...tag, title: '' }))
  return { text: send.text, picks: picks.reduce(addTagPick, current.picks) }
}
