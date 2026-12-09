import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useLocation } from 'react-router-dom'
import { closeAssistantConversation, openItemConversation } from '@/api/assistant'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import { useAuth } from '@/contexts/AuthContext'
import { ASSISTANT_TABS_KEY, useAssistantTabs } from '@/hooks/useAssistant'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { pageContextFromLocation } from '@/utils/assistantContext'
import {
  finishedTurns,
  initialTabState,
  itemKey,
  onClose,
  onDraftCreated,
  onLookup,
  onLookupFailed,
  onPick,
  onRouteChange,
  onSelect,
  routeItem,
  type TabState,
} from '@/utils/assistantTabs'
import { AssistantContext, type AssistantPageExtras, type AssistantPrefill } from './assistantPanelContext'

const OPEN_PREF = 'assistant_open'
const NO_TABS: AssistantTab[] = []

/**
 * Holds the assistant panel's open state, its chat tabs (which stay current
 * while the panel is closed, so the route can pick a tab and finished replies
 * can be flagged) and what pages add to its context.
 */
export function AssistantProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const { data: settings } = usePublicSettings()
  const available = user?.global_role === 'admin' && settings?.assistant_available === true
  const qc = useQueryClient()
  const location = useLocation()

  const { data: openPref } = usePreference<boolean>(OPEN_PREF)
  const { mutate: savePref } = useSetPreference()
  const [openLocal, setOpenLocal] = useState<boolean | null>(null)
  const open = available && (openLocal ?? openPref === true)

  // The list over the chat; a closed panel reopens on its chat.
  const [listOpenLocal, setListOpen] = useState(false)
  const listOpen = open && listOpenLocal

  const setOpen = useCallback(
    (v: boolean) => {
      setOpenLocal(v)
      if (!v) setListOpen(false)
      savePref({ key: OPEN_PREF, value: v })
    },
    [savePref],
  )
  const toggle = useCallback(() => setOpen(!open), [open, setOpen])
  const toggleList = useCallback(() => {
    if (!open) setOpen(true)
    setListOpen(!listOpen)
  }, [open, listOpen, setOpen])
  const [extras, setExtras] = useState<AssistantPageExtras>({})

  const tabsQuery = useAssistantTabs(available, open)
  const tabs = tabsQuery.data ?? NO_TABS
  // General's conversation id is the user's id, so General works before (or
  // without) the tab list.
  const generalId = tabs.find((t) => t.kind === 'general')?.id ?? user?.id ?? null
  const tabsError = tabsQuery.data ? null : tabsQuery.error
  const { refetch: refetchTabs } = tabsQuery
  const retryTabs = useCallback(() => void refetchTabs(), [refetchTabs])

  // The tab state is read inside async callbacks and effects that must not
  // re-run when it changes, so a ref mirrors it; commit() updates both.
  const [tabState, setTabState] = useState<TabState>(initialTabState)
  const stateRef = useRef(tabState)
  const commit = useCallback((next: TabState) => {
    stateRef.current = next
    setTabState(next)
  }, [])
  const tabsRef = useRef(tabs)
  tabsRef.current = tabs
  const generalIdRef = useRef(generalId)
  generalIdRef.current = generalId

  const routeItemNow = routeItem(pageContextFromLocation(location.pathname, location.search, {}))
  const routeItemRef = useRef(routeItemNow)
  routeItemRef.current = routeItemNow
  const routeKey = routeItemNow ? itemKey(routeItemNow) : ''

  /** Puts a tab in the cached list now, so activating it does not wait on a refetch. */
  const seedTab = useCallback(
    async (tab: AssistantTab) => {
      // A refetch already in flight may predate the tab; drop it.
      await qc.cancelQueries({ queryKey: ASSISTANT_TABS_KEY })
      qc.setQueryData<AssistantTab[]>(ASSISTANT_TABS_KEY, (old) =>
        old ? (old.some((t) => t.id === tab.id) ? old : [...old, tab]) : old,
      )
    },
    [qc],
  )

  /**
   * Asks for the item's chat, which reopens a closed one; none yet means a
   * draft. An answer for an item the panel no longer wants is dropped
   * (onLookup), and so is a failure. Rejects when the request for the item
   * still wanted fails, after showing what was shown before.
   */
  const lookUp = useCallback(
    async (requested: AssistantItemRef) => {
      let found: AssistantTab | null
      try {
        found = await openItemConversation(requested)
      } catch (err) {
        const want = stateRef.current.want
        if (!want || itemKey(want) !== itemKey(requested)) return
        commit(onLookupFailed(stateRef.current, requested))
        throw err
      }
      if (found) await seedTab(found)
      commit(onLookup(stateRef.current, requested, found))
      void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, qc, seedTab],
  )

  // The route's item picks the tab: an open chat activates, otherwise the
  // server is asked, and no chat yet means a draft. Keyed on the item alone,
  // not on the tab list, so a refetch never re-triggers it.
  useEffect(() => {
    if (!available) return
    const step = onRouteChange(stateRef.current, routeItemRef.current, tabsRef.current)
    commit(step.state)
    // A failed visit's lookup leaves the active tab showing, as it was.
    if (step.lookup) lookUp(step.lookup).catch(() => {})
  }, [available, routeKey, commit, lookUp])

  // An active tab missing from the list (closed elsewhere, its item deleted)
  // falls back to General.
  const activeId = tabState.activeId
  const listSettled = tabsQuery.isSuccess && !tabsQuery.isFetching
  useEffect(() => {
    if (!listSettled || activeId === null) return
    if (!tabs.some((t) => t.id === activeId)) commit({ ...stateRef.current, activeId: null })
  }, [listSettled, activeId, tabs, commit])

  // The tab on screen: a draft, or an item whose chat is being asked for, shows no conversation yet.
  const shownId = tabState.draft || tabState.want ? null : (activeId ?? generalId)

  // Replies that finish in a tab nobody is looking at are flagged; as with the
  // stream's tool events, a finished turn may have changed what pages show.
  const [unread, setUnread] = useState<ReadonlySet<string>>(new Set())
  const prevTabsRef = useRef<AssistantTab[] | null>(null)
  useEffect(() => {
    const prev = prevTabsRef.current
    prevTabsRef.current = tabsQuery.data ?? null
    if (!prev || !tabsQuery.data) return
    const finished = finishedTurns(prev, tabsQuery.data)
    if (finished.length === 0) return
    const st = stateRef.current
    const shown = st.draft || st.want ? null : (st.activeId ?? generalIdRef.current)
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

  const selectTab = useCallback(
    (id: string | null) => {
      commit(onSelect(stateRef.current, id))
      // Another client may have changed the chats since the last poll.
      void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, qc],
  )

  const pickItem = useCallback(
    async (item: AssistantItemRef, chatId: string | null) => {
      const step = onPick(stateRef.current, item, chatId)
      commit(step.state)
      if (step.lookup) await lookUp(step.lookup)
      // Another client may have changed the chats since the last poll.
      else void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, lookUp, qc],
  )

  const closeTab = useCallback(
    async (id: string) => {
      await closeAssistantConversation(id)
      commit(onClose(stateRef.current, id))
      await qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
    [commit, qc],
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

  // A request for the message box. General is the only tab that sends page
  // context, so a prefill always lands there; the box applies it once it is
  // mounted (the panel may be closed when this is set) and then clears it.
  const [prefill, setPrefill] = useState<AssistantPrefill | null>(null)
  const prefillSeq = useRef(0)
  const openWithPrefill = useCallback(
    (text: string) => {
      prefillSeq.current += 1
      setPrefill({ text, seq: prefillSeq.current })
      selectTab(null)
      setOpen(true)
    },
    [selectTab, setOpen],
  )
  const clearPrefill = useCallback((seq: number) => setPrefill((p) => (p?.seq === seq ? null : p)), [])

  const value = useMemo(
    () => ({ open, setOpen, toggle, available, extras, setExtras, tabs, tabState, selectTab, pickItem, listOpen, setListOpen, toggleList, closeTab, adoptDraft, unread, generalId, tabsError, retryTabs, prefill, openWithPrefill, clearPrefill }),
    [open, setOpen, toggle, available, extras, tabs, tabState, selectTab, pickItem, listOpen, toggleList, closeTab, adoptDraft, unread, generalId, tabsError, retryTabs, prefill, openWithPrefill, clearPrefill],
  )
  return <AssistantContext.Provider value={value}>{children}</AssistantContext.Provider>
}
