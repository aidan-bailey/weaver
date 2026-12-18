import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionView } from '@/api/agentSessions'
import type { Mockup, Session } from '@/api/loomTypes'
import { agentSessionQueryKey } from './agentSession'
import { MOCKUP_CSP, agentMockupQueryKey, mockupBodyState, mockupFrameProps, mockupOf, mockupSrcdoc } from './agentMockup'

const CSP = "default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src data: https:; font-src data: https:; connect-src 'none'; form-action 'none'; base-uri 'none'"
const PAGE = '<!DOCTYPE html><html><head><title>x</title></head><body>"a" & </iframe><script>1</script></body></html>'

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

const MOCKUP: Mockup = { screen: 'layout.html', changed: 't1', fresh: true }
const view = (mockup: Mockup | null | undefined, session: Partial<AgentSession> = {}): AgentSessionView => ({
  session: row(session),
  loom: loom({ mockup }),
})

describe('the frame policy', () => {
  it('pins the policy', () => expect(MOCKUP_CSP).toBe(CSP))

  it('prepends the policy tag and leaves the page byte for byte', () => {
    const doc = mockupSrcdoc(PAGE)
    const tag = `<meta http-equiv="Content-Security-Policy" content="${CSP}">`
    expect(doc.startsWith(tag)).toBe(true)
    expect(doc.endsWith(PAGE)).toBe(true)
    expect(doc.length).toBe(tag.length + PAGE.length)
  })

  it('grants the frame scripts and nothing else', () => {
    expect(mockupFrameProps(PAGE)).toEqual({ sandbox: 'allow-scripts', srcDoc: mockupSrcdoc(PAGE), referrerPolicy: 'no-referrer' })
  })
})

describe('agentMockupQueryKey', () => {
  it('is rooted outside the projects and the session keys, so their invalidations pass it by', () => {
    const key = agentMockupQueryKey('ADEVT', 748, 'layout.html', 't1')
    expect(key).toEqual(['agent-mockup', 'ADEVT', 748, 'layout.html', 't1'])
    expect(key.slice(0, 4)).not.toEqual(['projects', 'ADEVT', 'items', 748])
    expect(key[0]).not.toBe('projects')
    const session = agentSessionQueryKey('ADEVT', 748)
    expect(key.slice(0, session.length)).not.toEqual(session)
  })

  it('is namespaced like the other keys', () => {
    const key = agentMockupQueryKey('ADEVT', 748, 'layout.html', 't1')
    expect(agentMockupQueryKey('ADEVT', 748, 'layout.html', 't1', 'acme')).toEqual(['namespaces', 'acme', ...key])
  })

  it('differs for every item, namespace, screen and change stamp', () => {
    const key = agentMockupQueryKey('ADEVT', 748, 'layout.html', 't1')
    expect(agentMockupQueryKey('ADEVT', 749, 'layout.html', 't1')).not.toEqual(key)
    expect(agentMockupQueryKey('OTHER', 748, 'layout.html', 't1')).not.toEqual(key)
    expect(agentMockupQueryKey('ADEVT', 748, 'layout.html', 't1', 'acme')).not.toEqual(key)
    expect(agentMockupQueryKey('ADEVT', 748, 'colours.html', 't1')).not.toEqual(key)
    expect(agentMockupQueryKey('ADEVT', 748, 'layout.html', 't2')).not.toEqual(key)
  })
})

describe('mockupOf', () => {
  it('is null without a view', () => {
    expect(mockupOf(null)).toBeNull()
    expect(mockupOf(undefined)).toBeNull()
  })
  it('is the loom session mockup of a live view', () => {
    expect(mockupOf(view(MOCKUP))).toEqual(MOCKUP)
  })
  it('is null when loom sent no session or no mockup', () => {
    expect(mockupOf({ session: row(), loom: null })).toBeNull()
    expect(mockupOf(view(undefined))).toBeNull()
    expect(mockupOf(view(null))).toBeNull()
  })
  it('is null for an empty screen', () => {
    expect(mockupOf(view({ ...MOCKUP, screen: '' }))).toBeNull()
  })
  it('is null once the session has ended', () => {
    expect(mockupOf(view(MOCKUP, { ended_at: '2026-12-11T00:00:00Z' }))).toBeNull()
  })
})

describe('mockupBodyState', () => {
  const page = { html: '<p>hi</p>' }
  const failed = new Error('boom')

  it('is the spinner while the first read runs', () => {
    expect(mockupBodyState({ data: undefined, error: null, isFetching: true })).toBe('spinner')
  })
  it('is the spinner while a read after an error runs', () => {
    expect(mockupBodyState({ data: undefined, error: failed, isFetching: true })).toBe('spinner')
    expect(mockupBodyState({ data: page, error: failed, isFetching: true })).toBe('spinner')
  })
  it('is the error once a read has failed', () => {
    expect(mockupBodyState({ data: undefined, error: failed, isFetching: false })).toBe('error')
    expect(mockupBodyState({ data: page, error: failed, isFetching: false })).toBe('error')
  })
  it('is the frame once the page is read, a background read included', () => {
    expect(mockupBodyState({ data: page, error: null, isFetching: false })).toBe('frame')
    expect(mockupBodyState({ data: page, error: null, isFetching: true })).toBe('frame')
  })
  it('is the spinner for a read paused offline, with no page and no error', () => {
    expect(mockupBodyState({ data: undefined, error: null, isFetching: false })).toBe('spinner')
  })
})
