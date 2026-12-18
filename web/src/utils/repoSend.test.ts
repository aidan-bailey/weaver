import { describe, it, expect } from 'vitest'
import type { RepoSend, RepoSendState } from '@/api/repoSend'
import { pullRequestNoticeKey, sendDialogView, shownBranch, showSendButton, showPullRequestSendNotice } from './repoSend'

function send(over: Partial<RepoSend> = {}): RepoSend {
  return {
    id: 's1',
    state: 'sent',
    commit: 'a1b2c3d4',
    error_key: null,
    requested_by: { id: 'u1', display_name: 'Aidan' },
    requested_at: '2026-12-17T10:00:00Z',
    finished_at: '2026-12-17T10:00:05Z',
    ...over,
  }
}

function state(over: Partial<RepoSendState> = {}): RepoSendState {
  return {
    branch: 'main',
    commit: 'a1b2c3d4',
    upstream_commit: '9f8e7d6c',
    relation: 'ahead',
    ahead: 1,
    behind: 0,
    commits: [],
    commits_truncated: false,
    synced_at: '2026-12-17T09:58:00Z',
    may_send: true,
    blocked: null,
    send: null,
    ...over,
  }
}

describe('sendDialogView', () => {
  it.each(['ahead', 'new'] as const)('lets a %s branch be sent', (relation) => {
    const view = sendDialogView(state({ relation }))
    expect(view).toEqual({ body: { kind: relation, canSend: true }, sent: null, failed: null })
  })

  it.each([
    ['same', 'send_nothing_to_send'],
    ['behind', 'send_nothing_to_send'],
    ['diverged', 'send_diverged'],
  ] as const)('says a %s branch cannot be sent, with no send button', (relation, blocked) => {
    const view = sendDialogView(state({ relation, blocked }))
    expect(view.body).toEqual({ kind: relation })
    expect(view.body).not.toHaveProperty('canSend')
  })

  it.each(['send_not_synced', 'send_no_credential', 'send_provider_unsupported'])('shows %s as a blocked body', (blocked) => {
    const view = sendDialogView(state({ blocked, relation: blocked === 'send_no_credential' ? 'ahead' : null }))
    expect(view.body).toEqual({ kind: 'blocked', errorKey: blocked })
  })

  // Where Weaver has nothing to send, the relation's row is shown over a missing credential; a branch that could be sent shows the block.
  it.each(['diverged', 'same'] as const)('shows the %s row, not the block, when no credential also blocks it', (relation) => {
    expect(sendDialogView(state({ relation, blocked: 'send_no_credential' })).body).toEqual({ kind: relation })
  })

  it('shows a missing credential as the block when the relation is new', () => {
    expect(sendDialogView(state({ relation: 'new', upstream_commit: null, blocked: 'send_no_credential' })).body).toEqual({
      kind: 'blocked',
      errorKey: 'send_no_credential',
    })
  })

  it('reads a relation of null with nothing blocked as not synced', () => {
    expect(sendDialogView(state({ relation: null, blocked: null })).body).toEqual({ kind: 'blocked', errorKey: 'send_not_synced' })
  })

  it.each(['pending', 'sending'] as const)('shows a %s send whatever the relation says', (s) => {
    const view = sendDialogView(state({ relation: 'ahead', blocked: 'send_in_progress', send: send({ state: s, commit: 'ffff0000' }) }))
    expect(view.body).toEqual({ kind: 'sending', commit: 'ffff0000' })
    expect(view.sent).toBeNull()
    expect(view.failed).toBeNull()
  })

  it('reports a sent send while the branch still reads same', () => {
    const latest = send()
    const view = sendDialogView(state({ relation: 'same', blocked: 'send_nothing_to_send', send: latest }))
    expect(view.sent).toBe(latest)
    expect(view.body).toEqual({ kind: 'same' })
  })

  it('drops a sent send once the branch is ahead again', () => {
    const view = sendDialogView(state({ relation: 'ahead', send: send() }))
    expect(view.sent).toBeNull()
    expect(view.body).toEqual({ kind: 'ahead', canSend: true })
  })

  it('reports a failed send and still lets an ahead branch be tried again', () => {
    const latest = send({ state: 'failed', error_key: 'send_refused', detail: 'remote: no' })
    const view = sendDialogView(state({ relation: 'ahead', send: latest }))
    expect(view.failed).toBe(latest)
    expect(view.sent).toBeNull()
    expect(view.body).toEqual({ kind: 'ahead', canSend: true })
  })

  it('reports a failed send above a branch that cannot be sent', () => {
    const latest = send({ state: 'failed', error_key: 'send_failed' })
    const view = sendDialogView(state({ relation: 'diverged', blocked: 'send_diverged', send: latest }))
    expect(view.failed).toBe(latest)
    expect(view.body).toEqual({ kind: 'diverged' })
  })
})

