import { describe, it, expect } from 'vitest'
import type { OpenableSession, PullRequestCompare, PullRequestComment, PullRequestDetail, PullRequestEvent } from '@/api/pullRequests'
import {
  buildTimeline,
  commentEditUnsaved,
  compareView,
  countLabel,
  eventLine,
  mergeBlock,
  mergeCloseChoice,
  mergeCloseTicked,
  parsePullRoute,
  pullFilterFromParams,
  pullFilterToParams,
  pullRef,
  pullRequestRefreshScopes,
  pullRequestNotices,
  pullRequestPath,
  newestFreeSession,
  openConflictKind,
  pullStateKey,
  pullTabFromParam,
  repositoryFilterView,
  sessionsNewestFirst,
  shortHash,
} from './pullRequests'

const UUID = '0193b3a0-0000-7000-8000-000000000001'
const HEAD = 'a'.repeat(40)
const OTHER = 'b'.repeat(40)

describe('pullRef and pullRequestPath', () => {
  it('writes name!number', () => expect(pullRef({ repository: { name: 'weaver' }, number: 12 })).toBe('weaver!12'))
  it('builds the page path', () => expect(pullRequestPath('/p/ADEVT', 'r1', 12)).toBe('/p/ADEVT/pull-requests/r1/12'))
})

describe('parsePullRoute', () => {
  it('parses a UUID and a number', () => expect(parsePullRoute(UUID, '12')).toEqual({ repoId: UUID, number: 12 }))
  it('takes any UUID version, in either case', () => {
    const v4 = 'F47AC10B-58CC-4372-A567-0E02B2C3D479'
    expect(parsePullRoute(v4, '1')).toEqual({ repoId: v4, number: 1 })
  })
  it('takes the largest 32-bit number', () => expect(parsePullRoute(UUID, '2147483647')?.number).toBe(2147483647))
  it.each(['abc', '0', '2147483648', '-1', '+3', ' 3', '3 ', '1.5', '', '012'])('refuses the number %j', (n) =>
    expect(parsePullRoute(UUID, n)).toBeNull())
  it.each(['not-a-uuid', '', '0193b3a0-0000-7000-8000-00000000000'])('refuses the repository %j', (r) =>
    expect(parsePullRoute(r, '12')).toBeNull())
  it('refuses absent params', () => {
    expect(parsePullRoute(undefined, '12')).toBeNull()
    expect(parsePullRoute(UUID, undefined)).toBeNull()
  })
})

describe('pullStateKey', () => {
  it('names the i18n key of each state', () => {
    expect(pullStateKey('open')).toBe('pullRequests.state.open')
    expect(pullStateKey('closed')).toBe('pullRequests.state.closed')
    expect(pullStateKey('merged')).toBe('pullRequests.state.merged')
  })
})

const ev = (id: string, at: string): PullRequestEvent => ({
  id,
  event_type: 'pushed',
  actor: null,
  metadata: {},
  created_at: at,
})
const cm = (id: string, at: string): PullRequestComment => ({
  id,
  author: null,
  body: 'x',
  edit_count: 0,
  created_at: at,
  updated_at: at,
})

describe('buildTimeline', () => {
  it('interleaves events and comments by created_at', () => {
    const tl = buildTimeline(
      [ev('e1', '2026-12-10T10:00:00Z'), ev('e2', '2026-12-10T12:00:00Z')],
      [cm('c1', '2026-12-10T11:00:00Z'), cm('c2', '2026-12-10T13:00:00Z')],
    )
    expect(tl.map((t) => (t.kind === 'event' ? t.event.id : t.comment.id))).toEqual(['e1', 'c1', 'e2', 'c2'])
    expect(tl.map((t) => t.at)).toEqual([
      '2026-12-10T10:00:00Z',
      '2026-12-10T11:00:00Z',
      '2026-12-10T12:00:00Z',
      '2026-12-10T13:00:00Z',
    ])
  })
  it('puts an event before a comment at the same instant', () => {
    const at = '2026-12-10T10:00:00Z'
    const tl = buildTimeline([ev('e1', at)], [cm('c0', at)])
    expect(tl.map((t) => t.kind)).toEqual(['event', 'comment'])
  })
  it('breaks a tie of the same kind by ID, ascending', () => {
    const at = '2026-12-10T10:00:00Z'
    const tl = buildTimeline([ev('e2', at), ev('e1', at)], [cm('c2', at), cm('c1', at)])
    expect(tl.map((t) => (t.kind === 'event' ? t.event.id : t.comment.id))).toEqual(['e1', 'e2', 'c1', 'c2'])
  })
  it('compares instants, not strings, across offsets', () => {
    const tl = buildTimeline([ev('e1', '2026-12-10T12:00:00+02:00')], [cm('c1', '2026-12-10T10:30:00Z')])
    expect(tl.map((t) => t.kind)).toEqual(['event', 'comment'])
  })
  it('does not change its inputs and handles empty lists', () => {
    const events = [ev('e2', '2026-12-10T12:00:00Z'), ev('e1', '2026-12-10T10:00:00Z')]
    buildTimeline(events, [])
    expect(events.map((e) => e.id)).toEqual(['e2', 'e1'])
    expect(buildTimeline([], [])).toEqual([])
  })
})

