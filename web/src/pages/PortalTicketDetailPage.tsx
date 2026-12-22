import { useState, useRef } from 'react'
import { useParams, Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/contexts/AuthContext'
import { usePortalTicket, usePortalComments, useAddPortalComment, useUpdatePortalTicket, usePortalAttachments, useUploadPortalAttachment, useUpdatePortalAttachmentComment, useDeletePortalAttachment } from '@/hooks/usePortal'
import { useFileDownload } from '@/hooks/useFileDownload'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { Modal } from '@/components/ui/Modal'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { FilePreviewModal } from '@/components/workitems/FilePreviewModal'
import { isPreviewable } from '@/utils/filePreview'
import type { PreviewTarget } from '@/components/workitems/FilePreviewModal'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { ArrowLeft, CalendarPlus, Check, History, Pencil } from 'lucide-react'
import type { PortalComment, PortalAttachment } from '@/api/portal'
import type { Attachment } from '@/api/workitems'
import { formatFileSize } from '@/utils/fileSize'
import { getLocalizedError, isClientError, isNotFound } from '@/utils/apiError'

type Tab = 'comments' | 'attachments'

/** A page of its own for each ticket: what is typed on one never shows on the next, where Save would write it. */
export function PortalTicketDetailPage() {
  const { itemNumber } = useParams<{ itemNumber: string }>()
  return <PortalTicket key={itemNumber} />
}

function PortalTicket() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { namespace = 'default', projectKey = '', itemNumber } = useParams<{
    namespace: string
    projectKey: string
    itemNumber: string
  }>()
  const num = parseInt(itemNumber ?? '0', 10)

  const { data: ticket, isLoading, error: loadError } = usePortalTicket(namespace, projectKey, num)
  const { data: comments } = usePortalComments(namespace, projectKey, num)
  const addComment = useAddPortalComment(namespace, projectKey, num)
  // One each, so that a save, its lock and its error belong to one field.
  const titleUpdate = useUpdatePortalTicket(namespace, projectKey, num)
  const descUpdate = useUpdatePortalTicket(namespace, projectKey, num)
  const { data: attachments } = usePortalAttachments(namespace, projectKey, num)
  const uploadMutation = useUploadPortalAttachment(namespace, projectKey, num)
  const updateCommentMutation = useUpdatePortalAttachmentComment(namespace, projectKey, num)
  const deleteMutation = useDeletePortalAttachment(namespace, projectKey, num)

  const [activeTab, setActiveTab] = useState<Tab>('comments')
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('desc')
  const [commentBody, setCommentBody] = useState('')

  // Title editing
  const [editingTitle, setEditingTitle] = useState(false)
  const [titleDraft, setTitleDraft] = useState('')
  const [titleSaved, setTitleSaved] = useState(false)

  // Description editing
  const [editingDesc, setEditingDesc] = useState(false)
  const [descDraft, setDescDraft] = useState('')
  const [descSaved, setDescSaved] = useState(false)

  // Attachments & preview
  const { download, failed: failedDownload } = useFileDownload()
  const [previewTarget, setPreviewTarget] = useState<PreviewTarget | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const [uploadComment, setUploadComment] = useState('')
  const [editingCommentId, setEditingCommentId] = useState<string | null>(null)
  const [editCommentDraft, setEditCommentDraft] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<PortalAttachment | null>(null)

  // A server fault's own message ("internal server error") tells a customer nothing; a refusal's says what to change.
  const saveError = (err: unknown, fallbackKey: string) =>
    isClientError(err) ? getLocalizedError(err, t, fallbackKey) : t(fallbackKey)

  // Set at once, where isPending waits for a render: a key pressed twice sends one request.
  const savingTitle = useRef(false)
  const savingDesc = useRef(false)
  const commenting = useRef(false)

  function startEditTitle() {
    // Clears the last save's error. A save under way is left alone: forgotten, it could not say that it failed.
    if (!savingTitle.current) titleUpdate.reset()
    setTitleDraft(ticket?.title ?? '')
    setEditingTitle(true)
  }

  async function saveTitle() {
    const value = titleDraft.trim()
    if (!value || savingTitle.current) return
    savingTitle.current = true
    try {
      await titleUpdate.mutateAsync({ title: value })
      setEditingTitle(false)
      setTitleSaved(true)
      setTimeout(() => setTitleSaved(false), 2000)
    } catch { /* the form shows titleUpdate's error */ }
    savingTitle.current = false
  }

  function startEditDesc() {
    if (!savingDesc.current) descUpdate.reset()
    setDescDraft(ticket?.description ?? '')
    setEditingDesc(true)
  }

  async function saveDesc() {
    if (savingDesc.current) return
    const value = descDraft.trim() || null
    savingDesc.current = true
    try {
      await descUpdate.mutateAsync({ description: value })
      setEditingDesc(false)
      setDescSaved(true)
      setTimeout(() => setDescSaved(false), 2000)
    } catch { /* the form shows descUpdate's error */ }
    savingDesc.current = false
  }

  const handleAddComment = async () => {
    if (!commentBody.trim() || commenting.current) return
    commenting.current = true
    try {
      await addComment.mutateAsync(commentBody.trim())
      setCommentBody('')
    } catch { /* the form shows addComment's error */ }
    commenting.current = false
  }

  function handleFileSelect(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0]
    if (!file) return
    uploadMutation.mutate(
      { file, comment: uploadComment || undefined },
      {
        onSuccess: () => {
          setUploadComment('')
          if (fileInputRef.current) fileInputRef.current.value = ''
        },
      }
    )
  }

  const [dragging, setDragging] = useState(false)

  function handleDrop(e: React.DragEvent) {
    e.preventDefault()
    setDragging(false)
    const files = e.dataTransfer?.files
    if (!files?.length) return
    for (const file of files) {
      uploadMutation.mutate({ file })
    }
  }

  function handleDragOver(e: React.DragEvent) {
    e.preventDefault()
    e.dataTransfer.dropEffect = 'copy'
    setDragging(true)
  }

  function handleDragLeave(e: React.DragEvent) {
    e.preventDefault()
    setDragging(false)
  }

  // The API only lets a customer edit or delete attachments they uploaded themselves.
  function isOwnUpload(a: PortalAttachment) {
    return user != null && a.uploader_id === user.id
  }

  function toAttachment(a: PortalAttachment): Attachment {
    return { id: a.id, uploader_id: a.uploader_id, filename: a.filename, content_type: a.content_type, size_bytes: a.size_bytes, comment: a.comment, download_url: a.download_url, created_at: a.created_at }
  }

  function handleAttachmentClick(a: PortalAttachment) {
    const att = toAttachment(a)
    if (isPreviewable(att)) {
      setPreviewTarget({ kind: 'attachment', attachment: att, projectKey, itemNumber: num, downloadUrl: a.download_url })
    } else {
      download(a.download_url, a.filename)
    }
  }

  /** One note at a time: another one opened during a save would hide that save's failure. */
  function startEditAttachmentComment(a: PortalAttachment) {
    if (updateCommentMutation.isPending) return
    updateCommentMutation.reset()
    setEditingCommentId(a.id)
    setEditCommentDraft(a.comment ?? '')
  }

  async function saveAttachmentComment(attachmentId: string) {
    if (updateCommentMutation.isPending) return
    try {
      await updateCommentMutation.mutateAsync({ attachmentId, comment: editCommentDraft })
      setEditingCommentId((id) => (id === attachmentId ? null : id))
    } catch { /* the form shows updateCommentMutation's error */ }
  }

  function askDeleteAttachment(a: PortalAttachment) {
    deleteMutation.reset()
    setDeleteTarget(a)
  }

  function handleDeleteAttachment() {
    if (!deleteTarget) return
    deleteMutation.mutate(deleteTarget.id, {
      onSuccess: () => setDeleteTarget(null),
    })
  }

  if (isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner size="lg" />
      </div>
    )
  }

  if (!ticket) {
    return (
      <p role="alert" className="text-red-600 dark:text-red-400 py-8 text-center">
        {/* Offline the request waits and there is no error, so a missing ticket is claimed only when the API said so. */}
        {isNotFound(loadError) || !num ? t('workitems.notFound') : saveError(loadError, 'portal.loadTicketError')}
      </p>
    )
  }

  const tabs: { key: Tab; label: string }[] = [
    { key: 'comments', label: `${t('portal.comments')}${comments ? ` (${comments.length})` : ''}` },
    { key: 'attachments', label: `${t('tabs.attachments')}${attachments ? ` (${attachments.length})` : ''}` },
  ]

  return (
    <div>
      <Link
        to={`/${namespace}/projects/${projectKey}/support`}
        className="flex w-fit items-center gap-1.5 -mt-1 mb-3 py-1 text-sm text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200"
      >
        <ArrowLeft className="h-4 w-4" />
        {t('portal.backToTickets')}
      </Link>

      {/* Header row */}
      <div className="mb-6">
        <div className="flex items-center gap-3 mb-2">
          <span className="shrink-0 whitespace-nowrap text-base font-bold font-mono text-gray-600 dark:text-gray-400">{ticket.display_id}</span>
          <StatusBadge status={ticket.status} />
          <PriorityBadge priority={ticket.priority} />
          <Tooltip content={t('portal.created')}>
            <span className="hidden lg:inline-flex items-center gap-1 text-xs text-gray-500 dark:text-gray-400 ml-auto shrink-0">
              <CalendarPlus className="h-3.5 w-3.5" />
              {new Date(ticket.created_at).toLocaleString()}
            </span>
          </Tooltip>
          <Tooltip content={t('portal.updated')}>
            <span className="hidden lg:inline-flex items-center gap-1 text-xs text-gray-500 dark:text-gray-400 shrink-0">
              <History className="h-3.5 w-3.5" />
              {new Date(ticket.updated_at).toLocaleString()}
            </span>
          </Tooltip>
        </div>
        {/* Phone and tablet metadata line */}
        <ScrollableRow className="lg:hidden mb-2" contentClassName="gap-3 text-xs text-gray-500 dark:text-gray-400" gradientFrom="from-gray-50 dark:from-gray-900">
          <span className="inline-flex items-center gap-1 shrink-0">
            <CalendarPlus className="h-3.5 w-3.5" />
            {new Date(ticket.created_at).toLocaleString()}
          </span>
          <span className="inline-flex items-center gap-1 shrink-0">
            <History className="h-3.5 w-3.5" />
            {new Date(ticket.updated_at).toLocaleString()}
          </span>
        </ScrollableRow>

        {/* Editable title */}
        {editingTitle ? (
          <div className="space-y-2">
            <input
              type="text"
              value={titleDraft}
              readOnly={titleUpdate.isPending}
              onChange={(e) => setTitleDraft(e.target.value)}
              className="w-full text-xl font-semibold rounded-md border border-gray-300 dark:border-gray-600 px-2 py-1 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-100"
              autoFocus
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) saveTitle()
                if (e.key === 'Escape' && !e.nativeEvent.isComposing) setEditingTitle(false)
              }}
            />
            {titleUpdate.isError && (
              <p role="alert" className="text-sm text-red-600 dark:text-red-400">{saveError(titleUpdate.error, 'workitems.detail.updateError')}</p>
            )}
            <div className="flex gap-2">
              <Button size="sm" onClick={saveTitle} disabled={titleUpdate.isPending}>
                {titleUpdate.isPending ? t('common.saving') : t('common.save')}
              </Button>
              <Button size="sm" variant="secondary" onClick={() => setEditingTitle(false)}>
                {t('common.cancel')}
              </Button>
            </div>
          </div>
        ) : (
          <h1
            className="text-xl font-semibold text-gray-900 dark:text-gray-100 break-words rounded px-1 -mx-1 cursor-pointer border border-transparent hover:border-gray-300 dark:hover:border-gray-600"
            onClick={startEditTitle}
            onDoubleClick={startEditTitle}
          >
            {ticket.title}
            {titleSaved && <Check className="inline h-4 w-4 text-green-500 ml-2" />}
          </h1>
        )}

        {/* Editable description */}
        <div className="mt-3 group/desc">
          <div className="flex items-center gap-1 mb-1">
            <h3 className="text-sm font-medium text-gray-500 dark:text-gray-400 cursor-pointer" onClick={startEditDesc}>{t('workitems.detail.description')}</h3>
            {descSaved && <Check className="h-4 w-4 text-green-500" />}
            {!editingDesc && (
              <button
                className="inline-flex items-center justify-center w-7 h-7 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:text-gray-500 dark:hover:text-gray-300 dark:hover:bg-gray-700 transition-colors can-hover:opacity-0 group-hover/desc:opacity-100"
                aria-label={t('common.edit')}
                onClick={startEditDesc}
              >
                <Pencil className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
          {editingDesc ? (
            <div className="space-y-2">
              <textarea
                value={descDraft}
                readOnly={descUpdate.isPending}
                onChange={(e) => setDescDraft(e.target.value)}
                rows={4}
                className="block w-full rounded-md border border-gray-300 dark:border-gray-600 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:text-gray-100"
                autoFocus
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) saveDesc()
                  if (e.key === 'Escape' && !e.nativeEvent.isComposing) setEditingDesc(false)
                }}
              />
              {descUpdate.isError && (
                <p role="alert" className="text-sm text-red-600 dark:text-red-400">{saveError(descUpdate.error, 'workitems.detail.updateError')}</p>
              )}
              <div className="flex gap-2">
                <Button size="sm" onClick={saveDesc} disabled={descUpdate.isPending}>
                  {descUpdate.isPending ? t('common.saving') : t('common.save')}
                </Button>
                <Button size="sm" variant="secondary" onClick={() => setEditingDesc(false)}>
                  {t('common.cancel')}
                </Button>
              </div>
            </div>
          ) : (
            <div
              className="border border-transparent hover:border-gray-300 dark:hover:border-gray-600 rounded p-2 min-h-[2rem] cursor-pointer"
              onClick={startEditDesc}
            >
              {ticket.description ? (
                <p className="text-sm text-gray-700 dark:text-gray-300 whitespace-pre-wrap break-words">
                  {ticket.description}
                </p>
              ) : (
                <p className="text-sm text-gray-400 dark:text-gray-500 italic">
                  {t('portal.noDescription')}
                </p>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Tabs */}
      <div className="border-b border-gray-200 dark:border-gray-700 mb-4 flex items-center justify-between">
        <nav className="flex gap-6 pr-8 overflow-x-auto scrollbar-none">
          {tabs.map((tab) => (
            <button
              key={tab.key}
              className={`pb-2 text-sm font-medium border-b-2 whitespace-nowrap ${
                activeTab === tab.key
                  ? 'border-indigo-500 text-indigo-600 dark:text-indigo-400'
                  : 'border-transparent text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-300'
              }`}
              onClick={() => setActiveTab(tab.key)}
            >
              {tab.label}
            </button>
          ))}
        </nav>
        <Tooltip content={sortOrder === 'desc' ? t('common.showingNewestFirst') : t('common.showingOldestFirst')}>
          <button
            className="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 pb-2 flex items-center gap-1"
            onClick={() => setSortOrder((s) => (s === 'desc' ? 'asc' : 'desc'))}
          >
            <span className="text-base lg:text-xs">{sortOrder === 'desc' ? '\u2193' : '\u2191'}</span>
            <span className="hidden lg:inline">{sortOrder === 'desc' ? t('common.newestFirst') : t('common.oldestFirst')}</span>
          </button>
        </Tooltip>
      </div>

      {/* Comments tab */}
      {activeTab === 'comments' && (
        <div>
          <div className="mb-6">
            <textarea
              value={commentBody}
              readOnly={addComment.isPending}
              onChange={(e) => setCommentBody(e.target.value)}
              rows={3}
              placeholder={t('portal.commentPlaceholder')}
              className="block w-full rounded-md border border-gray-300 dark:border-gray-600 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:text-gray-100 dark:placeholder-gray-400"
              onKeyDown={(e) => {
                if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) handleAddComment()
              }}
            />
            {addComment.isError && (
              <p role="alert" className="mt-2 text-sm text-red-600 dark:text-red-400">{saveError(addComment.error, 'portal.commentError')}</p>
            )}
            <div className="mt-2">
              <Button size="sm" onClick={handleAddComment} disabled={addComment.isPending || !commentBody.trim()}>
                {addComment.isPending ? t('comments.adding') : t('comments.add')}
              </Button>
            </div>
          </div>

          {(!comments || comments.length === 0) ? (
            <p className="text-sm text-gray-500 dark:text-gray-400 py-4 text-center">
              {t('portal.noComments')}
            </p>
          ) : (
            <div className="space-y-4">
              {(sortOrder === 'desc' ? [...comments].reverse() : comments).map((c: PortalComment) => (
                <div key={c.id} className="rounded-lg border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800 p-4">
                  <div className="flex items-center gap-2 mb-2">
                    <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{c.author_name}</span>
                    <span className="text-xs text-gray-500 dark:text-gray-400">{new Date(c.created_at).toLocaleString()}</span>
                  </div>
                  <p className="text-sm text-gray-700 dark:text-gray-300 whitespace-pre-wrap break-words">{c.body}</p>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Attachments tab */}
      {activeTab === 'attachments' && (
        <div
          onDrop={handleDrop}
          onDragOver={handleDragOver}
          onDragLeave={handleDragLeave}
          className={`space-y-4 rounded-lg transition-colors ${dragging ? 'bg-indigo-50 dark:bg-indigo-900/20 ring-2 ring-indigo-400 ring-dashed' : ''}`}
        >
          {/* Upload form — matches AttachmentList */}
          <div className="space-y-2 pb-3 border-b border-gray-100 dark:border-gray-700">
            <input
              type="text"
              className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm"
              placeholder={t('attachments.commentPlaceholder')}
              value={uploadComment}
              onChange={(e) => setUploadComment(e.target.value)}
            />
            <div className="flex items-center gap-2">
              <input
                ref={fileInputRef}
                type="file"
                className="flex-1 min-w-0 text-sm text-gray-500 file:mr-2 file:py-1 file:px-3 file:rounded-md file:border-0 file:text-sm file:bg-indigo-50 file:text-indigo-600 dark:file:bg-indigo-900/30 dark:file:text-indigo-400 hover:file:bg-indigo-100"
                onChange={handleFileSelect}
                disabled={uploadMutation.isPending}
              />
              {uploadMutation.isPending && <Spinner size="sm" />}
            </div>
            {uploadMutation.isError && (
              <p className="text-xs text-red-500">{t('attachments.uploadFailed')}</p>
            )}
          </div>

          {/* Attachment list — matches AttachmentList */}
          {(sortOrder === 'desc' ? [...(attachments ?? [])].reverse() : (attachments ?? [])).map((a: PortalAttachment) => (
            <div key={a.id} className="flex items-start gap-3 border-b border-gray-100 dark:border-gray-700 pb-3">
              <div className="flex-1 min-w-0">
                <ScrollableRow gradientFrom="from-gray-50 dark:from-gray-900">
                  <button
                    onClick={() => handleAttachmentClick(a)}
                    className="shrink-0 text-sm font-medium text-indigo-600 dark:text-indigo-400 hover:underline whitespace-nowrap text-start cursor-pointer"
                  >
                    {a.filename}
                  </button>
                </ScrollableRow>
                {editingCommentId === a.id ? (
                  <div className="flex flex-wrap sm:flex-nowrap items-center gap-x-3 gap-y-1 sm:gap-1 mt-0.5">
                    <input
                      type="text"
                      aria-label={t('attachments.editDescription')}
                      className="text-xs border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 rounded px-1.5 py-0.5 min-w-0 basis-full sm:basis-0 grow"
                      value={editCommentDraft}
                      readOnly={updateCommentMutation.isPending}
                      onChange={(e) => setEditCommentDraft(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' && !e.nativeEvent.isComposing) saveAttachmentComment(a.id)
                        if (e.key === 'Escape' && !e.nativeEvent.isComposing) setEditingCommentId(null)
                      }}
                      autoFocus
                    />
                    <button className="text-xs text-indigo-600 dark:text-indigo-400 hover:underline disabled:opacity-50" disabled={updateCommentMutation.isPending} onClick={() => saveAttachmentComment(a.id)}>
                      {t('common.save')}
                    </button>
                    <button className="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300" onClick={() => setEditingCommentId(null)}>
                      {t('common.cancel')}
                    </button>
                  </div>
                ) : a.comment ? (
                  <p
                    className={`text-xs text-gray-500 dark:text-gray-400 mt-0.5 break-words rounded ${isOwnUpload(a) ? 'hover:bg-gray-100 dark:hover:bg-gray-700 cursor-default' : ''}`}
                    onDoubleClick={() => { if (isOwnUpload(a)) startEditAttachmentComment(a) }}
                  >
                    {a.comment}
                  </p>
                ) : null}
                {editingCommentId === a.id && updateCommentMutation.isError && (
                  <p role="alert" className="mt-1 text-xs text-red-600 dark:text-red-400">{saveError(updateCommentMutation.error, 'workitems.detail.updateError')}</p>
                )}
                <p className="text-xs text-gray-500 dark:text-gray-400 mt-0.5">
                  {formatFileSize(a.size_bytes)} &middot; {new Date(a.created_at).toLocaleString()}
                </p>
                {failedDownload?.url === a.download_url && (
                  <p role="alert" className="mt-1 text-xs text-red-600 dark:text-red-400 break-words">{t('attachments.downloadFailed', { filename: a.filename })}</p>
                )}
              </div>
              <div className="flex items-center gap-1 shrink-0">
                {isOwnUpload(a) && (
                  <Tooltip content={t('attachments.editDescription')}>
                    <button
                      className="p-1 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 rounded hover:bg-gray-100 dark:hover:bg-gray-700 disabled:opacity-50"
                      aria-label={t('attachments.editDescription')}
                      disabled={updateCommentMutation.isPending}
                      onClick={() => startEditAttachmentComment(a)}
                    >
                      <Pencil className="h-4 w-4" />
                    </button>
                  </Tooltip>
                )}
                <Tooltip content={t('preview.download')}>
                  <button
                    className="p-1 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 rounded hover:bg-gray-100 dark:hover:bg-gray-700"
                    aria-label={t('preview.download')}
                    onClick={() => download(a.download_url, a.filename)}
                  >
                    <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                      <path strokeLinecap="round" strokeLinejoin="round" d="M8 2v8m0 0l-3-3m3 3l3-3M3 12h10" />
                    </svg>
                  </button>
                </Tooltip>
                {isOwnUpload(a) && (
                  <Tooltip content={t('common.delete')}>
                    <button
                      className="p-1 text-red-400 hover:text-red-600 dark:hover:text-red-300 rounded hover:bg-gray-100 dark:hover:bg-gray-700"
                      aria-label={t('common.delete')}
                      onClick={() => askDeleteAttachment(a)}
                    >
                      <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                        <path strokeLinecap="round" strokeLinejoin="round" d="M3 4h10M6 4V3a1 1 0 011-1h2a1 1 0 011 1v1m2 0v9a1 1 0 01-1 1H5a1 1 0 01-1-1V4h8zM7 7v4M9 7v4" />
                      </svg>
                    </button>
                  </Tooltip>
                )}
              </div>
            </div>
          ))}

          {(attachments ?? []).length === 0 && (
            <p className="text-sm text-gray-400 italic">{t('attachments.noAttachments')}</p>
          )}

          {/* Delete confirmation modal */}
          <Modal open={!!deleteTarget} onClose={() => setDeleteTarget(null)} title={t('attachments.deleteTitle')}>
            <p className="text-sm text-gray-600 dark:text-gray-300 mb-4 break-words">
              {t('attachments.deleteConfirm')} <strong>{deleteTarget?.filename}</strong>
            </p>
            {deleteMutation.isError && (
              <p role="alert" className="mb-4 text-sm text-red-600 dark:text-red-400">{saveError(deleteMutation.error, 'attachments.deleteFailed')}</p>
            )}
            <div className="flex justify-end gap-3">
              <Button variant="secondary" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</Button>
              <Button variant="danger" autoFocus disabled={deleteMutation.isPending} onClick={handleDeleteAttachment}>
                {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
              </Button>
            </div>
          </Modal>
        </div>
      )}
      <FilePreviewModal target={previewTarget} onClose={() => setPreviewTarget(null)} />
    </div>
  )
}
