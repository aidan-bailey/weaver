import { useTranslation } from 'react-i18next'
import type { RepoSend, RepoSendState } from '@/api/repoSend'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { MONO_BLOCK } from '@/components/agent/styles'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useRepoSendState, useRequestRepoSend } from '@/hooks/useRepoSend'
import { getLocalizedError } from '@/utils/apiError'
import { shortHash } from '@/utils/pullRequests'
import { relativeTime } from '@/utils/relativeTime'
import { sendDialogView } from '@/utils/repoSend'

interface SendToGitHubDialogProps {
  repoId: string
  branch: string
  open: boolean
  onClose: () => void
}

/** What sending a branch to GitHub would do, the latest send's outcome, and the Send button when there is something to send. */
export function SendToGitHubDialog({ repoId, branch, open, onClose }: SendToGitHubDialogProps) {
  const { t, i18n } = useTranslation()
  const query = useRepoSendState(repoId, branch, open)
  const request = useRequestRepoSend(repoId)
  const state = query.data

  function close() {
    request.reset()
    onClose()
  }

  async function send(current: RepoSendState) {
    if (!current.commit) return
    try {
      await request.mutateAsync({ branch, commit: current.commit, upstream_commit: current.upstream_commit })
    } catch {
      // The refusal shows under the body from the mutation, and the state is read again.
    }
  }

  const view = state ? sendDialogView(state) : null
  const canSend = view?.body.kind === 'ahead' || view?.body.kind === 'new'
  const ago = (iso: string) => relativeTime(iso, Date.now(), i18n.language)

  return (
    <Modal open={open} onClose={close} title={t('repositories.send.title', { branch })}>
      <div className="space-y-4" data-testid="send-dialog">
        {!state && query.isError && (
          <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(query.error, t, 'repositories.send.stateFailed')}</p>
        )}
        {!state && !query.isError && (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        )}
        {state && view && (
          <>
            <Status view={view} ago={ago} />
            <Body state={state} view={view} ago={ago} />
          </>
        )}
        {request.error && (
          <p role="alert" data-testid="send-dialog-refusal" className={`text-sm ${ERROR_TEXT}`}>
            {getLocalizedError(request.error, t, 'repositories.send.actionFailed')}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={close}>
            {t(canSend ? 'common.cancel' : 'common.close')}
          </Button>
          {state && canSend && (
            <Button
              type="button"
              data-testid="send-dialog-confirm"
              disabled={request.isPending || query.isFetching || !state.commit}
              onClick={() => void send(state)}
            >
              {t('repositories.send.confirm')}
            </Button>
          )}
        </div>
      </div>
    </Modal>
  )
}

type View = ReturnType<typeof sendDialogView>

/** The line that says a send is under way, done or failed, and GitHub's words for a failure. */
function Status({ view, ago }: { view: View; ago: (iso: string) => string }) {
  const { t } = useTranslation()
  if (view.body.kind === 'sending') {
    return (
      <p role="status" data-testid="send-dialog-status" className="text-sm text-gray-700 dark:text-gray-300">
        {t('repositories.send.sending', { commit: shortHash(view.body.commit) })}
      </p>
    )
  }
  if (view.sent) return <SentLine send={view.sent} ago={ago} />
  if (view.failed) {
    const { error_key: key, detail } = view.failed
    return (
      <div className="space-y-2">
        <p role="alert" data-testid="send-dialog-status" className={`text-sm ${ERROR_TEXT}`}>
          {key ? t(`errors.${key}`, { defaultValue: t('repositories.send.failed') }) : t('repositories.send.failed')}
        </p>
        {/* GitHub's words, drawn as text. */}
        {detail && (
          <pre data-testid="send-dialog-detail" className={MONO_BLOCK}>
            {detail}
          </pre>
        )}
      </div>
    )
  }
  return null
}

function SentLine({ send, ago }: { send: RepoSend; ago: (iso: string) => string }) {
  const { t } = useTranslation()
  const params = { commit: shortHash(send.commit), when: ago(send.finished_at ?? send.requested_at), name: send.requested_by?.display_name }
  return (
    <p role="status" data-testid="send-dialog-status" className="text-sm text-gray-700 dark:text-gray-300">
      {send.requested_by ? t('repositories.send.sent', params) : t('repositories.send.sentNoName', params)}
    </p>
  )
}

/** The state's row of spec section 6: what the branch is against GitHub's, and the commits that would go. */
function Body({ state, view, ago }: { state: RepoSendState; view: View; ago: (iso: string) => string }) {
  const { t } = useTranslation()
  const { body } = view
  const branch = state.branch
  const text = 'text-sm text-gray-700 dark:text-gray-300'
  switch (body.kind) {
    case 'sending':
      return null
    case 'blocked':
      return <p className={text}>{t(`errors.${body.errorKey}`)}</p>
    case 'same':
      // A send that just landed has its own line above.
      return view.sent ? null : <p className={text}>{t('repositories.send.same', { branch })}</p>
    case 'behind':
      return <p className={text}>{t('repositories.send.behind', { branch })}</p>
    case 'diverged':
      return <p className={text}>{t('repositories.send.diverged', { branch, count: state.behind })}</p>
    case 'new':
    case 'ahead':
      return (
        <div className="space-y-3">
          {body.kind === 'new' ? (
            <p className={text}>{t('repositories.send.new', { branch })}</p>
          ) : (
            <p className={text}>{t('repositories.send.aheadCount', { branch, count: state.ahead })}</p>
          )}
          {state.commits.length > 0 && (
            <ul data-testid="send-dialog-commits" className="space-y-2 sm:space-y-1">
              {state.commits.map((commit) => (
                <li key={commit.hash} className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-sm">
                  <code className="shrink-0 font-mono text-xs text-gray-500 dark:text-gray-400">{shortHash(commit.hash)}</code>
                  <span className="order-first min-w-0 basis-full break-words text-gray-900 dark:text-gray-100 sm:order-none sm:flex-1 sm:truncate">{commit.subject}</span>
                  <span className={`min-w-0 truncate text-xs sm:shrink-0 ${MUTED}`}>
                    {commit.author} · {ago(commit.authored_at)}
                  </span>
                </li>
              ))}
            </ul>
          )}
          {body.kind === 'new' && state.commits.length === 0 && <p className={text}>{t('repositories.send.newNoCommits')}</p>}
          {state.commits_truncated && state.ahead > state.commits.length && (
            <p className={`text-xs ${MUTED}`}>{t('repositories.send.moreCommits', { count: state.ahead - state.commits.length })}</p>
          )}
          {state.upstream_commit && state.synced_at && (
            <p className={`text-xs ${MUTED}`}>
              {t('repositories.send.upstreamAt', { branch, commit: shortHash(state.upstream_commit), when: ago(state.synced_at) })}
            </p>
          )}
          <p className={`text-xs ${MUTED}`}>{t('repositories.send.pusher')}</p>
        </div>
      )
  }
}
