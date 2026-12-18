import { useCallback, useEffect, useState } from 'react'
import type { AgentSessionView } from '@/api/agentSessions'
import {
  NO_CHOICE,
  afterMockupAppeared,
  effectiveChoice,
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
  /** The shown item's open files in the Changes tab: null until its first patch seeds them (see `AgentChanges`). */
  changesOpen: Set<string> | null
  setChangesOpen(open: Set<string>): void
  /** The job the user picked in the Jobs tab, null for none; kept per item for the page's life. */
  jobPick: number | null
  setJobPick(id: number): void
  /** The job the Jobs tab last showed, null for none; kept per item for the page's life. */
  lastJob: number | null
  setLastJob(id: number): void
}

/** JobSelection is an item's job pick and the job last shown. */
interface JobSelection {
  pick: number | null
  last: number | null
}

const NO_JOBS: JobSelection = { pick: null, last: null }

/**
 * The side panel's state for the shown item: the held view its rules read, each item's choices (kept for the page's
 * life, across switches between agents) and the item the panel is widened for. The Jobs tab's pick and last-shown job
 * are kept per item like the choices. The Changes tab's open files outlive its body's mounts (a widen, a tab switch or
 * a hide remounts it) and reset when the shown item changes. The rules are in `utils/agentPanel`; this holds the state
 * and applies them. `view` is the shown item's session view, `xl` whether the side column fits.
 */
export function useWorkspacePanel(itemKey: string | null, view: AgentSessionView | null | undefined, xl: boolean): WorkspacePanel {
  const [held, setHeld] = useState<HeldView | null>(null)
  const [choices, setChoices] = useState<Record<string, PanelChoice>>({})
  const [widenedFor, setWidenedFor] = useState<string | null>(null)
  const [jobSelections, setJobSelections] = useState<Record<string, JobSelection>>({})
  const [openFiles, setOpenFiles] = useState<{ itemKey: string; open: Set<string> } | null>(null)
  // Another item drops the last item's open files during this render, before any child effect runs: the new item's
  // Changes body seeds its own set from its effect, which an effect here would run after and wipe. Coming back to an
  // item finds its files seeded afresh, never the set it had before.
  if (openFiles && openFiles.itemKey !== itemKey) setOpenFiles(null)

  // The held view of this render, and the choice the rules read with what an appearing mockup means for it (the
  // mockup takes the tab). The rules below read both at once, so the render that brings a view shows no stale
  // panel; the effect stores them.
  const next = holdView(held, itemKey, view)
  const facts = panelFacts(next)
  const tabs = panelTabs(facts)
  const choice = effectiveChoice(held, next, (itemKey && choices[itemKey]) || NO_CHOICE)
  useEffect(() => {
    if (next === held) return
    if (itemKey && mockupAppeared(held, next)) setChoices((c) => ({ ...c, [itemKey]: afterMockupAppeared(c[itemKey] ?? NO_CHOICE) }))
    setHeld(next)
  }, [next, held, itemKey])

  // Widening holds for the shown item while it has a panel, and ends in the render where the tab it was set on goes
  // (the mockup goes while the Mockup tab shows), so the Changes body never mounts widened. The state follows in an effect.
  const endsWidened = mockupWent(held, next) && selectedTab(panelTabs(panelFacts(held)), choice.pick) === 'mockup'
  const kept = endsWidened ? null : keepWidened(widenedFor, itemKey, tabs.length > 0)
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

  const jobs = (itemKey && jobSelections[itemKey]) || NO_JOBS
  // Stable, and a no-op for a value already held: the Jobs tab calls `setLastJob` from an effect.
  const changeJobs = useCallback(
    (patch: Partial<JobSelection>) => {
      if (!itemKey) return
      setJobSelections((s) => {
        const current = s[itemKey] ?? NO_JOBS
        const unchanged = (Object.keys(patch) as (keyof JobSelection)[]).every((k) => current[k] === patch[k])
        return unchanged ? s : { ...s, [itemKey]: { ...current, ...patch } }
      })
    },
    [itemKey],
  )
  const setJobPick = useCallback((id: number) => changeJobs({ pick: id }), [changeJobs])
  const setLastJob = useCallback((id: number) => changeJobs({ last: id }), [changeJobs])

  // Stable between renders (changing only with the item or `xl`): children keep them in effect and memo dependencies.
  const selectTab = useCallback((tab: PanelTab) => change({ pick: tab }), [change])
  const hide = useCallback(() => change({ open: 'hidden' }), [change])
  const openFrom = useCallback(
    (tab: PanelTab) => {
      change({ open: 'opened', pick: tab })
      if (!xl) setWidenedFor(itemKey)
    },
    [change, xl, itemKey],
  )
  const widen = useCallback(() => setWidenedFor(itemKey), [itemKey])
  const showChat = useCallback(() => setWidenedFor(null), [])
  const setChangesOpen = useCallback(
    (open: Set<string>) => {
      if (itemKey) setOpenFiles({ itemKey, open })
    },
    [itemKey],
  )

  return {
    facts,
    tabs,
    tab: selectedTab(tabs, choice.pick),
    form: panelForm(tabs.length > 0, panelOpen(choice, facts), xl, kept !== null),
    selectTab,
    hide,
    openFrom,
    widen,
    showChat,
    changesOpen: openFiles && openFiles.itemKey === itemKey ? openFiles.open : null,
    setChangesOpen,
    jobPick: jobs.pick,
    setJobPick,
    lastJob: jobs.last,
    setLastJob,
  }
}
