import type { TFunction } from 'i18next'
import type { AgentAccountUsage, AgentChat, AgentLaunchAgent, AgentLaunchOptions, AgentLaunchRepo, AgentQueuedStart, AgentSession, AgentSessionView, AgentUsageWindow, MyAgentSession, StartAgentInput } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Session } from '@/api/loomTypes'
import { isLiveJob } from '@/utils/agentJobs'
import { getErrorKey } from '@/utils/apiError'
import type { HeldTurns } from '@/utils/loomTurns'
import { namespacedKey } from '@/utils/namespacedKey'
import { sessionWord } from '@/utils/agentStatus'

/** What the header badge and the Agents dock show for a session. */
export type AgentBadge = 'starting' | 'working' | 'needs_you' | 'your_turn' | 'done' | 'paused' | 'ended' | 'sync_error' | 'closing'

/** Poll intervals: the Agents dock open on a live session, and otherwise (the header badge). */
export const AGENT_POLL_OPEN_MS = 5000
export const AGENT_POLL_IDLE_MS = 30000
/** How long a queued start with no live session polls at the open rate; past it the poll slows to the idle rate and keeps going. */
export const AGENT_QUEUED_SLOW_AFTER_MS = 10 * 60_000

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

/** canCloseAgent: a live session that is not closing, has no failed close, and whose viewer may manage it. */
export function canCloseAgent(s: AgentSession | null | undefined, canManage: boolean): boolean {
  return canManage && isLive(s) && !isClosing(s) && !isCloseFailed(s)
}

/** finishedAgents: the user's agents that finished and that they may close, in list order: what "Close finished agents" covers. An agent that asks a question is never one. */
export function finishedAgents(rows: MyAgentSession[] | undefined): MyAgentSession[] {
  return (rows ?? []).filter((r) => agentBadge(r) === 'done' && canCloseAgent(r, r.can_answer))
}

/**
 * hasUnsavedWork: the branch has commits the base lacks, is not merged, and either was never pushed through Weaver or
 * its last push is known to be of another head. An unknown `ahead`, or a push whose head is not read yet, is not.
 */
export function hasUnsavedWork(s: Pick<AgentSession, 'head' | 'ahead' | 'merged_at' | 'pushed'>): boolean {
  if (s.ahead === null || s.ahead <= 0 || s.merged_at) return false
  return !s.pushed || (s.pushed.head !== null && s.pushed.head !== s.head)
}

/** The columns of a session row that decide whether its close waits on a person; a list row may carry only some. */
export interface CloseWaitFacts {
  status?: string
  ended_at?: string | null
  close_requested_at?: string | null
  close_step?: string | null
  close_skip_wrap_up?: boolean
  close_wrap_up_sent_at?: string | null
}

/** wrapUpSentByThisClose: the wrap-up message was sent at or after the close was requested, so not by an earlier close (the dates compared, not the text). */
function wrapUpSentByThisClose(s: CloseWaitFacts): boolean {
  if (!s.close_wrap_up_sent_at || !s.close_requested_at) return false
  return Date.parse(s.close_wrap_up_sent_at) >= Date.parse(s.close_requested_at)
}

/**
 * closeWaitsOnYou: the one closing session that waits on a person: its close is at wrapping_up, not
 * skipped, has sent its wrap-up, and loom's status (the one the caller hands it: a list row's stored status, or loom's live one laid over the view's session) is Prompting, a
 * question or permission the agent waits on. Every other closing step moves on by itself.
 */
export function closeWaitsOnYou(s: CloseWaitFacts): boolean {
  return (
    !s.ended_at &&
    !!s.close_requested_at &&
    s.close_step === 'wrapping_up' &&
    !s.close_skip_wrap_up &&
    wrapUpSentByThisClose(s) &&
    s.status === 'Prompting'
  )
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
  if (!wrapUpSentByThisClose(session)) {
    return loomStatus === 'Running' || loomStatus === 'Loading' ? 'agent.close.step.wrapping_up_busy' : 'agent.close.step.wrapping_up_asking'
  }
  return loomStatus === 'Prompting' ? 'agent.close.step.wrapping_up_prompting' : 'agent.close.step.wrapping_up_waiting'
}

