import { describe, it, expect } from 'vitest'
import type { GitHubIssue, IssueFilter, IssueRepo, IssueSummaryRepo } from '@/api/githubIssues'
import {
  repoLabel,
  issuesBackSearch,
  issueRef,
  issuePagePath,
  parseIssueRoute,
  issueFilterFromParams,
  issueFilterToParams,
  issueSyncLine,
  issueSummaryPollMs,
  latestIssueSync,
  labelChipStyle,
  safeLinkHref,
  safeImageSrc,
  issueStateKey,
  mergeIssueRepos,
  issueEventRef,
  ISSUE_WORK_VALUES,
  issueWorkKey,
  issuesViewFromParams,
  uniqueIssues,
} from './githubIssues'

const A: IssueRepo = { id: 'a', name: 'api', full_name: 'acme/api' }
const B: IssueRepo = { id: 'b', name: 'API', full_name: 'other/API' }
const W: IssueRepo = { id: 'w', name: 'web', full_name: null }
const repo = (over: Partial<IssueSummaryRepo['sync']>, base = A): IssueSummaryRepo =>
  ({ ...base, sync: { status: 'ok', error: null, last_synced_at: '2026-12-10T10:00:00Z', caught_up: true, ...over } })
const UUID = '0193b3a0-0000-7000-8000-000000000001'

describe('issueRef', () => {
  it('uses the catalog name', () => expect(issueRef({ repository: A, number: 214 }, [A, W])).toBe('api#214'))
  it('uses the full name when another repository shares the name, whatever the case', () => {
    expect(issueRef({ repository: A, number: 214 }, [A, B])).toBe('acme/api#214')
    expect(issueRef({ repository: B, number: 3 }, [A, B])).toBe('other/API#3')
  })
  it('falls back to the name when there is no full name', () =>
    expect(issueRef({ repository: W, number: 1 }, [W, { ...W, id: 'x' }])).toBe('web#1'))
  it('does not count the repository itself as a clash', () =>
    expect(issueRef({ repository: A, number: 1 }, [A, { ...A }])).toBe('api#1'))
})

describe('repoLabel', () => {
  it('is the catalog name when the name is unique', () => expect(repoLabel(A, [A, W])).toBe('api'))
  it('is the full name when another repository shares the name, whatever the case', () => {
    expect(repoLabel(A, [A, B])).toBe('acme/api')
    expect(repoLabel(B, [A, B])).toBe('other/API')
  })
  it('falls back to the name when there is no full name', () => expect(repoLabel(W, [W, { ...W, id: 'x' }])).toBe('web'))
  it('does not count the repository itself as a clash', () => expect(repoLabel(A, [A, { ...A }])).toBe('api'))
})

describe('issuesBackSearch', () => {
  it('passes the query string the list left', () =>
    expect(issuesBackSearch({ issuesSearch: '?state=all&label=bug' })).toBe('?state=all&label=bug'))
  it.each([[null], [undefined], [{}], [{ issuesSearch: 5 }], [{ issuesSearch: 'state=all' }], [{ issuesSearch: '?a#b' }],
    [{ issuesSearch: '//evil.example' }], ['?state=all'], [5]])('gives an empty string for %j', (state) =>
    expect(issuesBackSearch(state)).toBe(''))
})

describe('parseIssueRoute', () => {
  it('accepts a UUID and a positive number', () => expect(parseIssueRoute(UUID, '214')).toEqual({ repoId: UUID, number: 214 }))
  it.each([[undefined, '1'], ['#', '1'], ['not-a-uuid', '1'], [UUID, undefined], [UUID, '0'], [UUID, '-1'], [UUID, '1.5'],
    [UUID, '1e3'], [UUID, ' 1'], [UUID, '2147483648'], [UUID, '99999999999999999999']])('rejects %s / %s', (r, n) =>
    expect(parseIssueRoute(r, n)).toBeNull())
  it('accepts the largest number', () => expect(parseIssueRoute(UUID, '2147483647')?.number).toBe(2147483647))
})

describe('issue filter params', () => {
  it('reads the known params and drops the rest', () => {
    const f = issueFilterFromParams(new URLSearchParams(`state=closed&repository=${UUID}&label=bug&assignee=octo&q=%20login%20&x=1`))
    expect(f).toEqual({ state: 'closed', repository: UUID, label: 'bug', assignee: 'octo', q: 'login' })
  })
  it('treats open, an unknown state and a repository that is not a UUID as unset', () => {
    expect(issueFilterFromParams(new URLSearchParams('state=open&repository=1'))).toEqual({})
    expect(issueFilterFromParams(new URLSearchParams('state=bogus'))).toEqual({})
  })
  it('round-trips, omitting defaults', () => {
    expect(issueFilterToParams({ state: 'open', q: '' }).toString()).toBe('')
    const f: IssueFilter = { state: 'all', label: 'good first issue', q: '#12' }
    expect(issueFilterFromParams(issueFilterToParams(f))).toEqual(f)
  })
  it.each(['none', 'todo', 'in_progress', 'done'] as const)('round-trips work=%s beside the other filters', (work) => {
    const f: IssueFilter = { state: 'all', repository: UUID, label: 'bug', assignee: 'octo', q: 'login', work }
    expect(issueFilterToParams(f).get('work')).toBe(work)
    expect(issueFilterFromParams(issueFilterToParams(f))).toEqual(f)
  })
  it('drops an unknown work value', () => {
    expect(issueFilterFromParams(new URLSearchParams('work=started&label=bug'))).toEqual({ label: 'bug' })
    expect(issueFilterFromParams(new URLSearchParams('work='))).toEqual({})
  })
})

