import { describe, it, expect } from 'vitest'
import type { RepoLoomState } from '@/api/repositories'
import { repoLoomView, followWorkspace, freshLoomState } from './repoLoom'

const t = (key: string) => key

const noSetup = { state: null, error: null, detail: null, at: null }

function state(over: Partial<RepoLoomState>): RepoLoomState {
  return { workspace: null, origin: null, setup: noSetup, warning: '', ...over }
}

describe('repoLoomView', () => {
  it('offers the move onto Weaver while the workspace pushes to GitHub', () => {
    expect(repoLoomView(state({ workspace: 'w', origin: 'github' }), t)).toEqual({
      line: 'repositories.loom.originGitHub',
      action: 'move_to_weaver',
    })
  })

  it('offers the move back to GitHub, with its hint, while the workspace pushes to Weaver', () => {
    expect(repoLoomView(state({ workspace: 'w', origin: 'weaver' }), t)).toEqual({
      line: 'repositories.loom.originWeaver',
      hint: 'repositories.loom.originWeaverHint',
      action: 'move_to_github',
    })
  })

  it.each([
    ['other_copy', 'repositories.loom.originOtherCopy'],
    ['none', 'repositories.loom.originNone'],
    ['unknown', 'repositories.loom.originUnknown'],
  ] as const)('offers no move for origin %s', (origin, line) => {
    expect(repoLoomView(state({ workspace: 'w', origin }), t)).toEqual({ line, action: null })
  })

  it('treats a workspace with no origin in the answer as unknown', () => {
    expect(repoLoomView(state({ workspace: 'w', origin: null }), t)).toEqual({
      line: 'repositories.loom.originUnknown',
      action: null,
    })
  })

  it('shows a waiting set-up without an action', () => {
    expect(repoLoomView(state({ setup: { ...noSetup, state: 'pending' } }), t)).toEqual({
      line: 'repositories.loom.setupPending',
      action: null,
    })
  })

  it('shows a running clone without an action', () => {
    expect(repoLoomView(state({ setup: { ...noSetup, state: 'cloning' } }), t)).toEqual({
      line: 'repositories.loom.setupCloning',
      action: null,
    })
  })

  it("gives loom's own text as the reason of a failed set-up, and offers a retry", () => {
    const failed = { state: 'failed' as const, error: 'loom_clone_failed', detail: 'the directory exists', at: null }
    expect(repoLoomView(state({ setup: failed }), t)).toEqual({
      line: 'repositories.loom.setupFailed',
      params: { reason: 'the directory exists' },
      action: 'try_again',
    })
  })

  it("translates the error key as the reason when loom gave no text", () => {
    const failed = { state: 'failed' as const, error: 'loom_agent_no_repo_access', detail: null, at: null }
    expect(repoLoomView(state({ setup: failed }), t).params).toEqual({ reason: 'errors.loom_agent_no_repo_access' })
  })

  it('offers to set up a repository with no workspace and no set-up', () => {
    expect(repoLoomView(state({}), t)).toEqual({ line: 'repositories.loom.noWorkspace', action: 'set_up' })
  })
})

describe('followWorkspace', () => {
  it('follows a clone that finished while the dialog was open', () => {
    expect(followWorkspace('', '', 'weaver')).toBe('weaver')
  })

  it('keeps what the user picked', () => {
    expect(followWorkspace('other', '', 'weaver')).toBe('other')
  })

  it('keeps the value when the state has no workspace', () => {
    expect(followWorkspace('weaver', 'weaver', null)).toBe('weaver')
  })

  it('keeps the value when the state agrees', () => {
    expect(followWorkspace('weaver', 'weaver', 'weaver')).toBe('weaver')
  })
})

describe('freshLoomState', () => {
  const cached = state({ workspace: 'a', origin: 'github' })

  it('drops a cached answer that was there before the panel mounted', () => {
    expect(freshLoomState(cached, false, false)).toBeUndefined()
  })

  it('keeps an answer fetched after the panel mounted', () => {
    expect(freshLoomState(cached, true, false)).toBe(cached)
  })

  it('drops the older data a failed read leaves in the cache, though the failure counts as fetched', () => {
    expect(freshLoomState(cached, true, true)).toBeUndefined()
  })

  it('has nothing before any answer', () => {
    expect(freshLoomState(undefined, true, false)).toBeUndefined()
  })
})