const detail = (over: Partial<PullRequestDetail> = {}): PullRequestDetail => ({
  id: UUID,
  repository: { id: UUID, name: 'weaver', full_name: null },
  number: 1,
  state: 'open',
  title: 't',
  author: null,
  head_branch: 'b',
  base_branch: 'main',
  opened_commit: HEAD,
  head_commit: HEAD,
  merge_base: OTHER,
  landed_commit: null,
  branch_deleted_at: null,
  closed_at: null,
  closed_by: null,
  merged_at: null,
  created_at: '2026-12-10T10:00:00Z',
  updated_at: '2026-12-10T10:00:00Z',
  description: '',
  items: [],
  session: null,
  ...over,
})
const session = (over: Partial<NonNullable<PullRequestDetail['session']>> = {}) => ({
  id: UUID,
  title: 's',
  status: 'running',
  ended_at: null,
  head: HEAD,
  ...over,
})

describe('mergeBlock', () => {
  it('is not_in_mirror without a stored head, whatever the session', () =>
    expect(mergeBlock(detail({ head_commit: null, session: null }))).toBe('not_in_mirror'))
  it('is session_ended without a session', () => expect(mergeBlock(detail({ session: null }))).toBe('session_ended'))
  it('is session_ended once the session ended', () =>
    expect(mergeBlock(detail({ session: session({ ended_at: '2026-12-15T11:00:00Z' }) }))).toBe('session_ended'))
  it('is null for a live session, even while the mirror is behind loom', () => {
    expect(mergeBlock(detail({ session: session() }))).toBeNull()
    expect(mergeBlock(detail({ session: session({ head: OTHER }) }))).toBeNull()
  })
})

describe('mergeCloseChoice', () => {
  it('offers nothing without a session', () =>
    expect(mergeCloseChoice(detail({ session: null }), HEAD, true)).toEqual({ offered: false, byDefault: false, ahead: false }))
  it('offers nothing once the session ended', () =>
    expect(mergeCloseChoice(detail({ session: session({ ended_at: '2026-12-15T11:00:00Z' }) }), HEAD, true)).toEqual({
      offered: false,
      byDefault: false,
      ahead: false,
    }))
  it('is on for a live session whose head is unknown', () =>
    expect(mergeCloseChoice(detail({ session: session({ head: null }) }), HEAD, true)).toEqual({ offered: true, byDefault: true, ahead: false }))
  it('is on for a live session at the head the merge lands', () =>
    expect(mergeCloseChoice(detail({ session: session({ head: HEAD }) }), HEAD, true)).toEqual({ offered: true, byDefault: true, ahead: false }))
  it('is off and ahead for a live session at another head', () =>
    expect(mergeCloseChoice(detail({ session: session({ head: OTHER }) }), HEAD, true)).toEqual({ offered: true, byDefault: false, ahead: true }))
  it('offers nothing when the page cannot close the session, whatever its head', () => {
    expect(mergeCloseChoice(detail({ session: session() }), HEAD, false)).toEqual({ offered: false, byDefault: false, ahead: false })
    expect(mergeCloseChoice(detail({ session: session({ head: OTHER }) }), HEAD, false)).toEqual({
      offered: false,
      byDefault: false,
      ahead: false,
    })
  })
})

