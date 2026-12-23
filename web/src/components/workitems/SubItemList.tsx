import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import {
  ChevronDown,
  ChevronRight,
  GripVertical,
  Link2,
  ListTree,
  Plus,
  User,
  X,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { unifiedSearch } from '@/api/search'
import type { SubItemDetail, SubItemSummary } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { BlockedBadge } from '@/components/workitems/BlockedBadge'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useUnsavedForm } from '@/contexts/UnsavedFormsContext'
import { useDebounce } from '@/hooks/useDebounce'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { usePreference } from '@/hooks/usePreferences'
import { useProjects } from '@/hooks/useProjects'
import {
  useCreateSubItem,
  useLinkSubItem,
  useReorderSubItems,
  useSubItems,
  useUnlinkSubItem,
} from '@/hooks/useWorkItems'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { middleClickProps, openInNewWindow } from '@/utils/middleClick'
import { linkableWorkItems } from '@/utils/workItemSearch'

const TYPES = ['task', 'ticket', 'bug', 'feedback', 'epic'] as const
const DISPLAY_ID_RE = /^[A-Z][A-Z0-9_]*-\d+$/i

interface SubItemListProps {
  projectKey: string
  itemNumber: number
  parentPriority?: string
  readOnly?: boolean
  summary?: SubItemSummary | null
}

function getErrorParentParam(err: unknown): string | undefined {
  if (!isAxiosError<{ error?: { params?: Record<string, string> } }>(err)) return undefined
  return err.response?.data?.error?.params?.parent
}

function buildSyntheticStatuses(status: string, category: string): WorkflowStatus[] {
  return [
    {
      id: status,
      name: status,
      display_name: status,
      category: (category as WorkflowStatus['category']) || 'todo',
      position: 0,
      color: null,
    },
  ]
}

