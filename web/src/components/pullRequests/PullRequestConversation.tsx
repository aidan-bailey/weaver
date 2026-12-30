import { useMemo, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { PullRequestAuthor, PullRequestComment, PullRequestDetail, PullRequestEvent } from '@/api/pullRequests'
import { Avatar } from '@/components/ui/Avatar'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { Button } from '@/components/ui/Button'
import { ConfirmCheck } from '@/components/ui/ConfirmCheck'
import { getMarkdownComponents } from '@/components/ui/markdownComponents'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from '@/components/ui/styles'
import { PullRequestTime } from '@/components/pullRequests/PullRequestBits'
import {
  useCreatePullRequestComment,
  useDeletePullRequestComment,
  useUpdatePullRequestComment,
} from '@/hooks/usePullRequests'
import { useConfirmFeedback } from '@/hooks/useConfirmFeedback'
import { getLocalizedError } from '@/utils/apiError'
import { buildTimeline, commentEditUnsaved, eventLine } from '@/utils/pullRequests'

// Written by Weaver project members, so it renders as item comments do.
const MARKDOWN_COMPONENTS = getMarkdownComponents()
const CARD = 'rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-700 dark:bg-gray-800'
const LINK_BUTTON =
  'px-2 py-1.5 rounded-md text-xs font-medium text-gray-500 hover:text-gray-900 hover:bg-gray-100 dark:text-gray-400 dark:hover:text-gray-100 dark:hover:bg-gray-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500'

/** The comment being edited and its text so far; the page holds it so an unsaved edit blocks leaving. */
export interface CommentEdit {
  id: string
  body: string
}

interface PullRequestConversationProps {
  projectKey: string
  pr: PullRequestDetail
  events: PullRequestEvent[] | undefined
  eventsError: unknown
  comments: PullRequestComment[] | undefined
  commentsError: unknown
  /** The viewer's account ID. */
  userId: string | undefined
  /** A viewer: no Edit, Delete or comment box. */
  readOnly: boolean
  /** Whether the viewer may delete someone else's comment (a project owner or admin, or a global admin). */
  canModerate: boolean
  draft: string
  onDraftChange: (value: string) => void
  editing: CommentEdit | null
  onEditingChange: (value: CommentEdit | null) => void
  /** The page's unsaved-changes guard: switching to another comment's edit asks first when the open one is unsaved. */
  guard: (action: () => void) => void
}

function Who({ author, size = 'xs' }: { author: PullRequestAuthor | null; size?: 'xs' | 'sm' }) {
  const { t } = useTranslation()
  const name = author?.display_name ?? t('pullRequests.deletedUser')
  return (
    <>
      <Avatar name={name} avatarUrl={author?.avatar_url ?? undefined} agentIcon={author?.agent_icon} size={size} />
      <span className="font-medium text-gray-900 dark:text-gray-100"><UserName name={name} user={author} /></span>
    </>
  )
}

function submitShortcut(e: KeyboardEvent, submit: () => void) {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault()
    submit()
  }
}

