import type { ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { AgentSession, AgentSessionPR, AgentSessionPullRequest } from '@/api/agentSessions'
import { Tooltip } from '@/components/ui/Tooltip'
import { shortBase } from '@/utils/agentChanges'
import { pullRequestLabelKey } from '@/utils/agentPullRequest'
import { pullRequestPath } from '@/utils/pullRequests'
import { whereaboutsParts } from '@/utils/agentWhereabouts'
import { MUTED } from '@/components/ui/styles'

interface AgentWhereaboutsProps {
  session: Pick<AgentSession, 'ended_at' | 'head' | 'ahead' | 'landed' | 'pushed' | 'merged_at'>
  testId?: string
}

/** Where the session's work went (landed, pushed, or left with the branch), as one line; nothing when there is nothing to say. */
export function AgentWhereabouts({ session, testId = 'agent-whereabouts' }: AgentWhereaboutsProps): ReactElement | null {
  const { t, i18n } = useTranslation()
  const parts = whereaboutsParts(session, (iso) => new Date(iso).toLocaleDateString(i18n.language, { dateStyle: 'medium' }))
  if (parts.length === 0) return null
  return (
    <p data-testid={testId} className={`text-sm ${MUTED}`}>
      {parts.map((p) => t(p.key, p.params)).join(' ')}
    </p>
  )
}

/** The branch name and the short head after it, with the full head in a tooltip; nothing when both are null. */
export function AgentBranchHead({ branch, head }: { branch: string | null; head: string | null }): ReactElement | null {
  const { t } = useTranslation()
  if (!branch && !head) return null
  return (
    <>
      {branch && <span className={`font-mono text-xs ${MUTED}`}>{t('agent.branch', { branch })}</span>}
      {head && (
        <Tooltip content={head} position="bottom">
          <span data-testid="agent-head" className={`font-mono text-xs ${MUTED}`}>
            {t('agent.branchHead', { head: shortBase(head) })}
          </span>
        </Tooltip>
      )}
    </>
  )
}

/** The session's pull request: a link that opens in a new tab, or plain text when loom sent no URL. */
export function AgentPR({ pr }: { pr: AgentSessionPR }): ReactElement {
  const { t } = useTranslation()
  const label = t('agent.pr', { number: pr.number })
  return pr.url ? (
    <a href={pr.url} target="_blank" rel="noopener noreferrer" className="text-xs text-indigo-600 dark:text-indigo-400 hover:underline">
      {label}
    </a>
  ) : (
    <span className={`text-xs ${MUTED}`}>{label}</span>
  )
}

/** The session's Weaver pull request: a link to its page ("(closed)" or "(merged)" after its state). `projectBase` is the project's URL path, in its own namespace. */
export function AgentPullRequestLink({ pr, projectBase }: { pr: AgentSessionPullRequest; projectBase: string }): ReactElement {
  const { t } = useTranslation()
  return (
    <Link
      to={pullRequestPath(projectBase, pr.repository_id, pr.number)}
      className="text-xs text-indigo-600 dark:text-indigo-400 hover:underline"
    >
      {t(pullRequestLabelKey(pr.state), { number: pr.number })}
    </Link>
  )
}
