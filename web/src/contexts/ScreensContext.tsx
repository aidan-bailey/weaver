import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { useLocation } from 'react-router-dom'
import { PANEL_START, closePanel, type PanelState } from '@/utils/screenPanel'
import { createInFlightPicks, dropPick, dropRepeatsOfSent, dropSent, holdPick, type HeldPick } from '@/utils/screenPicks'

// What the page holds about each chat's screens, for the life of the page: the panel's state and the picks
// waiting for the next send. Keyed by conversation id, so switching chats or items keeps each one's.
// A reload drops it all, as it drops the frame's own selection.

interface ScreensValue {
  panel: (conv: string) => PanelState
  setPanel: (conv: string, f: (s: PanelState) => PanelState) => void
  picks: (conv: string) => HeldPick[]
  holdPickFor: (conv: string, p: HeldPick) => void
  dropPickFor: (conv: string, index: number) => void
  /** A send carrying `sent` is on its way: a click that repeats the last of them is held, as it is not what stays. Ended by dropSentFor or sendEndedFor. */
  sendingFor: (conv: string, sent: HeldPick[]) => void
  /** A send of `sent` failed or was abandoned: its picks stay held, once each, and are no longer in flight. */
  sendEndedFor: (conv: string, sent: HeldPick[]) => void
  /** A send was accepted: the picks it carried leave the chat's held ones, and any clicked since stay. */
  dropSentFor: (conv: string, sent: HeldPick[]) => void
  /** New chat: the chat's picks and panel go back to the start. */
  forgetChat: (conv: string) => void
}

const NO_PICKS: HeldPick[] = []

const ScreensContext = createContext<ScreensValue | null>(null)

export function ScreensProvider({ children }: { children: ReactNode }) {
  const [panels, setPanels] = useState<Record<string, PanelState>>({})
  const [held, setHeld] = useState<Record<string, HeldPick[]>>({})
  const { pathname } = useLocation()

  // A route change closes every chat's panel.
  useEffect(() => {
    setPanels((all) => {
      let changed = false
      const next: Record<string, PanelState> = {}
      for (const [conv, s] of Object.entries(all)) {
        const closed = closePanel(s)
        if (closed.open !== s.open || closed.widened !== s.widened) changed = true
        next[conv] = closed
      }
      return changed ? next : all
    })
  }, [pathname])

  const panel = useCallback((conv: string) => panels[conv] ?? PANEL_START, [panels])
  const setPanel = useCallback((conv: string, f: (s: PanelState) => PanelState) => {
    setPanels((all) => {
      const cur = all[conv] ?? PANEL_START
      const next = f(cur)
      return next === cur ? all : { ...all, [conv]: next }
    })
  }, [])
  const picks = useCallback((conv: string) => held[conv] ?? NO_PICKS, [held])
  const setPicks = useCallback((conv: string, f: (h: HeldPick[]) => HeldPick[]) => {
    setHeld((all) => {
      const cur = all[conv] ?? NO_PICKS
      const next = f(cur)
      return next === cur ? all : { ...all, [conv]: next }
    })
  }, [])
  // The picks each chat's running send carries; no render reads it, so it never re-renders.
  const [inFlight] = useState(createInFlightPicks)
  const holdPickFor = useCallback(
    (conv: string, p: HeldPick) => {
      // Read at the click: React may run the updater later, after the send's end has emptied the list.
      const sending = inFlight.of(conv)
      setPicks(conv, (h) => holdPick(h, p, sending))
    },
    [setPicks, inFlight],
  )
  const sendingFor = useCallback((conv: string, sent: HeldPick[]) => inFlight.begin(conv, sent), [inFlight])
  const sendEndedFor = useCallback(
    (conv: string, sent: HeldPick[]) => {
      inFlight.end(conv, sent)
      setPicks(conv, (h) => dropRepeatsOfSent(h, sent))
    },
    [setPicks, inFlight],
  )
  const dropPickFor = useCallback((conv: string, index: number) => setPicks(conv, (h) => dropPick(h, index)), [setPicks])
  const dropSentFor = useCallback(
    (conv: string, sent: HeldPick[]) => {
      inFlight.end(conv, sent)
      setPicks(conv, (h) => dropSent(h, sent))
    },
    [setPicks, inFlight],
  )
  const forgetChat = useCallback(
    (conv: string) => {
      inFlight.clear(conv)
      setPicks(conv, () => NO_PICKS)
      // New chat deleted every screen, so what this page has seen is 0, not unknown: the first screen after
      // it must open the panel.
      setPanel(conv, () => ({ ...PANEL_START, seen: 0 }))
    },
    [setPicks, setPanel, inFlight],
  )

  const value = useMemo(
    () => ({ panel, setPanel, picks, holdPickFor, dropPickFor, sendingFor, sendEndedFor, dropSentFor, forgetChat }),
    [panel, setPanel, picks, holdPickFor, dropPickFor, sendingFor, sendEndedFor, dropSentFor, forgetChat],
  )
  return <ScreensContext.Provider value={value}>{children}</ScreensContext.Provider>
}

const outside: ScreensValue = {
  panel: () => PANEL_START,
  setPanel: () => {},
  picks: () => NO_PICKS,
  holdPickFor: () => {},
  dropPickFor: () => {},
  sendingFor: () => {},
  sendEndedFor: () => {},
  dropSentFor: () => {},
  forgetChat: () => {},
}

let warnedOutsideProvider = false

function warnOutsideProviderOnce() {
  if (warnedOutsideProvider) return
  warnedOutsideProvider = true
  console.warn('useScreens() was used outside a ScreensProvider: it returns an inert default that holds nothing.')
}

/**
 * The screens' page state; outside a ScreensProvider every chat is at the start and nothing is held. A dev build
 * warns once when it falls back to that, since it means a screens surface is mounted outside the provider.
 */
export function useScreens(): ScreensValue {
  const ctx = useContext(ScreensContext)
  if (!ctx && import.meta.env.DEV) warnOutsideProviderOnce()
  return ctx ?? outside
}
