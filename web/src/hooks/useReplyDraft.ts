import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { LocalSend } from '@/utils/agentSends'
import { draftHolds, draftOfSend, EMPTY_DRAFT, type BoxDraft, type MessageDraft } from '@/utils/boxDraft'
import { filesOfSend } from '@/utils/stagedFiles'
import { getStaged, subscribeStaged, takeUnsent, updateStaged } from '@/utils/stagedFilesStore'

/** A draft to put in the box from outside, once per seq. */
export interface BoxRestore {
  draft: BoxDraft
  seq: number
  /** Nobody asked for it, so the focus stays where it is. */
  quiet?: boolean
}

export interface ReplyDraft {
  /** For the box, which may go and come back while its host stays: it starts from what it last held. */
  draft: MessageDraft
  /** The draft outlives the host. */
  kept: boolean
  /** The box holds something, so no message can be put back in it. */
  holds: boolean
  restore: BoxRestore | null
  /** The box took it. */
  onRestored: (seq: number) => void
  /** Puts a message back in the box, its files as uploaded ones; false, and nothing done, while the box holds something. */
  putBack: (send: Pick<LocalSend, 'text' | 'tags' | 'files'>) => boolean
}

/**
 * What the agent's box holds, for its host, which also draws the messages that can go back in it. `kept` is the draft
 * of a host that keeps one longer than it is mounted (the dock). The files are not in the draft: a store has them, by
 * session, and the words of a message whose upload failed when its box was gone, which an empty box starts from.
 */
export function useReplyDraft(sessionKey: string, kept?: MessageDraft): ReplyDraft {
  const current = useRef(kept?.initial ?? EMPTY_DRAFT)
  const [holds, setHolds] = useState(() => draftHolds(current.current))
  const [restore, setRestore] = useState<BoxRestore | null>(null)
  const seq = useRef(0)
  const subscribe = useCallback((listener: () => void) => subscribeStaged(sessionKey, listener), [sessionKey])
  // Only whether there are any: an upload's progress must not draw the host's transcript again.
  const filesHeld = useSyncExternalStore(subscribe, () => getStaged(sessionKey).files.length > 0)

  const keep = useRef(kept?.onChange)
  useLayoutEffect(() => {
    keep.current = kept?.onChange
  })
  const onChange = useCallback((draft: BoxDraft): void => {
    current.current = draft
    setHolds(draftHolds(draft))
    keep.current?.(draft)
  }, [])

  const unsent = useSyncExternalStore(subscribe, () => getStaged(sessionKey).unsent)
  useLayoutEffect(() => {
    const draft = unsent && takeUnsent(sessionKey, current.current)
    if (!draft) return
    onChange(draft)
    setRestore({ draft, seq: ++seq.current, quiet: true })
  }, [unsent, sessionKey, onChange])

  function putBack(send: Pick<LocalSend, 'text' | 'tags' | 'files'>): boolean {
    const draft = draftOfSend(send, current.current, getStaged(sessionKey).files.length > 0)
    if (draft === null) return false
    // Kept at once: the row it comes from goes now, and the box may be gone before it takes it.
    onChange(draft)
    updateStaged(sessionKey, (s) => ({ ...s, files: filesOfSend(send.files), refused: [] }))
    setRestore({ draft, seq: ++seq.current })
    return true
  }

  const onRestored = useCallback((done: number) => setRestore((r) => (r?.seq === done ? null : r)), [])

  return {
    draft: { initial: current.current, onChange },
    kept: kept !== undefined,
    holds: holds || filesHeld,
    restore,
    onRestored,
    putBack,
  }
}
