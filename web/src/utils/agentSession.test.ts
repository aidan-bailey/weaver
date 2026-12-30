import { describe, it, expect } from 'vitest'
import { AxiosError, AxiosHeaders } from 'axios'
import type { TFunction } from 'i18next'
import type { AgentAccountUsage, AgentChat, AgentLaunchAgent, AgentLaunchOptions, AgentQueuedStart, AgentSession, AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Job, Session, Turn } from '@/api/loomTypes'
import {
  AGENT_POLL_IDLE_MS,
  AGENT_POLL_OPEN_MS,
  AGENT_QUEUED_SLOW_AFTER_MS,
  agentAccountChoicesFor,
  agentBadge,
  agentLaunchChoicesFor,
  agentStartBody,
  startBlockedByAgent,
  launchPicksAfterAgent,
  launchValueAfterAgentPick,
  agentIndicatorTooltip,
  agentStateLines,
  agentStatusLabel,
  agentPollMs,
  agentStreamCovers,
  agentStreamPollMs,
  turnsPollOn,
  queuedStartLine,
  agentSessionQueryKey,
  agentStartableBy,
  agentRepoChoices,
  groupArchiveChats,
  canCloseAgent,
  finishedAgents,
  hasUnsavedWork,
  isClosing,
  liveJobCount,
  canReply,
  closeStepKey,
  closeWaitsOnYou,
  agentStartView,
  defaultSplitTitle,
  repoDisplayName,
  isLive,
  loomSessionUrl,
  sessionsByItem,
  agentAccountChoices,
  agentAccountLabel,
  agentSelectedAccount,
  agentLaunchChoices,
  agentLaunchOptionLabel,
  agentLaunchValueLabel,
  agentSelectedLaunchValue,
  usageStale,
  type AgentAccountOption,
} from './agentSession'

const row = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null, close_skip_wrap_up: false, archived_at: null,
  model: null, effort: null, usage: null, branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null, agent: null,
  ...over,
})

const repo = (id: string, ws: string | null): WorkItemRepo => ({
  id, namespace_id: 'n', name: id, url: `https://github.com/a/${id}`, provider: 'github', has_token: false,
  full_name: `a/${id}`, description: null, default_branch: 'main', visibility: null, archived: null, stars: null,
  sync_status: 'ok', sync_error: null, last_synced_at: null, loom_workspace: ws, code_intelligence: false, code_graph: false, clone_url: null, created_at: '', updated_at: '',
  assigned: true, linked_by: 'u', linked_at: '',
})

const loom = (over: Partial<Session> = {}): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Running', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, jobs: null, ...over,
})

describe('agentBadge', () => {
  it('maps a session to its badge', () => {
    expect(agentBadge(row({ ended_at: '2026-11-30T00:00:00Z' }))).toBe('ended')
    expect(agentBadge(row({ sync_error: 'loom_unreachable' }))).toBe('sync_error')
    expect(agentBadge(row({ status: 'starting', session_group: null }))).toBe('starting')
    expect(agentBadge(row({ session_group: 'needs_you' }))).toBe('needs_you')
    expect(agentBadge(row({ session_group: 'your_turn' }))).toBe('your_turn')
    expect(agentBadge(row({ session_group: 'your_turn', verdict: 'done' }))).toBe('done')
    expect(agentBadge(row({ session_group: 'paused' }))).toBe('paused')
    expect(agentBadge(row())).toBe('working')
  })
  it('ends before it errors', () => {
    expect(agentBadge(row({ ended_at: 'x', sync_error: 'loom_unreachable' }))).toBe('ended')
  })
})

/** A minute after the queued starts below were requested: inside the bound that slows their poll. */
const QUEUED_NOW = Date.parse('2026-12-11T12:01:00Z')

describe('isLive and agentPollMs', () => {
  const view = (s: AgentSession): AgentSessionView => ({ session: s, loom: null })
  it('polls a live session fast while the tab is open', () => {
    expect(isLive(row())).toBe(true)
    expect(agentPollMs(view(row()), true)).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(view(row()), false)).toBe(AGENT_POLL_IDLE_MS)
  })
  it('stops polling an ended or absent session', () => {
    expect(isLive(row({ ended_at: 'x' }))).toBe(false)
    expect(isLive(null)).toBe(false)
    expect(agentPollMs(view(row({ ended_at: 'x' })), true)).toBe(false)
    expect(agentPollMs(null, true)).toBe(false)
    expect(agentPollMs(undefined, false)).toBe(false)
  })
  it('keeps polling an ended session while a queued start waits on the worker', () => {
    const ended = row({ ended_at: 'x' })
    const withStart = (state: 'queued' | 'starting' | 'failed' | null): AgentSessionView => ({
      session: ended,
      loom: null,
      queued_start: state && {
        state, to_status: 'design', requested_at: '2026-12-11T12:00:00Z', error: state === 'failed' ? 'queued_start_item_moved' : null,
        reason: null, next_attempt_at: null, retry_until: null,
      },
    })
    expect(agentPollMs(withStart('queued'), true, QUEUED_NOW)).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(withStart('starting'), false, QUEUED_NOW)).toBe(AGENT_POLL_IDLE_MS)
    expect(agentPollMs(withStart('failed'), true, QUEUED_NOW)).toBe(false)
    expect(agentPollMs(withStart(null), true, QUEUED_NOW)).toBe(false)
  })
})

describe('agentPollMs with no session', () => {
  const noSession = (state: AgentQueuedStart['state'] | null): AgentSessionView => ({
    session: null,
    loom: null,
    queued_start: state && {
      state, to_status: 'design', requested_at: '2026-12-11T12:00:00Z', error: state === 'failed' ? 'loom_unreachable' : null,
      waiting_for: 'loom', reason: 'loom_unreachable', next_attempt_at: '2026-12-11T12:00:15Z', retry_until: '2026-12-11T13:00:00Z',
    },
  })
  it('keeps polling a pending start, whichever way it waits', () => {
    expect(agentPollMs(noSession('queued'), true, QUEUED_NOW)).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(noSession('starting'), false, QUEUED_NOW)).toBe(AGENT_POLL_IDLE_MS)
  })
  it('stops for a failed start or none', () => {
    expect(agentPollMs(noSession('failed'), true, QUEUED_NOW)).toBe(false)
    expect(agentPollMs(noSession(null), true, QUEUED_NOW)).toBe(false)
  })
})

