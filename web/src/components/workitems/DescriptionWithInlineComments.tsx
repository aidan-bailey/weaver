import {
  Children,
  isValidElement,
  useState,
  useMemo,
  useCallback,
  useRef,
  useEffect,
  useLayoutEffect,
  type ReactNode,
} from 'react'
import Markdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CheckCircle2, Circle, CircleDot, ListPlus, Loader2, XCircle } from 'lucide-react'
import { getMarkdownComponents } from '@/components/ui/markdownComponents'
import { useComments, useCreateInlineComment } from '@/hooks/useWorkItems'
import { useMembers } from '@/hooks/useProjects'
import { UnsavedFormsTab } from '@/contexts/UnsavedFormsContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { usePreference } from '@/hooks/usePreferences'
import { rehypeSourcePos, resolveSelection, findAnchorRange, findLineElement, type AnchorDraft } from '@/lib/inlineAnchor'
import { getLocalizedError } from '@/utils/apiError'
import { classifyTaskListLine } from '@/utils/subItems'
import { middleClickProps, openInNewWindow } from '@/utils/middleClick'
import { InlineCommentComposer } from './InlineCommentComposer'
import { InlineCommentThread } from './InlineCommentThread'
import { PriorityBadge } from './PriorityBadge'
import { StatusBadge } from './StatusBadge'
import type { Comment, SubItemDetail } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'

