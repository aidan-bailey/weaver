import { useCallback, useRef, useState } from 'react'
import type { LocalSend } from '@/utils/agentSends'
import { draftHolds, draftOfSend, EMPTY_DRAFT, type BoxDraft, type MessageDraft } from '@/utils/boxDraft'

/** A draft to put in the box from outside, once per seq. */
export interface BoxRestore {
  draft: BoxDraft
  seq: number
}

export interface ReplyDraft {
  /** For the box, which may go and come back while its host stays: it starts from what it last held. */
  draft: MessageDraft
  /** The box holds something, so no message can be put back in it. */
  holds: boolean
  restore: BoxRestore | null
  /** The box took it. */
  onRestored: (seq: number) => void
  /** Puts a message back in the box; false, and nothing done, while the box holds something. */
  putBack: (send: Pick<LocalSend, 'text' | 'tags'>) => boolean
}

/**
 * What the agent's box holds, for its host, which also draws the messages that can go back in it. `kept` is the draft
 * of a host that keeps one longer than it is mounted (the dock).
 */
export function useReplyDraft(kept?: MessageDraft): ReplyDraft {
  const current = useRef(kept?.initial ?? EMPTY_DRAFT)
  const [holds, setHolds] = useState(() => draftHolds(current.current))
  const [restore, setRestore] = useState<BoxRestore | null>(null)
  const seq = useRef(0)

  function onChange(draft: BoxDraft): void {
    current.current = draft
    setHolds(draftHolds(draft))
    kept?.onChange(draft)
  }

  function putBack(send: Pick<LocalSend, 'text' | 'tags'>): boolean {
    const draft = draftOfSend(send, current.current, false)
    if (draft === null) return false
    // Kept at once: the row it comes from goes now, and the box may be gone before it takes it.
    onChange(draft)
    setRestore({ draft, seq: ++seq.current })
    return true
  }

  const onRestored = useCallback((done: number) => setRestore((r) => (r?.seq === done ? null : r)), [])

  return { draft: { initial: current.current, onChange }, holds, restore, onRestored, putBack }
}
