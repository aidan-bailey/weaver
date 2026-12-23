import { useState, useCallback, useRef, useMemo, useEffect, useLayoutEffect } from 'react'
import { useConfirmFeedback } from '@/hooks/useConfirmFeedback'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { ConfirmCheck } from '@/components/ui/ConfirmCheck'
import { useParams, useNavigate, useLocation, useSearchParams } from 'react-router-dom'
import { Trans, useTranslation } from 'react-i18next'
import {
  useWorkItem,
  useUpdateWorkItem,
  useDeleteWorkItem,
  useUploadAttachment,
  useAttachments,
  useSubItems,
  useCreateSubItemFromCheckbox,
  useWatchers,
} from '@/hooks/useWorkItems'
import { useMembers, useTypeWorkflows } from '@/hooks/useProjects'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { useProjectWorkflow, useProjectWorkflows } from '@/hooks/useWorkflows'
import { useMilestones } from '@/hooks/useMilestones'
import { Spinner } from '@/components/ui/Spinner'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { DetailSidebar } from '@/components/workitems/DetailSidebar'
import type { UpdateWorkItemInput } from '@/api/workitems'
import { localTimeFormatter } from '@/utils/localTime'
import { formatTransitionWarning, transitionActionWarnings } from '@/utils/transitionWarnings'
import { ParentBreadcrumb } from '@/components/workitems/ParentBreadcrumb'
import { ItemProblems } from '@/components/itemChecks/ItemProblems'
import { SubItemList } from '@/components/workitems/SubItemList'
import { CommentList } from '@/components/workitems/CommentList'
import { DescriptionWithInlineComments } from '@/components/workitems/DescriptionWithInlineComments'
import { ActivityTimeline } from '@/components/workitems/ActivityTimeline'
import { RelationList } from '@/components/workitems/RelationList'
import { BlockedBadge } from '@/components/workitems/BlockedBadge'
import { RepositoryList } from '@/components/workitems/RepositoryList'
import { ItemIssueList } from '@/components/issues/ItemIssueList'
import { ItemPullRequests } from '@/components/pullRequests/ItemPullRequests'
import { AttachmentList } from '@/components/workitems/AttachmentList'
import { TimeEntryList } from '@/components/workitems/TimeEntryList'
import { FilePreviewModal } from '@/components/workitems/FilePreviewModal'
import type { PreviewTarget } from '@/components/workitems/FilePreviewModal'
import { usePasteUpload } from '@/hooks/usePasteUpload'
import { useMentionAutocomplete } from '@/hooks/useMentionAutocomplete'
import { MentionSearchModal } from '@/components/ui/MentionSearchModal'
import { Tooltip } from '@/components/ui/Tooltip'
import { TypeBadge } from '@/components/workitems/TypeBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { CopyButton } from '@/components/ui/CopyButton'
import { SLAIndicator } from '@/components/SLAIndicator'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { useAuth } from '@/contexts/AuthContext'
import { useBrand } from '@/contexts/BrandContext'
import { Settings2, User, Calendar, CalendarPlus, History, Lock, Unlock, Globe, Target } from 'lucide-react'
import { InboxButton } from '@/components/workitems/InboxButton'
import { WatchButton } from '@/components/workitems/WatchButton'
import { WatcherList } from '@/components/workitems/WatcherList'
import { AgentAssignHint, AgentButton } from '@/components/agent/AgentButton'
import { ItemDocuments } from '@/components/agent/ItemDocuments'
import { useAgentDocuments } from '@/hooks/useAgentSession'
import { agentStartableBy } from '@/utils/agentSession'
import { useDockActions, useDockHalves } from '@/hooks/useDock'
import { dockItemFromPath } from '@/utils/agentDock'
import { useInboxItems } from '@/hooks/useInbox'
import { formatRelativeTime } from '@/utils/duration'
import { getLocalizedError } from '@/utils/apiError'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { UnsavedFormsProvider, UnsavedFormsTab, useUnsavedForms } from '@/contexts/UnsavedFormsContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useMediaQuery } from '@/hooks/useMediaQuery'
import { trackStickyHeaderHeight } from '@/utils/stickyHeader'

/** The text typed on an item and not saved yet. The title's and the description's fields are open while theirs is set. */
interface ItemEdits {
  title?: string
  description?: string
  comment?: string
  /** What the two fields opened with: text that somebody else changed meanwhile isn't typed text. */
  opened?: { title?: string; description?: string }
}
const NO_EDITS: ItemEdits = {}
const isTyped = (edits: ItemEdits, field: 'title' | 'description') =>
  edits[field] !== undefined && edits[field] !== edits.opened?.[field]

const TABS = ['comments', 'activity', 'relations', 'repositories', 'issues', 'pull-requests', 'documents', 'attachments', 'time', 'watchers'] as const
type Tab = (typeof TABS)[number]
const isTab = (tab: string | null): tab is Tab => (TABS as readonly (string | null)[]).includes(tab)