describe('agentPollMs for a start that has waited long', () => {
  const requested = '2026-12-11T12:00:00Z'
  const at = (minutes: number): number => Date.parse(requested) + minutes * 60_000
  const pending = (state: AgentQueuedStart['state'], session: AgentSession | null): AgentSessionView => ({
    session,
    loom: null,
    queued_start: {
      state, to_status: 'design', requested_at: requested, error: state === 'failed' ? 'loom_unreachable' : null,
      waiting_for: 'closed', reason: null, next_attempt_at: null, retry_until: null,
    },
  })
  it('polls a fresh start at the open rate while the tab is open', () => {
    expect(agentPollMs(pending('queued', null), true, at(1))).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(pending('starting', null), true, at(9))).toBe(AGENT_POLL_OPEN_MS)
  })
  it('bounds the open rate at ten minutes', () => {
    expect(AGENT_QUEUED_SLOW_AFTER_MS).toBe(10 * 60_000)
  })
  it('slows to the idle rate, never stopping, once a start with no live session has waited past the bound', () => {
    expect(agentPollMs(pending('queued', null), true, at(11))).toBe(AGENT_POLL_IDLE_MS)
    expect(agentPollMs(pending('starting', row({ ended_at: '2026-12-11T11:59:00Z' })), true, at(11))).toBe(AGENT_POLL_IDLE_MS)
    expect(agentPollMs(pending('queued', null), false, at(60 * 24))).toBe(AGENT_POLL_IDLE_MS)
  })
  it('keeps a live session at its own rate, however old its pending start', () => {
    const closing = row({ close_requested_at: requested, close_step: 'pausing' })
    expect(agentPollMs(pending('queued', closing), true, at(11))).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(pending('starting', row()), true, at(60))).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(pending('queued', closing), false, at(11))).toBe(AGENT_POLL_IDLE_MS)
  })
  it('stops for a failed start, however old', () => {
    expect(agentPollMs(pending('failed', null), true, at(1))).toBe(false)
    expect(agentPollMs(pending('failed', null), true, at(11))).toBe(false)
  })
})

describe('agentStreamPollMs', () => {
  it('slows a poll to the idle rate while the stream is live', () => {
    expect(agentStreamPollMs(AGENT_POLL_OPEN_MS, true)).toBe(AGENT_POLL_IDLE_MS)
  })
  it('leaves the poll alone while the stream is not live', () => {
    expect(agentStreamPollMs(AGENT_POLL_OPEN_MS, false)).toBe(AGENT_POLL_OPEN_MS)
  })
  it('keeps a stopped poll stopped', () => {
    expect(agentStreamPollMs(false, true)).toBe(false)
    expect(agentStreamPollMs(false, false)).toBe(false)
  })
  it('never speeds a poll that is already slower', () => {
    expect(agentStreamPollMs(AGENT_POLL_IDLE_MS, true)).toBe(AGENT_POLL_IDLE_MS)
    expect(agentStreamPollMs(60000, true)).toBe(60000)
  })
})

describe('turnsPollOn', () => {
  const turn = {} as Turn
  it('polls while the session is live, whatever is held', () => {
    expect(turnsPollOn(true, undefined)).toBe(true)
    expect(turnsPollOn(true, { turns: [] })).toBe(true)
    expect(turnsPollOn(true, { turns: [turn] })).toBe(true)
  })
  it('polls while nothing is held yet, or the held turns are empty, whatever the stored status says', () => {
    expect(turnsPollOn(false, undefined)).toBe(true)
    expect(turnsPollOn(false, { turns: [] })).toBe(true)
  })
  it('stops polling a session that is not live once it holds turns', () => {
    expect(turnsPollOn(false, { turns: [turn] })).toBe(false)
  })
})

describe('agentStreamCovers', () => {
  const start = (state: AgentQueuedStart['state']): AgentQueuedStart => ({
    state, to_status: 'design', requested_at: '2026-12-11T12:00:00Z', error: null,
    reason: null, next_attempt_at: null, retry_until: null,
  })
  const closing = row({ close_requested_at: '2026-12-14T00:00:00Z', close_step: 'pausing' })
  it('covers a live, settled session', () => {
    expect(agentStreamCovers({ session: row(), loom: null })).toBe(true)
    expect(agentStreamCovers({ session: row(), loom: null, queued_start: start('failed') })).toBe(true)
  })
  it('covers no view, and no ended session', () => {
    expect(agentStreamCovers(null)).toBe(false)
    expect(agentStreamCovers(undefined)).toBe(false)
    expect(agentStreamCovers({ session: row({ ended_at: 'x' }), loom: null, queued_start: start('queued') })).toBe(false)
  })
  it('covers no queued start the worker moves', () => {
    expect(agentStreamCovers({ session: row(), loom: null, queued_start: start('queued') })).toBe(false)
    expect(agentStreamCovers({ session: row(), loom: null, queued_start: start('starting') })).toBe(false)
  })
  it('covers no closing session', () => {
    expect(agentStreamCovers({ session: closing, loom: null })).toBe(false)
  })
  it('keeps a closing view on the open rate while the stream is live, as useAgentSession composes them', () => {
    const view: AgentSessionView = { session: closing, loom: null }
    const live = true
    expect(agentStreamPollMs(agentPollMs(view, true), live && agentStreamCovers(view))).toBe(AGENT_POLL_OPEN_MS)
    const settled: AgentSessionView = { session: row(), loom: null }
    expect(agentStreamPollMs(agentPollMs(settled, true), live && agentStreamCovers(settled))).toBe(AGENT_POLL_IDLE_MS)
  })
})

