import type { AgentSessionPullRequest } from '@/api/agentSessions'
import type { PullRequestState } from '@/api/pullRequests'

/**
 * openPullOffered: the Changes tab offers "Open pull request" to someone who can manage the agent, once the role is
 * known, while the session is not closing, has a branch and has commits ahead (null: loom does not know, so it is
 * offered), and has no open pull request. A closed or merged one does not stop it: the session may open another.
 */
export function openPullOffered(a: {
  canManage: boolean
  roleKnown: boolean
  closing: boolean
  branch: string
  ahead: number | null
  pullRequest: AgentSessionPullRequest | null
}): boolean {
  if (!a.canManage || !a.roleKnown || a.closing || a.branch === '') return false
  if (a.ahead !== null && a.ahead <= 0) return false
  return a.pullRequest?.state !== 'open'
}

/** pullRequestLabelKey: the i18n key of the session's pull request link, by the pull request's state. */
export function pullRequestLabelKey(state: PullRequestState): 'agent.pullRequest' | 'agent.pullRequestClosed' | 'agent.pullRequestMerged' {
  if (state === 'closed') return 'agent.pullRequestClosed'
  if (state === 'merged') return 'agent.pullRequestMerged'
  return 'agent.pullRequest'
}