/** liveJobCount is the number of loom jobs of the session still held, queued or running. */
export function liveJobCount(loom: Session | null | undefined): number {
  return (loom?.jobs ?? []).filter(isLiveJob).length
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

/**
 * agentPollMs is the refetch interval for an item's session view; false stops polling. An ended
 * session, or none, keeps polling while a queued start waits on the worker, which starts the next
 * session or fails the start without any request of the user's. A pending start with no live session
 * that has waited past `AGENT_QUEUED_SLOW_AFTER_MS` (the worker down, or loom out of reach) polls at
 * the idle rate: still polling, since the worker may start it later, but not at the open rate for good.
 * A live session keeps its own rate whatever its start's age: the stream doesn't cover a view with a
 * pending start, so a slower poll would show its changes late. `now` is the time in ms; the refetch
 * interval is read again after each fetch, so the rate drops with no change in the data.
 */
export function agentPollMs(view: AgentSessionView | null | undefined, tabOpen: boolean, now: number = Date.now()): number | false {
  if (!view) return false
  const start = view.queued_start
  const startPending = start?.state === 'queued' || start?.state === 'starting'
  const live = isLive(view.session)
  if (!live && !startPending) return false
  if (!live && startPending && now - Date.parse(start.requested_at) > AGENT_QUEUED_SLOW_AFTER_MS) return AGENT_POLL_IDLE_MS
  return tabOpen ? AGENT_POLL_OPEN_MS : AGENT_POLL_IDLE_MS
}

/**
 * agentStreamPollMs slows a poll to the idle rate while the item's live stream is open, since the
 * stream reports the changes and the poll is only a safety net; false stays false and a slower poll stays.
 */
export function agentStreamPollMs(ms: number | false, streamLive: boolean): number | false {
  if (!streamLive || ms === false) return ms
  return Math.max(ms, AGENT_POLL_IDLE_MS)
}

/**
 * turnsPollOn says whether the conversation pages are read on a timer: while the session is `live`, and while no turn is
 * held (none read yet, or an empty page), since the stored status can lag a session that has just started and a live
 * stream is the only other thing that would bring its first turns.
 */
export function turnsPollOn(live: boolean, held: Pick<HeldTurns, 'turns'> | undefined): boolean {
  return live || held === undefined || held.turns.length === 0
}

/**
 * agentStreamCovers says the item's live stream reports every change to the view, so its poll may
 * slow: a live session that is not closing, with no queued start queued or starting. The worker moves
 * a queued start, and a close completes, with no loom event for the stream to relay.
 */
export function agentStreamCovers(view: AgentSessionView | null | undefined): boolean {
  if (!view || !isLive(view.session)) return false
  if (view.queued_start?.state === 'queued' || view.queued_start?.state === 'starting') return false
  return !isClosing(view.session)
}

/** What the Agent tab says about a pending start: an i18n key with its params, and how to draw it. */
export interface QueuedStartLine {
  key: string
  params: Record<string, string>
  /** Set for a failed start: the `errors.*` key to translate into the `reason` param. */
  reasonKey?: string
  /** The params of `reasonKey`'s placeholders, as the API stored them; absent when it sent none. */
  reasonParams?: Record<string, string>
  tone: 'attention' | 'error'
}

/**
 * queuedStartLine is the line for an item's queued start. A failed start gives its error (the retry
 * fields stay as stored on a failed row, and say nothing). Otherwise it follows what the start waits
 * for: loom's answer (checking), loom's return (the next try and the give-up time, or starting when a
 * try is due now), a ready session, or the session's close (`live`: still open, else the start is under way).
 * `formatTime` converts the API's UTC times to the user's.
 */
export function queuedStartLine(q: AgentQueuedStart, live: boolean, formatTime: (iso: string) => string): QueuedStartLine {
  if (q.state === 'failed') {
    // The key may carry a placeholder ({{message}} for loom_rejected) that an older API sends no value for.
    return q.error
      ? { key: 'agent.queuedStart.failed', params: {}, reasonKey: `errors.${q.error}`, reasonParams: q.error_params, tone: 'error' }
      : { key: 'agent.queuedStart.failed', params: { reason: '' }, tone: 'error' }
  }
  // Without a give-up time (a start that never failed has none) "until ." would read as broken: it is starting.
  const starting: QueuedStartLine = { key: 'agent.queuedStart.starting', params: {}, tone: 'attention' }
  const until = q.retry_until ? formatTime(q.retry_until) : ''
  switch (q.waiting_for) {
    case 'confirm':
      if (!q.retry_until) return starting
      return { key: 'agent.queuedStart.confirming', params: { until }, tone: 'attention' }
    case 'loom':
      if (!q.next_attempt_at || !q.retry_until) return starting
      return { key: 'agent.queuedStart.retrying', params: { next: formatTime(q.next_attempt_at), until }, tone: 'attention' }
    case 'ready':
      return { key: 'agent.queuedStart.ready', params: {}, tone: 'attention' }
    default:
      return { key: q.state === 'queued' && live ? 'agent.queuedStart.waiting' : 'agent.queuedStart.starting', params: {}, tone: 'attention' }
  }
}

/** sessionsByItem indexes a project's sessions (one per item) by work item ID. */
export function sessionsByItem(rows: AgentSession[] | undefined): Map<string, AgentSession> {
  const out = new Map<string, AgentSession>()
  for (const r of rows ?? []) out.set(r.work_item_id, r)
  return out
}

type Translate = (key: string, opts?: Record<string, unknown>) => string

/**
 * agentStatusLabel is a session's status in words: "<agent's name>: <status>" for a session that runs
 * as an agent, else today's "Agent: <status>". An API older than agents sends no `agent`: a plain session.
 */
export function agentStatusLabel(s: Pick<AgentSession, 'agent'>, status: string, t: Translate): string {
  const agent = s.agent ?? null
  return agent ? t('agent.indicator.named', { name: agent.name, status }) : t('agent.indicator.label', { status })
}

/** agentStateLines is the session's state in words: its status (sessionWord), and what a live session waits on. */
export function agentStateLines(s: AgentSession, t: Translate): string[] {
  const lines = [agentStatusLabel(s, sessionWord(s, t), t)]
  if (isLive(s) && s.wait_reason) lines.push(t('agent.indicator.waiting', { reason: s.wait_reason }))
  return lines
}

/**
 * agentIndicatorTooltip is the List/Board indicator's tooltip, one fact per line: the status,
 * what a live session waits on, and when the state was last read (or the session ended).
 */
export function agentIndicatorTooltip(s: AgentSession, t: Translate, formatTime: (iso: string) => string): string {
  const lines = agentStateLines(s, t)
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

/** One account the Start dialog offers: whether it is loom's default, its usage sample (if any) and whether that is stale. */
export interface AgentAccountOption {
  name: string
  isDefault: boolean
  usage: AgentAccountUsage | undefined
  stale: boolean
}

/** The Start dialog's account picker: its options in loom's order and the one preselected. */
export interface AgentAccountChoices {
  options: AgentAccountOption[]
  preselect: string
}

/**
 * agentAccountChoices is the account picker, or null when it hides: no options (loading or failed) or fewer
 * than two accounts, so the start leaves the account to loom's default. Loom's default is preselected, else
 * the first account (a registry that failed to load keeps a default it no longer lists).
 */
export function agentAccountChoices(opts: AgentLaunchOptions | undefined, now: number): AgentAccountChoices | null {
  if (!opts || opts.accounts.length < 2) return null
  const options = opts.accounts.map((name) => {
    const usage = opts.usage.find((u) => u.account === name)
    return { name, isDefault: name === opts.account, usage, stale: !!usage && usageStale(usage.at, opts.usage_stale_after_s, now) }
  })
  return { options, preselect: opts.accounts.includes(opts.account) ? opts.account : opts.accounts[0] }
}

/** agentSelectedAccount is the account to send: the user's choice when the picker offers it, else its preselect; '' when it hides. */
export function agentSelectedAccount(choices: AgentAccountChoices | null, chosen: string): string {
  if (!choices) return ''
  return choices.options.some((o) => o.name === chosen) ? chosen : choices.preselect
}

/** usageStale: the sample is at least loom's bound old (as loom's app decides it); no bound or an unparsable time is never stale. */
export function usageStale(at: string, staleAfterS: number, now: number): boolean {
  if (staleAfterS <= 0) return false
  const t = Date.parse(at)
  return !Number.isNaN(t) && now - t >= staleAfterS * 1000
}

/** A window's share as the picker shows it: its whole percent, or reset once its reset time has passed. */
function windowShare(w: AgentUsageWindow, t: TFunction, now: number): string {
  const resets = Date.parse(w.resets_at)
  return !Number.isNaN(resets) && resets <= now ? t('agent.accountWindowReset') : `${Math.round(w.pct)}%`
}

/** agentAccountLabel is an account option's text: its name, the default marker, each reported window's share, and stale. */
export function agentAccountLabel(option: AgentAccountOption, t: TFunction, now: number): string {
  const parts = [option.isDefault ? t('agent.accountDefault', { name: option.name }) : option.name]
  const u = option.usage
  if (u?.five_hour) parts.push(t('agent.accountWindow5h', { share: windowShare(u.five_hour, t, now) }))
  if (u?.seven_day) parts.push(t('agent.accountWindow7d', { share: windowShare(u.seven_day, t, now) }))
  if (parts.length === 1) parts.push(t('agent.accountNoUsage'))
  else if (option.stale) parts.push(t('agent.accountStale'))
  return parts.join(' · ')
}

/** One value of the Start dialog's model or effort picker, and whether it is the workspace's setting. */
export interface AgentLaunchChoice {
  value: string
  isDefault: boolean
}

/** The model or effort picker: its values in loom's order and the one preselected. */
export interface AgentLaunchChoices {
  options: AgentLaunchChoice[]
  preselect: string
}

/**
 * agentLaunchChoices is the model or effort picker for loom's values and the workspace's setting, or null when
 * it hides (no list: loading, failed, or loom offers none), so the start leaves the value to loom. The setting
 * is preselected, else the first value (a setting loom no longer lists).
 */
export function agentLaunchChoices(values: string[] | undefined, def: string | undefined): AgentLaunchChoices | null {
  if (!values || values.length === 0) return null
  return {
    options: values.map((value) => ({ value, isDefault: value === def })),
    preselect: def !== undefined && values.includes(def) ? def : values[0],
  }
}

/** agentSelectedLaunchValue is the value to send: the user's choice when the picker lists it, else its preselect; '' when it hides. */
export function agentSelectedLaunchValue(choices: AgentLaunchChoices | null, chosen: string): string {
  if (!choices) return ''
  return choices.options.some((o) => o.value === chosen) ? chosen : choices.preselect
}

/** agentLaunchValueLabel is a model or effort as the UI shows it: loom's `default` (no flag) reads "Claude decides". */
export function agentLaunchValueLabel(value: string, t: TFunction): string {
  return value === 'default' ? t('agent.claudeDecides') : value
}

/** agentLaunchOptionLabel is a picker option's text: the value's label, marked when it is the workspace's setting. */
export function agentLaunchOptionLabel(choice: AgentLaunchChoice, t: TFunction): string {
  const label = agentLaunchValueLabel(choice.value, t)
  return choice.isDefault ? t('agent.launchOptionDefault', { name: label }) : label
}

/**
 * agentLaunchChoicesFor is a picker's choices with the agent's own value added when loom's list lacks it, so a
 * model the agent names is offered, not silently replaced by the preselect. Like agentLaunchChoices it hides
 * (null) when loom lists no values: the start then sends nothing and the server applies the agent's value.
 */
export function agentLaunchChoicesFor(values: string[] | undefined, def: string | undefined, agentValue: string | null): AgentLaunchChoices | null {
  const choices = agentLaunchChoices(values, def)
  if (!choices || agentValue === null || choices.options.some((o) => o.value === agentValue)) return choices
  return { ...choices, options: [...choices.options, { value: agentValue, isDefault: false }] }
}

/** agentAccountChoicesFor is the account picker with the agent's account added when loom's list lacks it; null still hides. */
export function agentAccountChoicesFor(choices: AgentAccountChoices | null, agentAccount: string | null): AgentAccountChoices | null {
  if (!choices || agentAccount === null || choices.options.some((o) => o.name === agentAccount)) return choices
  return { ...choices, options: [...choices.options, { name: agentAccount, isDefault: false, usage: undefined, stale: false }] }
}

/** launchValueAfterAgentPick is what a picker shows once an agent is picked: the agent's value when it sets one, else what was chosen. */
export function launchValueAfterAgentPick(agentValue: string | null, chosen: string): string {
  return agentValue ?? chosen
}

/** The Start dialog's account, model and effort picks; '' is a pick not made, which shows loom's default. */
export interface AgentLaunchPicks {
  account: string
  model: string
  effort: string
}

/**
 * launchPicksAfterAgent is the picks once an agent (null: the plain "Agent" option) is picked: each is the
 * agent's value where it sets one, else '' (loom's default). A pick made before is dropped, so picking
 * another agent, or "Agent" again, starts from loom's defaults; the user's changes after the pick are kept
 * by the dialog, which only calls this on a pick of an agent.
 */
export function launchPicksAfterAgent(agent: AgentLaunchAgent | null): AgentLaunchPicks {
  return {
    account: launchValueAfterAgentPick(agent?.account ?? null, ''),
    model: launchValueAfterAgentPick(agent?.model ?? null, ''),
    effort: launchValueAfterAgentPick(agent?.effort ?? null, ''),
  }
}

/**
 * agentStartBody is the start request: the dialog's fields as it sends them (an empty one is left out),
 * and `agent` only when one is picked, so a plain start's body has no `agent` key at all.
 */
export function agentStartBody(
  fields: { repositoryId: string; instructions: string; account: string; model: string; effort: string; env: string[] | undefined },
  agentKey: string,
): StartAgentInput {
  return {
    source_repository_id: fields.repositoryId || undefined,
    instructions: fields.instructions.trim() || undefined,
    account: fields.account || undefined,
    model: fields.model || undefined,
    effort: fields.effort || undefined,
    env: fields.env,
    ...(agentKey ? { agent: agentKey } : {}),
  }
}

/**
 * startBlockedByAgent is true when an agent is picked (`agentKey` is not '') but the loaded launch options
 * do not list it, as while they reload or after the agent is deleted: the start would go out with no agent,
 * a plain session the user did not ask for.
 */
export function startBlockedByAgent(agentKey: string, agents: readonly Pick<AgentLaunchAgent, 'key'>[]): boolean {
  return agentKey !== '' && !agents.some((a) => a.key === agentKey)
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

/**
 * The Start dialog's view: `single` for one linked repository; for none or several, `home` once the API names
 * the project's home repository, `split` when it refuses an item with several, `none` when it refuses one
 * with none, `error` for any other refusal (or a repository that is not the home one) or when the item's
 * repositories failed to load (`reposError`), and `loading` before the item's repositories or the answer arrive.
 */
export type AgentStartView = 'loading' | 'single' | 'home' | 'split' | 'none' | 'error'

export function agentStartView(repoCount: number | undefined, launchRepo: AgentLaunchRepo | undefined, launchError: unknown, reposError?: unknown): AgentStartView {
  if (reposError) return 'error'
  if (repoCount === undefined) return 'loading'
  if (repoCount === 1) return 'single'
  if (launchRepo) return launchRepo.home ? 'home' : 'error'
  if (!launchError) return 'loading'
  const key = getErrorKey(launchError)
  if (key === 'agent_multiple_repos') return 'split'
  if (key === 'agent_repo_not_linked') return 'none'
  return 'error'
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
