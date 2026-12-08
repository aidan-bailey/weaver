import type { AgentChat, AgentSession, AgentSessionView } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Session } from '@/api/loomTypes'
import { namespacedKey } from '@/utils/namespacedKey'

/** What the header badge and the Agents dock show for a session. */
export type AgentBadge = 'starting' | 'working' | 'needs_you' | 'your_turn' | 'done' | 'paused' | 'ended' | 'sync_error' | 'closing'

/** A Badge colour (components/ui/Badge.tsx) per state. */
export const AGENT_BADGE_COLOR: Record<AgentBadge, 'gray' | 'blue' | 'green' | 'yellow' | 'red' | 'indigo'> = {
  starting: 'gray',
  working: 'blue',
  needs_you: 'yellow',
  your_turn: 'indigo',
  done: 'green',
  paused: 'gray',
  ended: 'gray',
  sync_error: 'red',
  closing: 'yellow',
}

/** Poll intervals: the Agents dock open on a live session, and otherwise (the header badge). */
export const AGENT_POLL_OPEN_MS = 5000
export const AGENT_POLL_IDLE_MS = 30000

/**
 * agentSessionQueryKey is the item's session view query key. Without a namespace it is the key of the
 * active namespace's pages; the Feed spans namespaces, so it passes the row's slug to keep keys apart.
 */
export function agentSessionQueryKey(projectKey: string, itemNumber: number, namespace?: string): unknown[] {
  return namespacedKey(['projects', projectKey, 'items', itemNumber, 'agent-session'], namespace)
}

/** agentBadge maps Weaver's row to a badge: loom's group, with `done` from the verdict. */
export function agentBadge(s: AgentSession): AgentBadge {
  if (s.ended_at) return 'ended'
  if (isClosing(s)) return 'closing'
  if (s.sync_error) return 'sync_error'
  if (s.status === 'starting' || !s.session_group) return 'starting'
  if (s.session_group === 'your_turn' && s.verdict === 'done') return 'done'
  return s.session_group
}

/** isLive: the session has not ended. */
export function isLive(s: AgentSession | null | undefined): boolean {
  return !!s && !s.ended_at
}

/** isClosing: a close was requested and the session has not ended yet. */
export function isClosing(s: AgentSession | null | undefined): boolean {
  return !!s && !s.ended_at && !!s.close_requested_at
}

/** isCloseFailed: a live session whose last close attempt failed and that no close is retrying. */
export function isCloseFailed(s: AgentSession | null | undefined): boolean {
  return !!s && !s.ended_at && !s.close_requested_at && s.close_step === 'failed'
}

/**
 * closeStepKey is the i18n key of the close step's progress text. wrapping_up splits on what is
 * being waited for: a skip in progress; the agent's busy turn, then Weaver asking it (the message
 * is not sent yet, or was sent by an earlier close, and so is sent again); or, once this close has
 * sent it, the agent's turn, or a question the agent waits on a person to answer (loomStatus).
 */
export function closeStepKey(session: AgentSession, loomStatus?: Session['status']): string {
  if (session.close_step !== 'wrapping_up') return `agent.close.step.${session.close_step}`
  if (session.close_skip_wrap_up) return 'agent.close.step.wrapping_up_skipping'
  const sent = session.close_wrap_up_sent_at
  const sentByThisClose = !!sent && !!session.close_requested_at && new Date(sent) >= new Date(session.close_requested_at)
  if (!sentByThisClose) {
    return loomStatus === 'Running' || loomStatus === 'Loading' ? 'agent.close.step.wrapping_up_busy' : 'agent.close.step.wrapping_up_asking'
  }
  return loomStatus === 'Prompting' ? 'agent.close.step.wrapping_up_prompting' : 'agent.close.step.wrapping_up_waiting'
}

/** liveJobCount is the number of loom jobs of the session still held, queued or running. */
export function liveJobCount(loom: Session | null | undefined): number {
  return (loom?.jobs ?? []).filter((j) => j.state === 'held' || j.state === 'queued' || j.state === 'running').length
}

export interface ArchiveChatGroup {
  conversation: AgentChat
  agents: AgentChat[]
}

/**
 * groupArchiveChats nests each archived subagent chat under its conversation (conversations keep
 * their given order, current first). Agents whose conversation is not archived go under a
 * synthetic conversation (empty `id`, nothing to open) at the end, keyed by their conversation_id.
 */
