import { describe, it, expect } from 'vitest'
import type { Notice, Session, SessionPush } from '@/api/loomTypes'
import { NO_PUSH, branchFacts, pushFailureShown, pushNowOffered, pushOutcome, pushStatus, pushStatusParts, pushWaitsForTurn, pushedText, pushedWhen, type PushStatus } from './agentPush'

const notice: Notice = { text: 'pushed', error: false, at: 't' }

describe('NO_PUSH', () => {
  it('is idle with no outcome', () => {
    expect(NO_PUSH).toEqual({ running: false, outcome: null })
  })
})

describe('pushOutcome', () => {
  it('is pushed with the notices passed through', () => {
    expect(pushOutcome({ notices: [notice] }, 0)).toEqual({ kind: 'pushed', notices: [notice] })
  })

  it('turns null and missing notices into an empty list', () => {
    expect(pushOutcome({ notices: null }, 0)).toEqual({ kind: 'pushed', notices: [] })
    expect(pushOutcome({}, 0)).toEqual({ kind: 'pushed', notices: [] })
  })

  it.each([
    ['null', null],
    ['a string', 'x'],
    ['an array', []],
  ])('is a failure for %s', (_name, answer) => {
    const outcome = pushOutcome(answer, 1234)
    expect(outcome.kind).toBe('failed')
    expect(outcome.kind === 'failed' && outcome.error).toBeInstanceOf(Error)
    expect(outcome.kind === 'failed' && outcome.at).toBe(1234)
  })
})

describe('pushWaitsForTurn', () => {
  const session = (group: Session['group'], status: Session['status'] = 'Ready') => ({ group, status }) as Session

  it('is true while the agent is working', () => {
    expect(pushWaitsForTurn(session('working', 'Running'))).toBe(true)
  })

  it('is true while a question or permission dialog is open mid-turn', () => {
    expect(pushWaitsForTurn(session('needs_you', 'Prompting'))).toBe(true)
  })

  it('is false for every other group and for no session', () => {
    expect(pushWaitsForTurn(session('your_turn'))).toBe(false)
    expect(pushWaitsForTurn(session('needs_you', 'Ready'))).toBe(false)
    expect(pushWaitsForTurn(session('paused'))).toBe(false)
    expect(pushWaitsForTurn(null)).toBe(false)
  })
})

describe('pushedText', () => {
  it('names the branch when there is one', () => {
    expect(pushedText('agent/7')).toEqual({ key: 'agentPush.pushed', params: { branch: 'agent/7' } })
  })

  it('has a form without a branch', () => {
    expect(pushedText('')).toEqual({ key: 'agentPush.pushedNoBranch', params: {} })
    expect(pushedText(undefined as unknown as string)).toEqual({ key: 'agentPush.pushedNoBranch', params: {} })
  })
})

const A = 'a'.repeat(40)
const B = 'b'.repeat(40)
const AT = '2026-12-15T10:00:00Z'
const push = (over: Partial<SessionPush> = {}): SessionPush => ({ auto: true, head: '', at: '', error: '', error_at: '', ...over })

describe('pushStatus', () => {
  it('is failed while loom reports an error, even at a pushed head', () => {
    const p = push({ head: A, at: AT, error: 'rejected: non-fast-forward', error_at: AT })
    expect(pushStatus(p, A, 2)).toEqual({ kind: 'failed', error: 'rejected: non-fast-forward' })
  })

  it('is pushed when the pushed head is the branch head', () => {
    expect(pushStatus(push({ head: A, at: AT }), A, 2)).toEqual({ kind: 'pushed', head: A, at: AT })
    expect(pushStatus(push({ auto: false, head: A, at: AT }), A, 2)).toEqual({ kind: 'pushed', head: A, at: AT })
  })

  it('is none for a branch with no commits ahead of its base, push on or off', () => {
    expect(pushStatus(push({ auto: false }), A, 0)).toEqual({ kind: 'none' })
    expect(pushStatus(push(), A, 0)).toEqual({ kind: 'none' })
  })

  it('is off when the workspace pushes nothing by itself, with the last push when there was one', () => {
    expect(pushStatus(push({ auto: false, head: B, at: AT }), A, 2)).toEqual({ kind: 'off', last: { head: B, at: AT } })
    expect(pushStatus(push({ auto: false }), A, 2)).toEqual({ kind: 'off', last: null })
  })

  it('is none while the head is unknown', () => {
    expect(pushStatus(push(), '', null)).toEqual({ kind: 'none' })
    expect(pushStatus(push({ head: B, at: AT }), '', 2)).toEqual({ kind: 'none' })
  })

  it('is behind when the head is ahead of the last push', () => {
    expect(pushStatus(push({ head: B, at: AT }), A, 2)).toEqual({ kind: 'behind', last: { head: B, at: AT } })
  })

  it('is behind with no last push after a restart, and while paused (ahead unknown)', () => {
    expect(pushStatus(push(), A, null)).toEqual({ kind: 'behind', last: null })
    expect(pushStatus(push(), A, 3)).toEqual({ kind: 'behind', last: null })
  })
})

describe('pushNowOffered', () => {
  it('is offered for a failure, push off and unpushed commits, never for pushed or nothing', () => {
    const cases: [PushStatus, boolean][] = [
      [{ kind: 'failed', error: 'x' }, true],
      [{ kind: 'off', last: null }, true],
      [{ kind: 'behind', last: null }, true],
      [{ kind: 'pushed', head: A, at: AT }, false],
      [{ kind: 'none' }, false],
    ]
    for (const [status, offered] of cases) expect(pushNowOffered(status)).toBe(offered)
  })
})