describe('queuedStartLine', () => {
  const fmt = (iso: string): string => `local(${iso})`
  const start = (over: Partial<AgentQueuedStart> = {}): AgentQueuedStart => ({
    state: 'queued', to_status: 'design', requested_at: '2026-12-11T12:00:00Z', error: null,
    waiting_for: 'closed', reason: null, next_attempt_at: null, retry_until: null,
    ...over,
  })
  it('waits for the close of a live session, and starts once there is none', () => {
    expect(queuedStartLine(start(), true, fmt)).toEqual({ key: 'agent.queuedStart.waiting', params: {}, tone: 'attention' })
    expect(queuedStartLine(start(), false, fmt)).toEqual({ key: 'agent.queuedStart.starting', params: {}, tone: 'attention' })
    expect(queuedStartLine(start({ state: 'starting' }), true, fmt).key).toBe('agent.queuedStart.starting')
  })
  it('reads an absent waiting_for as the close', () => {
    expect(queuedStartLine(start({ waiting_for: undefined }), true, fmt).key).toBe('agent.queuedStart.waiting')
  })
  it('waits for a session to be ready, whether or not one is live', () => {
    expect(queuedStartLine(start({ waiting_for: 'ready' }), true, fmt)).toEqual({ key: 'agent.queuedStart.ready', params: {}, tone: 'attention' })
    expect(queuedStartLine(start({ waiting_for: 'ready' }), false, fmt).key).toBe('agent.queuedStart.ready')
  })
  it('names the next try and the give-up time, in the caller\'s format, while loom is unreachable', () => {
    const q = start({ waiting_for: 'loom', reason: 'loom_unreachable', next_attempt_at: '2026-12-11T12:00:15Z', retry_until: '2026-12-11T13:00:00Z' })
    expect(queuedStartLine(q, false, fmt)).toEqual({
      key: 'agent.queuedStart.retrying',
      params: { next: 'local(2026-12-11T12:00:15Z)', until: 'local(2026-12-11T13:00:00Z)' },
      tone: 'attention',
    })
  })
  it('says starting when a retry is due now', () => {
    const q = start({ waiting_for: 'loom', next_attempt_at: null, retry_until: '2026-12-11T13:00:00Z' })
    expect(queuedStartLine(q, false, fmt)).toEqual({ key: 'agent.queuedStart.starting', params: {}, tone: 'attention' })
  })
  it('says it is checking whether the session started, until the give-up time', () => {
    const q = start({ waiting_for: 'confirm', retry_until: '2026-12-11T13:00:00Z' })
    expect(queuedStartLine(q, false, fmt)).toEqual({
      key: 'agent.queuedStart.confirming', params: { until: 'local(2026-12-11T13:00:00Z)' }, tone: 'attention',
    })
  })
  it('says starting, never "until .", when a confirm or loom wait has no give-up time', () => {
    const starting = { key: 'agent.queuedStart.starting', params: {}, tone: 'attention' }
    expect(queuedStartLine(start({ waiting_for: 'confirm', retry_until: null }), false, fmt)).toEqual(starting)
    expect(queuedStartLine(start({ waiting_for: 'loom', next_attempt_at: '2026-12-11T12:00:15Z', retry_until: null }), false, fmt)).toEqual(starting)
  })
  it('reports a failed start with its error, ignoring the retry fields the row still holds', () => {
    const q = start({
      state: 'failed', error: 'queued_start_item_moved', waiting_for: 'loom', reason: 'loom_unreachable',
      next_attempt_at: '2026-12-11T12:00:15Z', retry_until: '2026-12-11T13:00:00Z',
    })
    expect(queuedStartLine(q, false, fmt)).toEqual({
      key: 'agent.queuedStart.failed', params: {}, reasonKey: 'errors.queued_start_item_moved', tone: 'error',
    })
  })
  it('gives a failed start\'s error params for its reason, and none when the API sends none', () => {
    const q = start({ state: 'failed', error: 'loom_rejected', error_params: { message: 'no such workspace' } })
    expect(queuedStartLine(q, false, fmt)).toEqual({
      key: 'agent.queuedStart.failed', params: {}, reasonKey: 'errors.loom_rejected',
      reasonParams: { message: 'no such workspace' }, tone: 'error',
    })
    expect(queuedStartLine(start({ state: 'failed', error: 'loom_rejected' }), false, fmt).reasonParams).toBeUndefined()
  })
  it('reports a failed start with no error as an empty reason', () => {
    expect(queuedStartLine(start({ state: 'failed' }), false, fmt)).toEqual({ key: 'agent.queuedStart.failed', params: { reason: '' }, tone: 'error' })
  })
})

describe('agentRepoChoices', () => {
  it('splits repositories by workspace and preselects a single usable one', () => {
    const c = agentRepoChoices([repo('a', 'weaver'), repo('b', null)])
    expect(c.usable.map((r) => r.id)).toEqual(['a'])
    expect(c.unusable.map((r) => r.id)).toEqual(['b'])
    expect(c.preselect).toBe('a')
  })
  it('preselects nothing with two usable repositories', () => {
    expect(agentRepoChoices([repo('a', 'x'), repo('b', 'y')]).preselect).toBe('')
  })
  it('treats a blank workspace as unmapped', () => {
    expect(agentRepoChoices([repo('a', '')]).usable).toEqual([])
  })
})

describe('canReply', () => {
  it('follows loom: no reply while busy or paused', () => {
    expect(canReply(loom())).toBe(true)
    expect(canReply(loom({ status: 'Loading' }))).toBe(false)
    expect(canReply(loom({ status: 'Deleting' }))).toBe(false)
    expect(canReply(loom({ group: 'paused', status: 'Paused' }))).toBe(false)
    expect(canReply(loom({ group: 'needs_you', status: 'Prompting' }))).toBe(true)
  })
})

describe('loomSessionUrl', () => {
  it('links to the session in loom’s web app', () => {
    expect(loomSessionUrl('http://loom.localhost:7420', 7)).toBe('http://loom.localhost:7420/#/s/7')
    expect(loomSessionUrl('http://loom.localhost:7420/', 7)).toBe('http://loom.localhost:7420/#/s/7')
  })
  it('has no link without a web URL or a session', () => {
    expect(loomSessionUrl('', 7)).toBe('')
    expect(loomSessionUrl('http://x', null)).toBe('')
  })
})

