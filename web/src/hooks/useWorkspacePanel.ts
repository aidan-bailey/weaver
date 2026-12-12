import { useCallback, useEffect, useState } from 'react'
import type { AgentSessionView } from '@/api/agentSessions'
import {
  NO_CHOICE,
  afterMockupAppeared,
  holdView,
  keepWidened,
  mockupAppeared,
  mockupWent,
  panelFacts,
  panelForm,
  panelOpen,
  panelTabs,
  selectedTab,
  type HeldView,
  type PanelChoice,
  type PanelFacts,
  type PanelForm,
  type PanelTab,
} from '@/utils/agentPanel'

/** WorkspacePanel is what the Agents workspace draws the side panel from, and the actions that move it. */
export interface WorkspacePanel {
  facts: PanelFacts
  tabs: PanelTab[]
  /** The tab that shows; null while there are no tabs. */
  tab: PanelTab | null
  form: PanelForm
  selectTab(tab: PanelTab): void
  hide(): void
  /** A header button: opens the panel on `tab` (widened below xl, where there is no side column). */
  openFrom(tab: PanelTab): void
  widen(): void
  showChat(): void
}

/**
 * The side panel's state for the shown item: the held view its rules read, each item's choices (kept for the page's
 * life, across switches between agents) and the item the panel is widened for. The rules are in `utils/agentPanel`;
 * this holds the state and applies them. `view` is the shown item's session view, `xl` whether the side column fits.
 */
export function useWorkspacePanel(itemKey: string | null, view: AgentSessionView | null | undefined, xl: boolean): WorkspacePanel {
  const [held, setHeld] = useState<HeldView | null>(null)
  const [choices, setChoices] = useState<Record<string, PanelChoice>>({})
  const [widenedFor, setWidenedFor] = useState<string | null>(null)

  // The held view of this render. The rules below read it at once, so a render never shows a stale panel for a frame;
  // the effect stores it and applies what its arrival means (an appearing mockup takes the tab, a going one ends widening).
  const next = holdView(held, itemKey, view)
  const facts = panelFacts(next)
  const tabs = panelTabs(facts)
  const choice = (itemKey && choices[itemKey]) || NO_CHOICE
  useEffect(() => {
    if (next === held) return
    if (itemKey && mockupAppeared(held, next)) setChoices((c) => ({ ...c, [itemKey]: afterMockupAppeared(c[itemKey] ?? NO_CHOICE) }))
    if (mockupWent(held, next) && selectedTab(panelTabs(panelFacts(held)), choice.pick) === 'mockup') setWidenedFor(null)
    setHeld(next)
  }, [next, held, itemKey, choice.pick])

  // Widening holds for the shown item while it has a panel; the state follows in an effect.
  const kept = keepWidened(widenedFor, itemKey, tabs.length > 0)
  useEffect(() => {
    if (kept !== widenedFor) setWidenedFor(kept)
  }, [kept, widenedFor])

  const change = useCallback(
    (patch: Partial<PanelChoice>) => {
      if (!itemKey) return
      setChoices((c) => ({ ...c, [itemKey]: { ...(c[itemKey] ?? NO_CHOICE), ...patch } }))
    },
    [itemKey],
  )

  return {
    facts,
    tabs,
    tab: selectedTab(tabs, choice.pick),
    form: panelForm(tabs.length > 0, panelOpen(choice, facts), xl, kept !== null),
    selectTab: (tab) => change({ pick: tab }),
    hide: () => change({ open: 'hidden' }),
    openFrom: (tab) => {
      change({ open: 'opened', pick: tab })
      if (!xl) setWidenedFor(itemKey)
    },
    widen: () => setWidenedFor(itemKey),
    showChat: () => setWidenedFor(null),
  }
}
