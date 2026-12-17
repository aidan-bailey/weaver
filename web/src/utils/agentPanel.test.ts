import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionPullRequest, AgentSessionView } from '@/api/agentSessions'
import type { FlowSummary, Job, Mockup, Session } from '@/api/loomTypes'
import {
  NO_CHOICE, afterMockupAppeared, effectiveChoice, holdView, jobsButton, keepWidened, mockupAppeared, mockupWent, panelFacts, panelForm, panelOpen, panelTabs, selectedTab,
  type HeldView, type PanelFacts,
} from './agentPanel'

const row = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null, close_skip_wrap_up: false, archived_at: null,
  model: null, effort: null, usage: null, branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null, agent: null,
  ...over,
})

const loom = (over: Partial<Session> = {}): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Running', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, jobs: null, ...over,
})

const SPEC = 'docs/superpowers/specs/a-design.md'
const PLAN = 'docs/superpowers/plans/a.md'

const flow = (over: Partial<FlowSummary>): FlowSummary => ({
  plan: '', spec: '', title: '', part: '', stage: '', status: '', kind: '', run: '', done: 0, total: 0,
  drafted: 0, asks: '', phase: '', updated: '', unreadable: '', spent: null, replying: false, pipeline: null,
  ...over,
})

const v = (
  o: { mockup?: Mockup | null; diff?: { added: number; removed: number }; flows?: FlowSummary[] | null; ended?: boolean; noLoom?: boolean } = {},
): AgentSessionView => ({
  session: row({ ended_at: o.ended ? '2026-12-12T00:00:00Z' : null }),
  loom: o.noLoom || o.ended ? null : loom({ mockup: o.mockup ?? null, diff: o.diff, flows: o.flows }),
})
const M: Mockup = { screen: 'layout.html', changed: 't1', fresh: true }
const held = (view: AgentSessionView, itemKey = 'd/A-1'): HeldView => ({ itemKey, view })
const job = (id: number, state: Job['state'] = 'running'): Job => ({
  id, state, description: '', command: 'make test', agent: '', submitted: '', started: '', ended: '', exit: null, failure: '',
  cancel_reason: '', waiting: '', parked: false, paused: false, pause_reclaimed: false, forced: false, control: '', control_error: '',
})
const facts = (over: Partial<PanelFacts> = {}): PanelFacts => ({
  loom: loom(), mockup: null, added: 0, removed: 0, jobs: [], liveJobs: 0, focus: undefined, closing: false, documents: [],
  sessionId: null, pullRequest: null, ...over,
})
const NONE = { loom: null, mockup: null, added: 0, removed: 0, jobs: [], liveJobs: 0, focus: undefined, closing: false, documents: [], sessionId: null, pullRequest: null }

describe('holdView', () => {
  it('is null without an item', () => {
    expect(holdView(null, null, v())).toBeNull()
    expect(holdView(held(v()), null, v())).toBeNull()
  })

  it('holds the first view of an item when it carries loom', () => {
    const view = v()
    expect(holdView(null, 'd/A-1', view)).toEqual({ itemKey: 'd/A-1', view })
  })

  it('returns the held view itself when given the view it holds', () => {
    const prev = held(v())
    expect(holdView(prev, 'd/A-1', prev.view)).toBe(prev)
  })

  it('keeps the held view through a view without loom or a load of the same item', () => {
    const prev = held(v({ mockup: M }))
    expect(holdView(prev, 'd/A-1', v({ noLoom: true }))).toBe(prev)
    expect(holdView(prev, 'd/A-1', undefined)).toBe(prev)
    expect(holdView(prev, 'd/A-1', null)).toBe(prev)
  })

  it('replaces the shown item with a fresh held view of another item whose view carries loom', () => {
    const prev = held(v({ mockup: M }), 'd/A-1')
    const view = v({ diff: { added: 1, removed: 0 } })
    const next = holdView(prev, 'd/A-2', view)
    expect(next).not.toBe(prev)
    expect(next).toEqual({ itemKey: 'd/A-2', view })
  })

  it('does not carry a blip or a load across to another item', () => {
    const prev = held(v({ mockup: M }))
    expect(holdView(prev, 'd/A-2', undefined)).toBeNull()
    expect(holdView(prev, 'd/A-2', v({ noLoom: true }))).toBeNull()
  })

  it('replaces the held view of the same item with a newer one that carries loom', () => {
    const prev = held(v())
    const view = v({ mockup: M })
    expect(holdView(prev, 'd/A-1', view)).toEqual({ itemKey: 'd/A-1', view })
  })

  it('holds an ended view, whose facts carry no loom', () => {
    const prev = held(v({ mockup: M, diff: { added: 3, removed: 1 } }))
    const next = holdView(prev, 'd/A-1', v({ ended: true }))
    expect(next).not.toBe(prev)
    expect(panelFacts(next)).toEqual({ ...NONE, sessionId: 'r1' })
  })
})