describe('agentStartView', () => {
  const home = { id: 'h', name: 'home', full_name: 'org/home', home: true }
  const refused = (key: string) => new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, {
    status: 422, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { error: { error_key: key } },
  })

  it('loads until the item\'s repositories are known', () => {
    expect(agentStartView(undefined, undefined, null)).toBe('loading')
    expect(agentStartView(undefined, home, null)).toBe('loading')
  })

  it('is error, not loading, when the item\'s repositories failed to load', () => {
    expect(agentStartView(undefined, undefined, null, new Error('network'))).toBe('error')
    expect(agentStartView(undefined, home, null, refused('agent_repo_no_workspace'))).toBe('error')
  })

  it('is single for one linked repository, whatever the launch says', () => {
    expect(agentStartView(1, undefined, null)).toBe('single')
    expect(agentStartView(1, home, null)).toBe('single')
    expect(agentStartView(1, undefined, refused('agent_multiple_repos'))).toBe('single')
  })

  it('is home for none or several repositories once the home repository is named', () => {
    expect(agentStartView(0, home, null)).toBe('home')
    expect(agentStartView(2, home, null)).toBe('home')
  })

  it('maps the API refusal to split, none or error', () => {
    expect(agentStartView(2, undefined, refused('agent_multiple_repos'))).toBe('split')
    expect(agentStartView(0, undefined, refused('agent_repo_not_linked'))).toBe('none')
    expect(agentStartView(2, undefined, refused('agent_repo_no_workspace'))).toBe('error')
    expect(agentStartView(0, undefined, new Error('network'))).toBe('error')
  })

  it('loads while there is neither a repository nor an error', () => {
    expect(agentStartView(0, undefined, null)).toBe('loading')
    expect(agentStartView(2, undefined, undefined)).toBe('loading')
  })

  it('refuses a resolved repository that is not the home one', () => {
    expect(agentStartView(2, { ...home, home: false }, null)).toBe('error')
  })
})

describe('repoDisplayName', () => {
  it('prefers a non-empty full name', () => {
    expect(repoDisplayName({ name: 'api', full_name: null })).toBe('api')
    expect(repoDisplayName({ name: 'api', full_name: '' })).toBe('api')
    expect(repoDisplayName({ name: 'api', full_name: 'acme/api' })).toBe('acme/api')
  })
})

describe('defaultSplitTitle', () => {
  const bytes = (s: string) => new TextEncoder().encode(s).length
  it('appends the repository', () => {
    expect(defaultSplitTitle('Fix it', 'acme/api')).toBe('Fix it (acme/api)')
  })
  it('cuts a long title to 500 bytes, keeping the suffix', () => {
    const t = defaultSplitTitle('a'.repeat(498), 'acme/api')
    expect(bytes(t)).toBe(500)
    expect(t.endsWith(' (acme/api)')).toBe(true)
  })
  it('never splits a multibyte character', () => {
    const t = defaultSplitTitle('é'.repeat(300), 'acme/api')
    expect(bytes(t)).toBeLessThanOrEqual(500)
    expect(new TextDecoder().decode(new TextEncoder().encode(t))).not.toContain('�')
    expect(t.endsWith(' (acme/api)')).toBe(true)
  })
})

describe('sessionsByItem', () => {
  it('indexes sessions by work item ID', () => {
    const m = sessionsByItem([row({ id: 'a', work_item_id: 'w1' }), row({ id: 'b', work_item_id: 'w2' })])
    expect(m.get('w1')?.id).toBe('a')
    expect(m.get('w2')?.id).toBe('b')
    expect(m.has('w3')).toBe(false)
  })
  it('is empty without data', () => {
    expect(sessionsByItem(undefined).size).toBe(0)
  })
})

describe('agentIndicatorTooltip', () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}${JSON.stringify(opts)}` : key)
  const fmt = (iso: string) => `<${iso}>`

  it('shows the status, wait reason and last sync of a live session', () => {
    const s = row({ session_group: 'needs_you', wait_reason: 'permission', synced_at: '2026-12-01T10:00:00Z', updated_at: 'u' })
    expect(agentIndicatorTooltip(s, t, fmt).split('\n')).toEqual([
      'agent.indicator.label{"status":"agent.status.needs_you"}',
      'agent.indicator.waiting{"reason":"permission"}',
      'agent.indicator.updated{"when":"<2026-12-01T10:00:00Z>"}',
    ])
  })

  it('falls back to updated_at before the first sync', () => {
    const s = row({ status: 'starting', session_group: null, updated_at: '2026-12-01T09:00:00Z' })
    expect(agentIndicatorTooltip(s, t, fmt)).toContain('agent.indicator.updated{"when":"<2026-12-01T09:00:00Z>"}')
  })

  it('shows when an ended session ended, and no stale wait reason', () => {
    const s = row({ ended_at: '2026-12-02T00:00:00Z', wait_reason: 'permission' })
    expect(agentIndicatorTooltip(s, t, fmt).split('\n')).toEqual([
      'agent.indicator.label{"status":"agent.status.ended"}',
      'agent.indicator.endedAt{"when":"<2026-12-02T00:00:00Z>"}',
    ])
  })
})

describe('agentStatusLabel', () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}${JSON.stringify(opts)}` : key)

  it('names the agent a session runs as', () => {
    const s = row({ agent: { key: 'implementer', name: 'Implementer' } })
    expect(agentStatusLabel(s, 'Working', t)).toBe('agent.indicator.named{"name":"Implementer","status":"Working"}')
  })

  it('keeps today\'s label for a plain session, whether the API sends null or (older) nothing', () => {
    const plain = t('agent.indicator.label', { status: 'Working' })
    expect(agentStatusLabel(row({ agent: null }), 'Working', t)).toBe(plain)
    const older = row()
    delete (older as Partial<AgentSession>).agent
    expect(agentStatusLabel(older, 'Working', t)).toBe(plain)
  })
})

