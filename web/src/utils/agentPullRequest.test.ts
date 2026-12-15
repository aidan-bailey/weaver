import { describe, it, expect } from 'vitest'
import type { AgentSessionPullRequest } from '@/api/agentSessions'
import { openPullOffered, pullRequestLabelKey } from './agentPullRequest'

const pr = (state: AgentSessionPullRequest['state']): AgentSessionPullRequest => ({
  repository_id: 'r1', repository_name: 'weaver', number: 3, state, title: 't',
})
const base = { canManage: true, roleKnown: true, closing: false, branch: 'b', ahead: 2 as number | null, pullRequest: null as AgentSessionPullRequest | null }

describe('openPullOffered', () => {
  it('is offered to a manager of a session with a branch and commits ahead', () => {
    expect(openPullOffered(base)).toBe(true)
  })

  it.each([
    ['the viewer cannot manage', { canManage: false }],
    ['the role is not known yet', { roleKnown: false }],
    ['the session is closing', { closing: true }],
    ['there is no branch', { branch: '' }],
    ['nothing is ahead', { ahead: 0 }],
  ])('is not offered when %s', (_, over) => {
    expect(openPullOffered({ ...base, ...over })).toBe(false)
  })

  it('is offered when loom does not know the commits ahead', () => {
    expect(openPullOffered({ ...base, ahead: null })).toBe(true)
  })

  it('is not offered while the session has an open pull request', () => {
    expect(openPullOffered({ ...base, pullRequest: pr('open') })).toBe(false)
  })

  it('is offered again after the pull request was closed or merged', () => {
    expect(openPullOffered({ ...base, pullRequest: pr('closed') })).toBe(true)
    expect(openPullOffered({ ...base, pullRequest: pr('merged') })).toBe(true)
  })
})

describe('pullRequestLabelKey', () => {
  it('names each state', () => {
    expect(pullRequestLabelKey('open')).toBe('agent.pullRequest')
    expect(pullRequestLabelKey('closed')).toBe('agent.pullRequestClosed')
    expect(pullRequestLabelKey('merged')).toBe('agent.pullRequestMerged')
  })
})