describe('panelFacts', () => {
  it('reads nothing when no view is held', () => {
    expect(panelFacts(null)).toEqual(NONE)
  })

  it('reads the mockup and the counts of a live view', () => {
    const view = v({ mockup: M, diff: { added: 3, removed: 1 } })
    expect(panelFacts(held(view))).toEqual({ loom: view.loom, mockup: M, added: 3, removed: 1, jobs: [], liveJobs: 0, focus: undefined, closing: false, documents: [], sessionId: 'r1', pullRequest: null })
  })

  it('reads the jobs, the live count and the focus', () => {
    const jobs = [job(1), job(2), job(3, 'done')]
    const view: AgentSessionView = { session: row(), loom: loom({ jobs, jobs_focus: 2 }) }
    const f = panelFacts(held(view))
    expect(f.jobs).toEqual(jobs)
    expect(f.liveJobs).toBe(2)
    expect(f.focus).toBe(2)
  })

  it('reads no jobs from an older loom', () => {
    const f = panelFacts(held(v()))
    expect(f.jobs).toEqual([])
    expect(f.liveJobs).toBe(0)
    expect(f.focus).toBeUndefined()
  })

  it('reads zero counts when loom sent no diff', () => {
    const f = panelFacts(held(v()))
    expect(f.loom).not.toBeNull()
    expect([f.added, f.removed]).toEqual([0, 0])
  })

  it('reads the session and its pull request from the held view, and null for both when nothing is held', () => {
    const pr: AgentSessionPullRequest = { repository_id: 'r1', repository_name: 'weaver', number: 4, state: 'open', title: 't' }
    const f = panelFacts(held({ ...v(), pull_request: pr }))
    expect(f.sessionId).toBe('r1')
    expect(f.pullRequest).toEqual(pr)
    expect(panelFacts(held(v())).pullRequest).toBeNull()
    const none = panelFacts(null)
    expect([none.sessionId, none.pullRequest]).toEqual([null, null])
  })

  it('is closing only for a live session with a close requested', () => {
    expect(panelFacts(null).closing).toBe(false)
    expect(panelFacts(held(v({ ended: true }))).closing).toBe(false)
    expect(panelFacts(held(v())).closing).toBe(false)
    const closing: AgentSessionView = { ...v(), session: row({ close_requested_at: '2026-12-12T00:00:00Z' }) }
    expect(panelFacts(held(closing)).closing).toBe(true)
  })
})

describe('mockupAppeared', () => {
  it('is true when the same item goes from no mockup to one', () => {
    expect(mockupAppeared(held(v()), held(v({ mockup: M })))).toBe(true)
  })
  it('is false for the first view of an item, so coming back to an agent reopens nothing', () => {
    expect(mockupAppeared(null, held(v({ mockup: M })))).toBe(false)
  })
  it('is false when the earlier view is another item\'s', () => {
    expect(mockupAppeared(held(v(), 'd/A-2'), held(v({ mockup: M })))).toBe(false)
  })
  it('is false for a mockup that only changed', () => {
    expect(mockupAppeared(held(v({ mockup: M })), held(v({ mockup: { ...M, changed: 't2' } })))).toBe(false)
  })
})

describe('a mockup swapped for another while loom stays', () => {
  const other: Mockup = { screen: 'other.html', changed: 't2', fresh: true }
  it('neither appears nor goes, and panelTabs keeps Mockup', () => {
    const before = held(v({ mockup: M }))
    const after = held(v({ mockup: other }))
    expect(mockupAppeared(before, after)).toBe(false)
    expect(mockupWent(before, after)).toBe(false)
    expect(panelTabs(panelFacts(after))).toEqual(['mockup', 'changes', 'jobs'])
  })
})

describe('mockupWent', () => {
  it('is true when the same item goes from a mockup to none', () => {
    expect(mockupWent(held(v({ mockup: M })), held(v()))).toBe(true)
  })
  it('is false across items', () => {
    expect(mockupWent(held(v({ mockup: M }), 'd/A-2'), held(v()))).toBe(false)
    expect(mockupWent(null, held(v()))).toBe(false)
  })
  it('is false for none to none', () => {
    expect(mockupWent(held(v()), held(v()))).toBe(false)
  })
})