describe('uniqueIssues', () => {
  const issue = (id: string, title = id) => ({ id, title }) as GitHubIssue
  const page = (...ids: string[]) => ({ data: ids.map((id) => issue(id)) })
  const ids = (issues: GitHubIssue[]) => issues.map((i) => i.id)
  it('is empty for no pages', () => {
    expect(uniqueIssues(undefined)).toEqual([])
    expect(uniqueIssues([])).toEqual([])
  })
  it("keeps the pages' order when nothing repeats", () =>
    expect(ids(uniqueIssues([page('c', 'a'), page('b')]))).toEqual(['c', 'a', 'b']))
  it('keeps an issue a later page repeats where it first appears', () => {
    const issues = uniqueIssues([{ data: [issue('a', 'first'), issue('b')] }, { data: [issue('a', 'again'), issue('c')] }])
    expect(ids(issues)).toEqual(['a', 'b', 'c'])
    expect(issues[0].title).toBe('first')
  })
  it('drops a whole page repeated', () => expect(ids(uniqueIssues([page('a', 'b'), page('a', 'b')]))).toEqual(['a', 'b']))
})

describe('issues view', () => {
  it.each([['view=board', 'board'], ['view=board&state=all', 'board'], ['', 'list'], ['view=list', 'list'], ['view=graph', 'list'], ['view=Board', 'list']])(
    'reads %j as %s',
    (query, view) => expect(issuesViewFromParams(new URLSearchParams(query))).toBe(view),
  )
  it('round-trips the board beside the filters', () => {
    const f: IssueFilter = { state: 'all', repository: UUID, label: 'bug', q: 'login', work: 'done' }
    const params = issueFilterToParams(f, 'board')
    expect(issuesViewFromParams(params)).toBe('board')
    expect(issueFilterFromParams(params)).toEqual(f)
  })
  it('writes no view for the list', () => expect(issueFilterToParams({}, 'list').toString()).toBe(''))
  it("is kept by the issue page's back link", () =>
    expect(issuesBackSearch({ issuesSearch: '?view=board&state=all' })).toBe('?view=board&state=all'))
})

describe('issueWorkKey', () => {
  it("lists the values in the board's order", () => expect(ISSUE_WORK_VALUES).toEqual(['none', 'todo', 'in_progress', 'done']))
  it('names each value', () =>
    expect(ISSUE_WORK_VALUES.map(issueWorkKey)).toEqual([
      'issues.work.none',
      'issues.work.todo',
      'issues.work.inProgress',
      'issues.work.done',
    ]))
})

describe('issueSyncLine', () => {
  it('is quiet when every repository is synced', () =>
    expect(issueSyncLine([repo({})])).toEqual({ syncing: false, firstSync: false, lastSyncedAt: '2026-12-10T10:00:00Z', errors: [] }))
  it('reports the oldest sync among healthy repositories', () => {
    const line = issueSyncLine([repo({ last_synced_at: '2026-12-10T10:00:00Z' }), repo({ last_synced_at: '2026-12-10T09:00:00Z' }, W)])
    expect(line.lastSyncedAt).toBe('2026-12-10T09:00:00Z')
  })
  it('marks syncing and a first sync', () => {
    expect(issueSyncLine([repo({ status: 'syncing' })]).syncing).toBe(true)
    expect(issueSyncLine([repo({ status: 'pending', caught_up: false, last_synced_at: null })])).toMatchObject({ syncing: true, firstSync: true, lastSyncedAt: null })
    expect(issueSyncLine([repo({ status: 'ok', caught_up: false })]).firstSync).toBe(true)
  })
  it('lists failing repositories with their error key, and does not call a failed backfill a first sync', () => {
    const line = issueSyncLine([repo({ status: 'error', error: 'repo_issues_forbidden', caught_up: false, last_synced_at: null })])
    expect(line.errors.map((e) => e.key)).toEqual(['errors.repo_issues_forbidden'])
    expect(line.firstSync).toBe(false)
    expect(line.lastSyncedAt).toBeNull()
    expect(issueSyncLine([repo({ status: 'error', error: null })]).errors[0].key).toBe('issues.sync.failed')
  })
  it('is empty for no repositories', () =>
    expect(issueSyncLine([])).toEqual({ syncing: false, firstSync: false, lastSyncedAt: null, errors: [] }))
})

