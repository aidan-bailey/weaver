// The files staged in the agent's box, per agent session id. As `agentSendStore.ts`, it lives outside React: a switch of
// item and back keeps the files, and an upload under way outlives the box that began it. A reload and sign-out clear it.
import type { MessageFile } from './agentMessage'
import { addTagPick } from './assistantTags'
import { draftHolds, type BoxDraft } from './boxDraft'
import { messageFile, uploadAll, type Refusal, type StagedFile } from './stagedFiles'

export interface StagedState {
  files: StagedFile[]
  /** The files the last paste, drop or pick could not add. */
  refused: Refusal[]
  /** The send the files upload for, null for none. The session's boxes take nothing until it is gone. */
  out: { namespace: string } | null
  /** The last message that took the files. A box that still holds its words came after the one that sent it. */
  sent: { text: string; seq: number } | null
  /** The words of a message that was not sent, its upload having failed when its box was gone; null for none. */
  unsent: BoxDraft | null
  /** How many pasted images were given a name. */
  pasted: number
}

const NONE_STAGED: StagedState = { files: [], refused: [], out: null, sent: null, unsent: null, pasted: 0 }

const states = new Map<string, StagedState>()
const listeners = new Map<string, Set<() => void>>()
let taken = 0

/** What the session's box holds; the same object until an update, as `useSyncExternalStore` needs of a snapshot. */
export function getStaged(sessionKey: string): StagedState {
  return states.get(sessionKey) ?? NONE_STAGED
}

/** Applies `fn` to what is held for the session; subscribers hear of it unless `fn` returns what it was given. */
export function updateStaged(sessionKey: string, fn: (s: StagedState) => StagedState): void {
  const held = getStaged(sessionKey)
  const next = fn(held)
  if (next === held) return
  states.set(sessionKey, next)
  listeners.get(sessionKey)?.forEach((listener) => listener())
}

/** Forgets every session's files, so the next person to sign in neither sees nor sends them. */
export function clearStaged(): void {
  const held = Array.from(states.keys())
  states.clear()
  held.forEach((sessionKey) => listeners.get(sessionKey)?.forEach((listener) => listener()))
}

export function subscribeStaged(sessionKey: string, listener: () => void): () => void {
  const set = listeners.get(sessionKey) ?? new Set<() => void>()
  set.add(listener)
  listeners.set(sessionKey, set)
  return () => {
    set.delete(listener)
  }
}

/**
 * Uploads the session's files for a message about to go. True once all are on the item: the caller sends the message at
 * once, taking them with `takeStaged`. False when one failed, when a send is out already, and when someone signed out
 * meanwhile: then nothing may be sent. `namespace` is the one of the click. `left` is asked when an upload failed: the
 * words nothing holds any more, which are kept for the session's next box, or null.
 */
export async function uploadStaged(
  sessionKey: string,
  namespace: string,
  upload: (file: File, onProgress: (bytes: number) => void) => Promise<MessageFile>,
  left: () => BoxDraft | null = () => null,
): Promise<boolean> {
  if (getStaged(sessionKey).out !== null) return false
  const out = { namespace }
  updateStaged(sessionKey, (s) => ({ ...s, out, refused: [] }))
  // Whoever signed in since has files and a send of their own under this key.
  const mine = () => getStaged(sessionKey).out === out
  const uploaded = await uploadAll(
    () => (mine() ? getStaged(sessionKey).files : []),
    (key, change) =>
      updateStaged(sessionKey, (s) =>
        mine() ? { ...s, files: s.files.map((f) => (f.key === key ? { ...f, ...change } : f)) } : s,
      ),
    upload,
  )
  if (!mine()) return false
  if (uploaded !== null) return true
  const words = left()
  updateStaged(sessionKey, (s) => ({ ...s, out: null, unsent: words && draftHolds(words) ? words : s.unsent }))
  return false
}

/**
 * Takes the words of a message that was not sent, for a box that holds `held`; null where there are none for it. They
 * never go over words of its own: they wait for a box without any, unless it has the same ones.
 */
export function takeUnsent(sessionKey: string, held: BoxDraft): BoxDraft | null {
  const { unsent } = getStaged(sessionKey)
  if (unsent === null) return null
  const holds = draftHolds(held)
  if (holds && held.text !== unsent.text) return null
  updateStaged(sessionKey, (s) => ({ ...s, unsent: null }))
  return holds ? null : { text: unsent.text, picks: unsent.picks.reduce(addTagPick, held.picks) }
}

/**
 * Takes the files of the send that is out, for the message `text`, and leaves the box without any. A message that goes
 * without files has none to take, and leaves those staged since. Words still unsent go with either.
 */
export function takeStaged(sessionKey: string, text: string): { files: MessageFile[]; namespace: string | undefined } {
  const { files, out } = getStaged(sessionKey)
  if (out === null) {
    updateStaged(sessionKey, (s) => (s.refused.length === 0 && s.unsent === null ? s : { ...s, refused: [], unsent: null }))
    return { files: [], namespace: undefined }
  }
  updateStaged(sessionKey, (s) => ({ ...s, files: [], out: null, unsent: null, sent: { text, seq: ++taken } }))
  return { files: files.map(messageFile), namespace: out.namespace }
}