interface DescriptionWithInlineCommentsProps {
  projectKey: string
  itemNumber: number
  description: string
  readOnly?: boolean
  onImageClick?: (src: string) => void
  onAttachmentLinkClick?: (href: string, attachmentId: string) => void
  /** Root comment id whose thread is open; controlled by the parent so the
   *  comments feed's "View" link can drive it too. */
  openThreadRootId?: string | null
  onOpenThread?: (rootId: string | null) => void
  subItems?: SubItemDetail[]
  onConvertCheckbox?: (lineNumber: number, expectedLine: string) => void
  convertingLine?: number | null
  convertError?: string | null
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

function renderCompletionIcon(statusCategory: string) {
  if (statusCategory === 'done') {
    return <CheckCircle2 className="h-4 w-4 text-green-600 dark:text-green-400 shrink-0" aria-hidden="true" />
  }
  if (statusCategory === 'cancelled') {
    return <XCircle className="h-4 w-4 text-gray-400 dark:text-gray-500 shrink-0" aria-hidden="true" />
  }
  if (statusCategory === 'in_progress') {
    return <CircleDot className="h-4 w-4 text-blue-500 dark:text-blue-400 shrink-0" aria-hidden="true" />
  }
  return <Circle className="h-4 w-4 text-gray-400 dark:text-gray-500 shrink-0" aria-hidden="true" />
}

function splitTaskListChildren(children: ReactNode): {
  inlineChildren: ReactNode[]
  nestedLists: ReactNode[]
} {
  const inlineChildren: ReactNode[] = []
  const nestedLists: ReactNode[] = []
  for (const child of Children.toArray(children)) {
    if (isValidElement(child) && (child.type === 'ul' || child.type === 'ol')) {
      nestedLists.push(child)
    } else {
      inlineChildren.push(child)
    }
  }
  return { inlineChildren, nestedLists }
}

function parseDisplayIdRef(displayId: string): { key: string; itemNumber: number } | null {
  const dashIdx = displayId.lastIndexOf('-')
  if (dashIdx <= 0) return null
  const key = displayId.slice(0, dashIdx)
  const itemNumber = Number(displayId.slice(dashIdx + 1))
  if (!key || !Number.isInteger(itemNumber) || itemNumber <= 0) return null
  return { key, itemNumber }
}

interface GutterMarker {
  rootId: string
  top: number
  count: number
}

interface FloatingPos {
  top: number
  left: number
}

const HIGHLIGHT_NAME = 'inline-comment-anchor'

export function DescriptionWithInlineComments({
  projectKey,
  itemNumber,
  description,
  readOnly = false,
  onImageClick,
  onAttachmentLinkClick,
  openThreadRootId = null,
  onOpenThread,
  subItems,
  onConvertCheckbox,
  convertingLine = null,
  convertError = null,
}: DescriptionWithInlineCommentsProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { data: strikethroughPref } = usePreference<boolean>('strikethrough_completed')
  const strikethroughEnabled = strikethroughPref ?? true
  const wrapperRef = useRef<HTMLDivElement>(null)
  const proseRef = useRef<HTMLDivElement>(null)

  const { data: comments } = useComments(projectKey, itemNumber)
  const { data: members } = useMembers(projectKey)
  const createInline = useCreateInlineComment(projectKey, itemNumber)

  // Pending text selection (the floating "Comment" button) and the composer.
  const [pending, setPending] = useState<{ draft: AnchorDraft; pos: FloatingPos } | null>(null)
  const [composer, setComposer] = useState<{ draft: AnchorDraft; pos: FloatingPos } | null>(null)
  const [gutter, setGutter] = useState<GutterMarker[]>([])
  // How far down the inline-thread overlay is pinned (below the anchored line).
  const [threadTop, setThreadTop] = useState<number | null>(null)

  const baseComponents = useMemo(
    () => getMarkdownComponents({ onImageClick, onAttachmentLinkClick }),
    [onImageClick, onAttachmentLinkClick],
  )

  const descriptionLines = useMemo(
    () => description.replace(/\r\n/g, '\n').split('\n'),
    [description],
  )
  const subItemByDisplayId = useMemo(
    () => new Map((subItems ?? []).map((s) => [s.display_id, s])),
    [subItems],
  )

  const markdownComponents = useMemo<Components>(
    () => ({
      ...baseComponents,
      li: ({ className, children, ...props }) => {
        const isTaskListItem =
          typeof className === 'string' && className.split(/\s+/).includes('task-list-item')
        const rawSrcLine = (props as Record<string, unknown>)['data-src-line']
        const lineNum =
          typeof rawSrcLine === 'number'
            ? rawSrcLine
            : typeof rawSrcLine === 'string'
              ? Number(rawSrcLine)
              : NaN

        if (!isTaskListItem || !Number.isInteger(lineNum) || lineNum < 1) {
          return (
            <li className={className} {...props}>
              {children}
            </li>
          )
        }

        const rawLine = descriptionLines[lineNum - 1] ?? ''
        const classified = classifyTaskListLine(rawLine)
        const { inlineChildren, nestedLists } = splitTaskListChildren(children)

        if (classified.kind === 'sub_item_ref') {
          const sub = subItemByDisplayId.get(classified.displayId)
          if (sub) {
            const childPath = p(`/projects/${sub.project_key}/items/${sub.item_number}`)
            const isDone =
              sub.status_category === 'done' || sub.status_category === 'cancelled'
            const strikethrough = strikethroughEnabled && isDone

            return (
              <li className={className} {...props}>
                <span
                  data-testid="sub-item-inline-chip"
                  onDoubleClick={(e) => e.stopPropagation()}
                  className="not-prose inline-flex items-center gap-1.5 flex-wrap align-middle rounded-md border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800/70 px-2 py-0.5 text-sm my-0.5"
                >
                  {renderCompletionIcon(sub.status_category)}
                  <Link
                    to={childPath}
                    {...middleClickProps(() => openInNewWindow(childPath))}
                    onClick={(e) => e.stopPropagation()}
                    className={`inline-flex items-center rounded px-1.5 py-0.5 text-xs font-mono font-bold transition-colors shrink-0 ${
                      isDone
                        ? 'bg-gray-100 dark:bg-gray-800 text-gray-400 dark:text-gray-500'
                        : 'bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-200 dark:hover:bg-indigo-900/60'
                    }`}
                  >
                    {sub.display_id}
                  </Link>
                  <Link
                    to={childPath}
                    {...middleClickProps(() => openInNewWindow(childPath))}
                    onClick={(e) => e.stopPropagation()}
                    className={`text-sm transition-colors ${
                      strikethrough
                        ? 'line-through text-gray-400 dark:text-gray-500'
                        : isDone
                          ? 'text-gray-400 dark:text-gray-500 hover:text-indigo-600 dark:hover:text-indigo-400'
                          : 'text-gray-800 dark:text-gray-200 hover:text-indigo-600 dark:hover:text-indigo-400'
                    }`}
                  >
                    {sub.title}
                  </Link>
                  <span className="shrink-0 inline-flex">
                    <PriorityBadge priority={sub.priority} variant="list" />
                  </span>
                  <span className="shrink-0 inline-flex">
                    <StatusBadge
                      status={sub.status}
                      statuses={buildSyntheticStatuses(sub.status, sub.status_category)}
                    />
                  </span>
                </span>
                {nestedLists}
              </li>
            )
          }

          const ref = parseDisplayIdRef(classified.displayId)
          const refPath = ref ? p(`/projects/${ref.key}/items/${ref.itemNumber}`) : null
          return (
            <li className={className} {...props}>
              <span
                onDoubleClick={(e) => e.stopPropagation()}
                className="not-prose inline-flex items-center gap-1.5 align-middle"
              >
                <input
                  type="checkbox"
                  disabled
                  checked={classified.checked}
                  readOnly
                  className="rounded border-gray-300 dark:border-gray-600"
                />
                {refPath ? (
                  <Link
                    to={refPath}
                    {...middleClickProps(() => openInNewWindow(refPath))}
                    onClick={(e) => e.stopPropagation()}
                    className={`inline-flex items-center rounded px-1.5 py-0.5 text-xs font-mono font-bold bg-gray-100 dark:bg-gray-800 text-indigo-600 dark:text-indigo-400 hover:bg-indigo-50 dark:hover:bg-indigo-900/30 transition-colors ${
                      classified.checked && strikethroughEnabled ? 'line-through' : ''
                    }`}
                  >
                    {classified.displayId}
                  </Link>
                ) : (
                  <span className="font-mono text-xs">{classified.displayId}</span>
                )}
              </span>
              {nestedLists}
            </li>
          )
        }

        if (classified.kind === 'unchecked' && !readOnly && onConvertCheckbox) {
          const isConverting = convertingLine === lineNum
          return (
            <li
              {...props}
              className={className ? `${className} group/checkbox` : 'group/checkbox'}
            >
              {inlineChildren}
              <button
                type="button"
                data-testid="convert-checkbox-btn"
                aria-label={t('subItems.convertFromCheckbox')}
                disabled={isConverting}
                onClick={(e) => {
                  e.stopPropagation()
                  onConvertCheckbox(lineNum, rawLine)
                }}
                onDoubleClick={(e) => e.stopPropagation()}
                className={`group/conv relative ml-1.5 inline-flex items-center justify-center w-5 h-5 rounded align-middle text-gray-400 hover:text-indigo-600 hover:bg-indigo-50 dark:text-gray-500 dark:hover:text-indigo-400 dark:hover:bg-indigo-900/30 transition-opacity focus:opacity-100 disabled:opacity-50 ${
                  isConverting
                    ? 'opacity-100'
                    : 'can-hover:opacity-0 group-hover/checkbox:opacity-100'
                }`}
              >
                {isConverting ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                ) : (
                  <ListPlus className="h-3.5 w-3.5" aria-hidden="true" />
                )}
                <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/conv:opacity-100 transition-opacity z-20">
                  {t('subItems.convertFromCheckbox')}
                </span>
              </button>
              {nestedLists}
            </li>
          )
        }

        return (
          <li className={className} {...props}>
            {children}
          </li>
        )
      },
    }),
    [
      baseComponents,
      convertingLine,
      descriptionLines,
      onConvertCheckbox,
      p,
      readOnly,
      strikethroughEnabled,
      subItemByDisplayId,
      t,
    ],
  )