describe('mergeCloseTicked', () => {
  const on = { offered: true, byDefault: true, ahead: false }
  const off = { offered: true, byDefault: false, ahead: true }
  it('follows the default while untouched, both ways', () => {
    expect(mergeCloseTicked(on, false, false)).toBe(true)
    expect(mergeCloseTicked(off, false, true)).toBe(false)
  })
  it('keeps the pick once touched, even when the default flips', () => {
    expect(mergeCloseTicked(off, true, true)).toBe(true)
    expect(mergeCloseTicked(on, true, false)).toBe(false)
  })
  it('is never ticked when nothing is offered', () => {
    const none = { offered: false, byDefault: false, ahead: false }
    expect(mergeCloseTicked(none, false, true)).toBe(false)
    expect(mergeCloseTicked(none, true, true)).toBe(false)
    expect(mergeCloseTicked({ offered: false, byDefault: true, ahead: false }, false, true)).toBe(false)
  })
})

describe('pullRequestNotices', () => {
  it('says not_pushed for a merged pull request whose commit is not on the mirror base', () =>
    expect(pullRequestNotices(detail({ state: 'merged' }), { landedInBase: false })).toEqual(['not_pushed']))
  it('says nothing once it is pushed, or when the check had no answer', () => {
    expect(pullRequestNotices(detail({ state: 'merged' }), { landedInBase: true })).toEqual([])
    expect(pullRequestNotices(detail({ state: 'merged' }), { landedInBase: null })).toEqual([])
    expect(pullRequestNotices(detail({ state: 'merged' }), {})).toEqual([])
  })
  it('never says not_pushed on an open pull request', () =>
    expect(pullRequestNotices(detail(), { landedInBase: false })).toEqual([]))
  it('hides already_in_base and landed_on_base on a merged pull request', () => {
    expect(pullRequestNotices(detail({ state: 'merged', merge_base: null }), { alreadyInBase: true })).toEqual([])
    expect(pullRequestNotices(detail({ state: 'merged' }), { alreadyInBase: true })).toEqual([])
  })
  it('puts not_pushed last', () =>
    expect(pullRequestNotices(detail({ state: 'merged', branch_deleted_at: '2026-12-11T10:00:00Z' }), { landedInBase: false })).toEqual([
      'branch_deleted',
      'not_pushed',
    ]))
  it('has none for a pull request that is up to date', () =>
    expect(pullRequestNotices(detail({ session: session() }), {})).toEqual([]))
  it('says not_in_mirror when no head was stored', () =>
    expect(pullRequestNotices(detail({ head_commit: null }), {})).toEqual(['not_in_mirror']))
  it('leaves mirror_behind to not_in_mirror when no head was stored', () =>
    expect(pullRequestNotices(detail({ head_commit: null, session: session() }), {})).toEqual(['not_in_mirror']))
  it('says mirror_behind for a live session whose head differs', () =>
    expect(pullRequestNotices(detail({ session: session({ head: OTHER }) }), {})).toEqual(['mirror_behind']))
  it('never says mirror_behind for a merged pull request', () =>
    expect(pullRequestNotices(detail({ state: 'merged', session: session({ head: OTHER }) }), {})).toEqual([]))
  it('never says mirror_behind for a closed pull request, which the heads worker no longer follows', () =>
    expect(pullRequestNotices(detail({ state: 'closed', session: session({ head: OTHER }) }), {})).toEqual([]))
  it('never says mirror_behind for an ended session', () =>
    expect(
      pullRequestNotices(detail({ session: session({ head: OTHER, ended_at: '2026-12-10T11:00:00Z' }) }), {}),
    ).toEqual([]))
  it('does not say mirror_behind without a session head or a session', () => {
    expect(pullRequestNotices(detail({ session: session({ head: null }) }), {})).toEqual([])
    expect(pullRequestNotices(detail({ session: null }), {})).toEqual([])
  })
  it('maps the compare error keys', () => {
    expect(pullRequestNotices(detail(), { errorKey: 'pull_request_commits_gone' })).toEqual(['commits_gone'])
    expect(pullRequestNotices(detail(), { errorKey: 'pull_request_base_missing' })).toEqual(['base_missing'])
  })
  it('ignores any other error key', () =>
    expect(pullRequestNotices(detail(), { errorKey: 'mirror_busy' })).toEqual([]))
  it('says branch_deleted when the worker marked the branch gone', () =>
    expect(pullRequestNotices(detail({ branch_deleted_at: '2026-12-11T10:00:00Z' }), {})).toEqual(['branch_deleted']))
  it('says already_in_base when the commits were on the base before any merge base was stored', () =>
    expect(pullRequestNotices(detail({ merge_base: null }), { alreadyInBase: true })).toEqual(['already_in_base']))
  it('says landed_on_base when the commits reached the base after a merge base was stored', () =>
    expect(pullRequestNotices(detail(), { alreadyInBase: true })).toEqual(['landed_on_base']))
  it('lists several in a stable order', () =>
    expect(
      pullRequestNotices(
        detail({ branch_deleted_at: '2026-12-11T10:00:00Z', session: session({ head: OTHER }), merge_base: null }),
        { errorKey: 'pull_request_commits_gone', alreadyInBase: true },
      ),
    ).toEqual(['mirror_behind', 'commits_gone', 'branch_deleted', 'already_in_base']))
})

