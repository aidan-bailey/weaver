import { useMemo, useState } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Spinner } from '@/components/ui/Spinner'
import { Tabs } from '@/components/ui/Tabs'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { AgentNotices } from '@/components/agent/AgentNotices'
import { EditPullRequestModal } from '@/components/pullRequests/EditPullRequestModal'
import { MergePullRequestModal } from '@/components/pullRequests/MergePullRequestModal'
import { PullRequestCommits } from '@/components/pullRequests/PullRequestCommits'
import { PullRequestConversation, type CommentEdit } from '@/components/pullRequests/PullRequestConversation'
import { PullRequestFiles } from '@/components/pullRequests/PullRequestFiles'
import { PullRequestBackLink, PullRequestHeader } from '@/components/pullRequests/PullRequestHeader'
import { PullRequestGitHubNotice } from '@/components/pullRequests/PullRequestGitHubNotice'
import { PullRequestNotices } from '@/components/pullRequests/PullRequestNotices'
import { PullRequestSendNotice } from '@/components/pullRequests/PullRequestSendNotice'
import { PullRequestSidebar } from '@/components/pullRequests/PullRequestSidebar'
import { useAuth } from '@/contexts/AuthContext'
import { useConfirmFeedback } from '@/hooks/useConfirmFeedback'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import { useCloseAgents } from '@/hooks/useAgentSession'
import { useDockPageItem } from '@/hooks/useDock'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useMembers } from '@/hooks/useProjects'
import {
  useClosePullRequest,
  useMergePullRequest,
  usePullRequest,
  usePullRequestComments,
  usePullRequestCompare,
  usePullRequestEvents,
  useReopenPullRequest,
  useRetryPullRequestGitHub,
} from '@/hooks/usePullRequests'
import type { Notice } from '@/api/loomTypes'
import { getErrorKey, getLocalizedError, isNotFound } from '@/utils/apiError'
import { localTimeFormatter } from '@/utils/localTime'
import { initialOpenKeys } from '@/utils/patchKeys'
import {
  commentEditUnsaved,
  compareView,
  countLabel,
  githubNotice,
  mergeBlock,
  parsePullRoute,
  pullRequestNotices,
  pullTabFromParam,
  type CompareView,
} from '@/utils/pullRequests'
import { itemMoveNotices } from '@/utils/workflowSettings'

/** The tab's label with its count after it; no count while the compare has not answered. */
function tabLabel(label: string, count: string | null): string {
  return count === null ? label : `${label} ${count}`
}

