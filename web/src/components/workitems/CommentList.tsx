import { useState, useRef, useEffect, useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { getLocalizedError } from '@/utils/apiError'
import { useComments, useCreateComment, useUpdateComment, useDeleteComment } from '@/hooks/useWorkItems'
import type { Comment } from '@/api/workitems'
import { useAuth } from '@/contexts/AuthContext'
import { useUnsavedForm } from '@/contexts/UnsavedFormsContext'
import { useMembers } from '@/hooks/useProjects'
import { usePasteUpload } from '@/hooks/usePasteUpload'
import { useMentionAutocomplete } from '@/hooks/useMentionAutocomplete'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { MentionSearchModal } from '@/components/ui/MentionSearchModal'
import { Avatar } from '@/components/ui/Avatar'
import { UserName } from '@/components/ui/UserName'
import { Spinner } from '@/components/ui/Spinner'
import { ScrollableDate } from '@/components/ui/ScrollableDate'
import { ViaAgentMark } from '@/components/workitems/ViaAgentMark'
import { commentViaAgentName } from '@/utils/viaAgent'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { getMarkdownComponents } from '@/components/ui/markdownComponents'

interface CommentListProps {
  projectKey: string
  itemNumber: number
  sortOrder?: 'asc' | 'desc'
  highlightedCommentId?: string | null
  onHighlightClear?: () => void
  onImageClick?: (src: string) => void
  onAttachmentLinkClick?: (href: string, attachmentId: string) => void
  draft?: string
  onDraftChange?: (value: string) => void
  /** Says whether an open edit of a comment holds typed text; false once the list goes away. */
  onEditDirtyChange?: (dirty: boolean) => void
  readOnly?: boolean
  itemVisibility?: string
  /** Opens the inline conversation thread for an anchored comment. */
  onViewInline?: (rootCommentId: string) => void
}

export function CommentList({ projectKey, itemNumber, sortOrder = 'desc', highlightedCommentId, onHighlightClear, onImageClick, onAttachmentLinkClick, draft, onDraftChange, onEditDirtyChange, readOnly = false, itemVisibility, onViewInline }: CommentListProps) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { data: comments, isLoading } = useComments(projectKey, itemNumber)
  const { data: members } = useMembers(projectKey)
  const createMutation = useCreateComment(projectKey, itemNumber)
  const updateMutation = useUpdateComment(projectKey, itemNumber)
  const deleteMutation = useDeleteComment(projectKey, itemNumber)
  // Set at once: isPending comes with the next render, and a double click before it would post the comment twice.
  const posting = useRef(false)

  // Use lifted state from parent if provided, otherwise fall back to local state
  const [localBody, setLocalBody] = useState('')
  const newBody = draft ?? localBody
  // Ref keeps the latest value so async callbacks (paste-upload) never read a stale draft.
  const draftRef = useRef(newBody)
  draftRef.current = newBody
  const setNewBody = useCallback((value: string | ((prev: string) => string)) => {
    if (onDraftChange) {
      if (typeof value === 'function') {
        onDraftChange(value(draftRef.current))
      } else {
        onDraftChange(value)
      }
    } else {
      setLocalBody(value)
    }
  }, [onDraftChange])
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editBody, setEditBody] = useState('')
  const editedComment = comments?.find((c) => c.id === editingId)
  const editDirty = editedComment !== undefined && editBody !== editedComment.body
  useEffect(() => {
    onEditDirtyChange?.(editDirty)
    return () => onEditDirtyChange?.(false)
  }, [editDirty, onEditDirtyChange])
  const [deletingId, setDeletingId] = useState<string | null>(null)
  const [commentVisibility, setCommentVisibility] = useState<'internal' | 'public'>('internal')
  const [editVisibility, setEditVisibility] = useState<'internal' | 'public'>('internal')
  const [confirmAction, setConfirmAction] = useState<(() => void) | null>(null)
  const showVisibilityToggle = itemVisibility === 'portal'

  const addCommentRef = useRef<HTMLDivElement>(null)
  const [addCommentVisible, setAddCommentVisible] = useState(true)

  const highlightNodeRef = useRef<HTMLDivElement | null>(null)

  const highlightRef = useCallback((node: HTMLDivElement | null) => {
    highlightNodeRef.current = node
  }, [highlightedCommentId]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const node = highlightNodeRef.current
    if (!node || !highlightedCommentId) return

    node.scrollIntoView({ behavior: 'smooth', block: 'center' })

    // Re-scroll when images in sibling comments load and shift layout.
    // Uses capture phase because load events don't bubble.
    const list = node.parentElement
    if (!list) return

    const rescroll = () => node.scrollIntoView({ behavior: 'smooth', block: 'center' })
    list.addEventListener('load', rescroll, true)

    const highlightTimer = setTimeout(() => onHighlightClear?.(), 2000)
    const cleanupTimer = setTimeout(() => list.removeEventListener('load', rescroll, true), 5000)

    return () => {
      list.removeEventListener('load', rescroll, true)
      clearTimeout(highlightTimer)
      clearTimeout(cleanupTimer)
    }
  }, [highlightedCommentId, onHighlightClear, isLoading])

  useEffect(() => {
    const el = addCommentRef.current
    if (!el) return
    const observer = new IntersectionObserver(
      ([entry]) => setAddCommentVisible(entry.isIntersecting),
      { threshold: 0.1 },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [isLoading])

  const { handlePaste, handleDrop, handleDragOver, uploading } = usePasteUpload({
    projectKey,
    itemNumber,
    onTextChange: (updater) => setNewBody(updater),
  })

  const editBodyRef = useRef(editBody)
  editBodyRef.current = editBody
  const editPaste = usePasteUpload({
    projectKey,
    itemNumber,
    onTextChange: (updater) => setEditBody(updater(editBodyRef.current)),
  })

  // Leaving the tab during an upload would lose track of it, and the placeholder could be posted.
  useUnsavedForm(uploading || editPaste.uploading)

  const newCommentRef = useRef<HTMLTextAreaElement>(null)
  const newMention = useMentionAutocomplete({
    value: newBody,
    onValueChange: (v) => setNewBody(v),
    textareaRef: newCommentRef,
  })

  const editCommentRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    const field = editCommentRef.current
    if (!editingId || !field) return
    field.focus()
    field.setSelectionRange(field.value.length, field.value.length)
  }, [editingId])
  const editMention = useMentionAutocomplete({
    value: editBody,
    onValueChange: setEditBody,
    textareaRef: editCommentRef,
  })

  const mdComponents = useMemo(() => getMarkdownComponents({ onImageClick, onAttachmentLinkClick }), [onImageClick, onAttachmentLinkClick])

  function authorName(authorId: string | null): string {
    if (!authorId) return t('common.unknown')
    const member = members?.find((m) => m.user_id === authorId)
    return member?.display_name ?? t('common.unknown')
  }

  function author(authorId: string | null) {
    return members?.find((m) => m.user_id === authorId)
  }

  /** Posts the new comment. Its text goes only once it is saved, also when the reader has moved to another item by then. */
  function addComment() {
    if (createMutation.isPending || uploading) return
    const post = async () => {
      if (posting.current) return
      posting.current = true
      try {
        await createMutation.mutateAsync({ body: newBody, visibility: showVisibilityToggle ? commentVisibility : undefined })
        setNewBody('')
      } catch {
        // Shown under the field from the mutation's error state.
      } finally {
        posting.current = false
      }
    }
    if (showVisibilityToggle && commentVisibility === 'public') setConfirmAction(() => () => void post())
    else void post()
  }

  function startEdit(c: Comment) {
    updateMutation.reset()
    setEditingId(c.id)
    setEditBody(c.body)
    setEditVisibility(c.visibility === 'public' ? 'public' : 'internal')
  }

  /** Saves the open edit. It closes only once it is saved: a failed one keeps its text, with the reason under it. */
  function saveEdit(c: Comment) {
    if (updateMutation.isPending || editPaste.uploading) return
    const save = async () => {
      try {
        await updateMutation.mutateAsync({ commentId: c.id, body: editBody, visibility: showVisibilityToggle ? editVisibility : undefined })
        setEditingId((id) => (id === c.id ? null : id))
      } catch {
        // Shown under the field from the mutation's error state.
      }
    }
    if (showVisibilityToggle && editVisibility === 'public' && c.visibility !== 'public') setConfirmAction(() => () => void save())
    else void save()
  }

  if (isLoading) return <Spinner size="sm" />

  return (
    <div className="space-y-4">
      {!readOnly && (
        <div ref={addCommentRef} className="space-y-2 pb-3 border-b border-gray-100 dark:border-gray-700">
          <textarea
            ref={newCommentRef}
            className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm"
            rows={3}
            placeholder={t('comments.placeholder')}
            value={newBody}
            readOnly={createMutation.isPending}
            onChange={(e) => setNewBody(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return
              newMention.onMentionKeyDown(e)
              if (e.defaultPrevented) return
              if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && newBody.trim()) {
                e.preventDefault()
                addComment()
              }
            }}
            onPaste={handlePaste}
            onDrop={handleDrop}
            onDragOver={handleDragOver}
          />
          <div className="flex items-center gap-3">
            <Button
              size="sm"
              onClick={addComment}
              disabled={!newBody.trim() || createMutation.isPending || uploading}
            >
              {createMutation.isPending ? t('comments.adding') : t('comments.add')}
            </Button>
            {showVisibilityToggle && (
              <label className="flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400 cursor-pointer select-none">
                <input
                  type="checkbox"
                  checked={commentVisibility === 'public'}
                  onChange={(e) => setCommentVisibility(e.target.checked ? 'public' : 'internal')}
                  className="h-3.5 w-3.5 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                />
                {t('comments.visibleToCustomer')}
              </label>
            )}
          </div>
          {createMutation.isError && (
            <p role="alert" className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(createMutation.error, t, 'comments.saveError')}</p>
          )}
        </div>
      )}

      {(sortOrder === 'desc' ? [...(comments ?? [])].reverse() : (comments ?? [])).map((c) => (
        <div
          key={c.id}
          data-testid="comment"
          ref={c.id === highlightedCommentId ? highlightRef : undefined}
          className={`group/comment relative border-b border-gray-100 dark:border-gray-700 pb-3 rounded-md transition-colors duration-700 ${
            c.id === highlightedCommentId ? 'bg-indigo-50 dark:bg-indigo-900/30 ring-1 ring-indigo-300 dark:ring-indigo-600 px-2 py-2 -mx-2' : ''
          }`}
        >
          {!addCommentVisible && (
            // In the gap above the comment (space-y-4), so that no comment moves when the link shows.
            <button
              className="absolute end-0 -top-6 pt-2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 flex items-center gap-1"
              onClick={() => addCommentRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })}
            >
              &uarr; {t('common.top')}
            </button>
          )}
          {editingId === c.id ? (
            <div className="space-y-2">
              <textarea
                ref={editCommentRef}
                className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm"
                rows={3}
                value={editBody}
                readOnly={updateMutation.isPending}
                onChange={(e) => setEditBody(e.target.value)}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing) return
                  editMention.onMentionKeyDown(e)
                  if (e.defaultPrevented) return
                  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                    e.preventDefault()
                    saveEdit(c)
                  }
                  if (e.key === 'Escape') setEditingId(null)
                }}
                onPaste={editPaste.handlePaste}
                onDrop={editPaste.handleDrop}
                onDragOver={editPaste.handleDragOver}
              />
              <div className="flex items-center gap-3">
                <Button
                  size="sm"
                  onClick={() => saveEdit(c)}
                  disabled={updateMutation.isPending || editPaste.uploading}
                >
                  {t('common.save')}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setEditingId(null)}>{t('common.cancel')}</Button>
                {showVisibilityToggle && (
                  <label className="flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400 cursor-pointer select-none">
                    <input
                      type="checkbox"
                      checked={editVisibility === 'public'}
                      onChange={(e) => setEditVisibility(e.target.checked ? 'public' : 'internal')}
                      className="h-3.5 w-3.5 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                    />
                    {t('comments.visibleToCustomer')}
                  </label>
                )}
              </div>
              {updateMutation.isError && updateMutation.variables.commentId === c.id && (
                <p role="alert" className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(updateMutation.error, t, 'comments.saveError')}</p>
              )}
            </div>
          ) : (
            <>
              {c.anchor && (
                <div className="mb-2 ml-8 rounded-md border-l-4 border-indigo-300 dark:border-indigo-600 bg-indigo-50/40 dark:bg-indigo-900/20 px-3 py-2">
                  <div className="flex flex-wrap items-center gap-2 text-xs text-gray-600 dark:text-gray-400 mb-1">
                    <span>{t('inlineComments.anchorLabel')}</span>
                    {c.anchor.status === 'outdated' && (
                      <span data-testid="inline-comment-outdated-badge" className="inline-flex items-center px-1.5 py-0.5 rounded bg-amber-100 dark:bg-amber-900/40 text-amber-700 dark:text-amber-300 text-[10px] uppercase tracking-wide">
                        {t('inlineComments.outdated')}
                      </span>
                    )}
                    <button
                      type="button"
                      className="ml-auto text-indigo-600 dark:text-indigo-400 hover:underline text-xs"
                      data-testid="inline-comment-view"
                      onClick={() => onViewInline?.(c.parent_comment_id ?? c.id)}
                    >
                      {t('inlineComments.view')}
                    </button>
                  </div>
                  <pre className="text-xs text-gray-700 dark:text-gray-300 whitespace-pre-wrap break-words bg-white dark:bg-gray-900 border border-gray-200 dark:border-gray-700 rounded p-2 overflow-x-auto">
                    {c.anchor.snippet}
                  </pre>
                </div>
              )}
              <div className="flex items-center justify-between gap-2 mb-1">
                <div className="flex items-start gap-2 min-w-0">
                  <span className="mt-px inline-flex shrink-0"><Avatar name={authorName(c.author_id)} avatarUrl={author(c.author_id)?.avatar_url} agentIcon={author(c.author_id)?.agent_icon} size="xs" /></span>
                  <div className="flex flex-wrap items-center gap-x-2 min-w-0">
                    <span className="text-sm font-medium text-gray-700 dark:text-gray-300 truncate"><UserName name={authorName(c.author_id)} user={author(c.author_id)} /></span>
                    {(() => {
                      const viaName = commentViaAgentName(c.via_agent)
                      return viaName ? <span className="flex items-center gap-2 min-w-0"><ViaAgentMark name={viaName} /></span> : null
                    })()}
                    <ScrollableDate date={c.created_at} className="shrink-0" />
                    {c.edit_count > 0 && <span className="text-xs text-gray-500 dark:text-gray-400 italic shrink-0">{t('comments.editCount', { count: c.edit_count })}</span>}
                    {c.visibility !== 'internal' && (() => {
                      // On portal items, public comments are shown with the portal badge
                      const displayAs = (itemVisibility === 'portal' && c.visibility === 'public') ? 'portal' : c.visibility
                      return (
                        <span className={`inline-flex items-center gap-1 text-xs shrink-0 ${
                          displayAs === 'portal' ? 'text-yellow-500 dark:text-yellow-400' :
                          displayAs === 'public' ? 'text-red-500 dark:text-red-400' :
                          'text-indigo-500'
                        }`}>
                          {displayAs === 'portal' && <svg className="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="2"><path strokeLinecap="round" strokeLinejoin="round" d="M8 11V7a4 4 0 118 0m-4 8v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2z" /></svg>}
                          {displayAs === 'public' && <svg className="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="2"><circle cx="12" cy="12" r="10" /><path d="M2 12h20M12 2a15.3 15.3 0 014 10 15.3 15.3 0 01-4 10 15.3 15.3 0 01-4-10 15.3 15.3 0 014-10z" /></svg>}
                          {t(`workitems.visibilities.${displayAs}`)}
                        </span>
                      )
                    })()}
                  </div>
                </div>
                <div className="flex items-center shrink-0">
                  {user && c.author_id === user.id && (
                    <button
                      className="group/edit relative inline-flex items-center justify-center w-7 h-7 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:text-gray-500 dark:hover:text-gray-300 dark:hover:bg-gray-700 transition-colors can-hover:opacity-0 group-hover/comment:opacity-100 focus-visible:opacity-100"
                      onClick={() => startEdit(c)}
                    >
                      <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                        <path strokeLinecap="round" strokeLinejoin="round" d="M11.5 2.5a1.5 1.5 0 012.121 2.121L6.5 11.743l-2.5.757.757-2.5L11.5 2.5z" />
                      </svg>
                      <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/edit:opacity-100 transition-opacity">
                        {t('common.edit')}
                      </span>
                    </button>
                  )}
                  {user && c.author_id === user.id && (
                    <button
                      className="group/del relative inline-flex items-center justify-center w-7 h-7 rounded-md text-red-400 hover:text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:text-red-300 dark:hover:bg-red-900/30 transition-colors can-hover:opacity-0 group-hover/comment:opacity-100 focus-visible:opacity-100"
                      onClick={() => { deleteMutation.reset(); setDeletingId(c.id) }}
                    >
                      <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                        <path strokeLinecap="round" strokeLinejoin="round" d="M3 4.5h10M6.5 4.5V3a1 1 0 011-1h1a1 1 0 011 1v1.5M5 4.5v8a1 1 0 001 1h4a1 1 0 001-1v-8" />
                      </svg>
                      <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/del:opacity-100 transition-opacity">
                        {t('common.delete')}
                      </span>
                    </button>
                  )}
                </div>
              </div>
              <div
                className={`prose prose-sm dark:prose-invert max-w-none text-gray-900 dark:text-gray-100 pl-8 rounded break-words ${user && c.author_id === user.id ? 'border border-transparent hover:border-gray-300 dark:hover:border-gray-600' : ''}`}
                onDoubleClick={() => {
                  if (user && c.author_id === user.id) startEdit(c)
                }}
              >
                <Markdown remarkPlugins={[remarkGfm]} components={mdComponents}>{c.body}</Markdown>
              </div>
            </>
          )}
        </div>
      ))}

      <MentionSearchModal
        open={newMention.mentionModalOpen}
        position={newMention.dropdownPosition}
        onClose={newMention.onMentionClose}
        onSelect={newMention.onMentionSelect}
        project={{ key: projectKey }}
      />
      <MentionSearchModal
        open={editMention.mentionModalOpen}
        position={editMention.dropdownPosition}
        onClose={editMention.onMentionClose}
        onSelect={editMention.onMentionSelect}
        project={{ key: projectKey }}
      />

      <Modal open={!!confirmAction} onClose={() => setConfirmAction(null)} title={t('comments.visibilityConfirmTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t('comments.visibilityConfirmBody')}
        </p>
        <div className="flex justify-end gap-3">
          <Button variant="secondary" onClick={() => setConfirmAction(null)}>{t('common.cancel')}</Button>
          <Button onClick={() => { confirmAction?.(); setConfirmAction(null) }}>
            {t('common.confirm')}
          </Button>
        </div>
      </Modal>


      <Modal open={!!deletingId} onClose={() => setDeletingId(null)} title={t('comments.deleteConfirm')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t('comments.deleteBody')}
        </p>
        {deleteMutation.isError && deleteMutation.variables === deletingId && (
          <p role="alert" className="text-sm text-red-600 dark:text-red-400 mb-4">{getLocalizedError(deleteMutation.error, t, 'comments.deleteError')}</p>
        )}
        <div className="flex justify-end gap-3">
          <Button variant="secondary" onClick={() => setDeletingId(null)}>{t('common.cancel')}</Button>
          <Button
            variant="danger"
            onClick={() => {
              if (deletingId) {
                deleteMutation.mutate(deletingId, {
                  onSuccess: () => setDeletingId(null),
                })
              }
            }}
            disabled={deleteMutation.isPending}
          >
            {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}