describe('shortHash', () => {
  it('keeps the first seven characters', () => expect(shortHash(HEAD)).toBe('aaaaaaa'))
  it('leaves a short value whole', () => expect(shortHash('abc')).toBe('abc'))
  it('is empty for null', () => expect(shortHash(null)).toBe(''))
})

describe('pull filters', () => {
  it('defaults to open', () => expect(pullFilterFromParams(new URLSearchParams())).toEqual({ state: 'open' }))
  it('reads closed, merged and all', () => {
    for (const s of ['closed', 'merged', 'all'])
      expect(pullFilterFromParams(new URLSearchParams(`state=${s}`))).toEqual({ state: s })
  })
  it('takes an unknown state as open', () =>
    expect(pullFilterFromParams(new URLSearchParams('state=bogus'))).toEqual({ state: 'open' }))
  it('reads a repository UUID and drops anything else', () => {
    expect(pullFilterFromParams(new URLSearchParams(`repository=${UUID}`))).toEqual({ state: 'open', repository: UUID })
    expect(pullFilterFromParams(new URLSearchParams('repository=nope'))).toEqual({ state: 'open' })
  })
  it('writes a clean URL for the default filter', () =>
    expect(pullFilterToParams({ state: 'open' }).toString()).toBe(''))
  it('omits an empty repository', () =>
    expect(pullFilterToParams({ state: 'closed', repository: '' }).toString()).toBe('state=closed'))
  it('round-trips state and repository', () => {
    for (const f of [
      { state: 'open', repository: UUID },
      { state: 'merged' },
      { state: 'all', repository: UUID },
    ] as const)
      expect(pullFilterFromParams(pullFilterToParams(f))).toEqual(f)
  })
})

describe('commentEditUnsaved', () => {
  const saved = [
    { ...cm('c1', '2026-12-10T10:00:00Z'), body: 'first' },
    { ...cm('c2', '2026-12-10T11:00:00Z'), body: 'second' },
  ]
  it('is false with no edit open', () => expect(commentEditUnsaved(null, saved)).toBe(false))
  it('is false while the edit holds the saved text', () =>
    expect(commentEditUnsaved({ id: 'c1', body: 'first' }, saved)).toBe(false))
  it('is true once the edit differs from the saved text', () =>
    expect(commentEditUnsaved({ id: 'c1', body: 'first, edited' }, saved)).toBe(true))
  it('is false for a comment no longer listed (deleted), or before the comments load', () => {
    expect(commentEditUnsaved({ id: 'gone', body: 'x' }, saved)).toBe(false)
    expect(commentEditUnsaved({ id: 'c1', body: 'x' }, undefined)).toBe(false)
  })
})