/** The description, then the events and comments by time, then the comment box. */
export function PullRequestConversation(props: PullRequestConversationProps) {
  const { t } = useTranslation()
  const { projectKey, pr, events, comments, userId, readOnly, canModerate, draft, onDraftChange, editing, onEditingChange, guard } = props
  const repoId = pr.repository.id
  const create = useCreatePullRequestComment(projectKey, repoId, pr.number)
  const update = useUpdatePullRequestComment(projectKey, repoId, pr.number)
  const remove = useDeletePullRequestComment(projectKey, repoId, pr.number)
  const { confirmed, showConfirm } = useConfirmFeedback(2000)
  const [deleting, setDeleting] = useState<PullRequestComment | null>(null)
  const [deleteError, setDeleteError] = useState('')

  const timeline = useMemo(() => buildTimeline(events ?? [], comments ?? []), [events, comments])
  const loading = (events === undefined && !props.eventsError) || (comments === undefined && !props.commentsError)
  const loadError = props.eventsError ?? props.commentsError

  async function submitComment() {
    if (draft.trim() === '' || create.isPending) return
    try {
      await create.mutateAsync(draft)
      onDraftChange('')
      showConfirm()
    } catch {
      // Shown from the mutation's error below the box; the draft stays.
    }
  }

  async function saveEdit() {
    if (!editing || editing.body.trim() === '' || update.isPending) return
    try {
      await update.mutateAsync({ commentId: editing.id, body: editing.body })
      onEditingChange(null)
    } catch {
      // Shown from the mutation's error in the card; the text stays.
    }
  }

  async function confirmDelete() {
    if (!deleting || remove.isPending) return
    try {
      await remove.mutateAsync(deleting.id)
      setDeleting(null)
    } catch (err) {
      setDeleteError(getLocalizedError(err, t, 'pullRequests.comment.deleteFailed'))
    }
  }

  function renderComment(c: PullRequestComment) {
    const isAuthor = !!userId && c.author?.id === userId
    const isEditing = editing?.id === c.id
    return (
      <article key={c.id} data-testid="pull-request-comment" className={`${CARD} space-y-2`}>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Who author={c.author} />
          <span className={MUTED}>
            <PullRequestTime iso={c.created_at} />
          </span>
          {c.edit_count > 0 && <span className={`text-xs ${MUTED}`}>{t('pullRequests.comment.edited')}</span>}
          {!readOnly && !isEditing && (
            <span className="-my-1.5 -me-2 ms-auto flex items-center">
              {isAuthor && (
                <button
                  type="button"
                  className={LINK_BUTTON}
                  onClick={() => {
                    const start = () => {
                      update.reset()
                      onEditingChange({ id: c.id, body: c.body })
                    }
                    if (commentEditUnsaved(editing, comments)) guard(start)
                    else start()
                  }}
                >
                  {t('common.edit')}
                </button>
              )}
              {(isAuthor || canModerate) && (
                <button
                  type="button"
                  className={LINK_BUTTON}
                  onClick={() => {
                    remove.reset()
                    setDeleteError('')
                    setDeleting(c)
                  }}
                >
                  {t('common.delete')}
                </button>
              )}
            </span>
          )}
        </div>
        {isEditing ? (
          <div className="space-y-2">
            <textarea
              aria-label={t('pullRequests.comment.editLabel')}
              rows={4}
              value={editing.body}
              onChange={(e) => onEditingChange({ id: c.id, body: e.target.value })}
              onKeyDown={(e) => submitShortcut(e, () => void saveEdit())}
              className={TEXT_INPUT}
            />
            {update.isError && (
              <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
                {getLocalizedError(update.error, t, 'pullRequests.comment.updateFailed')}
              </p>
            )}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="secondary" size="sm" onClick={() => onEditingChange(null)}>
                {t('common.cancel')}
              </Button>
              <Button type="button" size="sm" disabled={editing.body.trim() === '' || update.isPending} onClick={() => void saveEdit()}>
                {update.isPending ? t('common.saving') : t('common.save')}
              </Button>
            </div>
          </div>
        ) : (
          <div className="prose prose-sm max-w-none break-words text-gray-900 dark:prose-invert dark:text-gray-100">
            <Markdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
              {c.body}
            </Markdown>
          </div>
        )}
      </article>
    )
  }

  function renderEvent(event: PullRequestEvent) {
    const line = eventLine(event, projectKey, pr.base_branch)
    const actorName = event.actor?.display_name ?? t('common.system')
    return (
      <li key={event.id} data-testid="pull-request-event" className={`flex flex-wrap items-center gap-x-1.5 px-1 text-sm ${MUTED}`}>
        {!line.sentence && (
          <>
            <AgentAvatar name={actorName} user={event.actor} />
            <span className="font-medium text-gray-700 dark:text-gray-300">
              <UserName name={actorName} user={event.actor} />
            </span>
          </>
        )}
        <span>{t(line.key, line.params)}</span>
        <span aria-hidden="true">·</span>
        <PullRequestTime iso={event.created_at} />
      </li>
    )
  }

  return (
    <div className="space-y-4">
      <section className={`${CARD} space-y-2`} aria-label={t('pullRequests.open.description')}>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Who author={pr.author} />
          <span className={MUTED}>
            <PullRequestTime iso={pr.created_at} />
          </span>
        </div>
        {pr.description.trim() ? (
          <div className="prose prose-sm max-w-none break-words text-gray-900 dark:prose-invert dark:text-gray-100">
            <Markdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
              {pr.description}
            </Markdown>
          </div>
        ) : (
          <p className={`text-sm italic ${MUTED}`}>{t('pullRequests.noDescription')}</p>
        )}
      </section>

      {loadError != null && (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {getLocalizedError(loadError, t, 'pullRequests.timelineFailed')}
        </p>
      )}
      {loading && <Spinner />}
      {timeline.length > 0 && (
        <ol className="space-y-3">
          {timeline.map((entry) =>
            entry.kind === 'event' ? (
              renderEvent(entry.event)
            ) : (
              <li key={entry.comment.id}>{renderComment(entry.comment)}</li>
            ),
          )}
        </ol>
      )}

      {!readOnly && (
        <section className="space-y-2">
          <label htmlFor="pull-request-comment-box" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
            {t('pullRequests.comment.add')}
          </label>
          <textarea
            id="pull-request-comment-box"
            rows={4}
            value={draft}
            onChange={(e) => onDraftChange(e.target.value)}
            onKeyDown={(e) => submitShortcut(e, () => void submitComment())}
            className={TEXT_INPUT}
          />
          {create.isError && (
            <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
              {getLocalizedError(create.error, t, 'pullRequests.comment.createFailed')}
            </p>
          )}
          <div className="flex items-center justify-end gap-2">
            <ConfirmCheck visible={confirmed} />
            <Button type="button" disabled={draft.trim() === '' || create.isPending} onClick={() => void submitComment()}>
              {create.isPending ? t('pullRequests.comment.sending') : t('pullRequests.comment.submit')}
            </Button>
          </div>
        </section>
      )}

      <Modal open={deleting !== null} onClose={() => setDeleting(null)} title={t('pullRequests.comment.deleteTitle')}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('pullRequests.comment.deleteBody')}</p>
          {deleteError && (
            <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
              {deleteError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={() => setDeleting(null)}>
              {t('common.cancel')}
            </Button>
            <Button type="button" variant="danger" disabled={remove.isPending} onClick={() => void confirmDelete()}>
              {t('common.delete')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
