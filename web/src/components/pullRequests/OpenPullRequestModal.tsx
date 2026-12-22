import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from '@/components/ui/styles'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useOpenableSessions, useOpenPullRequest } from '@/hooks/usePullRequests'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getErrorKey, getErrorParams, getLocalizedError } from '@/utils/apiError'
import { toUrlSegment } from '@/utils/namespaceUrl'
import { newestFreeSession, openConflictKind, pullRef, pullRequestPath, sessionsNewestFirst } from '@/utils/pullRequests'

interface OpenPullRequestModalProps {
  projectKey: string
  itemNumber: number
  defaultTitle: string
  onClose: () => void
  /** Opens this session's pull request: no session list is read or offered, and `label` (its branch) names it. */
  session?: { id: string; label: string }
  /** The project's namespace slug when it is not the active one; the requests, keys and the new pull request's link follow it. */
  namespace?: string
  /** Called after the pull request is opened, or was already open, instead of going to its page; the dialog then closes. */
  onOpened?: () => void
}

/** Opens a pull request from one of the item's sessions, then goes to the new pull request's page (or calls `onOpened`). */
export function OpenPullRequestModal({ projectKey, itemNumber, defaultTitle, onClose, session, namespace, onOpened }: OpenPullRequestModalProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { guardedNavigate } = useNavigationGuard()
  const sessionsQuery = useOpenableSessions(projectKey, itemNumber, { enabled: !session, namespace })
  const openMutation = useOpenPullRequest(projectKey, itemNumber, namespace)
  const [choice, setChoice] = useState('')
  const [title, setTitle] = useState(defaultTitle)
  const [description, setDescription] = useState('')
  const [error, setError] = useState('')
  const projectBase = namespace ? `/${toUrlSegment(namespace)}/projects/${projectKey}` : p(`/projects/${projectKey}`)

  const sessions = sessionsQuery.data ? sessionsNewestFirst(sessionsQuery.data) : []
  const free = sessionsQuery.data ? newestFreeSession(sessionsQuery.data) : null
  // The user's pick holds while that session is still offered and free; otherwise the newest free one is selected.
  const picked = sessions.find((s) => s.id === choice && s.open_pull_request === null)
  const sessionId = session?.id ?? picked?.id ?? free?.id ?? ''

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (sessionId === '' || openMutation.isPending) return
    if (title.trim() === '') {
      setError(t('pullRequests.open.titleRequired'))
      return
    }
    setError('')
    try {
      const created = await openMutation.mutateAsync({ session_id: sessionId, title, description })
      if (onOpened) {
        onOpened()
        onClose()
        return
      }
      // Close first; the navigation then unmounts the item page, so nothing here updates state afterwards.
      onClose()
      guardedNavigate(pullRequestPath(projectBase, created.repository.id, created.number))
    } catch (err) {
      const conflict = openConflictKind(getErrorKey(err), getErrorParams(err))
      // The session's pull request was opened meanwhile (by the agent, or another person): the refetch shows it.
      if (onOpened && conflict === 'session') {
        onOpened()
        onClose()
        return
      }
      // Another pull request holds the branch; the dialog says which.
      if (conflict === 'branch') {
        setError(t('errors.pull_request_already_open_on_branch', getErrorParams(err)))
        return
      }
      setError(getLocalizedError(err, t, 'pullRequests.openFailed'))
    }
  }

  const fields = (
    <>
      <Input
        id="open-pull-request-title"
        label={t('pullRequests.open.titleLabel')}
        requiredMarker
        value={title}
        onChange={(e) => setTitle(e.target.value)}
      />
      <div className="space-y-1">
        <label htmlFor="open-pull-request-description" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
          {t('pullRequests.open.description')}
        </label>
        <textarea
          id="open-pull-request-description"
          rows={5}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          className={TEXT_INPUT}
        />
      </div>
    </>
  )

  function renderBody() {
    if (session) {
      return (
        <>
          <p className={`font-mono text-xs ${MUTED}`}>{t('agent.branch', { branch: session.label })}</p>
          {fields}
        </>
      )
    }
    if (sessionsQuery.error && !sessionsQuery.data) {
      return <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(sessionsQuery.error, t, 'pullRequests.open.sessionsFailed')}</p>
    }
    if (sessionsQuery.isPending) return <Spinner />
    if (sessions.length === 0) return <p className={`text-sm ${MUTED}`}>{t('pullRequests.open.noSessions')}</p>
    if (free === null) {
      return (
        <div className="space-y-2">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('pullRequests.open.allOpen')}</p>
          <ul className="list-disc space-y-1 pl-5 text-sm">
            {sessions.map((s) =>
              s.open_pull_request ? (
                <li key={s.id}>
                  <Link
                    to={pullRequestPath(projectBase, s.open_pull_request.repository_id, s.open_pull_request.number)}
                    className="text-indigo-600 hover:underline dark:text-indigo-400"
                  >
                    {pullRef({ repository: s.repository, number: s.open_pull_request.number })}
                  </Link>
                </li>
              ) : null,
            )}
          </ul>
        </div>
      )
    }
    return (
      <>
        <Select
          id="open-pull-request-session"
          label={t('pullRequests.open.session')}
          value={sessionId}
          onChange={(e) => setChoice(e.target.value)}
        >
          {sessions.map((s) => (
            <option key={s.id} value={s.id} disabled={s.open_pull_request !== null}>
              {s.open_pull_request
                ? t('pullRequests.open.sessionHasPull', {
                    title: s.title,
                    ref: pullRef({ repository: s.repository, number: s.open_pull_request.number }),
                  })
                : `${s.title} (${s.branch})`}
            </option>
          ))}
        </Select>
        {fields}
      </>
    )
  }

  // While the open is in flight the dialog stays: dismissed, it would still navigate to the new pull request.
  const opening = openMutation.isPending
  const close = () => {
    if (!opening) onClose()
  }

  return (
    <Modal open onClose={close} dismissable={!opening} title={t('pullRequests.open.title')}>
      <form onSubmit={(e) => void submit(e)} className="space-y-4">
        {renderBody()}
        {error && <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" disabled={opening} onClick={close}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={sessionId === '' || opening}>
            {opening ? t('pullRequests.open.submitting') : t('pullRequests.open.submit')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