describe('repositoryFilterView', () => {
  const repos = [{ id: UUID }, { id: OTHER }]
  it('shows the filter for a project with several repositories', () =>
    expect(repositoryFilterView(repos)).toEqual({ shown: true, unknown: false, pending: false }))
  it('hides it for one repository and none named', () => {
    expect(repositoryFilterView([{ id: UUID }])).toEqual({ shown: false, unknown: false, pending: false })
    expect(repositoryFilterView(undefined)).toEqual({ shown: false, unknown: false, pending: false })
  })
  it('shows it whenever the address names a repository, so it can be cleared', () =>
    expect(repositoryFilterView([{ id: UUID }], UUID)).toEqual({ shown: true, unknown: false, pending: false }))
  it("marks a named repository that is not the project's", () => {
    expect(repositoryFilterView([{ id: UUID }], OTHER)).toEqual({ shown: true, unknown: true, pending: false })
    expect(repositoryFilterView([], OTHER)).toEqual({ shown: true, unknown: true, pending: false })
  })
  it('gives a named repository a pending option, not the other-repository one, while the repositories are not known', () =>
    expect(repositoryFilterView(undefined, OTHER)).toEqual({ shown: true, unknown: false, pending: true }))
  it('takes that option back once the loaded repositories hold it', () =>
    expect(repositoryFilterView(repos, OTHER)).toEqual({ shown: true, unknown: false, pending: false }))
})

function openable(id: string, created_at: string, open: boolean): OpenableSession {
  return {
    id,
    title: id,
    branch: `b-${id}`,
    repository: { id: 'r1', name: 'weaver' },
    created_at,
    ended_at: null,
    open_pull_request: open ? { repository_id: 'r1', number: 1 } : null,
  }
}

describe('sessionsNewestFirst and newestFreeSession', () => {
  const old = openable('a', '2026-12-01T10:00:00Z', false)
  const mid = openable('b', '2026-12-02T10:00:00Z', false)
  const newest = openable('c', '2026-12-03T10:00:00Z', true)

  it('orders by created_at descending without changing the input', () => {
    const input = [old, newest, mid]
    expect(sessionsNewestFirst(input).map((s) => s.id)).toEqual(['c', 'b', 'a'])
    expect(input.map((s) => s.id)).toEqual(['a', 'c', 'b'])
  })
  it('breaks a tie by the larger ID', () => {
    const x = openable('x1', '2026-12-01T10:00:00Z', false)
    const y = openable('x2', '2026-12-01T10:00:00Z', false)
    expect(sessionsNewestFirst([x, y]).map((s) => s.id)).toEqual(['x2', 'x1'])
  })
  it('compares instants, not strings, across offsets', () => {
    const early = openable('e', '2026-12-01T12:00:00+02:00', false)
    const late = openable('l', '2026-12-01T11:00:00Z', false)
    expect(sessionsNewestFirst([early, late]).map((s) => s.id)).toEqual(['l', 'e'])
  })
  it('picks the newest session with no open pull request', () => expect(newestFreeSession([old, newest, mid])?.id).toBe('b'))
  it('picks none when every session has one', () => expect(newestFreeSession([newest])).toBeNull())
  it('picks none for no sessions', () => expect(newestFreeSession([])).toBeNull())
})

describe('pullTabFromParam', () => {
  it.each([
    ['commits', 'commits'],
    ['files', 'files'],
    ['conversation', 'conversation'],
    [null, 'conversation'],
    ['nope', 'conversation'],
    ['Files', 'conversation'],
  ])('reads %j as %s', (value, tab) => expect(pullTabFromParam(value)).toBe(tab))
})

describe('countLabel', () => {
  it('marks a cut-short list with a plus', () => {
    expect(countLabel(7, false)).toBe('7')
    expect(countLabel(300, true)).toBe('300+')
    expect(countLabel(0, false)).toBe('0')
  })
})