describe('agentStateLines', () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}${JSON.stringify(opts)}` : key)

  it('words a live session and what it waits on', () => {
    const s = row({ session_group: 'needs_you', wait_reason: 'Claude asked a question' })
    expect(agentStateLines(s, t)).toEqual([
      'agent.indicator.label{"status":"agent.status.needs_you"}',
      'agent.indicator.waiting{"reason":"Claude asked a question"}',
    ])
  })

  it('leads with the agent\'s name for a session that runs as one', () => {
    const s = row({ session_group: 'needs_you', agent: { key: 'implementer', name: 'Implementer', icon: 'wrench' } })
    expect(agentStateLines(s, t)).toEqual(['agent.indicator.named{"name":"Implementer","status":"agent.status.needs_you"}'])
  })

  it('words the status as loom does where it sends a label, and by the verdict of waiting without one', () => {
    expect(agentStateLines(row({ session_group: 'needs_you', status_label: 'Asks you' }), t)).toEqual(['agent.indicator.label{"status":"agent.label.asks_you"}'])
    expect(agentStateLines(row({ verdict: 'waiting' }), t)).toEqual(['agent.indicator.label{"status":"agent.label.waiting"}'])
  })

  it('says Weaver\'s word for an ended session, not the label loom last sent', () => {
    const s = row({ ended_at: '2026-12-02T00:00:00Z', status_label: 'Working' })
    expect(agentStateLines(s, t)).toEqual(['agent.indicator.label{"status":"agent.status.ended"}'])
  })

  it('words an ended session without its stale wait reason', () => {
    const s = row({ ended_at: '2026-12-02T00:00:00Z', wait_reason: 'Claude asked a question' })
    expect(agentStateLines(s, t)).toEqual(['agent.indicator.label{"status":"agent.status.ended"}'])
  })
})

describe('agentSessionQueryKey', () => {
  it('keeps the un-namespaced key', () => {
    expect(agentSessionQueryKey('WEB', 1)).toEqual(['projects', 'WEB', 'items', 1, 'agent-session'])
  })
  it('separates namespaces from each other and from the un-namespaced key', () => {
    const acme = agentSessionQueryKey('WEB', 1, 'acme')
    const beta = agentSessionQueryKey('WEB', 1, 'beta')
    expect(acme).toEqual(['namespaces', 'acme', 'projects', 'WEB', 'items', 1, 'agent-session'])
    expect(acme).not.toEqual(beta)
    expect(acme).not.toEqual(agentSessionQueryKey('WEB', 1))
  })
})

describe('isClosing', () => {
  it('is a close requested on a session that has not ended', () => {
    expect(isClosing(row({ close_requested_at: '2026-12-03T00:00:00Z', close_step: 'pausing' }))).toBe(true)
  })
  it('is not once the session ended', () => {
    expect(isClosing(row({ close_requested_at: '2026-12-03T00:00:00Z', ended_at: '2026-12-03T00:01:00Z', close_step: 'closed' }))).toBe(false)
  })
  it('is not without a requested close, nor without a session', () => {
    expect(isClosing(row({ close_step: 'failed' }))).toBe(false)
    expect(isClosing(null)).toBe(false)
    expect(isClosing(undefined)).toBe(false)
  })
})

describe('agentBadge closing', () => {
  it('shows closing before a sync error', () => {
    expect(agentBadge(row({ close_requested_at: 'x', close_step: 'copying', sync_error: 'loom_unreachable' }))).toBe('closing')
  })
  it('still ends before it closes', () => {
    expect(agentBadge(row({ close_requested_at: 'x', ended_at: 'y' }))).toBe('ended')
  })
})

describe('closeStepKey', () => {
  const CLOSE = '2026-12-03T10:00:00Z'
  const wrapping = (over: Partial<AgentSession> = {}) => row({ close_step: 'wrapping_up', close_requested_at: CLOSE, ...over })
  const sentAfterClose = { close_wrap_up_sent_at: '2026-12-03T10:00:30Z' }

  it('asks while the wrap-up message is not sent and the agent is idle', () => {
    expect(closeStepKey(wrapping())).toBe('agent.close.step.wrapping_up_asking')
    expect(closeStepKey(wrapping(), 'Ready')).toBe('agent.close.step.wrapping_up_asking')
  })
  it('says the agent is busy while the message is not sent and its turn runs or loads', () => {
    expect(closeStepKey(wrapping(), 'Running')).toBe('agent.close.step.wrapping_up_busy')
    expect(closeStepKey(wrapping(), 'Loading')).toBe('agent.close.step.wrapping_up_busy')
  })
  it('asks, not busy, when the agent waits on a person before the send', () => {
    expect(closeStepKey(wrapping(), 'Prompting')).toBe('agent.close.step.wrapping_up_asking')
  })
  it('waits once this close has sent the message', () => {
    expect(closeStepKey(wrapping(sentAfterClose))).toBe('agent.close.step.wrapping_up_waiting')
    expect(closeStepKey(wrapping(sentAfterClose), 'Running')).toBe('agent.close.step.wrapping_up_waiting')
    expect(closeStepKey(wrapping({ close_wrap_up_sent_at: CLOSE }), 'Ready')).toBe('agent.close.step.wrapping_up_waiting')
  })
  it('says the agent waits on a person after the send', () => {
    expect(closeStepKey(wrapping(sentAfterClose), 'Prompting')).toBe('agent.close.step.wrapping_up_prompting')
  })
  it('asks again on a retry: a send before this close was requested does not count', () => {
    const retry = wrapping({ close_wrap_up_sent_at: '2026-12-03T09:00:00Z' })
    expect(closeStepKey(retry)).toBe('agent.close.step.wrapping_up_asking')
    expect(closeStepKey(retry, 'Ready')).toBe('agent.close.step.wrapping_up_asking')
    expect(closeStepKey(retry, 'Running')).toBe('agent.close.step.wrapping_up_busy')
    expect(closeStepKey(retry, 'Prompting')).toBe('agent.close.step.wrapping_up_asking')
  })
  it('says the wrap-up is being skipped, whatever else holds', () => {
    expect(closeStepKey(wrapping({ close_skip_wrap_up: true }))).toBe('agent.close.step.wrapping_up_skipping')
    expect(closeStepKey(wrapping({ close_skip_wrap_up: true, ...sentAfterClose }), 'Prompting')).toBe('agent.close.step.wrapping_up_skipping')
    expect(closeStepKey(wrapping({ close_skip_wrap_up: true }), 'Running')).toBe('agent.close.step.wrapping_up_skipping')
  })
  it('is the step itself otherwise', () => {
    expect(closeStepKey(row({ close_step: 'copying' }))).toBe('agent.close.step.copying')
    expect(closeStepKey(row({ close_step: 'pausing' }), 'Prompting')).toBe('agent.close.step.pausing')
  })
})

describe('closeWaitsOnYou', () => {
  const CLOSE = '2026-12-03T10:00:00Z'
  // The one case: closing at wrapping_up, not skipped, the wrap-up sent by this close, loom prompting.
  const waiting = (over: Partial<AgentSession> = {}) => row({
    status: 'Prompting', close_requested_at: CLOSE, close_step: 'wrapping_up', close_skip_wrap_up: false,
    close_wrap_up_sent_at: '2026-12-03T10:00:30Z', ...over,
  })

  it('is true for a close that sent its wrap-up and waits on a question', () => {
    expect(closeWaitsOnYou(waiting())).toBe(true)
  })
  it('is true when the wrap-up was sent at the instant the close was requested', () => {
    expect(closeWaitsOnYou(waiting({ close_wrap_up_sent_at: CLOSE }))).toBe(true)
  })
  it.each<[string, Partial<AgentSession>]>([
    ['the session ended', { ended_at: '2026-12-03T10:05:00Z' }],
    ['no close was requested', { close_requested_at: null }],
    ['the close is at another step', { close_step: 'pausing' }],
    ['the wrap-up is skipped', { close_skip_wrap_up: true }],
    ['the wrap-up was sent before the close was requested', { close_wrap_up_sent_at: '2026-12-03T09:00:00Z' }],
    ['the wrap-up was never sent', { close_wrap_up_sent_at: null }],
    ['loom is running', { status: 'Running' }],
  ])('is false when %s', (_name, over) => {
    expect(closeWaitsOnYou(waiting(over))).toBe(false)
  })
  it('compares the times as dates, not as text', () => {
    // The same instant written with an offset: 10:00:30Z is 11:00:30+01:00, after a close at 10:00:00Z.
    expect(closeWaitsOnYou(waiting({ close_wrap_up_sent_at: '2026-12-03T11:00:30+01:00' }))).toBe(true)
    expect(closeWaitsOnYou(waiting({ close_wrap_up_sent_at: '2026-12-03T10:59:30+01:00' }))).toBe(false)
  })
  it('is false for a sent time that is not a date', () => {
    expect(closeWaitsOnYou(waiting({ close_wrap_up_sent_at: 'soon' }))).toBe(false)
  })
})

const job = (id: number, state: string): Job => ({
  id, state, description: '', command: '', agent: '', submitted: '', started: '', ended: '', exit: null, failure: '',
  cancel_reason: '', waiting: '', parked: false, paused: false, pause_reclaimed: false, forced: false, control: '', control_error: '',
})

describe('liveJobCount', () => {
  it('counts held, queued and running jobs', () => {
    const jobs = ['held', 'queued', 'running', 'done', 'lost'].map((state, id) => job(id, state))
    expect(liveJobCount(loom({ jobs }))).toBe(3)
  })
  it('is zero without jobs or without a loom session', () => {
    expect(liveJobCount(loom({ jobs: null }))).toBe(0)
    expect(liveJobCount(null)).toBe(0)
    expect(liveJobCount(undefined)).toBe(0)
  })
})

const chat = (id: string, over: Partial<AgentChat> = {}): AgentChat => ({
  id, kind: 'conversation', loom_chat_id: id, conversation_id: id, entrypoint: null, agent_type: null,
  description: null, is_current: false, started_at: null, updated_at: null, bytes: 1, turn_count: 1,
  ...over,
})

describe('groupArchiveChats', () => {
  it('nests agents under their conversation, keeping the given order', () => {
    const chats = [
      chat('c2', { is_current: true }),
      chat('a1', { kind: 'agent', conversation_id: 'c1', agent_type: 'Explore' }),
      chat('c1'),
      chat('a2', { kind: 'agent', conversation_id: 'c2' }),
    ]
    const groups = groupArchiveChats(chats)
    expect(groups.map((g) => g.conversation.id)).toEqual(['c2', 'c1'])
    expect(groups[0].agents.map((a) => a.id)).toEqual(['a2'])
    expect(groups[1].agents.map((a) => a.id)).toEqual(['a1'])
  })
  it('groups an agent whose conversation is absent at the end under a synthetic group', () => {
    const orphan = chat('a9', { kind: 'agent', conversation_id: 'gone', agent_type: 'Plan' })
    const groups = groupArchiveChats([orphan, chat('c1')])
    expect(groups).toHaveLength(2)
    expect(groups[0].conversation.id).toBe('c1')
    expect(groups[1].conversation.conversation_id).toBe('gone')
    expect(groups[1].conversation.kind).toBe('conversation')
    expect(groups[1].agents.map((a) => a.id)).toEqual(['a9'])
  })
  it('is empty for no chats', () => {
    expect(groupArchiveChats([])).toEqual([])
  })
})

describe('agentStartableBy', () => {
  it('is true only for the assignee', () => {
    expect(agentStartableBy('u1', 'u1')).toBe(true)
    expect(agentStartableBy('u1', 'u2')).toBe(false)
  })
  it('is false when the item is unassigned or the user unknown', () => {
    expect(agentStartableBy(null, 'u1')).toBe(false)
    expect(agentStartableBy(undefined, undefined)).toBe(false)
    expect(agentStartableBy('u1', null)).toBe(false)
  })
})

describe('the Start dialog account picker', () => {
  const NOW = Date.parse('2026-12-08T12:00:00Z')
  const ago = (s: number) => new Date(NOW - s * 1000).toISOString()
  const inFuture = (s: number) => new Date(NOW + s * 1000).toISOString()
  const EN: Record<string, string> = {
    'agent.accountDefault': '{{name}} (default)',
    'agent.accountWindow5h': '5h {{share}}',
    'agent.accountWindow7d': '7d {{share}}',
    'agent.accountWindowReset': 'reset',
    'agent.accountStale': 'stale',
    'agent.accountNoUsage': 'no usage yet',
  }
  const t = ((key: string, vars?: Record<string, string>) =>
    (EN[key] ?? key).replace(/\{\{(\w+)\}\}/g, (_, v: string) => vars?.[v] ?? '')) as unknown as TFunction
  const entry = (account: string, over: Partial<AgentAccountUsage> = {}): AgentAccountUsage => ({
    account, plan: 'max', five_hour: { pct: 42.4, resets_at: inFuture(3600) }, seven_day: { pct: 18, resets_at: inFuture(86400) },
    at: ago(10), ...over,
  })
  const opts = (over: Partial<AgentLaunchOptions> = {}): AgentLaunchOptions => ({
    account: 'work', accounts: ['default', 'work', 'spare'], model: 'default', models: [], effort: 'default', efforts: [],
    usage: [entry('work'), entry('default', { at: ago(3600) })], usage_stale_after_s: 240, env: [],
    repository: { id: 'r', name: 'weaver', full_name: null, home: false }, agents: [], ...over,
  })
  const option = (over: Partial<AgentAccountOption> = {}): AgentAccountOption => ({
    name: 'work', isDefault: false, usage: entry('work'), stale: false, ...over,
  })

  it('hides without options or with fewer than two accounts', () => {
    expect(agentAccountChoices(undefined, NOW)).toBeNull()
    expect(agentAccountChoices(opts({ accounts: [] }), NOW)).toBeNull()
    expect(agentAccountChoices(opts({ accounts: ['work'] }), NOW)).toBeNull()
  })

  it('lists the accounts in order, marks the default, and preselects it', () => {
    const c = agentAccountChoices(opts(), NOW)!
    expect(c.options.map((o) => o.name)).toEqual(['default', 'work', 'spare'])
    expect(c.options.filter((o) => o.isDefault).map((o) => o.name)).toEqual(['work'])
    expect(c.preselect).toBe('work')
    const [def, work, spare] = c.options
    expect(def.stale).toBe(true)
    expect(work.stale).toBe(false)
    expect(work.usage?.account).toBe('work')
    expect(spare.usage).toBeUndefined()
    expect(spare.stale).toBe(false)
  })

  it('preselects the first account when the default is not listed', () => {
    const c = agentAccountChoices(opts({ account: 'gone' }), NOW)!
    expect(c.preselect).toBe('default')
    expect(c.options.some((o) => o.isDefault)).toBe(false)
  })

  it('keeps a choice the workspace offers, else falls back to the preselect', () => {
    const c = agentAccountChoices(opts(), NOW)
    expect(agentSelectedAccount(null, 'work')).toBe('')
    expect(agentSelectedAccount(c, 'spare')).toBe('spare')
    expect(agentSelectedAccount(c, 'other')).toBe('work')
    expect(agentSelectedAccount(c, '')).toBe('work')
  })

  it('calls a sample stale once it is the bound old', () => {
    expect(usageStale(ago(240), 240, NOW)).toBe(true)
    expect(usageStale(ago(239), 240, NOW)).toBe(false)
    expect(usageStale(ago(900), 0, NOW)).toBe(false)
    expect(usageStale('nope', 240, NOW)).toBe(false)
  })

  it('labels an account with its usage', () => {
    expect(agentAccountLabel(option({ isDefault: true }), t, NOW)).toBe('work (default) · 5h 42% · 7d 18%')
    expect(agentAccountLabel(option({ name: 'default', usage: entry('default', { five_hour: null, seven_day: { pct: 64, resets_at: '' } }), stale: true }), t, NOW))
      .toBe('default · 7d 64% · stale')
    expect(agentAccountLabel(option({ usage: entry('work', { five_hour: { pct: 90, resets_at: ago(60) } }) }), t, NOW))
      .toBe('work · 5h reset · 7d 18%')
    expect(agentAccountLabel(option({ name: 'spare', usage: undefined }), t, NOW)).toBe('spare · no usage yet')
    expect(agentAccountLabel(option({ name: 'spare', usage: entry('spare', { five_hour: null, seven_day: null }), stale: true }), t, NOW))
      .toBe('spare · no usage yet')
  })
})

describe('the Start dialog model and effort pickers', () => {
  const EN: Record<string, string> = {
    'agent.claudeDecides': 'Claude decides',
    'agent.launchOptionDefault': '{{name}} (default)',
  }
  const t = ((key: string, vars?: Record<string, string>) =>
    (EN[key] ?? key).replace(/\{\{(\w+)\}\}/g, (_, v: string) => vars?.[v] ?? '')) as unknown as TFunction

  it('hides without a list', () => {
    expect(agentLaunchChoices(undefined, 'opus')).toBeNull()
    expect(agentLaunchChoices([], 'opus')).toBeNull()
  })

  it('lists the values in order, marks the default, and preselects it', () => {
    const c = agentLaunchChoices(['default', 'sonnet', 'opus'], 'sonnet')!
    expect(c.options.map((o) => o.value)).toEqual(['default', 'sonnet', 'opus'])
    expect(c.options.filter((o) => o.isDefault).map((o) => o.value)).toEqual(['sonnet'])
    expect(c.preselect).toBe('sonnet')
  })

  it('preselects the first value when the default is not listed', () => {
    const c = agentLaunchChoices(['default', 'opus'], 'gone')!
    expect(c.preselect).toBe('default')
    expect(c.options.some((o) => o.isDefault)).toBe(false)
  })

  it('keeps a listed choice, else falls back to the preselect', () => {
    const c = agentLaunchChoices(['default', 'sonnet', 'opus'], 'sonnet')
    expect(agentSelectedLaunchValue(null, 'opus')).toBe('')
    expect(agentSelectedLaunchValue(c, 'opus')).toBe('opus')
    expect(agentSelectedLaunchValue(c, 'other')).toBe('sonnet')
    expect(agentSelectedLaunchValue(c, '')).toBe('sonnet')
  })

  it('reads default as Claude decides and marks the workspace default', () => {
    expect(agentLaunchValueLabel('default', t)).toBe('Claude decides')
    expect(agentLaunchValueLabel('opus', t)).toBe('opus')
    expect(agentLaunchOptionLabel({ value: 'opus', isDefault: true }, t)).toBe('opus (default)')
    expect(agentLaunchOptionLabel({ value: 'default', isDefault: true }, t)).toBe('Claude decides (default)')
    expect(agentLaunchOptionLabel({ value: 'high', isDefault: false }, t)).toBe('high')
  })
})

describe('the Start dialog "Run as" agent', () => {
  const agent = (over: Partial<AgentLaunchAgent> = {}): AgentLaunchAgent => ({
    key: 'reviewer', name: 'Reviewer', description: '', icon: '', model: null, effort: null, account: null, permission_mode: null, ...over,
  })

  it('offers an agent model outside loom\'s list, and leaves the list alone otherwise', () => {
    expect(agentLaunchChoicesFor(['default', 'opus'], 'default', 'claude-x')!.options.map((o) => o.value)).toContain('claude-x')
    expect(agentLaunchChoicesFor(['default', 'opus'], 'default', 'claude-x')!.options.find((o) => o.value === 'claude-x')!.isDefault).toBe(false)
    expect(agentLaunchChoicesFor(['default', 'opus'], 'default', 'opus')!.options).toHaveLength(2)
    expect(agentLaunchChoicesFor(['default', 'opus'], 'default', null)).toEqual(agentLaunchChoices(['default', 'opus'], 'default'))
  })

  it('keeps a picker hidden when loom lists no values, whatever the agent sets', () => {
    expect(agentLaunchChoicesFor(undefined, undefined, 'opus')).toBeNull()
    expect(agentLaunchChoicesFor([], 'default', 'opus')).toBeNull()
  })

  it('offers an agent account outside loom\'s list, and keeps the account picker hidden', () => {
    const c = agentAccountChoices(
      { account: 'work', accounts: ['work', 'spare'], usage: [], usage_stale_after_s: 0 } as unknown as AgentLaunchOptions, 0)
    expect(agentAccountChoicesFor(c, 'other')!.options.map((o) => o.name)).toEqual(['work', 'spare', 'other'])
    expect(agentAccountChoicesFor(c, 'spare')).toBe(c)
    expect(agentAccountChoicesFor(c, null)).toBe(c)
    expect(agentAccountChoicesFor(null, 'other')).toBeNull()
  })

  it('shows the agent value when it sets one, else what was chosen', () => {
    expect(launchValueAfterAgentPick('opus', 'sonnet')).toBe('opus')
    expect(launchValueAfterAgentPick(null, 'sonnet')).toBe('sonnet')
  })

  it('moves the picks to the agent, and back to loom\'s defaults on "Agent"', () => {
    const a = agent({ key: 'a', model: 'opus', effort: 'high', account: 'work' })
    const b = agent({ key: 'b' })
    expect(launchPicksAfterAgent(a)).toEqual({ account: 'work', model: 'opus', effort: 'high' })
    // B sets nothing: its picks are loom's defaults, not what A or the user had picked.
    expect(launchPicksAfterAgent(b)).toEqual({ account: '', model: '', effort: '' })
    expect(launchPicksAfterAgent(null)).toEqual({ account: '', model: '', effort: '' })
  })

  it('shows opus after the pick, keeps a later manual choice, and returns to the default on another pick', () => {
    const models = agentLaunchChoicesFor(['default', 'sonnet', 'opus'], 'default', 'opus')
    let model = launchPicksAfterAgent(agent({ model: 'opus' })).model
    expect(agentSelectedLaunchValue(models, model)).toBe('opus')
    model = 'sonnet' // the user changes the model after the pick
    expect(agentSelectedLaunchValue(models, model)).toBe('sonnet')
    model = launchPicksAfterAgent(agent({ key: 'b' })).model
    expect(agentSelectedLaunchValue(agentLaunchChoicesFor(['default', 'sonnet', 'opus'], 'default', null), model)).toBe('default')
  })

  it('sends no agent key for a plain start, and the key for an agent', () => {
    const fields = { repositoryId: 'r1', instructions: ' go ', account: '', model: 'opus', effort: '', env: ['A'] }
    const plain = agentStartBody(fields, '')
    expect(plain).not.toHaveProperty('agent')
    expect(plain).toEqual({ source_repository_id: 'r1', instructions: 'go', account: undefined, model: 'opus', effort: undefined, env: ['A'] })
    expect(agentStartBody(fields, 'reviewer')).toHaveProperty('agent', 'reviewer')
  })

  it('holds a start back only when the picked agent is not in the loaded list', () => {
    const listed = [agent({ key: 'a' }), agent({ key: 'b' })]
    expect(startBlockedByAgent('', listed)).toBe(false)
    expect(startBlockedByAgent('', [])).toBe(false)
    expect(startBlockedByAgent('a', listed)).toBe(false)
    expect(startBlockedByAgent('gone', listed)).toBe(true)
    expect(startBlockedByAgent('a', [])).toBe(true)
  })
})

describe('canCloseAgent', () => {
  it('is a live session that is not closing, for a viewer who may manage it', () => {
    expect(canCloseAgent(row(), true)).toBe(true)
  })
  it('is not without the permission, nor without a session', () => {
    expect(canCloseAgent(row(), false)).toBe(false)
    expect(canCloseAgent(null, true)).toBe(false)
    expect(canCloseAgent(undefined, true)).toBe(false)
  })
  it('is not once the session ended', () => {
    expect(canCloseAgent(row({ ended_at: '2026-12-03T00:01:00Z' }), true)).toBe(false)
  })
  it('is not while a close is under way', () => {
    expect(canCloseAgent(row({ close_requested_at: '2026-12-03T00:00:00Z', close_step: 'pausing' }), true)).toBe(false)
  })
  it('is not after a failed close that nothing retries, where the pane offers Retry close instead', () => {
    expect(canCloseAgent(row({ close_step: 'failed' }), true)).toBe(false)
  })
})

const mine = (over: Partial<MyAgentSession> = {}): MyAgentSession => ({
  ...row({ session_group: 'your_turn', verdict: 'done', ...over }),
  project_key: 'P', project_name: 'P', namespace_slug: 'default', namespace_name: 'Default', can_answer: true,
  ...over,
} as MyAgentSession)

describe('finishedAgents', () => {
  it('keeps a finished agent the user may answer, in list order', () => {
    const a = mine({ id: 'a' })
    const b = mine({ id: 'b' })
    expect(finishedAgents([a, b])).toEqual([a, b])
  })
  it('drops one that asks a question, one that is closing, and one whose close failed', () => {
    expect(finishedAgents([mine({ verdict: 'needs_you' })])).toEqual([])
    expect(finishedAgents([mine({ close_requested_at: '2026-12-03T00:00:00Z', close_step: 'pausing' })])).toEqual([])
    expect(finishedAgents([mine({ close_step: 'failed' })])).toEqual([])
  })
  it('drops one the user may not answer, and one that ended', () => {
    expect(finishedAgents([mine({ can_answer: false })])).toEqual([])
    expect(finishedAgents([mine({ ended_at: '2026-12-03T00:01:00Z' })])).toEqual([])
  })
  it('is empty before the list loads', () => {
    expect(finishedAgents(undefined)).toEqual([])
  })
})

describe('hasUnsavedWork', () => {
  const work = (over: Partial<AgentSession> = {}) => hasUnsavedWork(row({ head: 'h1', ahead: 3, ...over }))
  it('needs commits ahead of the base', () => {
    expect(work({ ahead: 0 })).toBe(false)
    expect(work({ ahead: null })).toBe(false)
    expect(work({ ahead: 3 })).toBe(true)
  })
  it('is not once the branch is merged', () => {
    expect(work({ merged_at: '2026-12-03T00:00:00Z' })).toBe(false)
  })
  it('is not when the last push was of the head', () => {
    expect(work({ pushed: { at: '2026-12-03T00:00:00Z', head: 'h1' } })).toBe(false)
  })
  it('is when the last push was of another head, or was never made', () => {
    expect(work({ pushed: { at: '2026-12-03T00:00:00Z', head: 'h0' } })).toBe(true)
    expect(work({ pushed: null })).toBe(true)
  })
  it('is not when the push head is not read yet', () => {
    expect(work({ pushed: { at: '2026-12-03T00:00:00Z', head: null } })).toBe(false)
  })
})