  // Root inline comments (anchored, no parent) and a parent → replies index.
  const { roots, repliesByRoot } = useMemo(() => {
    const rootList: Comment[] = []
    const replies = new Map<string, Comment[]>()
    for (const c of comments ?? []) {
      if (c.parent_comment_id) {
        const list = replies.get(c.parent_comment_id) ?? []
        list.push(c)
        replies.set(c.parent_comment_id, list)
      } else if (c.anchor) {
        rootList.push(c)
      }
    }
    return { roots: rootList, repliesByRoot: replies }
  }, [comments])

  const openRoot = useMemo(
    () => roots.find((c) => c.id === openThreadRootId) ?? null,
    [roots, openThreadRootId],
  )

  // All anchored comments in reading order — by line, then column, then age.
  // Drives the prev/next navigation in the thread overlay, so comments that
  // share a line (same gutter marker) are all still reachable.
  const orderedRoots = useMemo(
    () =>
      [...roots].sort((a, b) => {
        const aa = a.anchor!
        const ba = b.anchor!
        if (aa.start_line !== ba.start_line) return aa.start_line - ba.start_line
        if (aa.start_col !== ba.start_col) return aa.start_col - ba.start_col
        return a.created_at.localeCompare(b.created_at)
      }),
    [roots],
  )
  const openIndex = useMemo(
    () => orderedRoots.findIndex((c) => c.id === openThreadRootId),
    [orderedRoots, openThreadRootId],
  )
  const steppedRef = useRef<'prev' | 'next' | null>(null)
  const navigateThread = useCallback(
    (delta: number) => {
      if (orderedRoots.length === 0) return
      const base = openIndex < 0 ? 0 : openIndex
      const next = (base + delta + orderedRoots.length) % orderedRoots.length
      steppedRef.current = delta < 0 ? 'prev' : 'next'
      onOpenThread?.(orderedRoots[next].id)
    },
    [orderedRoots, openIndex, onOpenThread],
  )

