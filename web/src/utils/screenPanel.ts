import type { AssistantScreen } from '@/api/assistantTypes'

// The rules of the panel that shows an agent's screen beside its chat, kept pure so they can be unit-tested
// (docs/superpowers/specs/2026-12-15-assistant-screens-design.md, "The panel"). The provider keeps one state
// per chat; the panel and the dock call these to change it.

export interface PanelState {
  open: boolean
  /** The open panel also covers the chat; closing the panel ends it. */
  widened: boolean
  /** The ID of the screen the panel shows, or null before one was opened. */
  shown: string | null
  /** The newest screen number this page has read for the chat; -1 before its first read. */
  seen: number
}

export const PANEL_START: PanelState = { open: false, widened: false, shown: null, seen: -1 }

function newestOf(screens: AssistantScreen[]): AssistantScreen | null {
  let newest: AssistantScreen | null = null
  for (const s of screens) if (!newest || s.number > newest.number) newest = s
  return newest
}

/**
 * The chat's screen list was read. The first read of the chat on this page only sets `seen`, so a reload, a
 * chat switch or a replayed finish opens nothing. A later read whose newest number is higher opens the panel
 * at it, even after Show page. The same newest changes nothing (the same state is returned). A list that
 * fell behind what was seen (the chat was reset) sets `seen` to the list's newest, 0 when empty, and drops
 * the panel, so the next screen 1 opens.
 */
export function onScreensRead(s: PanelState, screens: AssistantScreen[]): PanelState {
  const newest = newestOf(screens)
  const number = newest?.number ?? 0
  if (s.seen === -1) return { ...s, seen: number }
  if (number === s.seen) return s
  if (number < s.seen) return { open: false, widened: false, shown: null, seen: number }
  return { ...s, open: true, shown: newest!.id, seen: number }
}

/** Opens the panel at the screen whose ID is `screen`. */
export function openAt(s: PanelState, screen: string): PanelState {
  return { ...s, open: true, shown: screen }
}

/** Opens the panel at the chat's newest screen (the dock's Screen button); a chat with none is left alone. */
export function openNewest(s: PanelState, screens: AssistantScreen[]): PanelState {
  const newest = newestOf(screens)
  return newest ? openAt(s, newest.id) : s
}

/** Show page, a route change or closing the dock: closes the panel, which ends widened too. */
export function closePanel(s: PanelState): PanelState {
  return { ...s, open: false, widened: false }
}

/** Widen, or bring the chat back; a closed panel has nothing to widen. */
export function toggleWiden(s: PanelState): PanelState {
  return s.open ? { ...s, widened: !s.widened } : s
}

/** Browses to the previous (-1) or next (1) screen of the list, oldest first; it stops at both ends. */
export function step(s: PanelState, screens: AssistantScreen[], delta: -1 | 1): PanelState {
  const at = screens.findIndex((x) => x.id === s.shown)
  const to = screens[at + delta]
  return at < 0 || !to ? s : { ...s, shown: to.id }
}

/** The ID of the newest screen titled `title` (a transcript line names a screen by title), or null for none. */
export function screenForTitle(screens: AssistantScreen[], title: string): string | null {
  return newestOf(screens.filter((x) => x.title === title))?.id ?? null
}