describe('issueSummaryPollMs and latestIssueSync', () => {
  it('polls fast while syncing, slower during a first sync, slowly otherwise', () => {
    expect(issueSummaryPollMs([repo({ status: 'pending' })])).toBe(5000)
    expect(issueSummaryPollMs([repo({ caught_up: false })])).toBe(15000)
    expect(issueSummaryPollMs([repo({})])).toBe(60000)
    expect(issueSummaryPollMs([repo({ status: 'error', caught_up: false })])).toBe(60000)
  })
  it('polls slowly while sync is off, though a repository is pending', () => {
    const pending = [repo({ status: 'pending', caught_up: false })]
    expect(issueSummaryPollMs(pending, false)).toBe(60000)
    expect(issueSummaryPollMs(pending)).toBe(5000)
    expect(issueSummaryPollMs(pending, true)).toBe(5000)
  })
  it('returns the newest sync, or an empty string', () => {
    expect(latestIssueSync([repo({ last_synced_at: '2026-12-10T09:00:00Z' }), repo({ last_synced_at: '2026-12-10T10:00:00Z' })])).toBe('2026-12-10T10:00:00Z')
    expect(latestIssueSync([repo({ last_synced_at: null })])).toBe('')
  })
})

describe('labelChipStyle', () => {
  it('picks white text on a dark colour and black on a light one', () => {
    expect(labelChipStyle('d73a4a')).toEqual({ backgroundColor: '#d73a4a', color: '#ffffff' })
    expect(labelChipStyle('FFFFFF')).toEqual({ backgroundColor: '#FFFFFF', color: '#000000' })
  })
  it.each(['', 'red', 'd73a4', 'd73a4a0', '#d73a4a', 'd73a4a;background:url(x)', 'zzzzzz'])('refuses %s', (c) =>
    expect(labelChipStyle(c)).toBeNull())
})

describe('safeLinkHref and safeImageSrc', () => {
  it('pass absolute web URLs', () => {
    expect(safeLinkHref('https://example.com/a')).toBe('https://example.com/a')
    expect(safeLinkHref('HTTP://example.com')).toBe('HTTP://example.com')
    expect(safeImageSrc('https://example.com/a.png')).toBe('https://example.com/a.png')
  })
  it.each([undefined, '', '/api/v1/auth/me', 'api/v1/x', '//evil.example/x', 'javascript:alert(1)', 'data:text/html,x',
    ' https://example.com', 'mailto:a@b.c', '#anchor'])('refuse %s', (u) => {
    expect(safeLinkHref(u)).toBeNull()
    expect(safeImageSrc(u)).toBeNull()
  })
  it('refuses a plain-http image', () => expect(safeImageSrc('http://example.com/a.png')).toBeNull())
})

describe('issuePagePath and issueStateKey', () => {
  it('builds the page path', () => expect(issuePagePath('/d/projects/TF', UUID, 7)).toBe(`/d/projects/TF/issues/${UUID}/7`))
  it('names the state', () => {
    expect(issueStateKey({ state: 'open', state_reason: null })).toBe('issues.state.open')
    expect(issueStateKey({ state: 'closed', state_reason: 'completed' })).toBe('issues.state.closed')
    expect(issueStateKey({ state: 'closed', state_reason: 'not_planned' })).toBe('issues.state.notPlanned')
  })
})

describe('mergeIssueRepos', () => {
  it('keeps the first list and adds the repositories of the second that it lacks', () => {
    const C: IssueRepo = { id: 'c', name: 'cli', full_name: null }
    const staleB: IssueRepo = { id: 'b', name: 'old-name', full_name: null }
    expect(mergeIssueRepos([A, B], [staleB, C])).toEqual([A, B, C])
  })
  it('adds a repository of the second list once, though several issues come from it', () =>
    expect(mergeIssueRepos([], [W, { ...W }])).toEqual([W]))
})

describe('issueEventRef', () => {
  const metadata = { repository_id: UUID, repository_name: 'api', issue_number: 214 }
  it('names the repository and the number', () =>
    expect(issueEventRef(metadata)).toEqual({ repositoryId: UUID, label: 'api#214', number: 214 }))
  it('accepts the largest number', () =>
    expect(issueEventRef({ ...metadata, issue_number: 2147483647 })?.number).toBe(2147483647))
  it.each([
    ['no metadata', undefined],
    ['no repository_id', { repository_name: 'api', issue_number: 214 }],
    ['no repository_name', { repository_id: UUID, issue_number: 214 }],
    ['no issue_number', { repository_id: UUID, repository_name: 'api' }],
    ['a number in a string', { ...metadata, issue_number: '214' }],
    ['zero', { ...metadata, issue_number: 0 }],
    ['a fraction', { ...metadata, issue_number: 1.5 }],
    ['a number too large', { ...metadata, issue_number: 2147483648 }],
    ['a repository_id that is not a UUID', { ...metadata, repository_id: 'x' }],
    ['an empty name', { ...metadata, repository_name: '' }],
  ])('is null for %s', (_, value) => expect(issueEventRef(value)).toBeNull())
})
