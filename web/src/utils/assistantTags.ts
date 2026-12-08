/**
 * Pure helpers of the assistant's `@` tags: when the popup opens, inserting a
 * pick, which picked tags still count in the text, splitting a sent message
 * into tag links, and ordering the popup's rows. The server stays the
 * authority on what a tag resolves to; this module only reads the text.
 *
 * This module must stay free of `@/api/client` (directly or through imports)
 * so unit tests can import it.
 */
import type { AssistantStoredTag, AssistantTagKind, AssistantTagResult } from '@/api/assistantTypes'

/** The popup query's longest length, in characters after the `@`. */
export const TAG_QUERY_MAX = 64

/** The popup's group order. */
export const TAG_KIND_ORDER: AssistantTagKind[] = ['work_item', 'project', 'milestone', 'namespace', 'repository', 'memories']

const WHITESPACE = /\s/
// A label ends where the next character could continue a longer label.
const LABEL_CONTINUES = /[A-Za-z0-9_:/-]/

/**
 * What the person has typed of a tag, for the popup: the `@` before the caret
 * and the text between it and the caret. Null (popup closed) when there is no
 * `@` in the caret's word, the `@` is neither at the start of the text nor
 * after whitespace or `(` (so `ada@example.com` never opens it), or more than
 * TAG_QUERY_MAX characters follow it.
 */
export function tagQuery(text: string, caret: number): { start: number; query: string } | null {
  let i = caret - 1
  while (i >= 0 && text[i] !== '@' && !WHITESPACE.test(text[i])) i--
  if (i < 0 || text[i] !== '@') return null
  if (i > 0 && !WHITESPACE.test(text[i - 1]) && text[i - 1] !== '(') return null
  const query = text.slice(i + 1, caret)
  if (query.length > TAG_QUERY_MAX) return null
  return { start: i, query }
}

/**
 * The text after a pick: the label replaces the token being typed (from the
 * `@` to the end of its word, even past the caret), one space or tab right
 * after it is dropped, and the caret lands after the inserted `label `.
 */
export function applyTagPick(text: string, start: number, caret: number, label: string): { text: string; caret: number } {
  let end = caret
  while (end < text.length && !WHITESPACE.test(text[end])) end++
  if (text[end] === ' ' || text[end] === '\t') end++
  const inserted = `${label} `
  return { text: text.slice(0, start) + inserted + text.slice(end), caret: start + inserted.length }
}

/** The picks with `pick` added; a pick with the same label as an earlier one replaces it. */
export function addTagPick(picks: AssistantTagResult[], pick: AssistantTagResult): AssistantTagResult[] {
  return [...picks.filter((p) => p.label !== pick.label), pick]
}

/** The first index at or after `from` where `label` stands as a whole tag, or -1. */
function labelIndexFrom(text: string, label: string, from: number): number {
  if (label === '') return -1
  let i = text.indexOf(label, from)
  while (i >= 0) {
    const next = text[i + label.length]
    if (next === undefined || !LABEL_CONTINUES.test(next)) return i
    i = text.indexOf(label, i + 1)
  }
  return -1
}

/**
 * Where `label` first appears in `text` as a whole tag, or -1: the character
 * after it must be absent or not a letter, digit, `-`, `_`, `:` or `/`. That
 * stops `@ADEVT` counting inside `@ADEVT-22` while "see @ADEVT-22." counts.
 */
export function labelIndex(text: string, label: string): number {
  return labelIndexFrom(text, label, 0)
}

/** The tags whose label still counts in the text, in order of first appearance. */
export function countedTags<T extends { label: string }>(text: string, tags: T[]): T[] {
  return tags
    .map((tag) => ({ tag, at: labelIndex(text, tag.label) }))
    .filter((x) => x.at >= 0)
    .sort((a, b) => a.at - b.at)
    .map((x) => x.tag)
}

export type TagSegment = { text: string; tag?: AssistantStoredTag }

/**
 * Splits a message into plain text and tag links: every counted occurrence of
 * a stored tag's label that has a path becomes a segment carrying the tag.
 * Longer labels claim their place first, so a shorter one never cuts into
 * them. Labels without a path stay plain text.
 */
export function tagSegments(text: string, tags: AssistantStoredTag[]): TagSegment[] {
  const claimed: { start: number; end: number; tag: AssistantStoredTag }[] = []
  const overlaps = (start: number, end: number) => claimed.some((c) => start < c.end && c.start < end)

  const linkable = tags.filter((t) => t.path && t.label !== '').sort((a, b) => b.label.length - a.label.length)
  for (const tag of linkable) {
    for (let at = labelIndexFrom(text, tag.label, 0); at >= 0; at = labelIndexFrom(text, tag.label, at + tag.label.length)) {
      const end = at + tag.label.length
      if (!overlaps(at, end)) claimed.push({ start: at, end, tag })
    }
  }
  claimed.sort((a, b) => a.start - b.start)

  const segments: TagSegment[] = []
  let pos = 0
  for (const c of claimed) {
    if (c.start > pos) segments.push({ text: text.slice(pos, c.start) })
    segments.push({ text: text.slice(c.start, c.end), tag: c.tag })
    pos = c.end
  }
  if (pos < text.length) segments.push({ text: text.slice(pos) })
  return segments
}

/** The popup's rows grouped by kind in TAG_KIND_ORDER, keeping the server's order inside a kind. */
export function orderTagResults(results: AssistantTagResult[]): AssistantTagResult[] {
  const rank = (r: AssistantTagResult) => TAG_KIND_ORDER.indexOf(r.kind)
  return results
    .map((r, i) => ({ r, i }))
    .sort((a, b) => rank(a.r) - rank(b.r) || a.i - b.i)
    .map((x) => x.r)
}

/** The transcript's form of a picked tag. */
export function storedFromResult(r: AssistantTagResult): AssistantStoredTag {
  const stored: AssistantStoredTag = { kind: r.kind, label: r.label, ref: r.ref }
  if (r.path) stored.path = r.path
  return stored
}

/**
 * Whether the popup's rows answer the query now typed: the search has caught
 * up with the text (debounce over), the fetch for it has landed, and the rows
 * are not a previous query's kept on screen meanwhile. Enter and Tab pick a
 * row only then; before it a stale row could insert the wrong label.
 */
export function tagResultsCurrent(
  typed: string | null,
  searched: string | null,
  search: { isPending: boolean; isPlaceholderData: boolean },
): boolean {
  return typed !== null && typed === searched && !search.isPending && !search.isPlaceholderData
}

/**
 * What Enter and Tab do while the `@` popup is open: pick the active row once
 * the rows answer the typed query, hold (no pick, no send) while they are still
 * on their way, since sending then would drop the tag the person is typing,
 * and pass to the key's normal job when there is nothing to pick or the search
 * failed.
 */
export function tagKeyAction(current: boolean, rowCount: number, searchFailed: boolean): 'pick' | 'hold' | 'pass' {
  if (searchFailed) return 'pass'
  if (!current) return 'hold'
  return rowCount > 0 ? 'pick' : 'pass'
}