  // --- Gutter marker positioning -------------------------------------------
  const recomputeGutter = useCallback(() => {
    const prose = proseRef.current
    const wrapper = wrapperRef.current
    if (!prose || !wrapper) return
    const wrapperTop = wrapper.getBoundingClientRect().top
    // Group roots by source line so multiple comments on one line share a marker.
    const byLine = new Map<number, GutterMarker>()
    for (const c of roots) {
      if (!c.anchor || c.anchor.status !== 'active') continue
      const el = findLineElement(prose, c.anchor.start_line)
      if (!el) continue
      const top = el.getBoundingClientRect().top - wrapperTop
      const existing = byLine.get(c.anchor.start_line)
      if (existing) {
        existing.count += 1
      } else {
        byLine.set(c.anchor.start_line, { rootId: c.id, top, count: 1 })
      }
    }
    setGutter(Array.from(byLine.values()))
  }, [roots])

  useLayoutEffect(() => {
    recomputeGutter()
  }, [recomputeGutter, description])

  useEffect(() => {
    const prose = proseRef.current
    if (!prose) return
    const ro = new ResizeObserver(() => recomputeGutter())
    ro.observe(prose)
    window.addEventListener('resize', recomputeGutter)
    return () => {
      ro.disconnect()
      window.removeEventListener('resize', recomputeGutter)
    }
  }, [recomputeGutter])

  // --- Text selection → floating "Comment" button --------------------------
  const floatingPosFromSelection = useCallback((): FloatingPos | null => {
    const wrapper = wrapperRef.current
    const sel = window.getSelection()
    if (!wrapper || !sel || sel.rangeCount === 0) return null
    const rects = sel.getRangeAt(0).getClientRects()
    if (rects.length === 0) return null
    const last = rects[rects.length - 1]
    const wRect = wrapper.getBoundingClientRect()
    return { top: last.bottom - wRect.top + 6, left: Math.max(0, last.left - wRect.left) }
  }, [])

  useEffect(() => {
    if (readOnly) return
    const handler = () => {
      // While the composer is open the selection is frozen into it.
      if (composer) return
      const prose = proseRef.current
      if (!prose) return
      const draft = resolveSelection(prose, description)
      const pos = draft ? floatingPosFromSelection() : null
      setPending(draft && pos ? { draft, pos } : null)
    }
    document.addEventListener('selectionchange', handler)
    return () => document.removeEventListener('selectionchange', handler)
  }, [readOnly, composer, description, floatingPosFromSelection])

  // --- Anchor highlight while a thread is open -----------------------------
  useEffect(() => {
    const highlights = (CSS as unknown as { highlights?: Map<string, unknown> }).highlights
    const HighlightCtor = (window as unknown as { Highlight?: new (r: Range) => unknown }).Highlight
    if (!highlights || !HighlightCtor) return
    const prose = proseRef.current
    if (openRoot && prose && openRoot.anchor && openRoot.anchor.status === 'active') {
      const range = findAnchorRange(
        prose,
        openRoot.anchor.start_line,
        openRoot.anchor.start_col,
        openRoot.anchor.end_line,
        openRoot.anchor.end_col,
      )
      if (range) {
        highlights.set(HIGHLIGHT_NAME, new HighlightCtor(range))
        return () => {
          highlights.delete(HIGHLIGHT_NAME)
        }
      }
    }
    highlights.delete(HIGHLIGHT_NAME)
  }, [openRoot, description, comments])