export function WorkItemDetailPage() {
  const { t, i18n } = useTranslation()
  const { projectKey, itemNumber: itemNumberParam } = useParams<{ projectKey: string; itemNumber: string }>()
  const navigate = useNavigate()
  const { p } = useNamespacePath()
  const itemNumber = Number(itemNumberParam)

  const { data: item, isLoading } = useWorkItem(projectKey ?? '', itemNumber)
  const { statuses, transitionsMap } = useProjectWorkflow(projectKey ?? '', item?.type)
  const { data: members } = useMembers(projectKey ?? '')
  const { data: typeWorkflows } = useTypeWorkflows(projectKey ?? '')
  const { data: allWorkflows } = useProjectWorkflows(projectKey ?? '')
  const { data: milestones } = useMilestones(projectKey ?? '')
  const { user } = useAuth()
  const { brandName } = useBrand()
  const updateMutation = useUpdateWorkItem(projectKey ?? '')
  const { reset: resetUpdate } = updateMutation
  // The title and the description save by themselves, so that a failure shows under the field it belongs to.
  const textMutation = useUpdateWorkItem(projectKey ?? '')
  const { reset: resetText } = textMutation
  // The failed transition actions of the last status change, with the item they belong to:
  // the page stays mounted when the route moves to another item, so they show only for that item.
  const [transitionState, setTransitionState] = useState<{ projectKey: string; itemNumber: number; messages: string[] } | null>(null)
  const transitionMessages =
    transitionState && transitionState.projectKey === (projectKey ?? '') && transitionState.itemNumber === itemNumber
      ? transitionState.messages
      : []
  const dismissTransitionMessages = useCallback(() => setTransitionState(null), [])
  // The status change waiting for the API, with the item it belongs to: a move that starts agent sessions holds
  // its response for a minute or more, and the sidebar shows the requested status until the item catches up.
  const [statusEdit, setStatusEdit] = useState<{ projectKey: string; itemNumber: number; status: string; type?: string; settled: boolean } | null>(null)
  const pendingStatusEdit =
    statusEdit && statusEdit.projectKey === (projectKey ?? '') && statusEdit.itemNumber === itemNumber &&
    !(statusEdit.settled && item?.status === statusEdit.status)
      ? { status: statusEdit.status, type: statusEdit.type }
      : undefined
  useEffect(() => {
    if (statusEdit?.settled && item && item.status === statusEdit.status) setStatusEdit(null)
  }, [statusEdit, item])
  /** A sidebar edit. A status change clears the shown warnings, and the actions it fails are added to them. */
  const updateFromSidebar = async (input: UpdateWorkItemInput) => {
    const target = { projectKey: projectKey ?? '', itemNumber }
    if (input.status !== undefined) {
      setTransitionState(null)
      setStatusEdit({ ...target, status: input.status, type: input.type, settled: false })
    }
    try {
      const data = await updateMutation.mutateAsync({ itemNumber, input })
      if (input.status !== undefined) {
        setStatusEdit((prev) => (prev && prev.projectKey === target.projectKey && prev.itemNumber === target.itemNumber ? { ...prev, settled: true } : prev))
      }
      const added = transitionActionWarnings(data.warnings).map((w) => formatTransitionWarning(w, t, localTimeFormatter(i18n.language)))
      if (added.length === 0) return
      setTransitionState((prev) => {
        const kept = prev && prev.projectKey === target.projectKey && prev.itemNumber === target.itemNumber ? prev.messages : []
        return { ...target, messages: [...kept, ...added] }
      })
    } catch {
      // The update error shows from the mutation's error state; the select goes back to the item's status.
      if (input.status !== undefined) {
        setStatusEdit((prev) => (prev && prev.projectKey === target.projectKey && prev.itemNumber === target.itemNumber ? null : prev))
      }
    }
  }
  const deleteMutation = useDeleteWorkItem(projectKey ?? '')
  const currentDisplayId = projectKey && itemNumber ? `${projectKey}-${itemNumber}` : ''
  const { data: subItemsData } = useSubItems(projectKey ?? '', itemNumber)
  const fromCheckboxMutation = useCreateSubItemFromCheckbox(projectKey ?? '', itemNumber)
  const { reset: resetFromCheckbox } = fromCheckboxMutation
  const [convertingTarget, setConvertingTarget] = useState<{ displayId: string; line: number } | null>(null)
  const handleConvertCheckbox = useCallback(
    (lineNumber: number, expectedLine: string) => {
      if (fromCheckboxMutation.isPending) return
      const targetDisplayId = currentDisplayId
      setConvertingTarget({ displayId: targetDisplayId, line: lineNumber })
      fromCheckboxMutation.mutate(
        { line_number: lineNumber, expected_line: expectedLine },
        {
          onSettled: () => {
            setConvertingTarget((prev) =>
              prev && prev.displayId === targetDisplayId && prev.line === lineNumber ? null : prev,
            )
          },
        },
      )
    },
    [fromCheckboxMutation, currentDisplayId],
  )

  useEffect(() => {
    resetFromCheckbox()
    resetUpdate()
    resetText()
  }, [currentDisplayId, resetFromCheckbox, resetUpdate, resetText])

  // Inbox: find if this work item is in the user's inbox
  const { data: inboxData } = useInboxItems(
    item ? { include_completed: true, work_item_id: item.id } : {}
  )
  const inboxItemId = useMemo(() => {
    if (!item || !inboxData?.items) return undefined
    return inboxData.items.find((i) => i.work_item_id === item.id)?.id
  }, [item, inboxData])

  // Watchers: check if current user is watching
  const { data: watcherData } = useWatchers(projectKey ?? '', itemNumber)
  const isWatching = useMemo(() => {
    if (!watcherData || !user) return false
    if (Array.isArray(watcherData)) {
      return watcherData.some((w) => w.user_id === user.id)
    }
    // ViewerWatcherResponse
    return !!(watcherData as { me: unknown }).me
  }, [watcherData, user])

  const currentUserRole = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canEdit = user?.global_role === 'admin' || (currentUserRole != null && currentUserRole !== 'viewer')
  const readOnly = !canEdit
  const dockHalves = useDockHalves()
  const { showAgent, showChat } = useDockActions()
  const location = useLocation()
  // The item's agent view in the dock: the page's item, read from the URL as the dock reads it.
  const showItemAgent = useCallback(() => showAgent(dockItemFromPath(location.pathname)), [showAgent, location.pathname])

  // Prefer the API-provided absolute URL (built from the instance's configured
  // base URL); fall back to the current origin when the API omits it.
  const itemUrl = item?.url || `${window.location.origin}${p(`/projects/${projectKey}/items/${itemNumber}`)}`
  const subItemsTotal = item?.sub_item_summary?.total ?? 0
  const subItemsCompleted = item?.sub_item_summary?.completed ?? 0

  const [searchParams, setSearchParams] = useSearchParams()
  const linkTab = searchParams.get('tab')
  const linkHighlight = searchParams.get('highlight')
  // ?tab=agent predates the dock: the Agents pages and the Feed link here with it, and it opens the item's agent view.
  const openDockFromLink = useRef(linkTab === 'agent')
  // ?tab=assistant is the Feed's Open chat link: it opens the dock on the item's chat.
  const openChatFromLink = useRef(linkTab === 'assistant')
  // &agent=<key> names whose chat on the item it opens (the Feed's link for a Designer's or Planner's chat).
  const chatAgentFromLink = useRef(searchParams.get('agent'))
  const [activeTab, setActiveTab] = useState<Tab>(isTab(linkTab) ? linkTab : 'comments')
  // The item's stored session documents, whether or not the loom integration is on: a closed session's copies remain.
  const { data: documentSessions, isSuccess: documentsLoaded, isError: documentsFailed } = useAgentDocuments(projectKey ?? '', itemNumber, {
    enabled: !!projectKey && itemNumber > 0,
    open: activeTab === 'documents',
  })
  const sessions = documentSessions ?? []
  // A list that loaded empty or failed to load hides the Documents tab, so a link to it falls back to the comments.
  const noDocuments = (documentsLoaded || documentsFailed) && sessions.length === 0
  useEffect(() => {
    if (noDocuments && activeTab === 'documents') setActiveTab('comments')
  }, [noDocuments, activeTab])
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('desc')
  // The page stays mounted when the route moves to another item, so typed text is kept by the item it was typed on:
  // it never shows on, or saves to, the next one, and it is still there on the way back.
  const itemPath = location.pathname
  const [edits, setEdits] = useState<Record<string, ItemEdits>>({})
  const itemEdits = edits[itemPath] ?? NO_EDITS
  const { title: titleDraft, description: descDraft, comment: commentDraft = '' } = itemEdits
  const setEdit = useCallback(
    (change: ItemEdits) => setEdits((all) => ({ ...all, [itemPath]: { ...all[itemPath], ...change } })),
    [itemPath],
  )
  const openField = useCallback(
    (field: 'title' | 'description', text: string) => setEdits((all) => {
      const before = all[itemPath] ?? NO_EDITS
      return { ...all, [itemPath]: { ...before, [field]: text, opened: { ...before.opened, [field]: text } } }
    }),
    [itemPath],
  )
  const setCommentDraft = useCallback((comment: string) => setEdit({ comment }), [setEdit])
  const setDescDraft = useCallback((description: string) => setEdit({ description }), [setEdit])
  const [commentEditDirty, setCommentEditDirty] = useState(false)
  const [showDelete, setShowDelete] = useState(false)
  const [showProperties, setShowProperties] = useState(false)
  const [draggingOver, setDraggingOver] = useState(false)
  const [copiedId, setCopiedId] = useState(false)
  const [highlightedAttachmentId, setHighlightedAttachmentId] = useState<string | null>(
    linkTab === 'attachments' ? linkHighlight : null
  )
  const [highlightedCommentId, setHighlightedCommentId] = useState<string | null>(
    linkTab === 'comments' ? linkHighlight : null
  )
  const [previewTarget, setPreviewTarget] = useState<PreviewTarget | null>(null)
  // Root comment id whose inline conversation thread is open in the description.
  const [openThreadRootId, setOpenThreadRootId] = useState<string | null>(null)

  // What was opened on the last item closes on the way to another one. The forms below keep their own state, so `key` remounts them.
  const [openedOn, setOpenedOn] = useState(itemPath)
  if (openedOn !== itemPath) {
    setOpenedOn(itemPath)
    // A field opened there and not typed in closes: on the way back it would hold the text of then.
    setEdits((all) => {
      const left = all[openedOn]
      if (!left) return all
      return { ...all, [openedOn]: { ...left, title: isTyped(left, 'title') ? left.title : undefined, description: isTyped(left, 'description') ? left.description : undefined } }
    })
    setOpenThreadRootId(null)
    setPreviewTarget(null)
    setShowProperties(false)
    setShowDelete(false)
  }

  // Update browser tab title with work item display ID. The app shell titles every other page, but no item's:
  // one that is loading or missing is named by its ID.
  const itemTitle = item?.title
  useEffect(() => {
    document.title = `${currentDisplayId}${itemTitle ? ` ${itemTitle}` : ''} - ${brandName}`
  }, [itemTitle, currentDisplayId, brandName])

  // A link's ?tab= and &highlight= also arrive on the page already open (a found comment of this item). They apply once
  // and leave the address, so that they never undo a tab chosen since.
  useEffect(() => {
    if (!linkTab) return
    if (isTab(linkTab)) setActiveTab(linkTab)
    if (linkTab === 'comments') setHighlightedCommentId(linkHighlight)
    if (linkTab === 'attachments') setHighlightedAttachmentId(linkHighlight)
    setSearchParams({}, { replace: true })
  }, [linkTab, linkHighlight, setSearchParams])

  // Opens the agent view once, the first time the dock has one (not while loom settings load, nor with loom off).
  useEffect(() => {
    if (!openDockFromLink.current || !dockHalves.agents) return
    openDockFromLink.current = false
    showItemAgent()
  }, [dockHalves.agents, showItemAgent])

  // Opens the item's chat once, the first time the dock has the assistant.
  useEffect(() => {
    if (!openChatFromLink.current || !dockHalves.assistant) return
    const dockItem = dockItemFromPath(location.pathname)
    if (!dockItem) return
    openChatFromLink.current = false
    showChat(dockItem, chatAgentFromLink.current ?? undefined)
  }, [dockHalves.assistant, showChat, location.pathname])

  const { confirmed: titleConfirmed, showConfirm: showTitleConfirm } = useConfirmFeedback()
  const { confirmed: descConfirmed, showConfirm: showDescConfirm } = useConfirmFeedback()

  // Build back URL — inbox, watchlist, milestone, or project items list
  const navState = location.state as { from?: string; backUrl?: string } | null
  const fromPage = navState?.from
  const backToListUrl = useMemo(() => {
    if (fromPage === 'inbox') return '/user/inbox'
    if (fromPage === 'watchlist') return '/user/watchlist'
    if (fromPage === 'milestone' && navState?.backUrl) return navState.backUrl
    const base = p(`/projects/${projectKey}/items`)
    const stored = sessionStorage.getItem(`weaver_listParams_${projectKey}`)
    return stored ? `${base}?${stored}` : base
  }, [projectKey, fromPage, navState?.backUrl, p])
  const backLabelKey = fromPage === 'inbox' ? 'workitems.backToInbox'
    : fromPage === 'watchlist' ? 'workitems.backToWatchlist'
    : fromPage === 'milestone' ? 'workitems.backToMilestone'
    : 'workitems.backToItems'
  useKeyboardShortcut({ key: '#' }, () => setShowDelete(true), canEdit)

  const shownPath = useRef(itemPath)
  shownPath.current = itemPath
  /** Saves an open field. It closes only once the save succeeds: a failed one keeps the text, with the reason under it. */
  const saveText = async (field: 'title' | 'description') => {
    const text = itemEdits[field]
    if (text === undefined || textMutation.isPending || (field === 'description' && descUploading)) return
    // Nothing typed, nothing to send: it would put back what somebody else has changed since.
    if (!isTyped(itemEdits, field)) return closeText(field)
    try {
      await textMutation.mutateAsync({ itemNumber, input: field === 'title' ? { title: text } : { description: text || null } })
    } catch {
      return // textError shows it.
    }
    setEdit({ [field]: undefined })
    if (shownPath.current !== itemPath) return
    if (field === 'title') showTitleConfirm()
    else showDescConfirm()
  }
  const closeText = (field: 'title' | 'description') => {
    if (textMutation.isPending) return
    setEdit({ [field]: undefined })
    resetText()
  }
  const textError = (field: 'title' | 'description') =>
    textMutation.isError && field in textMutation.variables.input && (
      <p role="alert" className="basis-full text-xs text-red-600 dark:text-red-400">
        {getLocalizedError(textMutation.error, t, 'workitems.detail.updateError')}
      </p>
    )

  // Navigation guard for an unsaved comment (a new one or an edit), title, description, or form inside the page
  const hasUnsavedComment = commentDraft.trim().length > 0 || commentEditDirty
  const hasUnsavedText = isTyped(itemEdits, 'title') || isTyped(itemEdits, 'description')
  const { hasUnsavedForm, reportForm } = useUnsavedForms()
  const hasUnsaved = hasUnsavedComment || hasUnsavedText || hasUnsavedForm
  // Only a comment has wording of its own.
  const discardsOther = hasUnsavedText || hasUnsavedForm
  const { guardRef, cancelCallbackRef, guardedNavigate, guardLinkClick, pendingPath, confirmNavigation, cancelNavigation } = useNavigationGuard()

  // A layout effect, so that a link clicked right after a keystroke asks too.
  useLayoutEffect(() => {
    guardRef.current = () => hasUnsaved
    // Another form asked too: the reader stays where that one is.
    cancelCallbackRef.current = hasUnsavedComment && !discardsOther ? () => setActiveTab('comments') : null
    return () => {
      guardRef.current = null
      cancelCallbackRef.current = null
    }
  }, [hasUnsaved, hasUnsavedComment, discardsOther, guardRef, cancelCallbackRef])

  // Text counts as unsaved until its save has succeeded. When that happens under the question, there is nothing left to ask.
  useEffect(() => {
    if (pendingPath && !hasUnsaved) confirmNavigation()
  }, [pendingPath, hasUnsaved, confirmNavigation])

  // Browser refresh/tab close warning
  useEffect(() => {
    if (!hasUnsaved) return
    const handler = (e: BeforeUnloadEvent) => { e.preventDefault() }
    window.addEventListener('beforeunload', handler)
    return () => window.removeEventListener('beforeunload', handler)
  }, [hasUnsaved])
  const dragCounter = useRef(0)

  // Reset drag overlay on any drop, even when stopPropagation prevents bubbling
  // (e.g. drops on textarea handled by usePasteUpload)
  useEffect(() => {
    const handler = () => {
      dragCounter.current = 0
      setDraggingOver(false)
    }
    document.addEventListener('drop', handler, true) // capture phase
    return () => document.removeEventListener('drop', handler, true)
  }, [])

  const uploadMut = useUploadAttachment(projectKey ?? '', itemNumber)
  const { data: allAttachments } = useAttachments(projectKey ?? '', itemNumber)

  const handleImageClick = useCallback((src: string) => {
    // Try to resolve attachment filename from the URL (e.g. /api/v1/projects/X/items/N/attachments/{id})
    const parts = src.split('/')
    const attIdx = parts.indexOf('attachments')
    const attId = attIdx >= 0 ? parts[attIdx + 1] : undefined
    const match = attId ? allAttachments?.find((a) => a.id === attId) : undefined
    setPreviewTarget({ kind: 'image', src, label: match?.filename, comment: match?.comment || undefined })
  }, [allAttachments])

  const handleAttachmentLinkClick = useCallback((_href: string, attachmentId: string) => {
    const match = allAttachments?.find((a) => a.id === attachmentId)
    if (match) {
      setPreviewTarget({ kind: 'attachment', attachment: match, projectKey: projectKey ?? '', itemNumber })
    }
  }, [allAttachments, projectKey, itemNumber])

  const handlePageDragEnter = useCallback((e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    dragCounter.current++
    setDraggingOver(true)
  }, [])

  const handlePageDragLeave = useCallback((e: React.DragEvent) => {
    e.preventDefault()
    dragCounter.current--
    if (dragCounter.current <= 0) {
      dragCounter.current = 0
      setDraggingOver(false)
    }
  }, [])

  const handlePageDragOver = useCallback((e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'copy'
  }, [])

  const handlePageDrop = useCallback(async (e: React.DragEvent) => {
    e.preventDefault()
    dragCounter.current = 0
    setDraggingOver(false)
    const files = e.dataTransfer?.files
    if (!files?.length) return
    for (const file of files) {
      uploadMut.mutate({ file }, {
        onSuccess: (attachment) => {
          setActiveTab('attachments')
          setHighlightedAttachmentId(attachment.id)
        },
      })
    }
  }, [uploadMut])

  const startEditingDescription = useCallback(() => {
    if (!item) return
    resetFromCheckbox()
    openField('description', item.description ?? '')
  }, [item, resetFromCheckbox, openField])

  const { handlePaste: handleDescPaste, handleDrop: handleDescDrop, handleDragOver: handleDescDragOver, uploading: descUploading } = usePasteUpload({
    projectKey: projectKey ?? '',
    itemNumber,
    // An upload can finish after the field has closed, or on the way to another item: it opens nothing.
    onTextChange: (updater) => setEdits((all) => {
      const description = all[itemPath]?.description
      return description === undefined ? all : { ...all, [itemPath]: { ...all[itemPath], description: updater(description) } }
    }),
  })

  const canHover = useMediaQuery('(hover: hover)')
  const descTextareaRef = useRef<HTMLTextAreaElement>(null)
  const descMention = useMentionAutocomplete({
    value: descDraft ?? '',
    onValueChange: setDescDraft,
    textareaRef: descTextareaRef,
  })

  if (isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner size="lg" />
      </div>
    )
  }

  if (!item) {
    return <p className="text-red-600">{t('workitems.notFound')}</p>
  }

  const allowed = transitionsMap?.[item.status]?.map((tr) => tr.to_status) ?? []
  const assignee = members?.find((m) => m.user_id === item.assignee_id)
  const assigneeName = assignee?.display_name ?? t('userPicker.unassigned')

  const tabs: { key: Tab; label: string }[] = [
    { key: 'comments', label: t('tabs.comments') },
    { key: 'activity', label: t('tabs.activity') },
    { key: 'time', label: t('tabs.time') },
    { key: 'relations', label: t('tabs.relations') },
    { key: 'repositories', label: t('tabs.repositories') },
    { key: 'issues', label: t('tabs.issues') },
    { key: 'pull-requests', label: t('tabs.pullRequests') },
    ...(sessions.length > 0 ? [{ key: 'documents' as const, label: t('tabs.documents') }] : []),
    { key: 'attachments', label: t('tabs.attachments') },
    { key: 'watchers', label: t('watchers.watchersTab') },
  ]

  return (
    <UnsavedFormsProvider value={reportForm}>
    <div
      className="space-y-4 relative overflow-x-clip"
      // The page's own links (a relation, a sub-item, the parent) ask first too.
      onClickCapture={guardLinkClick}
      onDragEnter={readOnly ? undefined : handlePageDragEnter}
      onDragLeave={readOnly ? undefined : handlePageDragLeave}
      onDragOver={readOnly ? undefined : handlePageDragOver}
      onDrop={readOnly ? undefined : handlePageDrop}
    >
      {draggingOver && (
        <div className="fixed inset-0 z-50 bg-indigo-500/10 border-2 border-dashed border-indigo-400 flex items-center justify-center pointer-events-none">
          <span className="text-lg font-medium text-indigo-600 dark:text-indigo-400 bg-white dark:bg-gray-900 px-6 py-3 rounded-lg shadow-lg">
            {t('workitems.dropToAttach')}
          </span>
        </div>
      )}

      <div key={itemPath} className="flex gap-6">
        {/* Left column */}
        <div className="flex-1 min-w-0 space-y-6">
          {/* Header: pinned from lg up while the content below scrolls under it */}
          <div ref={trackStickyHeaderHeight} className="lg:sticky-page-header [--page-header-gap:1.5rem]">
            {/* Back link + mobile properties button */}
            <div className="flex items-center gap-2 mb-4">
              <button
                className="min-w-0 truncate text-sm text-gray-400 hover:text-gray-600 dark:hover:text-gray-300"
                onClick={() => guardedNavigate(backToListUrl)}
              >
                &larr; {t(backLabelKey)}
              </button>
              <span className="lg:hidden ml-auto flex shrink-0 items-center gap-1">
                {/* The assign hint is a sentence: it has a line of its own below this row. */}
                {item && <AgentButton projectKey={projectKey ?? ''} itemNumber={itemNumber} displayId={currentDisplayId} canStart={canEdit} isAssignee={agentStartableBy(item?.assignee_id, user?.id)} assignHint={false} onOpen={showItemAgent} />}
                {item && <InboxButton workItemId={item.id} inboxItemId={inboxItemId} className="p-1.5" />}
                {item && <WatchButton projectKey={projectKey ?? ''} itemNumber={itemNumber} isWatching={isWatching} className="p-1.5" />}
                <button
                  onClick={() => setShowProperties(true)}
                  className="p-1.5 rounded-md text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-800"
                  aria-label={t('workitems.detail.properties')}
                >
                  <Settings2 className="h-5 w-5" />
                </button>
              </span>
            </div>
            {item && (
              <AgentAssignHint projectKey={projectKey ?? ''} itemNumber={itemNumber} canStart={canEdit} isAssignee={agentStartableBy(item?.assignee_id, user?.id)} className="lg:hidden -mt-2 mb-3" />
            )}

            {item.parent && (
              <ParentBreadcrumb
                parent={item.parent}
                projectKey={projectKey ?? ''}
                itemNumber={itemNumber}
                readOnly={readOnly}
              />
            )}
            <div className="flex items-center gap-2 mb-1 group/header flex-wrap">
              <Tooltip content={copiedId ? t('common.copied') : t('common.clickToCopy')}>
                <button
                  type="button"
                  // Green while it says "Copied!": a tap opens no tooltip, so on a phone the colour is the answer.
                  className={`text-base font-bold lg:font-semibold font-mono cursor-pointer transition-colors ${copiedId ? 'text-green-600 dark:text-green-400' : 'text-gray-600 lg:text-gray-500 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-200'}`}
                  onClick={async (e) => {
                    e.stopPropagation()
                    try {
                      await navigator.clipboard.writeText(item.display_id)
                    } catch {
                      const ta = document.createElement('textarea')
                      ta.value = item.display_id
                      ta.style.position = 'fixed'
                      ta.style.opacity = '0'
                      document.body.appendChild(ta)
                      ta.select()
                      document.execCommand('copy')
                      document.body.removeChild(ta)
                    }
                    setCopiedId(true)
                    setTimeout(() => setCopiedId(false), 2000)
                  }}
                >
                  {item.display_id}
                </button>
              </Tooltip>
              <TypeBadge type={item.type} />
              <StatusBadge status={item.status} statuses={statuses} />
              <PriorityBadge priority={item.priority} />
              <BlockedBadge summary={item.blocker_summary} />
              <span className="hidden lg:inline-flex">
                <Tooltip content={t('workitems.form.assignee')}>
                  <span className="inline-flex items-center gap-1 text-xs text-gray-400 dark:text-gray-500">
                    <AgentAvatar name={assigneeName} user={assignee} fallback={<User className="h-3.5 w-3.5" />} />
                    <UserName name={assigneeName} user={assignee} />
                  </span>
                </Tooltip>
              </span>
              {item.due_date && (
                <span className="hidden lg:inline-flex items-center gap-1 text-xs text-gray-400 dark:text-gray-500">
                  <Calendar className="h-3.5 w-3.5" />
                  {item.due_date}
                </span>
              )}
              <span className="hidden lg:inline-flex">
                <Tooltip content={t(`workitems.visibilities.${item.visibility}.description`)}>
                  <span className={`inline-flex items-center gap-1 text-xs ${
                    item.visibility === 'portal' ? 'text-yellow-500 dark:text-yellow-400' :
                    item.visibility === 'public' ? 'text-red-500 dark:text-red-400' :
                    'text-gray-400 dark:text-gray-500'
                  }`}>
                    {item.visibility === 'internal' && <Lock className="h-3.5 w-3.5" />}
                    {item.visibility === 'portal' && <Unlock className="h-3.5 w-3.5" />}
                    {item.visibility === 'public' && <Globe className="h-3.5 w-3.5" />}
                    {t(`workitems.visibilities.${item.visibility}`)}
                  </span>
                </Tooltip>
              </span>
              <span className="hidden lg:inline-flex"><SLAIndicator sla={item.sla} /></span>
              <CopyButton
                text={[
                  '---',
                  `id: ${item.display_id}`,
                  `title: ${item.title}`,
                  `type: ${item.type}`,
                  `status: ${item.status}`,
                  `assignee: ${item.assignee_id ? (members?.find(m => m.user_id === item.assignee_id)?.display_name ?? '') : ''}`,
                  `link: ${itemUrl}`,
                  '---',
                  '',
                  `# ${item.display_id} - ${item.title}`,
                  '',
                  item.description ?? '',
                ].join('\n')}
                tooltip={t('common.copyAsMarkdown')}
                className=""
              />
              <span className="hidden lg:inline-flex items-center gap-1">
                <AgentButton projectKey={projectKey ?? ''} itemNumber={itemNumber} displayId={currentDisplayId} canStart={canEdit} isAssignee={agentStartableBy(item?.assignee_id, user?.id)} onOpen={showItemAgent} />
                <InboxButton workItemId={item.id} inboxItemId={inboxItemId} className="p-1" />
                <WatchButton projectKey={projectKey ?? ''} itemNumber={itemNumber} isWatching={isWatching} className="p-1" />
              </span>
              {subItemsTotal > 0 && (
                <button
                  type="button"
                  onClick={() => document.getElementById('sub-items-section')?.scrollIntoView({ behavior: 'smooth' })}
                  className="hidden lg:inline-flex items-center gap-2 ml-auto hover:opacity-80 transition-opacity cursor-pointer"
                >
                  <span className="text-xs text-gray-400 dark:text-gray-500">
                    {t('relations.childrenProgress', { completed: subItemsCompleted, total: subItemsTotal })}
                  </span>
                  <span className="inline-block w-24 h-1.5 rounded-full bg-gray-200 dark:bg-gray-700 overflow-hidden">
                    <span
                      className="block h-full rounded-full bg-green-500 dark:bg-green-400 transition-all duration-300"
                      style={{ width: `${(subItemsCompleted / subItemsTotal) * 100}%` }}
                    />
                  </span>
                </button>
              )}
            </div>

            {/* Mobile metadata line */}
            <ScrollableRow className="lg:hidden mb-2" contentClassName="gap-3 text-xs text-gray-400 dark:text-gray-500">
              <span className="inline-flex items-center gap-1 shrink-0">
                <AgentAvatar name={assigneeName} user={assignee} fallback={<User className="h-3.5 w-3.5" />} />
                <UserName name={assigneeName} user={assignee} />
              </span>
              {item.milestone_id && (
                <span className="inline-flex items-center gap-1 shrink-0">
                  <Target className="h-3.5 w-3.5" />
                  {milestones?.find(m => m.id === item.milestone_id)?.name ?? ''}
                </span>
              )}
              <span className="inline-flex items-center gap-1 shrink-0">
                <CalendarPlus className="h-3.5 w-3.5" />
                {formatRelativeTime(item.created_at)}
              </span>
              <span className="inline-flex items-center gap-1 shrink-0">
                <History className="h-3.5 w-3.5" />
                {formatRelativeTime(item.updated_at)}
              </span>
              {item.sla && <SLAIndicator sla={item.sla} />}
              {subItemsTotal > 0 && (
                <button
                  type="button"
                  onClick={() => document.getElementById('sub-items-section')?.scrollIntoView({ behavior: 'smooth' })}
                  className="inline-flex items-center gap-2 shrink-0 hover:opacity-80 transition-opacity cursor-pointer"
                >
                  <span>{t('relations.childrenProgress', { completed: subItemsCompleted, total: subItemsTotal })}</span>
                  <span className="inline-block w-16 h-1.5 rounded-full bg-gray-200 dark:bg-gray-700 overflow-hidden">
                    <span
                      className="block h-full rounded-full bg-green-500 dark:bg-green-400"
                      style={{ width: `${(subItemsCompleted / subItemsTotal) * 100}%` }}
                    />
                  </span>
                </button>
              )}
            </ScrollableRow>

            {/* Title */}
            {!readOnly && titleDraft !== undefined ? (
              <div className="flex flex-wrap gap-2 items-center">
                {/* Where the column is narrow the field has the row to itself, and its buttons go below it together. */}
                <input
                  aria-label={t('activity.fields.title')}
                  className="text-xl font-semibold text-gray-900 dark:text-gray-100 border-b border-indigo-500 outline-none min-w-0 grow basis-80 bg-transparent"
                  value={titleDraft}
                  readOnly={textMutation.isPending}
                  onChange={(e) => setEdit({ title: e.target.value })}
                  onKeyDown={(e) => {
                    if (e.nativeEvent.isComposing) return
                    if (e.key === 'Enter') void saveText('title')
                    if (e.key === 'Escape') closeText('title')
                  }}
                  autoFocus
                />
                <div className="flex shrink-0 gap-2">
                  <Button size="sm" disabled={textMutation.isPending} onClick={() => void saveText('title')}>{t('common.save')}</Button>
                  <Button size="sm" variant="ghost" disabled={textMutation.isPending} onClick={() => closeText('title')}>{t('common.cancel')}</Button>
                </div>
                {textError('title')}
              </div>
            ) : (
              <div className="flex items-center gap-2">
                <h1
                  className={`text-xl font-semibold text-gray-900 dark:text-gray-100 rounded px-1 -mx-1 ${readOnly ? '' : 'cursor-pointer border border-transparent hover:border-gray-300 dark:hover:border-gray-600'}`}
                  onClick={readOnly ? undefined : () => openField('title', item.title)}
                >
                  {item.title}
                </h1>
                <ConfirmCheck visible={titleConfirmed} />
              </div>
            )}
          </div>

          {/* Content: scrolls under the header, and jumps to it land below it */}
          <div className="space-y-6 below-sticky-header">
            {/* Description */}
            <div className="group/desc">
              <div className="flex items-center gap-1 mb-1">
                <h3
                  className="text-sm font-medium text-gray-500 dark:text-gray-400 select-none"
                  onDoubleClick={readOnly ? undefined : startEditingDescription}
                >{t('workitems.detail.description')}</h3>
                <ConfirmCheck visible={descConfirmed} />
                {!readOnly && descDraft === undefined && (
                  <button
                    className="group/edit relative inline-flex items-center justify-center w-7 h-7 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:text-gray-500 dark:hover:text-gray-300 dark:hover:bg-gray-700 transition-colors can-hover:opacity-0 group-hover/desc:opacity-100"
                    onClick={startEditingDescription}
                  >
                    <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                      <path strokeLinecap="round" strokeLinejoin="round" d="M11.5 2.5a1.5 1.5 0 012.121 2.121L6.5 11.743l-2.5.757.757-2.5L11.5 2.5z" />
                    </svg>
                    <span className="pointer-events-none absolute z-30 bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/edit:opacity-100 transition-opacity">
                      {t('common.edit')}
                    </span>
                  </button>
                )}
                {descDraft === undefined && item.description && (
                  <CopyButton text={item.description} className="can-hover:opacity-0 group-hover/desc:opacity-100" />
                )}
                {!readOnly && descDraft === undefined && (
                  <span className="ml-auto text-xs text-gray-400 dark:text-gray-500 opacity-0 group-hover/desc:opacity-100 transition-opacity select-none pointer-events-none">
                    {t('workitems.detail.descriptionEditHint')}
                  </span>
                )}
              </div>
              {!readOnly && descDraft !== undefined ? (
                <div className="space-y-2">
                  <textarea
                    ref={descTextareaRef}
                    // Grows with the text up to most of the window; rows is for a browser without field-sizing.
                    className="block w-full field-sizing-content min-h-40 max-h-[60dvh] overscroll-contain rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm"
                    rows={6}
                    value={descDraft}
                    readOnly={textMutation.isPending}
                    onChange={(e) => setDescDraft(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing) return
                      descMention.onMentionKeyDown(e)
                      if (e.defaultPrevented) return
                      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                        e.preventDefault()
                        void saveText('description')
                      }
                      if (e.key === 'Escape') closeText('description')
                    }}
                    onPaste={handleDescPaste}
                    onDrop={handleDescDrop}
                    onDragOver={handleDescDragOver}
                    autoFocus
                  />
                  <div className="flex gap-2">
                    <Button size="sm" disabled={textMutation.isPending || descUploading} onClick={() => void saveText('description')}>{t('common.save')}</Button>
                    <Button size="sm" variant="ghost" disabled={textMutation.isPending} onClick={() => closeText('description')}>{t('common.cancel')}</Button>
                  </div>
                  {textError('description')}
                </div>
              ) : (
                <div
                  className="relative group/descbody border border-transparent sm:hover:border-gray-300 sm:dark:hover:border-gray-600 rounded py-2 sm:px-2 min-h-[2rem]"
                  onDoubleClick={readOnly ? undefined : startEditingDescription}
                >
                  {item.description ? (
                    <DescriptionWithInlineComments
                      projectKey={projectKey ?? ''}
                      itemNumber={itemNumber}
                      description={item.description}
                      readOnly={readOnly}
                      onImageClick={handleImageClick}
                      onAttachmentLinkClick={handleAttachmentLinkClick}
                      openThreadRootId={openThreadRootId}
                      onOpenThread={setOpenThreadRootId}
                      subItems={subItemsData?.data}
                      onConvertCheckbox={handleConvertCheckbox}
                      convertingLine={convertingTarget?.displayId === currentDisplayId ? convertingTarget.line : null}
                      convertError={
                        fromCheckboxMutation.isError
                          ? getLocalizedError(fromCheckboxMutation.error, t, 'workitems.detail.updateError')
                          : null
                      }
                    />
                  ) : !readOnly && !canHover ? (
                    <button type="button" className="block w-full -my-1 py-1 text-sm text-start text-gray-400 dark:text-gray-500 italic" onClick={startEditingDescription}>{t('portal.noDescription')}</button>
                  ) : (
                    <span className="text-sm text-gray-400 dark:text-gray-500 italic">{t(readOnly ? 'agentWorkspace.noDescription' : 'workitems.detail.noDescription')}</span>
                  )}
                </div>
              )}
            </div>

            {/* Sub-items */}
            <SubItemList
              projectKey={projectKey ?? ''}
              itemNumber={itemNumber}
              parentPriority={item.priority}
              readOnly={readOnly}
              summary={item.sub_item_summary}
            />

            {/* Possible problems */}
            <ItemProblems projectKey={projectKey ?? ''} itemNumber={itemNumber} readOnly={readOnly} />

            {/* Tabs */}
            <div>
              <div className="border-b border-gray-200 dark:border-gray-700 mb-4 flex items-center justify-between gap-4">
                {/* -mt-2 takes back the tabs' top padding, which puts the row's arrows level with the labels. */}
                <nav className="min-w-0 flex-1 -mt-2">
                  {/* The Documents tab joins once its list has loaded, so the count is part of what brings the current tab into view. */}
                  <ScrollableRow contentClassName="!gap-4" gradientFrom="from-gray-50 dark:from-gray-900" revealCurrentOn={`${activeTab}:${tabs.length}`}>
                    {tabs.map((tab) => (
                      <button
                        key={tab.key}
                        aria-current={activeTab === tab.key ? 'page' : undefined}
                        className={`shrink-0 py-2 text-sm font-medium border-b-2 whitespace-nowrap ${
                          activeTab === tab.key
                            ? 'border-indigo-500 text-indigo-600 dark:text-indigo-400'
                            : 'border-transparent text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-300'
                        }`}
                        onClick={() => setActiveTab(tab.key)}
                      >
                        {tab.label}
                      </button>
                    ))}
                  </ScrollableRow>
                </nav>
                {(activeTab === 'comments' || activeTab === 'activity' || activeTab === 'attachments' || activeTab === 'time') && (
                  <Tooltip className="relative inline-flex shrink-0" content={sortOrder === 'desc' ? t('common.showingNewestFirst') : t('common.showingOldestFirst')}>
                    <button
                      aria-label={sortOrder === 'desc' ? t('common.showingNewestFirst') : t('common.showingOldestFirst')}
                      className="whitespace-nowrap text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 pb-2 pl-3 -ml-3 lg:pl-0 lg:ml-0 flex items-center gap-1"
                      onClick={() => setSortOrder((s) => (s === 'desc' ? 'asc' : 'desc'))}
                    >
                    <span className="text-base lg:text-xs">{sortOrder === 'desc' ? '\u2193' : '\u2191'}</span>
                    <span className="hidden lg:inline">{sortOrder === 'desc' ? t('common.newestFirst') : t('common.oldestFirst')}</span>
                    </button>
                  </Tooltip>
                )}
              </div>

              <UnsavedFormsTab active={activeTab === 'comments'} keep={hasUnsavedComment}>
                <CommentList projectKey={projectKey ?? ''} itemNumber={itemNumber} sortOrder={sortOrder} highlightedCommentId={highlightedCommentId} onHighlightClear={() => setHighlightedCommentId(null)} onImageClick={handleImageClick} onAttachmentLinkClick={handleAttachmentLinkClick} draft={commentDraft} onDraftChange={setCommentDraft} onEditDirtyChange={setCommentEditDirty} readOnly={readOnly} itemVisibility={item?.visibility} onViewInline={setOpenThreadRootId} />
              </UnsavedFormsTab>
              {activeTab === 'activity' && <ActivityTimeline projectKey={projectKey ?? ''} itemNumber={itemNumber} sortOrder={sortOrder} onAttachmentClick={(id) => { setActiveTab('attachments'); setHighlightedAttachmentId(id) }} onCommentClick={(id) => { setActiveTab('comments'); setHighlightedCommentId(id) }} />}
              {activeTab === 'relations' && <RelationList projectKey={projectKey ?? ''} itemNumber={itemNumber} readOnly={readOnly} />}
              {activeTab === 'repositories' && <RepositoryList projectKey={projectKey ?? ''} itemNumber={itemNumber} readOnly={readOnly} />}
              {activeTab === 'issues' && <ItemIssueList key={currentDisplayId} projectKey={projectKey ?? ''} itemNumber={itemNumber} readOnly={readOnly} />}
              {activeTab === 'pull-requests' && <ItemPullRequests projectKey={projectKey ?? ''} itemNumber={itemNumber} itemTitle={item?.title ?? ''} readOnly={readOnly} />}
              {activeTab === 'documents' && <ItemDocuments projectKey={projectKey ?? ''} itemNumber={itemNumber} sessions={sessions} />}
              <UnsavedFormsTab active={activeTab === 'attachments'}>
                <AttachmentList projectKey={projectKey ?? ''} itemNumber={itemNumber} sortOrder={sortOrder} highlightedAttachmentId={highlightedAttachmentId} onHighlightClear={() => setHighlightedAttachmentId(null)} onPreview={(a) => setPreviewTarget({ kind: 'attachment', attachment: a, projectKey: projectKey ?? '', itemNumber })} readOnly={readOnly} />
              </UnsavedFormsTab>
              <UnsavedFormsTab active={activeTab === 'time'}>
                <TimeEntryList projectKey={projectKey ?? ''} itemNumber={itemNumber} sortOrder={sortOrder} readOnly={readOnly} />
              </UnsavedFormsTab>
              {activeTab === 'watchers' && <WatcherList projectKey={projectKey ?? ''} itemNumber={itemNumber} members={members ?? []} currentUserRole={currentUserRole} />}
            </div>
          </div>
        </div>

        {/* Right sidebar (desktop only): pinned below the top bar and capped to
            the window, scrolling inside when taller. w-54 with -ml-1 p-1 keeps
            the fields 208px wide from where they started, with room for focus
            rings inside the scroll container; no right margin, since the root
            clips anything past its right edge (the scrollbar). */}
        <aside
          aria-label={t('workitems.detail.properties')}
          className="hidden lg:block sticky-below-header shrink-0 w-54 -ml-1 p-1 max-h-(--app-fill-h) overflow-y-auto overscroll-contain"
        >
          <DetailSidebar
            item={item}
            projectKey={projectKey ?? ''}
            itemNumber={itemNumber}
            statuses={statuses}
            allowedTransitions={allowed}
            members={members ?? []}
            milestones={milestones}
            typeWorkflows={typeWorkflows}
            allWorkflows={allWorkflows}
            onUpdate={updateFromSidebar}
            pendingStatusEdit={pendingStatusEdit}
            onDelete={() => setShowDelete(true)}
            readOnly={readOnly}
            transitionMessages={transitionMessages}
            onDismissTransitionMessages={dismissTransitionMessages}
            updateError={updateMutation.isError}
            updateErrorMessage={updateMutation.isError ? getLocalizedError(updateMutation.error, t, 'workitems.detail.updateError') : undefined}
          />
        </aside>
      </div>

      <MentionSearchModal
        open={descMention.mentionModalOpen}
        position={descMention.dropdownPosition}
        onClose={descMention.onMentionClose}
        onSelect={descMention.onMentionSelect}
        project={{ key: projectKey ?? '' }}
      />

      {/* Mobile properties modal */}
      <Modal open={showProperties} onClose={() => setShowProperties(false)} title={t('workitems.detail.properties')}>
        <DetailSidebar
          inDialog
          item={item}
          projectKey={projectKey ?? ''}
          itemNumber={itemNumber}
          statuses={statuses}
          allowedTransitions={allowed}
          members={members ?? []}
          milestones={milestones}
          typeWorkflows={typeWorkflows}
          allWorkflows={allWorkflows}
          onUpdate={updateFromSidebar}
          pendingStatusEdit={pendingStatusEdit}
          onDelete={() => { setShowProperties(false); setShowDelete(true) }}
          readOnly={readOnly}
          transitionMessages={transitionMessages}
          onDismissTransitionMessages={dismissTransitionMessages}
          updateError={updateMutation.isError}
          updateErrorMessage={updateMutation.isError ? getLocalizedError(updateMutation.error, t, 'workitems.detail.updateError') : undefined}
        />
      </Modal>

      {/* Delete confirmation */}
      <Modal open={showDelete} onClose={() => setShowDelete(false)} title={t('workitems.detail.deleteTitle')}>
        <form onSubmit={(e) => {
          e.preventDefault()
          deleteMutation.mutate(itemNumber, {
            onSuccess: () => navigate(backToListUrl),
          })
        }}>
          <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
            <Trans i18nKey="workitems.detail.deleteConfirmBody" values={{ displayId: item.display_id }} components={{ bold: <strong /> }} />
          </p>
          <div className="flex justify-end gap-3">
            <Button type="button" variant="secondary" onClick={() => setShowDelete(false)}>{t('common.cancel')}</Button>
            <Button
              type="submit"
              variant="danger"
              autoFocus
              disabled={deleteMutation.isPending}
            >
              {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Unsaved text warning */}
      <Modal open={!!pendingPath} onClose={cancelNavigation} title={t(discardsOther ? 'common.discard.title' : 'comments.unsavedTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t(discardsOther ? 'common.discard.body' : 'comments.unsavedBody')}
        </p>
        <div className="flex justify-end gap-3">
          <Button variant="secondary" onClick={cancelNavigation}>
            {t('comments.keepEditing')}
          </Button>
          <Button variant="danger" onClick={() => { setEdits((all) => ({ ...all, [itemPath]: NO_EDITS })); confirmNavigation() }}>
            {t('comments.discard')}
          </Button>
        </div>
      </Modal>

      {/* File preview */}
      <FilePreviewModal target={previewTarget} onClose={() => setPreviewTarget(null)} />
    </div>
    </UnsavedFormsProvider>
  )
}
