import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useLocation } from 'react-router-dom'
import { closeAssistantConversation, listAssistantTabs, openItemConversation } from '@/api/assistant'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import { useAuth } from '@/contexts/AuthContext'
import { useLoomSettings, useMyAgentSessions } from '@/hooks/useAgentSession'
import { ASSISTANT_TABS_KEY, useAssistantAgents, useAssistantTabs } from '@/hooks/useAssistant'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { dockItemFromPath, type DockItem } from '@/utils/agentDock'
import { dockRouteItem, isWorkspacePath } from '@/utils/agentWorkspace'
import type { ListRow } from '@/utils/assistantList'
import { EMPTY_DRAFT, isEmptyDraft, type BoxDraft } from '@/utils/boxDraft'
import {
  findChat,
  finishedTurns,
  initialTabState,
  itemKey,
  onAsk,
  onChooseChat,
  onClose,
  onDraftCreated,
  onGeneral,
  onLookup,
  onLookupFailed,
  onPick,
  onReturn,
  onRouteChange,
  onSelect,
  onTabsListed,
  onViewChosen,
  showChatPlan,
  stillWanted,
  type DockView,
  type TabState,
} from '@/utils/assistantTabs'
import {
  activeAgentRow,
  AGENT_DOCK_OPEN_PREF,
  AGENT_DOCK_WIDTH_PREF,
  agentFallback,
  afterAgentClose,
  agentFallbackDue,
  ASSISTANT_OPEN_PREF,
  ASSISTANT_WIDTH_PREF,
  closeAskKept,
  DOCK_OPEN_PREF,
  DOCK_PIN_FOLDED_PREF,
  DOCK_KEEP_KEY,
  DOCK_VIEW_PREF,
  DOCK_WIDTH_PREF,
  dockDisplay,
  dockHalves,
  dockPrefs,
  dockRendered,
  draftShown,
  followNeeded,
  keepRecordOf,
  pageMismatch,
  parseKeep,
  refOfDockItem,
  serializeKeep,
  shownPullRequest,
  type KeepRecord,
} from '@/utils/dock'
import { chatAfterClose, chatToShow, DOCK_CHOSEN_CHATS_KEY, parseChosenChats, serializeChosenChats } from '@/utils/dockTabs'
import {
  DockActionsContext,
  DockFrameContext,
  DockHalvesContext,
  DockListsContext,
  type AssistantPageExtras,
  type AssistantPrefill,
  type DockActions,
  type DockFrame,
  type DockLists,
  type PageReport,
} from './dockContext'

const NO_TABS: AssistantTab[] = []

function refOfChat(tab: AssistantTab | undefined): AssistantItemRef | null {
  return tab?.kind === 'item' && tab.item ? { namespace: tab.item.namespace, project_key: tab.item.project_key, number: tab.item.number } : null
}

/** The conversation the assistant view shows: none for a draft, an asked-for or a bare item, nor on the agent view. */
function shownConversation(s: TabState, view: DockView, generalId: string | null): string | null {
  if (view !== 'assistant' || s.draft || s.want || s.bare) return null
  return s.activeId ?? generalId
}

/**
 * The kept chat stored for this browser tab by `userId`; null for none or a storage that fails. A record of another user (or
 * one with no user, or none that parses) is removed: a tab outlives a sign-out, so the next sign-in must not inherit it.
 */
function readKeep(userId: string): KeepRecord | null {
  try {
    const raw = sessionStorage.getItem(DOCK_KEEP_KEY)
    const record = parseKeep(raw, userId)
    if (raw !== null && !record) sessionStorage.removeItem(DOCK_KEEP_KEY)
    return record
  } catch {
    return null
  }
}

/** Stores the record for `userId`, or removes it for null; a storage that fails leaves the pin in memory for the page's life. */
function writeKeep(record: KeepRecord | null, userId: string): void {
  try {
    if (record) sessionStorage.setItem(DOCK_KEEP_KEY, serializeKeep(record, userId))
    else sessionStorage.removeItem(DOCK_KEEP_KEY)
  } catch {
    // No storage: the pin lives in memory.
  }
}

/**
 * The state a stored kept chat starts the dock on: General, or the item bare on the stored view (the assistant
 * view then asks for its chat as a pick does, once the dock is open). The route's own step is skipped while kept.
 */
function keptInitialState(record: KeepRecord | null): TabState {
  if (!record) return initialTabState
  return record.item ? onPick(initialTabState, record.item, null, { ask: false, override: record.view }).state : onGeneral()
}

/**
 * Holds the one dock (design: docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md):
 * what the user has of it, its open state and kept view (carried over from the two old docks'
 * preferences), the item it shows and how that item's chat stands (which stays current while the dock
 * is closed, so the route can pick a chat and finished replies can be flagged), the list, the user's
 * agents and their reply drafts, and what pages add to General's context.
 */