describe('panelTabs', () => {
  it('has no tabs without loom', () => {
    expect(panelTabs(facts({ loom: null }))).toEqual([])
  })
  it('has Mockup, Changes and Jobs while there is a mockup', () => {
    expect(panelTabs(facts({ mockup: M }))).toEqual(['mockup', 'changes', 'jobs'])
  })
  it('has only Changes and Jobs while there is no mockup', () => {
    expect(panelTabs(facts())).toEqual(['changes', 'jobs'])
  })
})

const DESIGN = flow({ plan: SPEC, spec: SPEC, stage: 'design', updated: 't1' })
const PLANNED = flow({ plan: PLAN, spec: SPEC, stage: 'draft', updated: 't2' })

describe('panel documents', () => {
  it('reads the documents of a live view', () => {
    expect(panelFacts(held(v({ flows: [DESIGN] }))).documents).toEqual([
      { kind: 'design', path: SPEC, title: '', updated: 't1', flowPlan: SPEC, doc: 'spec' },
    ])
  })
  it('has no documents once the session has ended', () => {
    expect(panelFacts(held(v({ flows: [DESIGN], ended: true }))).documents).toEqual([])
  })
  it('orders the tabs mockup, design, plan, changes, jobs', () => {
    expect(panelTabs(panelFacts(held(v({ mockup: M, flows: [PLANNED] }))))).toEqual(['mockup', 'design', 'plan', 'changes', 'jobs'])
    expect(panelTabs(panelFacts(held(v({ flows: [DESIGN] }))))).toEqual(['design', 'changes', 'jobs'])
    expect(panelTabs(panelFacts(held(v())))).toEqual(['changes', 'jobs'])
  })
  it('never selects a document tab that was not picked', () => {
    expect(selectedTab(['design', 'plan', 'changes', 'jobs'], null)).toBe('changes')
    expect(selectedTab(['mockup', 'design', 'changes', 'jobs'], null)).toBe('mockup')
  })
  it('keeps a picked document tab while it is there and falls back when it goes', () => {
    expect(selectedTab(['design', 'changes', 'jobs'], 'design')).toBe('design')
    expect(selectedTab(['changes', 'jobs'], 'design')).toBe('changes')
    expect(selectedTab(['mockup', 'changes', 'jobs'], 'plan')).toBe('mockup')
  })
  it('does not open the panel for a document alone', () => {
    expect(panelOpen(NO_CHOICE, facts({ documents: [{ kind: 'design', path: SPEC, title: '', updated: 't1', flowPlan: SPEC, doc: 'spec' }] }))).toBe(false)
  })
})

describe('selectedTab', () => {
  it('is null without tabs', () => {
    expect(selectedTab([], null)).toBeNull()
    expect(selectedTab([], 'changes')).toBeNull()
  })
  it('is the pick while it is among the tabs', () => {
    expect(selectedTab(['mockup', 'changes'], 'changes')).toBe('changes')
    expect(selectedTab(['mockup', 'changes'], 'mockup')).toBe('mockup')
  })
  it('is Jobs only when picked, never with no pick', () => {
    expect(selectedTab(['changes', 'jobs'], null)).toBe('changes')
    expect(selectedTab(['mockup', 'changes', 'jobs'], null)).toBe('mockup')
    expect(selectedTab(['changes', 'jobs'], 'jobs')).toBe('jobs')
    expect(selectedTab(['mockup', 'changes', 'jobs'], 'jobs')).toBe('jobs')
  })
  it('falls back to Changes when the picked Mockup has gone', () => {
    expect(selectedTab(['changes'], 'mockup')).toBe('changes')
  })
  it('is Mockup with no pick when there is one, else Changes', () => {
    expect(selectedTab(['mockup', 'changes'], null)).toBe('mockup')
    expect(selectedTab(['changes'], null)).toBe('changes')
  })
})