  // --- Inline-thread overlay positioning -----------------------------------
  // The thread floats below the anchored line as a fixed-width overlay so it
  // never resizes the description body.
  useLayoutEffect(() => {
    if (!openRoot?.anchor) {
      setThreadTop(null)
      return
    }
    const prose = proseRef.current
    const wrapper = wrapperRef.current
    if (!prose || !wrapper) return
    const a = openRoot.anchor
    const wRect = wrapper.getBoundingClientRect()
    let rect: DOMRect | null = null
    const range =
      a.status === 'active'
        ? findAnchorRange(prose, a.start_line, a.start_col, a.end_line, a.end_col)
        : null
    if (range) {
      const rects = range.getClientRects()
      if (rects.length) rect = rects[rects.length - 1]
    }
    if (!rect) {
      const el = findLineElement(prose, a.end_line) ?? findLineElement(prose, a.start_line)
      if (el) rect = el.getBoundingClientRect()
    }
    setThreadTop(rect ? rect.bottom - wRect.top + 6 : 0)
  }, [openRoot, description, comments])

  const threadRef = useRef<HTMLDivElement>(null)
  const threadShown = openRoot !== null && threadTop !== null
  // All threads share one scrolling box, and each has its own arrows: the next thread opens at its top, and an arrow
  // that was pressed keeps the focus, so that pressing it again goes on.
  useLayoutEffect(() => {
    const box = threadRef.current
    if (!threadShown || !box) return
    const stepped = steppedRef.current
    steppedRef.current = null
    box.scrollTop = 0
    if (!stepped) return
    // A thread kept for its typed reply is hidden, and its arrows have no box.
    for (const arrow of box.querySelectorAll<HTMLElement>(`[data-step="${stepped}"]`)) {
      if (arrow.getClientRects().length > 0) arrow.focus({ preventScroll: true })
    }
  }, [openThreadRootId, threadShown])

  useEffect(() => {
    if (openRoot && threadRef.current) {
      threadRef.current.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    }
  }, [openRoot, threadTop])

  // Set at once: isPending comes with the next render, and a double click before it would post the comment twice.
  const submitting = useRef(false)
  const handleSubmit = useCallback(
    (body: string) => {
      if (!composer || submitting.current) return
      submitting.current = true
      const { draft } = composer
      createInline.mutate(
        {
          body,
          anchor: {
            start_line: draft.startLine,
            start_col: draft.startCol,
            end_line: draft.endLine,
            end_col: draft.endCol,
            snippet: draft.snippet,
          },
        },
        {
          onSuccess: (created) => {
            setComposer(null)
            setPending(null)
            onOpenThread?.(created.id)
          },
          onSettled: () => {
            submitting.current = false
          },
        },
      )
    },
    [composer, createInline, onOpenThread],
  )

  // The page opens the description's editor on a double click, which would drop what is typed in these two boxes.
  const keepDoubleClick = (e: React.MouseEvent) => e.stopPropagation()

  // The gutter's space is reserved only for a comment that draws a marker in
  // it: an outdated one has none, and its text keeps the full width.
  const hasMarkers = roots.some((c) => c.anchor?.status === 'active')