describe('eventLine', () => {
  const event = (event_type: string, metadata: Record<string, unknown> = {}): PullRequestEvent => ({
    id: 'e1',
    event_type,
    actor: null,
    metadata,
    created_at: '2026-12-15T10:00:00Z',
  })
  it.each(['opened', 'edited', 'closed', 'reopened', 'branch_deleted'])('names the %s line', (type) =>
    expect(eventLine(event(type), 'ADEVT', 'main')).toEqual({ key: `pullRequests.event.${type}`, params: {} }))
  it('shows both short hashes of a push', () =>
    expect(eventLine(event('pushed', { from: HEAD, to: OTHER }), 'ADEVT', 'main')).toEqual({
      key: 'pullRequests.event.pushed',
      params: { from: 'aaaaaaa', to: 'bbbbbbb' },
    }))
  it('shows the first push as one hash', () =>
    expect(eventLine(event('pushed', { from: null, to: OTHER }), 'ADEVT', 'main')).toEqual({
      key: 'pullRequests.event.pushedFirst',
      params: { to: 'bbbbbbb' },
    }))
  it('writes a linked item as a display ID', () => {
    expect(eventLine(event('item_linked', { work_item_id: 'w', item_number: 23 }), 'ADEVT', 'main').params).toEqual({ item: 'ADEVT-23' })
    expect(eventLine(event('item_unlinked', { item_number: 4 }), 'ADEVT', 'main')).toEqual({
      key: 'pullRequests.event.item_unlinked',
      params: { item: 'ADEVT-4' },
    })
  })
  it('falls back to a generic line for a type it does not know', () =>
    expect(eventLine(event('merged_somehow'), 'ADEVT', 'main').key).toBe('pullRequests.event.unknown'))
  it('names the merged commit and loom\'s base', () =>
    expect(eventLine(event('merged', { commit: HEAD, base: 'trunk', already: false }), 'ADEVT', 'main')).toEqual({
      key: 'pullRequests.event.merged',
      params: { commit: 'aaaaaaa', base: 'trunk' },
    }))
  it.each([[{ commit: HEAD, base: '' }], [{ commit: HEAD }]])('falls back to the base branch for %j', (meta) =>
    expect(eventLine(event('merged', meta), 'ADEVT', 'main').params).toEqual({ commit: 'aaaaaaa', base: 'main' }))
})

describe('compareView', () => {
  const compare = { commits: [], files: [] } as unknown as PullRequestCompare
  it('shows the answer, even after a later error', () =>
    expect(compareView({ data: compare, error: new Error('x'), enabled: true })).toEqual({ kind: 'ready', compare }))
  it('is unavailable while no compare was asked for', () =>
    expect(compareView({ error: null, enabled: false })).toEqual({ kind: 'unavailable' }))
  it('is loading until the query answers', () => expect(compareView({ error: null, enabled: true })).toEqual({ kind: 'loading' }))
  it.each(['pull_request_not_in_mirror', 'pull_request_base_missing', 'pull_request_commits_gone'])(
    'leaves %s to the notices',
    (errorKey) => expect(compareView({ error: new Error('x'), errorKey, enabled: true })).toEqual({ kind: 'unavailable' }),
  )
  it('fails inline on any other error', () => {
    const error = new Error('busy')
    expect(compareView({ error, errorKey: 'mirror_busy', enabled: true })).toEqual({ kind: 'failed', error })
    expect(compareView({ error, enabled: true })).toEqual({ kind: 'failed', error })
  })
})

describe('openConflictKind', () => {
  it('reads pull_request_already_open without params as the session case', () => {
    expect(openConflictKind('pull_request_already_open', undefined)).toBe('session')
    expect(openConflictKind('pull_request_already_open', {})).toBe('session')
  })
  it('reads pull_request_already_open with a number as the branch case', () =>
    expect(openConflictKind('pull_request_already_open', { number: '5', branch: 'weaver/x' })).toBe('branch'))
  it('is null for any other error', () => {
    expect(openConflictKind('pull_request_no_branch', undefined)).toBeNull()
    expect(openConflictKind(undefined, { number: '5' })).toBeNull()
  })
})

describe('pullRequestRefreshScopes', () => {
  it('leaves the compare alone for an edit, which runs no git on the mirror', () => {
    const scopes = pullRequestRefreshScopes('edit')
    expect(scopes).not.toContain('compare')
    expect(scopes).toEqual(expect.arrayContaining(['detail', 'events', 'lists', 'item']))
  })
  it.each(['close', 'reopen'] as const)('includes the compare for a %s', (change) => {
    const scopes = pullRequestRefreshScopes(change)
    expect(scopes).toContain('compare')
    expect(scopes).toEqual(expect.arrayContaining(['detail', 'events', 'lists', 'item', 'sessions']))
  })
})
