import { DARK_CLASS, FRAME_CSS, HELPER_JS } from '@/utils/screenFrameAssets'

/**
 * A screen an assistant agent shows beside its chat: Weaver's copy of the brainstorm companion's frame and
 * click helper, composed in the browser so a fix to the frame reaches every screen already stored. The page
 * this returns is session-written HTML: hand it to mockupFrameProps and nothing else. See
 * docs/claude/session-written-html.md.
 */

/** SCREEN_PICK is the `weaver` value of the message the helper posts when a choice is clicked. */
export const SCREEN_PICK = 'screen-pick'

const CHOICE_MAX = 100
const TEXT_MAX = 200

const HELPER_TAG = `<script>${HELPER_JS}</script>`

/** isFullDocument is true when the page starts, after whitespace, with a doctype or an html tag (as loom's does). */
export function isFullDocument(html: string): boolean {
  return /^\s*(?:<!doctype|<html)/i.test(html)
}

/** withHelper puts the helper in front of the document's last `</body>`, or at its end when it has none. */
function withHelper(doc: string): string {
  let at = -1
  for (const m of doc.matchAll(/<\/body>/gi)) at = m.index
  if (at < 0) return doc + HELPER_TAG
  return doc.slice(0, at) + HELPER_TAG + doc.slice(at)
}

/**
 * composeScreen is the page to give mockupFrameProps: a fragment wrapped in the frame with the helper, a full
 * document as is with the helper. The theme sets the frame's colours; a full document keeps its own.
 * The page is spliced from slices, never through String.replace, whose `$` patterns would rewrite it.
 * A fragment's helper sits in the frame's head, ahead of the fragment: one that leaves a script, style, textarea
 * or comment open would swallow a helper placed after it. The helper listens on the document, so it needs no body.
 */
export function composeScreen(html: string, theme: 'light' | 'dark'): string {
  if (isFullDocument(html)) return withHelper(html)
  const cls = theme === 'dark' ? ` class="${DARK_CLASS}"` : ''
  return (
    `<!DOCTYPE html>\n<html${cls}>\n<head>\n<meta charset="utf-8">\n<style>${FRAME_CSS}</style>\n${HELPER_TAG}\n</head>\n<body>\n` +
    `<div class="main">\n<div id="frame-content">\n` +
    html +
    `\n</div>\n</div>\n</body>\n</html>\n`
  )
}

/** ScreenPickMessage is a pick as the page reports it, cut to the lengths the page keeps. */
export interface ScreenPickMessage {
  choice: string
  text: string
  id: string | null
}

/** cut keeps the first max characters (code points, so a pair is never split). */
function cut(s: string, max: number): string {
  if (s.length <= max) return s
  // Two code units per character at most, so this slice holds at least max characters without copying a huge string.
  return Array.from(s.slice(0, max * 2)).slice(0, max).join('')
}

/**
 * pickFromMessage is the pick a message event carries, or null. It is null unless the event came from the frame
 * (e.source is frame) and its data is {weaver: SCREEN_PICK, choice: string, text: string, id: string | null}.
 * Choice and id are cut to 100 characters and text to 200.
 */
export function pickFromMessage(e: { source: unknown; data: unknown }, frame: unknown): ScreenPickMessage | null {
  if (frame == null || e.source !== frame) return null
  const d = e.data
  if (typeof d !== 'object' || d === null) return null
  const m = d as Record<string, unknown>
  if (m.weaver !== SCREEN_PICK) return null
  if (typeof m.choice !== 'string' || typeof m.text !== 'string') return null
  if (m.id !== null && typeof m.id !== 'string') return null
  return { choice: cut(m.choice, CHOICE_MAX), text: cut(m.text, TEXT_MAX), id: m.id === null ? null : cut(m.id, CHOICE_MAX) }
}