  return (
    // -ml-2 cancels the description box's left padding (it has none on a phone)
    // so the gutter sits flush against the box edge, only when there is one.
    <div ref={wrapperRef} className={`relative ${hasMarkers ? 'sm:-ml-2' : ''}`}>
      {/* Left gutter with a comment marker per anchored line. Not drawn empty: it would lie over the text's start and take its clicks. */}
      {gutter.length > 0 && (
        <div className="absolute left-0 top-0 bottom-0 w-6">
          {gutter.map((m) => (
            <button
              key={m.rootId}
              type="button"
              data-testid="inline-comment-gutter-icon"
              aria-label={t('inlineComments.gutterTooltip', { count: m.count })}
              className="group/marker absolute left-0 hover:z-20 inline-flex items-center justify-center w-6 h-6 rounded-md text-indigo-500 hover:text-indigo-700 hover:bg-indigo-100 dark:hover:bg-indigo-900/40 transition-colors"
              style={{ top: m.top }}
              onClick={() => onOpenThread?.(openThreadRootId === m.rootId ? null : m.rootId)}
            >
              <svg className="w-4 h-4" viewBox="0 0 20 20" fill="currentColor">
                <path d="M2 4a2 2 0 012-2h12a2 2 0 012 2v8a2 2 0 01-2 2H7l-4 4v-4H4a2 2 0 01-2-2V4z" />
              </svg>
              {m.count > 1 && (
                <span
                  data-testid="inline-comment-gutter-count"
                  className="absolute -top-1 -right-1 inline-flex items-center justify-center min-w-[14px] h-[14px] px-0.5 rounded-full bg-indigo-600 text-white text-[9px] font-semibold leading-none"
                >
                  {m.count}
                </span>
              )}
              <span className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/marker:opacity-100 transition-opacity">
                {t('inlineComments.gutterTooltip', { count: m.count })}
              </span>
            </button>
          ))}
        </div>
      )}

      {convertError && (
        <p
          data-testid="convert-checkbox-error"
          className={`text-xs text-red-600 dark:text-red-400 mb-1.5 ${hasMarkers ? 'pl-7 sm:pl-9' : ''}`}
        >
          {convertError}
        </p>
      )}

      <div
        ref={proseRef}
        data-testid="description-body"
        className={`prose prose-sm dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words ${hasMarkers ? 'pl-7 sm:pl-9' : ''}`}
      >
        <Markdown remarkPlugins={[remarkGfm]} rehypePlugins={[rehypeSourcePos]} components={markdownComponents}>
          {description}
        </Markdown>
      </div>

      {/* Floating "Comment" button shown below an active text selection. */}
      {pending && !composer && (
        <button
          type="button"
          data-testid="inline-comment-add-button"
          // preventDefault on mousedown keeps the selection alive through the click.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            createInline.reset()
            submitting.current = false
            setComposer(pending)
            setPending(null)
          }}
          className="absolute z-20 inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600 hover:bg-indigo-700 text-white text-xs shadow-lg"
          // Kept inside the text column: 8rem holds the label in every language.
          style={{ top: pending.pos.top, left: `min(${pending.pos.left}px, calc(100% - 8rem))` }}
        >
          <svg className="w-3.5 h-3.5" viewBox="0 0 20 20" fill="currentColor">
            <path d="M2 4a2 2 0 012-2h12a2 2 0 012 2v8a2 2 0 01-2 2H7l-4 4v-4H4a2 2 0 01-2-2V4z" />
          </svg>
          {t('inlineComments.commentButton')}
        </button>
      )}

      {/* Floating composer for a new inline comment. */}
      {composer && (
        // Kept inside the text column (w-80 is 20rem): past it a phone's screen ends, and on a desktop the Properties panel paints over it.
        <div
          className="absolute z-30 w-80 max-w-full"
          style={{ top: composer.pos.top, left: `min(${composer.pos.left}px, max(0px, calc(100% - 20rem)))` }}
          onDoubleClick={keepDoubleClick}
        >
          <InlineCommentComposer
            selectedText={composer.draft.selectedText}
            submitting={createInline.isPending}
            error={createInline.isError ? getLocalizedError(createInline.error, t, 'workitems.detail.updateError') : undefined}
            onSubmit={handleSubmit}
            onCancel={() => setComposer(null)}
          />
        </div>
      )}

      {/* Inline conversation thread — a floating overlay so it never resizes
          the description body. A thread that isn't open stays mounted while it holds a typed reply, so that the
          reply, and the reason it didn't save, stay with their own comment. */}
      <div
        ref={threadRef}
        hidden={!threadShown}
        // Starts where the text does: after the gutter only when there is one.
        className={`absolute z-30 w-[26rem] max-h-[75dvh] overflow-y-auto ${hasMarkers ? 'left-7 sm:left-9 max-w-[calc(100%-2.5rem)]' : 'start-0 max-w-full'}`}
        style={{ top: threadTop ?? 0 }}
        onDoubleClick={keepDoubleClick}
      >
        {orderedRoots.map((root, i) => (
          <UnsavedFormsTab key={root.id} active={root.id === openThreadRootId}>
            <InlineCommentThread
              projectKey={projectKey}
              itemNumber={itemNumber}
              root={root}
              replies={repliesByRoot.get(root.id) ?? []}
              members={members ?? []}
              readOnly={readOnly}
              onClose={() => onOpenThread?.(null)}
              position={i + 1}
              total={orderedRoots.length}
              onPrev={() => navigateThread(-1)}
              onNext={() => navigateThread(1)}
            />
          </UnsavedFormsTab>
        ))}
      </div>
    </div>
  )
}