describe('pushedWhen', () => {
  const now = Date.parse('2026-12-15T10:00:00Z')

  it('words a past push against now', () => {
    expect(pushedWhen('2026-12-15T09:58:00Z', now, 'en')).toBe('2 minutes ago')
  })

  it('reads a time ahead of the browser clock as now, never as the future', () => {
    expect(pushedWhen('2026-12-15T10:00:05Z', now, 'en')).toBe('now')
    expect(pushedWhen('2026-12-15T12:00:00Z', now, 'en')).toBe('now')
  })

  it('is empty for a time that does not parse', () => {
    expect(pushedWhen('soon', now, 'en')).toBe('')
  })
})

describe('pushStatusParts', () => {
  const when = () => '2 minutes ago'
  const undated = () => ''

  it('words a push with the short head and when', () => {
    expect(pushStatusParts({ kind: 'pushed', head: A, at: AT }, when)).toEqual([
      { key: 'agentPush.status.pushed', params: { head: 'aaaaaaa', when: '2 minutes ago' } },
    ])
  })

  it('drops the time it cannot word', () => {
    expect(pushStatusParts({ kind: 'pushed', head: A, at: 'soon' }, undated)).toEqual([
      { key: 'agentPush.status.pushedUndated', params: { head: 'aaaaaaa' } },
    ])
    expect(pushStatusParts({ kind: 'behind', last: { head: B, at: 'soon' } }, undated)).toEqual([
      { key: 'agentPush.status.behind', params: {} },
      { key: 'agentPush.status.lastUndated', params: { head: 'bbbbbbb' } },
    ])
  })

  it('adds the last push to off and behind only when there was one', () => {
    expect(pushStatusParts({ kind: 'behind', last: { head: B, at: AT } }, when)).toEqual([
      { key: 'agentPush.status.behind', params: {} },
      { key: 'agentPush.status.last', params: { head: 'bbbbbbb', when: '2 minutes ago' } },
    ])
    expect(pushStatusParts({ kind: 'behind', last: null }, when)).toEqual([{ key: 'agentPush.status.behind', params: {} }])
    expect(pushStatusParts({ kind: 'off', last: null }, when)).toEqual([{ key: 'agentPush.status.off', params: {} }])
  })

  it("passes loom's words through for a failure, and says nothing for none", () => {
    expect(pushStatusParts({ kind: 'failed', error: 'rejected: non-fast-forward' }, when)).toEqual([
      { key: 'agentPush.status.failed', params: { error: 'rejected: non-fast-forward' } },
    ])
    expect(pushStatusParts({ kind: 'none' }, when)).toEqual([])
  })
})

describe('branchFacts', () => {
  const session = (over: Partial<Session>): Session => ({
    id: 7, title: 't', branch: 'b', group: 'working', status: 'Ready', since: '',
    wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, jobs: null, ...over,
  })

  it("counts ahead only when loom knows the parity", () => {
    expect(branchFacts(session({ head: A, ahead: 3, parity_known: false })).ahead).toBeNull()
    expect(branchFacts(session({ head: A, ahead: 0, parity_known: true })).ahead).toBe(0)
    expect(branchFacts(session({ head: A, ahead: 2 })).ahead).toBeNull()
  })

  it('reads the head, and none from an older loom', () => {
    expect(branchFacts(session({ head: A })).head).toBe(A)
    expect(branchFacts(session({})).head).toBe('')
  })

  it("has no push for a loom without the block, or one that sent null", () => {
    expect(branchFacts(session({})).push).toBeNull()
    expect(branchFacts(session({ push: null })).push).toBeNull()
    expect(branchFacts(session({ push: push({ head: A }) })).push).toEqual(push({ head: A }))
  })
})

describe('pushFailureShown', () => {
  const FAILED_AT = Date.parse('2026-12-15T10:00:00Z')
  const failed = { kind: 'failed' as const, error: new Error('x'), at: FAILED_AT }
  const facts = (p: SessionPush | null, head = A, ahead: number | null = 2) => ({ head, ahead, push: p })
  const before = '2026-12-15T09:59:00Z'
  const after = '2026-12-15T10:01:00Z'

  it('shows the failure of a loom without push state, which has no other report of it', () => {
    expect(pushFailureShown(failed, facts(null))).toBe(true)
  })

  it('shows it while loom has pushed nothing since, or only before it', () => {
    expect(pushFailureShown(failed, facts(push({ head: B, at: before })))).toBe(true)
    expect(pushFailureShown(failed, facts(push()))).toBe(true)
  })

  it('drops it once loom pushed after it', () => {
    expect(pushFailureShown(failed, facts(push({ head: B, at: after })))).toBe(false)
  })

  it('drops it once loom reports a newer failure of its own, which its status line then says', () => {
    expect(pushFailureShown(failed, facts(push({ error: 'rejected', error_at: after })))).toBe(false)
  })

  it('keeps it beside an older failure of loom', () => {
    expect(pushFailureShown(failed, facts(push({ error: 'rejected', error_at: before })))).toBe(true)
  })

  it('drops it once the status is pushed, whatever the times say', () => {
    expect(pushFailureShown(failed, facts(push({ head: A, at: before })))).toBe(false)
  })

  it('reads a time that does not parse as no push', () => {
    expect(pushFailureShown(failed, facts(push({ head: B, at: 'soon', error_at: 'later' })))).toBe(true)
  })
})