describe('panelOpen', () => {
  it('with no choice, is open for a mockup or changed lines', () => {
    expect(panelOpen(NO_CHOICE, facts({ mockup: M }))).toBe(true)
    expect(panelOpen(NO_CHOICE, facts({ added: 2 }))).toBe(true)
    expect(panelOpen(NO_CHOICE, facts({ removed: 2 }))).toBe(true)
  })
  it('with no choice, is closed at zero with no mockup', () => {
    expect(panelOpen(NO_CHOICE, facts())).toBe(false)
  })
  it('with no choice, stays closed for running jobs alone', () => {
    expect(panelOpen(NO_CHOICE, facts({ jobs: [job(1), job(2)], liveJobs: 2, focus: 1 }))).toBe(false)
  })
  it('stays closed when hidden, whatever changes', () => {
    expect(panelOpen({ open: 'hidden', pick: null }, facts({ added: 5, removed: 1, mockup: M }))).toBe(false)
  })
  it('stays open when opened, at zero too', () => {
    expect(panelOpen({ open: 'opened', pick: null }, facts())).toBe(true)
  })
})

describe('mockupAppeared with jobs', () => {
  const withJobs = (jobs: Job[], o: { mockup?: Mockup | null } = {}): HeldView =>
    held({ session: row(), loom: loom({ jobs, mockup: o.mockup ?? null }) })
  it('is not an appearance when a job starts', () => {
    expect(mockupAppeared(withJobs([]), withJobs([job(1)]))).toBe(false)
  })
  it('is an appearance of a mockup whatever the jobs do', () => {
    expect(mockupAppeared(withJobs([job(1)]), withJobs([job(1, 'done')], { mockup: M }))).toBe(true)
  })
  it('afterMockupAppeared clears a pick of Jobs like any other', () => {
    expect(afterMockupAppeared({ open: 'opened', pick: 'jobs' })).toEqual({ open: 'opened', pick: null })
  })
})

describe('jobsButton', () => {
  it('is false with no jobs', () => {
    expect(jobsButton(facts({ jobs: [] }))).toBe(false)
  })
  it('is false for an older loom whose jobs are null', () => {
    expect(jobsButton(panelFacts(held(v())))).toBe(false)
  })
  it('is true with one finished job', () => {
    expect(jobsButton(facts({ jobs: [job(1, 'done')] }))).toBe(true)
  })
})

describe('afterMockupAppeared', () => {
  it('clears hidden and the pick', () => {
    expect(afterMockupAppeared({ open: 'hidden', pick: 'changes' })).toEqual({ open: null, pick: null })
  })
  it('keeps opened and clears the pick', () => {
    expect(afterMockupAppeared({ open: 'opened', pick: 'changes' })).toEqual({ open: 'opened', pick: null })
  })
  it('leaves no choice as it is', () => {
    expect(afterMockupAppeared(NO_CHOICE)).toEqual(NO_CHOICE)
  })
})

describe('effectiveChoice', () => {
  const picked = { open: 'hidden', pick: 'changes' } as const
  it('applies the appearance of a mockup in the render that brings it', () => {
    expect(effectiveChoice(held(v()), held(v({ mockup: M })), picked)).toEqual({ open: null, pick: null })
  })
  it('is the stored choice when no mockup appears', () => {
    expect(effectiveChoice(held(v({ mockup: M })), held(v({ mockup: { ...M, changed: 't2' } })), picked)).toBe(picked)
    expect(effectiveChoice(null, held(v({ mockup: M })), picked)).toBe(picked)
    expect(effectiveChoice(held(v()), held(v()), picked)).toBe(picked)
  })
  it('gives the same choice once the appearance is stored, so the next render shows no change', () => {
    const appeared = held(v({ mockup: M }))
    const stored = effectiveChoice(held(v()), appeared, picked)
    expect(effectiveChoice(appeared, appeared, stored)).toBe(stored)
  })
})

describe('panelForm', () => {
  it('is none without a panel', () => {
    expect(panelForm(false, true, true, true)).toBe('none')
  })
  it('is widened, from xl and below it', () => {
    expect(panelForm(true, false, true, true)).toBe('widened')
    expect(panelForm(true, true, false, true)).toBe('widened')
  })
  it('is beside from xl while open, else buttons', () => {
    expect(panelForm(true, true, true, false)).toBe('beside')
    expect(panelForm(true, false, true, false)).toBe('buttons')
  })
  it('is buttons below xl while open', () => {
    expect(panelForm(true, true, false, false)).toBe('buttons')
  })
})

describe('keepWidened', () => {
  it('keeps the item while it is shown and has a panel', () => {
    expect(keepWidened('d/A-1', 'd/A-1', true)).toBe('d/A-1')
  })
  it('drops it for another item, with no panel, or from null', () => {
    expect(keepWidened('d/A-1', 'd/A-2', true)).toBeNull()
    expect(keepWidened('d/A-1', 'd/A-1', false)).toBeNull()
    expect(keepWidened(null, 'd/A-1', true)).toBeNull()
  })
})