/** A pull request: header, notices, the Conversation, Commits and Files tabs, and the sidebar. */
export function PullRequestPage() {
  const { t, i18n } = useTranslation()
  const { projectKey = '', repoId, number } = useParams<{ projectKey: string; repoId: string; number: string }>()
  const { p } = useNamespacePath()
  const { activeNamespace } = useNamespaceContext()
  const { user } = useAuth()
  const [searchParams, setSearchParams] = useSearchParams()
  const route = parsePullRoute(repoId, number)
  const tab = pullTabFromParam(searchParams.get('tab'))

  const { data: members } = useMembers(projectKey)
  const { data: pr, error } = usePullRequest(projectKey, route)
  const { data: events, error: eventsError } = usePullRequestEvents(projectKey, route)
  const { data: comments, error: commentsError } = usePullRequestComments(projectKey, route)
  // A pull request that never reached the mirror has nothing to compare, so the request is held back.
  const compareEnabled = !!pr && pr.head_commit !== null
  const compare = usePullRequestCompare(projectKey, route, { enabled: compareEnabled })
  const closeMutation = useClosePullRequest(projectKey, route?.repoId ?? '', route?.number ?? 0)
  const reopenMutation = useReopenPullRequest(projectKey, route?.repoId ?? '', route?.number ?? 0)
  const retryMutation = useRetryPullRequestGitHub(projectKey, route?.repoId ?? '', route?.number ?? 0)
  const mergeMutation = useMergePullRequest(
    projectKey,
    route?.repoId ?? '',
    route?.number ?? 0,
    pr?.items.find((i) => i.session_item)?.item_number ?? null,
  )

  // The pull request is its session item's page: the dock follows that item, and its top line names the pull request.
  // Until the pull request answers (while its query runs, as `usePullRequest` enables it) the page is pending, so the
  // dock keeps the item it had instead of passing through a page with none.
  const sessionItem = pr?.items.find((i) => i.session_item)
  useDockPageItem(
    pr && sessionItem ? { namespace: activeNamespace?.slug ?? 'default', projectKey, itemNumber: sessionItem.item_number } : null,
    pr?.number ?? null,
    !!projectKey && route !== null && !pr && !error,
  )

  const { confirmed: pullSaved, showConfirm: showPullSaved } = useConfirmFeedback(2000)
  const [editingPull, setEditingPull] = useState(false)
  const [stateError, setStateError] = useState('')
  // The head the open merge dialog asks to land, read when Merge was pressed and never from a later refetch.
  const [mergeHead, setMergeHead] = useState<string | null>(null)
  // The lines for the linked items the last merge did not move.
  const [moveNotices, setMoveNotices] = useState<Notice[]>([])
  // The line that says the merge's close was asked.
  const [closeNotices, setCloseNotices] = useState<Notice[]>([])
  const close = useCloseAgents()
  const [draft, setDraft] = useState('')
  const [editing, setEditing] = useState<CommentEdit | null>(null)
  // The files open once the first compare answer arrives, then are the reader's.
  const [openFiles, setOpenFiles] = useState<Set<string>>(new Set())
  const [filesSeeded, setFilesSeeded] = useState(false)
  if (!filesSeeded && compare.data) {
    setFilesSeeded(true)
    setOpenFiles(initialOpenKeys(compare.data.files))
  }

  const dirty = draft.trim() !== '' || commentEditUnsaved(editing, comments)
  const { guard, modal: discardModal } = useDirtyGuard(dirty)

  // Who may do what, as the item page decides it: the members list, with a global admin counting as owner.
  const role = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const readOnly = !(user?.global_role === 'admin' || (role !== null && role !== 'viewer'))
  const canModerate = user?.global_role === 'admin' || role === 'owner' || role === 'admin'

  const backTo = p(`/projects/${projectKey}/pull-requests`)

  const view: CompareView = useMemo(
    () =>
      compareView({
        data: compare.data,
        error: compare.error,
        errorKey: getErrorKey(compare.error),
        enabled: compareEnabled,
      }),
    [compare.data, compare.error, compareEnabled],
  )

  function switchTab(next: string) {
    const params = new URLSearchParams(searchParams)
    params.set('tab', next)
    setSearchParams(params, { replace: true })
  }

  function toggleFile(key: string) {
    setOpenFiles((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  async function changeState(mutation: typeof closeMutation) {
    setStateError('')
    try {
      await mutation.mutateAsync()
    } catch (err) {
      setStateError(getLocalizedError(err, t, 'pullRequests.stateFailed'))
    }
  }

  async function retryGitHub() {
    setStateError('')
    try {
      await retryMutation.mutateAsync()
    } catch (err) {
      setStateError(getLocalizedError(err, t, 'pullRequests.stateFailed'))
    }
  }

  async function merge(head: string, closeAfter: boolean) {
    setStateError('')
    setMoveNotices([])
    setCloseNotices([])
    // The session item is read before the merge is awaited: the refetch after it may no longer name it.
    const target = sessionItem
      ? { projectKey, itemNumber: sessionItem.item_number, namespace: activeNamespace?.slug ?? 'default' }
      : null
    try {
      const merged = await mergeMutation.mutateAsync(head)
      setMoveNotices(itemMoveNotices(merged.item_moves ?? [], t, localTimeFormatter(i18n.language)))
    } catch (err) {
      setStateError(getLocalizedError(err, t, 'pullRequests.merge.failed'))
      setMergeHead(null)
      return
    }
    setMergeHead(null)
    if (!closeAfter || !target) return
    try {
      await close(target)
      setCloseNotices([{ text: t('pullRequests.merge.sessionClosing'), error: false, at: new Date().toISOString() }])
    } catch (err) {
      // The session is already gone (the merge's own transition may have closed it): nothing to report.
      const key = getErrorKey(err)
      if (key === 'agent_session_gone' || key === 'agent_session_not_found') return
      setStateError(t('pullRequests.merge.closeFailed', { reason: getLocalizedError(err, t, 'agent.close.requestFailed') }))
    }
  }

  const notFound = route === null || isNotFound(error)
  if (notFound || !pr) {
    return (
      <div className="max-w-6xl mx-auto space-y-6">
        <PullRequestBackLink to={backTo} guard={guard} />
        {discardModal}
        {notFound ? (
          <p className={`text-sm ${MUTED}`}>{t('pullRequests.notFound')}</p>
        ) : error ? (
          <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
            {getLocalizedError(error, t, 'pullRequests.loadOneFailed')}
          </p>
        ) : (
          <div className="flex justify-center py-12">
            <Spinner size="lg" />
          </div>
        )}
      </div>
    )
  }

  const notices = pullRequestNotices(pr, {
    errorKey: getErrorKey(compare.error),
    alreadyInBase: compare.data?.already_in_base,
    landedInBase: compare.data?.landed_in_base,
  })
  const ghNotice = githubNotice(pr)
  const ready = view.kind === 'ready' ? view.compare : null
  const tabs = [
    { key: 'conversation', label: tabLabel(t('pullRequests.tab.conversation'), comments ? String(comments.length) : null) },
    {
      key: 'commits',
      label: tabLabel(t('pullRequests.tab.commits'), ready ? countLabel(ready.commits.length, ready.commits_truncated) : null),
    },
    {
      key: 'files',
      label: tabLabel(t('pullRequests.tab.files'), ready ? countLabel(ready.files.length, ready.files_truncated) : null),
    },
  ]

  return (
    <div className="max-w-6xl mx-auto space-y-6">
      <PullRequestHeader
        pr={pr}
        backTo={backTo}
        guard={guard}
        readOnly={readOnly}
        onEdit={() => setEditingPull(true)}
        onClose={() => void changeState(closeMutation)}
        onReopen={() => void changeState(reopenMutation)}
        onMerge={() => setMergeHead(pr.head_commit)}
        mergeBlocked={mergeBlock(pr)}
        pending={closeMutation.isPending || reopenMutation.isPending || mergeMutation.isPending}
        error={stateError}
        saved={pullSaved}
      />
      {moveNotices.length > 0 && (
        <div data-testid="pull-request-item-move-notices" className="space-y-1">
          <AgentNotices notices={moveNotices} />
        </div>
      )}
      {closeNotices.length > 0 && (
        <div data-testid="pull-request-close-notices" className="space-y-1">
          <AgentNotices notices={closeNotices} />
        </div>
      )}
      {ghNotice && (
        <PullRequestGitHubNotice pr={pr} notice={ghNotice} readOnly={readOnly} retrying={retryMutation.isPending} onRetry={() => void retryGitHub()} />
      )}
      <PullRequestNotices pr={pr} notices={notices} />
      <PullRequestSendNotice
        repoId={pr.repository.id}
        base={pr.base_branch}
        prState={pr.state}
        landedInBase={compare.data?.landed_in_base}
        githubNumber={pr.github?.number ?? null}
      />
      <Tabs tabs={tabs} activeTab={tab} onTabChange={switchTab} />
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
        <div className="min-w-0">
          {tab === 'conversation' && (
            <PullRequestConversation
              projectKey={projectKey}
              pr={pr}
              events={events}
              eventsError={eventsError}
              comments={comments}
              commentsError={commentsError}
              userId={user?.id}
              readOnly={readOnly}
              canModerate={canModerate}
              draft={draft}
              onDraftChange={setDraft}
              editing={editing}
              onEditingChange={setEditing}
              guard={guard}
            />
          )}
          {tab === 'commits' && <PullRequestCommits view={view} />}
          {tab === 'files' && <PullRequestFiles view={view} open={openFiles} onToggle={toggleFile} />}
        </div>
        <PullRequestSidebar projectKey={projectKey} pr={pr} guard={guard} readOnly={readOnly} />
      </div>
      {editingPull && (
        <EditPullRequestModal projectKey={projectKey} pr={pr} onClose={() => setEditingPull(false)} onSaved={showPullSaved} />
      )}
      {mergeHead !== null && (
        <MergePullRequestModal
          pr={pr}
          head={mergeHead}
          canClose={!!sessionItem}
          pending={mergeMutation.isPending}
          onConfirm={(closeAfter) => void merge(mergeHead, closeAfter)}
          onClose={() => setMergeHead(null)}
        />
      )}
      {discardModal}
    </div>
  )
}
