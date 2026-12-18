import type { RepoSend, RepoSendState } from '@/api/repoSend'
import type { RepoRefs } from '@/api/repoCode'

export type SendDialogBody =
  | { kind: 'sending'; commit: string }
  | { kind: 'ahead' | 'new'; canSend: true }
  | { kind: 'same' | 'behind' | 'diverged' }
  | { kind: 'blocked'; errorKey: string }

export interface SendDialogView {
  body: SendDialogBody
  /** The latest send, when it is sent and the branch still reads same. */
  sent: RepoSend | null
  /** The latest send, when it failed. */
  failed: RepoSend | null
}

/** What the send dialog shows for a branch's state (spec section 6's table). */
export function sendDialogView(state: RepoSendState): SendDialogView {
  const latest = state.send
  const failed = latest?.state === 'failed' ? latest : null
  const sent = latest?.state === 'sent' && state.relation === 'same' ? latest : null
  return { body: sendDialogBody(state), sent, failed }
}

function sendDialogBody(state: RepoSendState): SendDialogBody {
  const latest = state.send
  if (latest && (latest.state === 'pending' || latest.state === 'sending')) {
    return { kind: 'sending', commit: latest.commit }
  }
  switch (state.relation) {
    case 'same':
    case 'behind':
    case 'diverged':
      // Weaver has nothing to send whatever else blocks, and the relation says more than the block does.
      return { kind: state.relation }
    case 'ahead':
    case 'new':
      return state.blocked ? { kind: 'blocked', errorKey: state.blocked } : { kind: state.relation, canSend: true }
    default:
      // No relation: the copy isn't synced or the repository isn't a GitHub one. The API names which.
      return { kind: 'blocked', errorKey: state.blocked ?? 'send_not_synced' }
  }
}

/** Whether the code page shows the button: the caller may send and the repository is one Weaver can send from. */
export function showSendButton(state: RepoSendState | undefined): boolean {
  return !!state && state.may_send && state.blocked !== 'send_provider_unsupported'
}

/**
 * Whether a merged pull request shows the send notice for its base branch: only one merged the old way, which has no
 * GitHub number. GitHub merged the others, so their base needs no send, and the notice would flash before the next sync.
 */
export function showPullRequestSendNotice(
  prState: string,
  landedInBase: boolean | null | undefined,
  state: RepoSendState | undefined,
  githubNumber: number | null,
): boolean {
  return (
    githubNumber === null &&
    prState === 'merged' &&
    landedInBase === true &&
    !!state &&
    state.may_send &&
    state.blocked === null &&
    (state.relation === 'ahead' || state.relation === 'new')
  )
}

/** The branch the code page shows, or null when `ref` names a tag or a commit: only a branch can be sent. */
export function shownBranch(ref: string | undefined, refs: Pick<RepoRefs, 'default_branch' | 'branches'>): string | null {
  if (!ref) return refs.default_branch || null
  return refs.branches.some((branch) => branch.name === ref) ? ref : null
}

/** The text of the pull request notice: a new branch with no commits of its own has no count to give. */
export function pullRequestNoticeKey(state: Pick<RepoSendState, 'relation' | 'ahead'>): 'repositories.send.prNotice' | 'repositories.send.new' {
  return state.relation === 'new' && state.ahead === 0 ? 'repositories.send.new' : 'repositories.send.prNotice'
}