export function groupArchiveChats(chats: AgentChat[]): ArchiveChatGroup[] {
  const groups = new Map<string, ArchiveChatGroup>()
  for (const c of chats) {
    if (c.kind === 'conversation') groups.set(c.conversation_id, { conversation: c, agents: [] })
  }
  const orphans = new Map<string, ArchiveChatGroup>()
  for (const c of chats) {
    if (c.kind === 'conversation') continue
    const known = groups.get(c.conversation_id)
    if (known) {
      known.agents.push(c)
      continue
    }
    let orphan = orphans.get(c.conversation_id)
    if (!orphan) {
      orphan = {
        conversation: {
          id: '', kind: 'conversation', loom_chat_id: c.conversation_id, conversation_id: c.conversation_id,
          entrypoint: null, agent_type: null, description: null, is_current: false, started_at: null,
          updated_at: null, bytes: 0, turn_count: 0,
        },
        agents: [],
      }
      orphans.set(c.conversation_id, orphan)
    }
    orphan.agents.push(c)
  }
  return [...groups.values(), ...orphans.values()]
}

/** agentPollMs is the refetch interval for an item's session view; false stops polling. */
export function agentPollMs(view: AgentSessionView | null | undefined, tabOpen: boolean): number | false {
  if (!view || !isLive(view.session)) return false
  return tabOpen ? AGENT_POLL_OPEN_MS : AGENT_POLL_IDLE_MS
}

/** sessionsByItem indexes a project's sessions (one per item) by work item ID. */
export function sessionsByItem(rows: AgentSession[] | undefined): Map<string, AgentSession> {
  const out = new Map<string, AgentSession>()
  for (const r of rows ?? []) out.set(r.work_item_id, r)
  return out
}

type Translate = (key: string, opts?: Record<string, unknown>) => string

/**
 * agentIndicatorTooltip is the List/Board indicator's tooltip, one fact per line: the status,
 * what a live session waits on, and when the state was last read (or the session ended).
 */
export function agentIndicatorTooltip(s: AgentSession, t: Translate, formatTime: (iso: string) => string): string {
  const lines = [t('agent.indicator.label', { status: t(`agent.status.${agentBadge(s)}`) })]
  if (isLive(s) && s.wait_reason) lines.push(t('agent.indicator.waiting', { reason: s.wait_reason }))
  if (s.ended_at) {
    lines.push(t('agent.indicator.endedAt', { when: formatTime(s.ended_at) }))
  } else {
    lines.push(t('agent.indicator.updated', { when: formatTime(s.synced_at ?? s.updated_at) }))
  }
  return lines.join('\n')
}

export interface AgentRepoChoices {
  /** Linked repositories with a loom workspace. */
  usable: WorkItemRepo[]
  /** Linked repositories without one (shown disabled). */
  unusable: WorkItemRepo[]
  /** The repository to preselect: the only usable one, else ''. */
  preselect: string
}

export function agentRepoChoices(repos: WorkItemRepo[]): AgentRepoChoices {
  const usable = repos.filter((r) => !!r.loom_workspace)
  const unusable = repos.filter((r) => !r.loom_workspace)
  return { usable, unusable, preselect: usable.length === 1 ? usable[0].id : '' }
}

/** canReply is loom's sessionActions(session).send: not while loading, deleting or paused. */
export function canReply(session: Session): boolean {
  const busy = session.status === 'Loading' || session.status === 'Deleting'
  return !busy && session.group !== 'paused'
}

/** loomSessionUrl is the session's page in loom's web app (hash routes), '' without one. */
export function loomSessionUrl(webUrl: string, loomSessionId: number | null): string {
  if (webUrl === '' || loomSessionId === null) return ''
  return `${webUrl.replace(/\/+$/, '')}/#/s/${loomSessionId}`
}

/** agentStartBlocked: an agent works in one repository, so an item linked to more than one can't start one. */
export function agentStartBlocked(repos: WorkItemRepo[]): boolean {
  return repos.length > 1
}

/** agentStartableBy: only the item's assignee may start an agent on it, so an unassigned item can't start one. */
export function agentStartableBy(assigneeId: string | null | undefined, userId: string | null | undefined): boolean {
  return !!assigneeId && !!userId && assigneeId === userId
}

/** repoDisplayName is a repository's full name when set, else its name. */
export function repoDisplayName(r: { name: string; full_name: string | null }): string {
  return r.full_name ? r.full_name : r.name
}

/** The work item title limit in UTF-8 bytes (the API's model.MaxWorkItemTitleLen). */
export const MAX_TITLE_BYTES = 500

/**
 * defaultSplitTitle is a split item's default title, "<title> (<repo>)", cutting the title (never
 * the suffix) by whole characters to fit MAX_TITLE_BYTES. It matches the API's splitTitle.
 */
export function defaultSplitTitle(title: string, repoName: string): string {
  const enc = new TextEncoder()
  const suffix = ` (${repoName})`
  const room = MAX_TITLE_BYTES - enc.encode(suffix).length
  const chars = Array.from(title)
  let size = enc.encode(title).length
  while (chars.length > 0 && size > room) {
    size -= enc.encode(chars.pop()!).length
  }
  return chars.join('') + suffix
}