describe('showSendButton', () => {
  it('hides the button until the state is read', () => {
    expect(showSendButton(undefined)).toBe(false)
  })

  it('hides it from a caller who may not send', () => {
    expect(showSendButton(state({ may_send: false }))).toBe(false)
  })

  it('hides it for a repository Weaver cannot send from', () => {
    expect(showSendButton(state({ blocked: 'send_provider_unsupported', relation: null }))).toBe(false)
  })

  it.each([null, 'send_not_synced', 'send_no_credential', 'send_diverged', 'send_nothing_to_send', 'send_in_progress'])(
    'shows it for a sender when blocked is %s',
    (blocked) => {
      expect(showSendButton(state({ blocked }))).toBe(true)
    },
  )
})

describe('showPullRequestSendNotice', () => {
  it.each(['ahead', 'new'] as const)('shows for a merged pull request landed in a base that is %s', (relation) => {
    expect(showPullRequestSendNotice('merged', true, state({ relation }), null)).toBe(true)
  })

  it.each(['open', 'closed'])('hides for a %s pull request', (prState) => {
    expect(showPullRequestSendNotice(prState, true, state(), null)).toBe(false)
  })

  it.each([false, null, undefined])('hides when landed_in_base is %s', (landed) => {
    expect(showPullRequestSendNotice('merged', landed, state(), null)).toBe(false)
  })

  it('hides without the state', () => {
    expect(showPullRequestSendNotice('merged', true, undefined, null)).toBe(false)
  })

  it('hides from a caller who may not send', () => {
    expect(showPullRequestSendNotice('merged', true, state({ may_send: false }), null)).toBe(false)
  })

  it('hides when something blocks the send', () => {
    expect(showPullRequestSendNotice('merged', true, state({ blocked: 'send_no_credential' }), null)).toBe(false)
  })

  it.each(['same', 'behind', 'diverged'] as const)('hides when the relation is %s', (relation) => {
    expect(showPullRequestSendNotice('merged', true, state({ relation }), null)).toBe(false)
  })

  it('hides for a pull request that has a GitHub number: GitHub merged it, so the base needs no send', () => {
    expect(showPullRequestSendNotice('merged', true, state(), 348)).toBe(false)
  })
})

describe('shownBranch', () => {
  const refs = { default_branch: 'main', branches: [{ name: 'main', commit: 'a' }, { name: 'dev', commit: 'b' }] }

  it('is the default branch when no ref is given', () => {
    expect(shownBranch(undefined, refs)).toBe('main')
  })

  it('is the ref when it names a branch', () => {
    expect(shownBranch('dev', refs)).toBe('dev')
  })

  it('is null for a tag or a commit', () => {
    expect(shownBranch('v1.0', refs)).toBeNull()
    expect(shownBranch('a1b2c3d4e5f6', refs)).toBeNull()
  })

  it('is null when there is no default branch to show', () => {
    expect(shownBranch(undefined, { default_branch: '', branches: [] })).toBeNull()
  })
})

describe('pullRequestNoticeKey', () => {
  it('counts the commits of an ahead branch', () => {
    expect(pullRequestNoticeKey({ relation: 'ahead', ahead: 3 })).toBe('repositories.send.prNotice')
  })

  it('counts the commits of a new branch that has some', () => {
    expect(pullRequestNoticeKey({ relation: 'new', ahead: 2 })).toBe('repositories.send.prNotice')
  })

  it('says a new branch will be created when it has no commits to count', () => {
    expect(pullRequestNoticeKey({ relation: 'new', ahead: 0 })).toBe('repositories.send.new')
  })
})