export function SubItemList({
  projectKey,
  itemNumber,
  parentPriority,
  readOnly = false,
  summary,
}: SubItemListProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { user } = useAuth()
  const { activeNamespace } = useNamespaceContext()
  const { data: projects } = useProjects()
  const { data: strikethroughPref } = usePreference<boolean>('strikethrough_completed')
  const strikethroughEnabled = strikethroughPref ?? true

  const { data: subItemsData, isLoading } = useSubItems(projectKey, itemNumber)
  const createMutation = useCreateSubItem(projectKey, itemNumber)
  const linkMutation = useLinkSubItem(projectKey, itemNumber)
  const reorderMutation = useReorderSubItems(projectKey, itemNumber)
  const unlinkMutation = useUnlinkSubItem(projectKey, itemNumber)

  const items = useMemo(() => subItemsData?.data ?? [], [subItemsData?.data])
  const total = subItemsData?.meta?.total ?? summary?.total ?? 0
  const completed = subItemsData?.meta?.completed ?? summary?.completed ?? 0

  const [userExpanded, setUserExpanded] = useState<boolean | null>(null)
  const expanded = userExpanded ?? total > 0

  // Inline create form state
  const [showCreateForm, setShowCreateForm] = useState(false)
  const [createTitle, setCreateTitle] = useState('')
  const [createType, setCreateType] = useState('task')
  const [createProjectKey, setCreateProjectKey] = useState(projectKey)
  const createInputRef = useRef<HTMLInputElement>(null)
  useUnsavedForm(showCreateForm && createTitle.trim() !== '')

  // Link existing form state
  const [showLinkForm, setShowLinkForm] = useState(false)
  const [linkQuery, setLinkQuery] = useState('')
  const [linkDropdownOpen, setLinkDropdownOpen] = useState(false)
  const [linkHighlightIndex, setLinkHighlightIndex] = useState(-1)
  const linkContainerRef = useRef<HTMLDivElement>(null)
  const linkInputRef = useRef<HTMLInputElement>(null)
  const linkListRef = useRef<HTMLUListElement>(null)
  const debouncedLinkQuery = useDebounce(linkQuery, 300)

  // Reparent modal state
  const [reparentConfirm, setReparentConfirm] = useState<{
    childDisplayId: string
    currentParent?: string
  } | null>(null)

  // Drag-and-drop state
  const [draggedId, setDraggedId] = useState<string | null>(null)
  const [dragOverId, setDragOverId] = useState<string | null>(null)

  // Inline error state
  const [actionError, setActionError] = useState<string | null>(null)

  const editableProjects = useMemo(
    () =>
      (projects ?? []).filter(
        (proj) =>
          user?.global_role === 'admin' ||
          (proj.member_role != null &&
            proj.member_role !== 'viewer' &&
            proj.member_role !== 'customer'),
      ),
    [projects, user?.global_role],
  )

  const currentDisplayId = `${projectKey}-${itemNumber}`
  const existingChildDisplayIds = useMemo(
    () => new Set(items.map((c) => c.display_id)),
    [items],
  )

  const trimmedLinkQuery = debouncedLinkQuery.trim()
  const linkSearchEnabled = showLinkForm && trimmedLinkQuery.length >= 2
  const { data: linkSearchData, isFetching: linkSearching } = useQuery({
    queryKey: ['sub-item-link-search', activeNamespace?.slug ?? 'default', trimmedLinkQuery],
    queryFn: ({ signal }) =>
      unifiedSearch(trimmedLinkQuery, {
        entityTypes: ['work_item'],
        limit: 10,
        signal,
      }),
    enabled: linkSearchEnabled,
  })

  const linkResults = useMemo(() => {
    if (!linkSearchEnabled || !linkSearchData) return []
    return linkableWorkItems(linkSearchData.fts.results ?? [], {
      namespace: activeNamespace?.slug,
      exclude: new Set([currentDisplayId, ...existingChildDisplayIds]),
    })
  }, [linkSearchEnabled, linkSearchData, activeNamespace?.slug, currentDisplayId, existingChildDisplayIds])

  const activeHighlightIndex =
    linkHighlightIndex >= 0 && linkHighlightIndex < linkResults.length ? linkHighlightIndex : -1

  // Close link dropdown on outside click
  useEffect(() => {
    if (!linkDropdownOpen) return
    function handleMouseDown(e: MouseEvent) {
      if (linkContainerRef.current && !linkContainerRef.current.contains(e.target as Node)) {
        setLinkDropdownOpen(false)
      }
    }
    document.addEventListener('mousedown', handleMouseDown)
    return () => document.removeEventListener('mousedown', handleMouseDown)
  }, [linkDropdownOpen])

  // Scroll highlighted link option into view
  useEffect(() => {
    if (activeHighlightIndex < 0 || !linkListRef.current) return
    const el = linkListRef.current.children[activeHighlightIndex] as HTMLElement | undefined
    el?.scrollIntoView({ block: 'nearest' })
  }, [activeHighlightIndex])

  if (readOnly && total === 0) {
    return null
  }

  function handleToggleExpanded() {
    setUserExpanded(!expanded)
  }

  function handleOpenCreate() {
    setActionError(null)
    setShowLinkForm(false)
    setShowCreateForm((prev) => {
      const next = !prev
      if (next) {
        setUserExpanded(true)
        requestAnimationFrame(() => createInputRef.current?.focus())
      }
      return next
    })
  }

  function handleOpenLink() {
    setActionError(null)
    setShowCreateForm(false)
    setShowLinkForm((prev) => {
      const next = !prev
      if (next) {
        setUserExpanded(true)
        requestAnimationFrame(() => linkInputRef.current?.focus())
      }
      return next
    })
  }

  function handleCreateSubmit(e: React.FormEvent) {
    e.preventDefault()
    const trimmed = createTitle.trim()
    if (!trimmed || createMutation.isPending) return

    setActionError(null)
    createMutation.mutate(
      {
        title: trimmed,
        type: createType,
        priority: parentPriority,
        project_key: createProjectKey !== projectKey ? createProjectKey : undefined,
      },
      {
        onSuccess: () => {
          setCreateTitle('')
          requestAnimationFrame(() => createInputRef.current?.focus())
        },
        onError: (err) => {
          setActionError(getLocalizedError(err, t, 'workitems.detail.updateError'))
          requestAnimationFrame(() => createInputRef.current?.focus())
        },
      },
    )
  }

  function submitLink(childDisplayId: string) {
    const normalized = childDisplayId.trim().toUpperCase()
    if (!normalized || linkMutation.isPending) return

    setActionError(null)
    linkMutation.mutate(
      { child_display_id: normalized },
      {
        onSuccess: () => {
          setLinkQuery('')
          setLinkHighlightIndex(-1)
          setLinkDropdownOpen(false)
        },
        onError: (err) => {
          if (getErrorKey(err) === 'sub_item_already_has_parent') {
            setLinkDropdownOpen(false)
            setReparentConfirm({
              childDisplayId: normalized,
              currentParent: getErrorParentParam(err),
            })
            return
          }
          setActionError(getLocalizedError(err, t, 'workitems.detail.updateError'))
        },
      },
    )
  }

  function handleConfirmReparent() {
    if (!reparentConfirm || linkMutation.isPending) return
    setActionError(null)
    linkMutation.mutate(
      { child_display_id: reparentConfirm.childDisplayId, replace_parent: true },
      {
        onSuccess: () => {
          setReparentConfirm(null)
          setLinkQuery('')
          setLinkHighlightIndex(-1)
          setLinkDropdownOpen(false)
        },
        onError: (err) => {
          setReparentConfirm(null)
          setActionError(getLocalizedError(err, t, 'workitems.detail.updateError'))
        },
      },
    )
  }

  function handleLinkKeyDown(e: React.KeyboardEvent) {
    if (e.key === 'Escape' && !e.nativeEvent.isComposing) {
      if (linkDropdownOpen) {
        setLinkDropdownOpen(false)
      } else {
        setShowLinkForm(false)
      }
      return
    }

    if (linkDropdownOpen && linkResults.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setLinkHighlightIndex((i) => (i < linkResults.length - 1 ? i + 1 : 0))
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        setLinkHighlightIndex((i) => (i > 0 ? i - 1 : linkResults.length - 1))
        return
      }
      if (e.key === 'Enter' && activeHighlightIndex >= 0 && activeHighlightIndex < linkResults.length) {
        e.preventDefault()
        submitLink(linkResults[activeHighlightIndex].displayId)
        return
      }
    }

    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      e.preventDefault()
      const trimmed = linkQuery.trim()
      if (DISPLAY_ID_RE.test(trimmed)) {
        submitLink(trimmed)
      } else if (linkResults.length > 0) {
        submitLink(linkResults[0].displayId)
      }
    }
  }

  function handleRowDragStart(e: React.DragEvent, child: SubItemDetail) {
    if (readOnly) return
    setDraggedId(child.id)
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', child.id)
  }

  function handleRowDragOver(e: React.DragEvent, targetId: string) {
    if (readOnly || !draggedId || draggedId === targetId) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    if (dragOverId !== targetId) {
      setDragOverId(targetId)
    }
  }

  function handleRowDrop(e: React.DragEvent, targetId: string) {
    e.preventDefault()
    const sourceId = draggedId || e.dataTransfer.getData('text/plain')
    setDraggedId(null)
    setDragOverId(null)
    if (readOnly || !sourceId || sourceId === targetId) return

    const fromIndex = items.findIndex((c) => c.id === sourceId)
    const toIndex = items.findIndex((c) => c.id === targetId)
    if (fromIndex < 0 || toIndex < 0 || fromIndex === toIndex) return

    const reordered = [...items]
    const [moved] = reordered.splice(fromIndex, 1)
    reordered.splice(toIndex, 0, moved)

    setActionError(null)
    reorderMutation.mutate(
      reordered.map((c) => c.id),
      {
        onError: (err) => {
          setActionError(getLocalizedError(err, t, 'workitems.detail.updateError'))
        },
      },
    )
  }

  function handleRowDragEnd() {
    setDraggedId(null)
    setDragOverId(null)
  }

  const showBody = expanded || showCreateForm || showLinkForm
  const progressPct = total > 0 ? Math.round((completed / total) * 100) : 0
  const hiddenCount = Math.max(0, total - items.length)

  return (
    <section
      id="sub-items-section"
      className="rounded-lg border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800/40"
    >
      {/* Header */}
      <div className="flex items-center justify-between gap-2 px-3 py-2 flex-wrap">
        <div className="flex items-center gap-2 min-w-0">
          <button
            type="button"
            onClick={handleToggleExpanded}
            aria-expanded={expanded}
            className="inline-flex items-center gap-1.5 text-sm font-medium text-gray-700 dark:text-gray-200 hover:text-gray-900 dark:hover:text-white"
          >
            {expanded ? (
              <ChevronDown className="h-4 w-4 text-gray-400 dark:text-gray-500 shrink-0" />
            ) : (
              <ChevronRight className="h-4 w-4 text-gray-400 dark:text-gray-500 shrink-0" />
            )}
            <span>{t('subItems.title')}</span>
          </button>

          {total > 0 && (
            <div className="inline-flex items-center gap-2 min-w-0">
              <span className="text-xs text-gray-500 dark:text-gray-400">
                {t('relations.childrenProgress', { completed, total })}
              </span>
              <span className="inline-block w-20 h-1.5 rounded-full bg-gray-200 dark:bg-gray-700 overflow-hidden">
                <span
                  className="block h-full rounded-full bg-green-500 dark:bg-green-400 transition-all duration-300"
                  style={{ width: `${progressPct}%` }}
                />
              </span>
            </div>
          )}
        </div>

        {!readOnly && (
          <div className="flex items-center gap-1.5">
            <Button
              type="button"
              variant={showCreateForm ? 'secondary' : 'ghost'}
              size="sm"
              onClick={handleOpenCreate}
              className="gap-1"
            >
              <Plus className="h-3.5 w-3.5" />
              {t('subItems.create')}
            </Button>
            <Button
              type="button"
              variant={showLinkForm ? 'secondary' : 'ghost'}
              size="sm"
              onClick={handleOpenLink}
              className="gap-1"
            >
              <Link2 className="h-3.5 w-3.5" />
              {t('subItems.linkExisting')}
            </Button>
          </div>
        )}
      </div>

      {/* Body */}
      {showBody && (
        <div className="border-t border-gray-100 dark:border-gray-700 px-3 py-2 space-y-2">
          {actionError && (
            <p className="text-xs text-red-600 dark:text-red-400">{actionError}</p>
          )}

          {/* Inline Create Form */}
          {!readOnly && showCreateForm && (
            <form onSubmit={handleCreateSubmit} className="flex flex-wrap items-center gap-2 pb-1">
              <input
                ref={createInputRef}
                type="text"
                value={createTitle}
                readOnly={createMutation.isPending}
                onChange={(e) => setCreateTitle(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape' && !e.nativeEvent.isComposing) {
                    setShowCreateForm(false)
                  }
                }}
                placeholder={t('subItems.titlePlaceholder')}
                className="grow-[999] basis-48 min-w-0 rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 text-gray-900 dark:text-gray-100 px-2.5 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
              />
              <div className="flex flex-wrap grow items-center gap-2">
                <div className="flex-1 min-w-[7.5rem] sm:flex-initial sm:min-w-0">
                  <Select
                    value={createType}
                    onChange={(e) => setCreateType(e.target.value)}
                    className="py-1.5 text-xs"
                    aria-label={t('workitems.form.type')}
                  >
                    {TYPES.map((tp) => (
                      <option key={tp} value={tp}>
                        {t(`workitems.types.${tp}`)}
                      </option>
                    ))}
                  </Select>
                </div>
                {editableProjects.length > 1 && (
                  <div className="flex-1 min-w-[7.5rem] sm:flex-initial sm:min-w-0">
                    <Select
                      value={createProjectKey}
                      onChange={(e) => setCreateProjectKey(e.target.value)}
                      className="py-1.5 text-xs"
                      aria-label={t('workitems.form.project')}
                    >
                      {editableProjects.map((proj) => (
                        <option key={proj.id} value={proj.key}>
                          {proj.key}
                        </option>
                      ))}
                    </Select>
                  </div>
                )}
                <div className="flex items-center gap-2">
                  <Button
                    type="submit"
                    size="sm"
                    disabled={!createTitle.trim() || createMutation.isPending}
                  >
                    {createMutation.isPending ? t('common.creating') : t('common.create')}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => setShowCreateForm(false)}
                  >
                    {t('common.cancel')}
                  </Button>
                </div>
              </div>
            </form>
          )}

          {/* Link Existing Form */}
          {!readOnly && showLinkForm && (
            <div ref={linkContainerRef} className="relative flex items-center gap-2 pb-1">
              <div className="relative flex-1 min-w-0">
                <input
                  ref={linkInputRef}
                  type="text"
                  value={linkQuery}
                  onChange={(e) => {
                    setLinkQuery(e.target.value)
                    setLinkHighlightIndex(-1)
                    setLinkDropdownOpen(true)
                  }}
                  onFocus={() => setLinkDropdownOpen(true)}
                  onKeyDown={handleLinkKeyDown}
                  placeholder={t('workItemPicker.searchPlaceholder')}
                  className="block w-full rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 text-gray-900 dark:text-gray-100 px-2.5 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
                />

                {linkDropdownOpen && linkQuery.trim().length >= 2 && (
                  <div className="absolute z-20 mt-1 w-full bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-600 rounded-md shadow-lg">
                    {linkSearching ? (
                      <div className="flex items-center justify-center py-3">
                        <Spinner size="sm" />
                      </div>
                    ) : linkResults.length > 0 ? (
                      <ul ref={linkListRef} className="max-h-48 overflow-auto py-1" role="listbox">
                        {linkResults.map((result, idx) => {
                          const { displayId, title } = result
                          return (
                            <li
                              key={`work_item-${result.id}`}
                              role="option"
                              aria-selected={idx === activeHighlightIndex}
                            >
                              <button
                                type="button"
                                className={`w-full text-start flex items-center gap-2 px-3 py-2 text-sm ${
                                  idx === activeHighlightIndex
                                    ? 'bg-gray-100 dark:bg-gray-700'
                                    : 'hover:bg-gray-50 dark:hover:bg-gray-700'
                                }`}
                                onClick={() => submitLink(displayId)}
                                onMouseEnter={() => setLinkHighlightIndex(idx)}
                              >
                                <span className="font-mono font-medium text-indigo-600 dark:text-indigo-400 shrink-0">
                                  {displayId}
                                </span>
                                <span className="text-gray-700 dark:text-gray-300 truncate">
                                  {title}
                                </span>
                              </button>
                            </li>
                          )
                        })}
                      </ul>
                    ) : (
                      <div className="px-3 py-2.5 text-sm text-gray-400 dark:text-gray-500">
                        {t('workItemPicker.noItems')}
                      </div>
                    )}
                  </div>
                )}
              </div>
              {DISPLAY_ID_RE.test(linkQuery.trim()) && (
                <Button
                  type="button"
                  size="sm"
                  disabled={linkMutation.isPending}
                  onClick={() => submitLink(linkQuery)}
                >
                  {t('common.add')}
                </Button>
              )}
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setShowLinkForm(false)}
              >
                {t('common.cancel')}
              </Button>
            </div>
          )}

          {/* Items list */}
          {expanded && (
            <>
              {isLoading && items.length === 0 && total > 0 ? (
                <div className="flex justify-center py-2">
                  <Spinner size="sm" />
                </div>
              ) : items.length > 0 ? (
                <div className="divide-y divide-gray-100 dark:divide-gray-700/60">
                  {items.map((child) => {
                    const childPath = p(`/projects/${child.project_key}/items/${child.item_number}`)
                    const isDone =
                      child.status_category === 'done' || child.status_category === 'cancelled'
                    const strikethrough = strikethroughEnabled && isDone
                    const isDragTarget = dragOverId === child.id && draggedId !== child.id
                    const nestedTotal = child.sub_item_summary?.total ?? 0
                    const nestedCompleted = child.sub_item_summary?.completed ?? 0

                    return (
                      <div
                        key={child.id}
                        draggable={!readOnly}
                        onDragStart={(e) => handleRowDragStart(e, child)}
                        onDragOver={(e) => handleRowDragOver(e, child.id)}
                        onDrop={(e) => handleRowDrop(e, child.id)}
                        onDragEnd={handleRowDragEnd}
                        className={`group/subitem flex items-center justify-between gap-2 py-1.5 text-sm ${
                          isDragTarget ? 'border-t-2 border-indigo-500' : ''
                        } ${draggedId === child.id ? 'opacity-50' : ''}`}
                      >
                        <div className="flex flex-wrap xl:flex-nowrap items-center gap-x-2 gap-y-0.5 min-w-0 flex-1">
                          {!readOnly && (
                            <Tooltip content={t('subItems.dragToReorder')}>
                              <span className="inline-flex items-center text-gray-400 dark:text-gray-500 cursor-grab shrink-0">
                                <GripVertical className="h-4 w-4" />
                              </span>
                            </Tooltip>
                          )}
                          <span className="shrink-0 inline-flex">
                            <StatusBadge
                              status={child.status}
                              statuses={buildSyntheticStatuses(child.status, child.status_category)}
                            />
                          </span>
                          <Link
                            to={childPath}
                            {...middleClickProps(() => openInNewWindow(childPath))}
                            className={`inline-flex items-center rounded-md px-2 py-0.5 text-xs font-mono font-bold transition-colors shrink-0 ${
                              isDone
                                ? 'bg-gray-100 dark:bg-gray-800 text-gray-400 dark:text-gray-500'
                                : 'bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-200 dark:hover:bg-indigo-900/60'
                            }`}
                          >
                            {child.display_id}
                          </Link>
                          <span className="shrink-0">
                            <PriorityBadge priority={child.priority} variant="list" />
                          </span>
                          <Link
                            to={childPath}
                            {...middleClickProps(() => openInNewWindow(childPath))}
                            className={`order-last basis-full xl:order-none xl:basis-auto truncate transition-colors ${
                              strikethrough
                                ? 'line-through text-gray-400 dark:text-gray-500'
                                : isDone
                                  ? 'text-gray-400 dark:text-gray-500 hover:text-indigo-600 dark:hover:text-indigo-400'
                                  : 'text-gray-700 dark:text-gray-200 hover:text-indigo-600 dark:hover:text-indigo-400'
                            }`}
                          >
                            {child.title}
                          </Link>
                          <BlockedBadge summary={child.blocker_summary} />
                          {nestedTotal > 0 && (
                            <Tooltip
                              content={t('relations.childrenProgress', {
                                completed: nestedCompleted,
                                total: nestedTotal,
                              })}
                            >
                              <span className="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-gray-100 dark:bg-gray-700 text-gray-600 dark:text-gray-300 shrink-0">
                                <ListTree className="h-3 w-3" />
                                {nestedCompleted}/{nestedTotal}
                              </span>
                            </Tooltip>
                          )}
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          {child.assignee_display_name && (
                            <span className="hidden sm:inline-flex items-center gap-1 text-xs text-gray-400 dark:text-gray-500 max-w-[8rem]">
                              <AgentAvatar
                                name={child.assignee_display_name}
                                user={{ kind: child.assignee_kind, agent_icon: child.assignee_agent_icon }}
                                fallback={<User className="h-3 w-3 shrink-0" />}
                              />
                              <span className="truncate">
                                <UserName name={child.assignee_display_name} user={{ kind: child.assignee_kind }} />
                              </span>
                            </span>
                          )}
                          {!readOnly && (
                            <Tooltip content={t('subItems.unlinkTooltip')}>
                              <button
                                type="button"
                                onClick={() => {
                                  setActionError(null)
                                  unlinkMutation.mutate(child.id, {
                                    onError: (err) => {
                                      setActionError(
                                        getLocalizedError(err, t, 'workitems.detail.updateError'),
                                      )
                                    },
                                  })
                                }}
                                disabled={unlinkMutation.isPending}
                                aria-label={t('subItems.unlink')}
                                className="inline-flex items-center justify-center w-6 h-6 rounded-md text-gray-400 hover:text-red-600 hover:bg-red-50 dark:text-gray-500 dark:hover:text-red-400 dark:hover:bg-red-900/30 transition-opacity can-hover:opacity-0 group-hover/subitem:opacity-100 focus:opacity-100 disabled:opacity-50"
                              >
                                <X className="h-3.5 w-3.5" />
                              </button>
                            </Tooltip>
                          )}
                        </div>
                      </div>
                    )
                  })}
                </div>
              ) : !showCreateForm && !showLinkForm ? (
                <p className="text-xs text-gray-400 dark:text-gray-500 py-1">
                  {t('subItems.emptyHint')}
                </p>
              ) : null}

              {hiddenCount > 0 && (
                <p className="text-xs text-gray-400 dark:text-gray-500 italic pt-1">
                  {t('subItems.hiddenCount', { count: hiddenCount })}
                </p>
              )}
            </>
          )}
        </div>
      )}

      {/* Reparent confirmation modal */}
      <Modal
        open={!!reparentConfirm}
        onClose={() => setReparentConfirm(null)}
        title={t('subItems.reparentTitle')}
      >
        {reparentConfirm?.currentParent && (
          <p className="text-sm text-gray-600 dark:text-gray-300 mb-2">
            {t('errors.sub_item_already_has_parent', { parent: reparentConfirm.currentParent })}
          </p>
        )}
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t('subItems.reparentMessage')}
        </p>
        <div className="flex justify-end gap-3">
          <Button
            type="button"
            variant="secondary"
            onClick={() => setReparentConfirm(null)}
          >
            {t('common.cancel')}
          </Button>
          <Button
            type="button"
            variant="primary"
            disabled={linkMutation.isPending}
            onClick={handleConfirmReparent}
          >
            {t('subItems.reparentConfirm')}
          </Button>
        </div>
      </Modal>
    </section>
  )
}
