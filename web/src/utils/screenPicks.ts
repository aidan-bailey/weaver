import type { AssistantPickRef, AssistantStoredPick } from '@/api/assistantTypes'

// The picks the page holds for a chat until the next send: what the user clicked on its screens, in click
// order (docs/superpowers/specs/2026-12-15-assistant-screens-design.md, "Picks", "In the page").

/** A pick with the screen it was made on: its ID for the send, its number and title for the chip. */
export interface HeldPick {
  screen: string
  screenNumber: number
  title: string
  choice: string
  text: string
  id: string | null
}

/** At most this many picks are held, and a send carries at most this many. */
export const MAX_HELD_PICKS = 20

function samePick(a: HeldPick, b: HeldPick): boolean {
  return a.screen === b.screen && a.choice === b.choice && a.text === b.text && a.id === b.id
}

/**
 * Holds `p` after the others: one equal to the last held is not added again, and the oldest goes past the cap.
 * A held pick that a send is carrying (`inFlight`, by identity) leaves the list when the send is accepted, so
 * it does not count as the last: a click that repeats it is held, and is what stays.
 */
export function holdPick(held: HeldPick[], p: HeldPick, inFlight: readonly HeldPick[] = []): HeldPick[] {
  const last = held[held.length - 1]
  if (last && !inFlight.includes(last) && samePick(last, p)) return held
  return [...held, p].slice(-MAX_HELD_PICKS)
}

/** The picks each chat's running send carries, which holdPick takes as its `inFlight`. */
export interface InFlightPicks {
  /** A send of `sent` began on `conv`; one that carries no picks begins nothing, so it leaves a carrying send's list. */
  begin(conv: string, sent: readonly HeldPick[]): void
  /** The send of `sent` ended; a later send's list, which replaced it, stays. */
  end(conv: string, sent: readonly HeldPick[]): void
  /** The chat's list goes, whatever send began it. */
  clear(conv: string): void
  of(conv: string): readonly HeldPick[]
}

export function createInFlightPicks(): InFlightPicks {
  const lists = new Map<string, readonly HeldPick[]>()
  return {
    begin: (conv, sent) => {
      if (sent.length > 0) lists.set(conv, sent)
    },
    end: (conv, sent) => {
      if (lists.get(conv) === sent) lists.delete(conv)
    },
    clear: (conv) => void lists.delete(conv),
    of: (conv) => lists.get(conv) ?? [],
  }
}

/**
 * Drops each held pick that repeats the one before it when that one is among `sent`: a click that repeated a pick
 * while a send carried it was held beside it (holdPick), and once the send ends without being accepted both
 * would stay, so the next send would carry the pick twice. The list comes back as it was when nothing repeats.
 */
export function dropRepeatsOfSent(held: HeldPick[], sent: readonly HeldPick[]): HeldPick[] {
  if (sent.length === 0) return held
  const kept = held.filter((p, i) => i === 0 || !sent.includes(held[i - 1]) || !samePick(held[i - 1], p))
  return kept.length === held.length ? held : kept
}

/** Removes the pick at `index`; an index outside the list leaves it. */
export function dropPick(held: HeldPick[], index: number): HeldPick[] {
  return index < 0 || index >= held.length ? held : held.filter((_, i) => i !== index)
}

/**
 * Removes each of `sent` once, by identity, keeping the order of the rest: what a send carried leaves the held
 * picks, and a pick clicked while the send was on its way stays for the next one.
 */
export function dropSent(held: HeldPick[], sent: HeldPick[]): HeldPick[] {
  if (sent.length === 0) return held
  const left = new Set(sent)
  const kept = held.filter((p) => !left.delete(p))
  return kept.length === held.length ? held : kept
}

/**
 * A chip's text, `Screen 3: B · Over the page`: the pick's text, else its choice. Takes a held pick or a stored
 * one. `screenName` names the screen for a translated UI; it defaults to English.
 */
export function pickLabel(
  p: { screenNumber?: number; screen_number?: number; text: string; choice: string },
  screenName: (n: number) => string = (n) => `Screen ${n}`,
): string {
  return `${screenName(p.screenNumber ?? p.screen_number ?? 0)}: ${p.text || p.choice}`
}

/** The send request's picks: an `id` is sent only when the pick has one. */
export function picksForSend(held: HeldPick[]): AssistantPickRef[] {
  return held.map((p) => ({ screen: p.screen, choice: p.choice, text: p.text, ...(p.id !== null ? { id: p.id } : {}) }))
}

/** Held picks as a stored message keeps them, so a sent message is drawn with its chips before it is stored. */
export function storedPicks(held: HeldPick[]): AssistantStoredPick[] {
  return held.map((p) => ({
    screen_number: p.screenNumber,
    title: p.title,
    choice: p.choice,
    text: p.text,
    ...(p.id !== null ? { id: p.id } : {}),
  }))
}