export function DockProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const { data: settings } = usePublicSettings()
  const { enabled: loomEnabled } = useLoomSettings()
  const assistantAvailable = settings?.assistant_available === true
  const halves = useMemo(() => dockHalves(user, assistantAvailable, loomEnabled), [user, assistantAvailable, loomEnabled])
  const anyHalf = halves.assistant || halves.agents
  const qc = useQueryClient()
  const location = useLocation()
  const onWorkspace = isWorkspacePath(location.pathname)

  // The preferences come from one bulk query, so reading the old docks' keys costs no request.
  const { data: openPref } = usePreference<boolean>(DOCK_OPEN_PREF)
  const { data: viewPref } = usePreference<string>(DOCK_VIEW_PREF)
  const { data: widthPref } = usePreference<number>(DOCK_WIDTH_PREF)
  const { data: assistantOpenPref } = usePreference<boolean>(ASSISTANT_OPEN_PREF)
  const { data: agentsOpenPref } = usePreference<boolean>(AGENT_DOCK_OPEN_PREF)
  const { data: assistantWidthPref } = usePreference<number>(ASSISTANT_WIDTH_PREF)
  const { data: agentsWidthPref } = usePreference<number>(AGENT_DOCK_WIDTH_PREF)
  const { data: pinFoldedPref } = usePreference<boolean>(DOCK_PIN_FOLDED_PREF)
  const prefs = dockPrefs({
    open: openPref,
    view: viewPref,
    width: widthPref,
    assistantOpen: assistantOpenPref,
    agentsOpen: agentsOpenPref,
    assistantWidth: assistantWidthPref,
    agentsWidth: agentsWidthPref,
  })
  const { mutate: savePref } = useSetPreference()
  const [openLocal, setOpenLocal] = useState<boolean | null>(null)
  const [viewLocal, setViewLocal] = useState<DockView | null>(null)
  const open = anyHalf && (openLocal ?? prefs.open)
  const kept = viewLocal ?? prefs.view
  // One fold for every item's pin; the local value holds a choice until its save comes back.
  const [pinFoldedLocal, setPinFoldedLocal] = useState<boolean | null>(null)
  const pinFolded = pinFoldedLocal ?? pinFoldedPref === true

  // The list over the item view; a closed dock reopens on its item.
  const [listOpenLocal, setListOpenLocal] = useState(false)
  const listOpen = open && listOpenLocal

  const [extras, setExtras] = useState<AssistantPageExtras>({})

  // The state is read inside async callbacks and effects that must not re-run when it changes, so a
  // ref mirrors it; commit() updates both.
  // "Keep this chat" (design: docs/superpowers/specs/2026-12-17-agent-chats-status-and-ways-design.md, section 7):
  // while kept, a change of page does not change what the dock shows; the dock's own controls still do, and
  // the stored record follows them. The flag has a ref beside it, which the route effect and the ways in read: a
  // page's `?tab=` effect runs before this provider's in the same commit, so turning the pin off must be
  // readable there at once, on a reload with a stored pin as well. The stored record starts the dock on its chat.
  // The provider mounts inside ProtectedRoute, so the user is known from its first render and a sign-out unmounts it: a
  // stored record is read once, for the user who is signed in, and a sign-in as another user meets a fresh provider.
  const userId = user?.id ?? ''
  const [stored] = useState(() => readKeep(userId))
  const [keep, setKeepFlag] = useState(stored !== null)
  const keepRef = useRef(stored !== null)
  const userIdRef = useRef(userId)
  userIdRef.current = userId
  const [tabState, setTabState] = useState<TabState>(() => keptInitialState(stored))
  const stateRef = useRef(tabState)
  const commit = useCallback((next: TabState) => {
    stateRef.current = next
    setTabState(next)
  }, [])

  // The item the page is about, as opposed to the one the dock shows: the route's item (an item page's, or
  // the Agents workspace's selection), else null for a page with none (a list, a board, the graph). The route
  // effect below sets it in the same pass as the commit() it makes, so React renders the two together and moving
  // between pages that each have an item never passes through a render where the dock shows one item and the
  // page names another. It is state, not derived from the URL, so a page that knows its item without the URL
  // saying so (the pull request page) can report it: the route's item is then the report's (below), and a
  // report arriving after the route changed is one more route change, set with its own commit.
  const [pageItem, setPageItem] = useState<AssistantItemRef | null>(null)
  // The item the last showItem named (the graph's selection) and the page it was made on: a page with no item
  // of its own owns what its own selection put in the dock, so the dock says nothing about it. Cleared when
  // the pathname changes (the functional update below spares a selection made on the new page in the same
  // commit, whose effect runs first).
  const [selection, setSelection] = useState<{ pathname: string; item: AssistantItemRef } | null>(null)
  const pathnameRef = useRef(location.pathname)
  pathnameRef.current = location.pathname
  // What a page that names no item in its path says it is about (the pull request page), and the page it
  // said it on: it counts only there, so the moment the path changes the old report is gone, before the
  // page's own cleanup runs. The ref holds the same at once: a page's effects run before the provider's in
  // the commit that mounts it, so the route effect reads a report that this render's state does not hold yet.
  const [reported, setReported] = useState<{ pathname: string; report: PageReport } | null>(null)
  const reportRef = useRef<{ pathname: string; report: PageReport } | null>(null)
  const reportPageItem = useCallback((report: PageReport | null) => {
    const next = report ? { pathname: pathnameRef.current, report } : null
    reportRef.current = next
    setReported(next)
  }, [])
  useEffect(() => {
    setSelection((sel) => (sel && sel.pathname !== location.pathname ? null : sel))
  }, [location.pathname])

  const tabsQuery = useAssistantTabs(halves.assistant, open, draftShown(halves, kept, tabState))
  const tabs = tabsQuery.data ?? NO_TABS
  // General's conversation id is the user's id, so General works before (or without) the chat list.
  const generalId = tabs.find((t) => t.kind === 'general')?.id ?? user?.id ?? null
  const tabsError = tabsQuery.data ? null : tabsQuery.error
  const { refetch: refetchTabs } = tabsQuery
  const retryTabs = useCallback(() => void refetchTabs(), [refetchTabs])

  const { data: assistantAgents } = useAssistantAgents(halves.assistant && open)

  const agentsQuery = useMyAgentSessions(halves.agents && open)
  const agents = halves.agents && open ? agentsQuery.data : undefined
  const agentsError = agentsQuery.data ? null : agentsQuery.error

  const display = useMemo(() => dockDisplay(halves, kept, tabState, tabs, onWorkspace), [halves, kept, tabState, tabs, onWorkspace])
  const rendered = dockRendered(halves, open, display.view, onWorkspace)
  const selectionShown =
    selection !== null &&
    selection.pathname === location.pathname &&
    display.shown.kind === 'item' &&
    itemKey(display.shown.item) === itemKey(selection.item)
  const mismatch = useMemo(
    () => pageMismatch(display.shown, pageItem, onWorkspace || selectionShown),
    [display.shown, pageItem, onWorkspace, selectionShown],
  )

  // Mirrors for callbacks and effects keyed on less than they read.
  const tabsRef = useRef(tabs)
  tabsRef.current = tabs
  // Whether the chat list has answered (with a list or an error) yet; a lookup before that waits for it.
  const tabsAnsweredRef = useRef(false)
  tabsAnsweredRef.current = tabsQuery.data !== undefined || tabsQuery.isError
  const generalIdRef = useRef(generalId)
  generalIdRef.current = generalId
  const agentsRef = useRef(agents)
  agentsRef.current = agents
  const displayRef = useRef(display)
  displayRef.current = display
  const halvesRef = useRef(halves)
  halvesRef.current = halves
  const keptRef = useRef(kept)
  keptRef.current = kept
  const openRef = useRef(open)
  openRef.current = open
  const listOpenRef = useRef(listOpen)
  listOpenRef.current = listOpen
  const viewPrefRef = useRef(viewPref)
  viewPrefRef.current = viewPref

  // The route's item: an item page's, or the Agents workspace's selection. Only an item page asks for
  // the item's chat by itself; a selection waits for the assistant view to show it.
  // The item the path names, else the page's report (an item page's or a reported item counts as an item page).
  const pathDockItem = useMemo(() => dockItemFromPath(location.pathname), [location.pathname])
  const reportedHere = reported !== null && reported.pathname === location.pathname && pathDockItem === null
  const report = reportedHere && 'item' in reported.report ? reported.report : null
  const routeDockItem = useMemo(() => dockRouteItem(location.pathname) ?? report?.item ?? null, [location.pathname, report])
  const routeItemNow = routeDockItem ? refOfDockItem(routeDockItem) : null
  const route = useRef({ item: routeItemNow, itemPage: false })
  route.current = { item: routeItemNow, itemPage: pathDockItem !== null || report !== null }
  const routeKey = routeItemNow ? itemKey(routeItemNow) : ''
  const pagePullRequest = useMemo(
    () => shownPullRequest(display.shown, pathDockItem ? refOfDockItem(pathDockItem) : null, report),
    [display.shown, pathDockItem, report],
  )

  // The agent last chosen on each item, itemKey -> agent key, for the browser session. Read from
  // sessionStorage once, on first use; a storage that fails leaves the choices in memory only.
  const chosenRef = useRef<Map<string, string> | null>(null)
  const chosenChats = useCallback((): Map<string, string> => {
    if (!chosenRef.current) {
      let raw: string | null = null
      try {
        raw = sessionStorage.getItem(DOCK_CHOSEN_CHATS_KEY)
      } catch {
        // No storage: the choices live in memory.
      }
      chosenRef.current = parseChosenChats(raw)
    }
    return chosenRef.current
  }, [])
  const saveChosen = useCallback(() => {
    try {
      sessionStorage.setItem(DOCK_CHOSEN_CHATS_KEY, serializeChosenChats(chosenChats()))
    } catch {
      // No storage: the choices live in memory.
    }
  }, [chosenChats])

  /** The chat the dock shows for the item: the chosen agent's open chat, else the most recently active one. */
  const chatIdFor = useCallback(
    (ref: AssistantItemRef): string | null => chatToShow(ref, tabsRef.current, chosenChats().get(itemKey(ref))),
    [chosenChats],
  )

  /** Puts a chat in the cached list now, so showing it does not wait on a refetch. */
  const seedTab = useCallback(
    async (tab: AssistantTab) => {
      // A refetch already in flight may predate the chat; drop it.
      await qc.cancelQueries({ queryKey: ASSISTANT_TABS_KEY })
      qc.setQueryData<AssistantTab[]>(ASSISTANT_TABS_KEY, (old) =>
        old ? (old.some((t) => t.id === tab.id) ? old : [...old, tab]) : old,
      )
    },
    [qc],
  )

  /**
   * Asks for the item's chat, which reopens a closed one; none yet means a draft. An answer for an
   * item the dock no longer wants is dropped (onLookup), and so is a failure. Rejects when the
   * request for the item still wanted fails, after showing what was shown before.
   */
  const lookUp = useCallback(
    async (requested: AssistantItemRef) => {
      // A visit made before the chat list answered (a page load or reload) can't tell which chats are
      // open, so it waits for the list and shows the chat the dock would show, the remembered agent's
      // else the most recently active, instead of asking for the Assistant's. A list that fails falls
      // through to the lookup. A list already answered leaves the lookup as it is: a click on a tab
      // asks for that agent's chat.
      if (!tabsAnsweredRef.current) {
        try {
          const listed = await qc.ensureQueryData({ queryKey: ASSISTANT_TABS_KEY, queryFn: listAssistantTabs })
          if (!stillWanted(stateRef.current, requested)) return
          const shownId = chatToShow(requested, listed, chosenChats().get(itemKey(requested)))
          const tab = shownId ? listed.find((t) => t.id === shownId) : undefined
          if (tab) {
            commit(onLookup(stateRef.current, requested, tab))
            return
          }
        } catch {
          // No list: ask the server for the item's chat, as without one.
        }
      }
      // The wait for the list, or a list with no chat for the item, may have outlasted the user's
      // stay: the server call reopens a closed chat, so it is made only for an item still wanted.
      if (!stillWanted(stateRef.current, requested)) return
      let found: AssistantTab | null
      try {
        found = await openItemConversation(requested)
      } catch (err) {
        if (!stillWanted(stateRef.current, requested)) return
        commit(onLookupFailed(stateRef.current, requested, displayRef.current.view))
        throw err
      }
      if (found) await seedTab(found)
      commit(onLookup(stateRef.current, requested, found))
      void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, qc, seedTab, chosenChats],
  )

  // The route's item shows in the dock, open or closed: an open chat at once, otherwise (on an item
  // page, with the assistant) the server is asked, else the item shows bare. Keyed on the item alone,
  // not on the lists, so a refetch never re-triggers it.
  //
  // A page that has reported on this path (pending, or with an item this render's state does not hold yet)
  // holds the route as it was, with no commit and no new page item: the pull request page knows its item
  // only once its pull request loads, and passing through "no item" meanwhile would leave the item's page
  // and come back, marking the dock as elsewhere and asking for the chat again. When the report lands on the
  // item the route held, as an item page again, nothing changed and the step is not run again; another item (or
  // the same one held from a page that is no item page, the Agents workspace's selection) runs it, and a pending
  // page that settles with no item clears its report (`reportedHere` turns false), which takes the leave path.
  const assistantHalf = halves.assistant
  // The route the step last ran for: the item's key ('' for none) and whether it was an item page.
  const applied = useRef<{ key: string; itemPage: boolean } | null>(null)
  const held = useRef(false)
  useEffect(() => {
    if (!anyHalf) return
    const { item, itemPage } = route.current
    if (!item && reportRef.current?.pathname === pathnameRef.current) {
      held.current = true
      return
    }
    const key = item ? itemKey(item) : ''
    if (held.current) {
      held.current = false
      if (applied.current?.key === key && applied.current.itemPage === itemPage) return
    }
    applied.current = { key, itemPage }
    // Kept: the page's item is still recorded, so the line can compare it with the kept chat; nothing moves.
    if (keepRef.current) {
      setPageItem(item)
      return
    }
    const step = onRouteChange(stateRef.current, item, item ? chatIdFor(item) : null, {
      ask: assistantHalf && itemPage,
      view: displayRef.current.view,
    })
    commit(step.state)
    setPageItem(item)
    // A failed visit's lookup leaves what was shown, as it was.
    if (step.lookup) lookUp(step.lookup).catch(() => {})
  }, [anyHalf, assistantHalf, routeKey, reportedHere, commit, lookUp, chatIdFor])

  // A chat that appears for the draft's item (a run's, made after the lookup answered none) replaces
  // the draft. The draft is a dependency too: a chat listed before the lookup's draft commits comes back
  // in an equal list, which keeps the same array, so only the draft's own commit runs this again. That
  // run commits a state with no draft, and the run after it changes nothing.
  useEffect(() => {
    const next = onTabsListed(stateRef.current, tabs)
    if (next !== stateRef.current) commit(next)
  }, [tabs, tabState.draft, commit])

  // The assistant view asks for a bare item's chat when it shows it ("Asking for a chat"); the agent
  // view asks for nothing.
  const bareKey = tabState.bare ? itemKey(tabState.bare) : ''
  const shownView = display.view
  useEffect(() => {
    if (!open || !assistantHalf || shownView !== 'assistant' || !bareKey) return
    const step = onAsk(stateRef.current, stateRef.current.bare ? chatIdFor(stateRef.current.bare) : null)
    commit(step.state)
    if (step.lookup) lookUp(step.lookup).catch(() => {})
  }, [open, assistantHalf, shownView, bareKey, commit, lookUp, chatIdFor])

  // The last item shown that had an active agent, for the agent view's fallback.
  const lastAgent = useRef<AssistantItemRef | null>(null)
  const shownItemKey = display.shown.kind === 'item' ? itemKey(display.shown.item) : ''
  useEffect(() => {
    const shown = displayRef.current.shown
    if (shown.kind === 'item' && activeAgentRow(agents, shown.item)) lastAgent.current = shown.item
  }, [shownItemKey, agents])

  // The agent view with no item shows the last item with an agent, else the first agent (waiting on
  // the user first), and keeps it, so it stays put as the list changes. An active chat the list does
  // not hold yet is an item still to come (agentFallbackDue).
  const needsFallback = open && display.shown.kind === 'agents' && agents !== undefined && agentFallbackDue(tabState, tabs)
  useEffect(() => {
    if (!needsFallback) return
    const f = agentFallback(lastAgent.current, agentsRef.current)
    if (f) commit(onPick(stateRef.current, f, chatIdFor(f), { ask: false, override: null }).state)
  }, [needsFallback, agents, commit, chatIdFor])

  // An active chat missing from the list (closed elsewhere, its item deleted) goes as closing it here
  // does: first to the item's other most recently active open chat (`next`), and only without one to
  // its item's agent view while the item has an active agent, else to General.
  const activeId = tabState.activeId
  const listSettled = tabsQuery.isSuccess && !tabsQuery.isFetching
  const activeChat = useRef<{ id: string; item: AssistantItemRef | null } | null>(null)
  useEffect(() => {
    if (!listSettled || activeId === null) return
    const tab = tabs.find((t) => t.id === activeId)
    if (tab) {
      activeChat.current = { id: tab.id, item: refOfChat(tab) }
      return
    }
    const item = activeChat.current?.id === activeId ? activeChat.current.item : null
    const next = chatAfterClose(item, tabs, activeId)
    commit(onClose(stateRef.current, activeId, { next, agentItem: activeAgentRow(agentsRef.current, item) ? item : null }))
  }, [listSettled, activeId, tabs, commit])

  // Replies that finish in a chat nobody is looking at are flagged; as with the stream's tool events,
  // a finished turn may have changed what pages show.
  const shownId = shownConversation(tabState, display.view, generalId)
  const [unread, setUnread] = useState<ReadonlySet<string>>(new Set())
  const prevTabsRef = useRef<AssistantTab[] | null>(null)
  useEffect(() => {
    const prev = prevTabsRef.current
    prevTabsRef.current = tabsQuery.data ?? null
    if (!prev || !tabsQuery.data) return
    const finished = finishedTurns(prev, tabsQuery.data)
    if (finished.length === 0) return
    const shown = shownConversation(stateRef.current, displayRef.current.view, generalIdRef.current)
    const hidden = finished.filter((id) => id !== shown)
    if (hidden.length > 0) setUnread((u) => new Set([...u, ...hidden]))
    void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'assistant' })
  }, [tabsQuery.data, qc])
  useEffect(() => {
    if (shownId === null) return
    setUnread((u) => {
      if (!u.has(shownId)) return u
      const next = new Set(u)
      next.delete(shownId)
      return next
    })
  }, [shownId])

  const setOpen = useCallback(
    (v: boolean) => {
      setOpenLocal(v)
      if (!v) setListOpenLocal(false)
      savePref({ key: DOCK_OPEN_PREF, value: v })
    },
    [savePref],
  )

  const chooseView = useCallback(
    (v: DockView) => {
      setViewLocal(v)
      if (viewPrefRef.current !== v) savePref({ key: DOCK_VIEW_PREF, value: v })
      commit(onViewChosen(stateRef.current))
    },
    [savePref, commit],
  )

  /** A top-bar button or its shortcut: closes the dock while it shows `view`, else opens it there. */
  const toggleView = useCallback(
    (view: DockView) => {
      if (openRef.current && displayRef.current.view === view) {
        setOpen(false)
        return
      }
      chooseView(view)
      setOpen(true)
    },
    [chooseView, setOpen],
  )
  const toggleAssistant = useCallback(() => toggleView('assistant'), [toggleView])
  const toggleAgents = useCallback(() => toggleView('agent'), [toggleView])

  /** A way in that names a chat turns the pin off (in the ref first, for the route effect that follows) and drops the record. */
  const dropKeep = useCallback(() => {
    if (!keepRef.current) return
    keepRef.current = false
    setKeepFlag(false)
    writeKeep(null, userIdRef.current)
  }, [])

  const showAgent = useCallback(
    (item: DockItem | null) => {
      dropKeep()
      chooseView('agent')
      if (item) {
        const ref = refOfDockItem(item)
        commit(onPick(stateRef.current, ref, chatIdFor(ref), { ask: false, override: null }).state)
      }
      setOpen(true)
    },
    [dropKeep, chooseView, commit, chatIdFor, setOpen],
  )

  // A selection (the graph) shows the item on the view the dock shows now. It never calls chooseView,
  // lookUp or openItemConversation: the lookup endpoint reopens a closed chat. A closed dock opens
  // only from lg up, where it does not cover the page the selection came from. While the chat is kept it
  // does nothing: a selection is a kind of following.
  const showItem = useCallback(
    (item: DockItem) => {
      if (keepRef.current) return
      const h = halvesRef.current
      if (!h.assistant && !h.agents) return
      const ref = refOfDockItem(item)
      commit(onSelect(stateRef.current, ref, chatIdFor(ref), displayRef.current.view))
      setSelection({ pathname: pathnameRef.current, item: ref })
      // The list would cover the item the selection shows.
      setListOpenLocal(false)
      if (!openRef.current && window.matchMedia('(min-width: 1024px)').matches) setOpen(true)
    },
    [commit, chatIdFor, setOpen],
  )

  // A link to an item's chat (?tab=assistant): the assistant view, as a Chats row's pick shows it,
  // with the dock open. The lookup, when the chat is not in the list yet, reopens a closed chat or
  // answers with a draft; it never creates one. With `agent` (&agent=<key>) the link names that
  // agent's chat: an open one shows at once. An agent with no open chat, or a list that has not
  // answered yet, takes today's path, which shows the chat the dock would show (the remembered
  // agent's, else the most recently active) and never makes the agent a draft; a list that then
  // holds the agent's chat switches to it.
  const showChat = useCallback(
    (item: DockItem, agent?: string) => {
      if (!halvesRef.current.assistant) return
      dropKeep()
      const ref = refOfDockItem(item)
      /** Shows `agent`'s open chat, remembering the choice: the route effect, which runs after the page's effect in the same commit, replaces the state with chatIdFor's chat and no override, so the view is chosen, not overridden. */
      const showAgentChat = (agentKey: string, chatId: string) => {
        chosenChats().set(itemKey(ref), agentKey)
        saveChosen()
        chooseView('assistant')
        commit(onChooseChat(stateRef.current, ref, agentKey, chatId).state)
      }
      const plan = showChatPlan(tabsRef.current, ref, agent, tabsAnsweredRef.current)
      if (plan.kind === 'open' && agent !== undefined) {
        showAgentChat(agent, plan.chatId)
        setListOpenLocal(false)
        setOpen(true)
        return
      }
      const step = onPick(stateRef.current, ref, chatIdFor(ref), { ask: true, override: 'assistant' })
      commit(step.state)
      setListOpenLocal(false)
      setOpen(true)
      if (step.lookup) lookUp(step.lookup).catch(() => {})
      if (plan.kind !== 'pickThenSwitch' || agent === undefined) return
      // A visit made before the list answered can't tell whether the agent has a chat; the list can.
      qc.ensureQueryData({ queryKey: ASSISTANT_TABS_KEY, queryFn: listAssistantTabs })
        .then((listed) => {
          const chat = findChat(listed, ref, agent)
          const now = route.current.item
          if (chat && now && itemKey(now) === itemKey(ref)) showAgentChat(agent, chat.id)
        })
        .catch(() => {})
    },
    [dropKeep, chooseView, commit, chatIdFor, chosenChats, saveChosen, lookUp, qc, setOpen],
  )

  const setListOpen = useCallback((v: boolean) => setListOpenLocal(v), [])
  const toggleList = useCallback(() => {
    if (!openRef.current) setOpen(true)
    setListOpenLocal(!listOpenRef.current)
  }, [setOpen])

  const pickGeneral = useCallback(() => {
    commit(onGeneral())
    // Another client may have changed the chats since the last poll.
    void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
  }, [commit, qc])

  const pickRow = useCallback(
    async (row: ListRow) => {
      const h = halvesRef.current
      // A Chats row has no agent: the assistant view is all it has. An agent's row shows the kept view.
      const override: DockView | null = row.badge ? null : 'assistant'
      const view: DockView = !h.assistant ? 'agent' : !h.agents ? 'assistant' : (override ?? keptRef.current)
      const step = onPick(stateRef.current, row.item, chatIdFor(row.item), { ask: h.assistant && view === 'assistant', override })
      commit(step.state)
      if (step.lookup) await lookUp(step.lookup)
      // Another client may have changed the chats since the last poll.
      else if (h.assistant) void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, lookUp, qc, chatIdFor],
  )

  // The way back from a pick (or the graph's selection) to the page's item, on the view the dock shows
  // now. Modelled on pickRow: an open chat shows at once, else the item's chat is asked for (an item
  // page with the assistant) or the item shows bare. Rejects when that lookup fails.
  const showPageItem = useCallback(async () => {
    const { item, itemPage } = route.current
    if (!item) return
    const step = onReturn(stateRef.current, item, chatIdFor(item), {
      ask: halvesRef.current.assistant && itemPage,
      view: displayRef.current.view,
      kept: keptRef.current,
    })
    commit(step.state)
    if (step.lookup) await lookUp(step.lookup)
    // Another client may have changed the chats since the last poll.
    else if (halvesRef.current.assistant) void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
  }, [commit, lookUp, qc, chatIdFor])

  /**
   * The pin. On: keeps what the dock shows now (an item or General; the agent view with no item has nothing to keep, so the pin
   * stays off). Off: forgets the record and shows the page's item, as "Show this page's chat" does, unless the dock already
   * shows it or the page has none. Rejects when that lookup fails; the pin is off by then.
   */
  const setKeep = useCallback(
    async (on: boolean) => {
      if (on) {
        const record = keepRecordOf(displayRef.current.shown, displayRef.current.view)
        if (!record) return
        keepRef.current = true
        setKeepFlag(true)
        writeKeep(record, userIdRef.current)
        return
      }
      keepRef.current = false
      setKeepFlag(false)
      writeKeep(null, userIdRef.current)
      if (followNeeded(displayRef.current.shown, route.current.item)) await showPageItem()
    },
    [showPageItem],
  )

  // While kept, the stored record follows what the dock shows, so a reload keeps the chat the dock was left on. The
  // agent view with no item (its fallback, still choosing) has no record and leaves the last one.
  const shownKind = display.shown.kind
  useEffect(() => {
    if (!keepRef.current) return
    const record = keepRecordOf(displayRef.current.shown, displayRef.current.view)
    if (record) writeKeep(record, userIdRef.current)
  }, [keep, shownKind, shownItemKey, shownView])

  const chooseChat = useCallback(
    async (agent: string) => {
      const shown = displayRef.current.shown
      if (shown.kind !== 'item') return
      const item = shown.item
      chosenChats().set(itemKey(item), agent)
      saveChosen()
      chooseView('assistant')
      const step = onChooseChat(stateRef.current, item, agent, findChat(tabsRef.current, item, agent)?.id ?? null)
      commit(step.state)
      if (step.lookup) await lookUp(step.lookup)
    },
    [chooseView, commit, lookUp, chosenChats, saveChosen],
  )

  const closeChats = useCallback(
    async (ids: string[]) => {
      const before = tabsRef.current
      const results = await Promise.allSettled(ids.map((id) => closeAssistantConversation(id)))
      const closed = ids.filter((_, i) => results[i].status === 'fulfilled')
      // The list as it is now: a poll during the closes may have dropped chats `before` still holds,
      // which must not be picked as the next chat. `before` still names the closed chats' items.
      const remaining = tabsRef.current.filter((t) => !closed.includes(t.id))
      for (const id of closed) {
        const tab = before.find((t) => t.id === id)
        const item = refOfChat(tab)
        commit(
          onClose(stateRef.current, id, {
            next: chatAfterClose(item, remaining, id),
            agentItem: activeAgentRow(agentsRef.current, item) ? item : null,
          }),
        )
        // The remembered agent's chat closed: the item falls back to its most recent chat.
        if (item && tab && chosenChats().get(itemKey(item)) === tab.agent.key) {
          chosenChats().delete(itemKey(item))
          saveChosen()
        }
      }
      await qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
      const refused = results.find((r) => r.status === 'rejected')
      if (refused) throw refused.reason
    },
    [commit, qc, chosenChats, saveChosen],
  )

  const adoptDraft = useCallback(
    (tab: AssistantTab) => {
      void (async () => {
        await seedTab(tab)
        commit(onDraftCreated(stateRef.current, tab))
        void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
      })()
    },
    [commit, qc, seedTab],
  )

  // A request for the message box. General is the only chat that sends page context, so a prefill
  // always lands there; the box applies it once it is mounted (the dock may be closed when this is
  // set) and then clears it.
  const [prefill, setPrefill] = useState<AssistantPrefill | null>(null)
  const prefillSeq = useRef(0)
  const openWithPrefill = useCallback(
    (text: string) => {
      dropKeep()
      prefillSeq.current += 1
      setPrefill({ text, seq: prefillSeq.current })
      pickGeneral()
      setOpen(true)
    },
    [dropKeep, pickGeneral, setOpen],
  )
  const clearPrefill = useCallback((seq: number) => setPrefill((p) => (p?.seq === seq ? null : p)), [])

  // Reply drafts live until a reload; a ref, so typing never re-renders the provider.
  const drafts = useRef(new Map<string, BoxDraft>())
  const getDraft = useCallback((sessionId: string) => drafts.current.get(sessionId) ?? EMPTY_DRAFT, [])
  const saveDraft = useCallback((sessionId: string, draft: BoxDraft) => {
    if (isEmptyDraft(draft)) drafts.current.delete(sessionId)
    else drafts.current.set(sessionId, draft)
  }, [])

  // The close each item's user last asked for, itemKey -> Weaver session ID; a ref, so a close re-renders nothing.
  // An ask lives only while the dock shows its item on the agent view ("The dock moves on after a close the
  // user asked for"): noteAgentClose records none the dock is not showing then, and the effect below forgets an
  // ask once the dock shows anything else, so a user who goes elsewhere and comes back to the ended session
  // is not sent away.
  const closeAsks = useRef(new Map<string, string>())
  const noteAgentClose = useCallback((item: DockItem, sessionId: string) => {
    const key = itemKey(refOfDockItem(item))
    if (closeAskKept(key, displayRef.current)) closeAsks.current.set(key, sessionId)
  }, [])
  useEffect(() => {
    for (const key of closeAsks.current.keys()) {
      if (!closeAskKept(key, displayRef.current)) closeAsks.current.delete(key)
    }
  }, [shownItemKey, shownView])
  // The dock saw the session of an ask end or fail its close. Either way the ask is spent; only an end moves
  // the dock, and a failure leaves the pane, whose error and Retry close are what the user needs. A session
  // with no ask moves nothing. Reads state through refs, so it is stable for the provider's life.
  const agentCloseSeen = useCallback(
    (item: DockItem, sessionId: string, outcome: 'ended' | 'failed') => {
      const ref = refOfDockItem(item)
      const key = itemKey(ref)
      if (closeAsks.current.get(key) !== sessionId) return
      closeAsks.current.delete(key)
      if (outcome === 'failed') return
      const next = afterAgentClose(agentsRef.current, ref, route.current.item, halvesRef.current)
      switch (next.to) {
        case 'agent':
          commit(onPick(stateRef.current, next.item, chatIdFor(next.item), { ask: false, override: null }).state)
          break
        case 'page':
          showPageItem().catch(() => {})
          break
        case 'assistant':
          chooseView('assistant')
          break
        case 'hide':
          setOpen(false)
          break
      }
    },
    [commit, chatIdFor, showPageItem, chooseView, setOpen],
  )

  const setPinFolded = useCallback(
    (v: boolean) => {
      setPinFoldedLocal(v)
      savePref({ key: DOCK_PIN_FOLDED_PREF, value: v })
    },
    [savePref],
  )

  // One value per context, so a poll that changes the lists re-renders only their readers.
  const actions = useMemo<DockActions>(
    () => ({
      setOpen, toggleAssistant, toggleAgents, chooseView, showAgent, showChat, showItem, setListOpen, toggleList, pickGeneral, pickRow, showPageItem, chooseChat, closeChats,
      adoptDraft, setExtras, reportPageItem, retryTabs, openWithPrefill, clearPrefill, getDraft, saveDraft, setPinFolded, noteAgentClose, agentCloseSeen, setKeep,
    }),
    [
      setOpen, toggleAssistant, toggleAgents, chooseView, showAgent, showChat, showItem, setListOpen, toggleList, pickGeneral, pickRow, showPageItem, chooseChat, closeChats,
      adoptDraft, reportPageItem, retryTabs, openWithPrefill, clearPrefill, getDraft, saveDraft, setPinFolded, noteAgentClose, agentCloseSeen, setKeep,
    ],
  )
  const savedWidth = prefs.width
  const frame = useMemo<DockFrame>(
    () => ({ open, view: shownView, rendered, savedWidth, listOpen, pinFolded, assistantAgents, keep }),
    [open, shownView, rendered, savedWidth, listOpen, pinFolded, assistantAgents, keep],
  )
  const lists = useMemo<DockLists>(
    () => ({ display, extras, tabs, tabState, unread, generalId, tabsError, prefill, agents, agentsError, mismatch, pagePullRequest }),
    [display, extras, tabs, tabState, unread, generalId, tabsError, prefill, agents, agentsError, mismatch, pagePullRequest],
  )
  return (
    <DockActionsContext.Provider value={actions}>
      <DockHalvesContext.Provider value={halves}>
        <DockFrameContext.Provider value={frame}>
          <DockListsContext.Provider value={lists}>{children}</DockListsContext.Provider>
        </DockFrameContext.Provider>
      </DockHalvesContext.Provider>
    </DockActionsContext.Provider>
  )
}
