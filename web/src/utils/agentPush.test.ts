import { describe, it, expect } from 'vitest'
import type { Notice, Session, SessionPush } from '@/api/loomTypes'
import { NO_PUSH, branchFacts, pushFailureShown, pushNowOffered, pushOutcome, pushSeen, pushStatus, pushStatusParts, pushWaitsForTurn, pushedText, pushedWhen, type PushStatus } from './agentPush'

const notice: Notice = { text: 'pushed', error: false, at: 't' }

describe('NO_PUSH', () => {
  it('is idle with no outcome', () => {
    expect(NO_PUSH).toEqual({ running: false, outcome: null })
  })
})

describe('pushOutcome', () => {
  it('is pushed with the notices passed through', () => {
    expect(pushOutcome({ notices: [notice] }, null)).toEqual({ kind: 'pushed', notices: [notice] })
  })

  it('turns null and missing notices into an empty list', () => {
    expect(pushOutcome({ notices: null }, null)).toEqual({ kind: 'pushed', notices: [] })
    expect(pushOutcome({}, null)).toEqual({ kind: 'pushed', notices: [] })
  })

  it.each([
    ['null', null],
    ['a string', 'x'],
    ['an array', []],
  ])('is a failure for %s', (_name, answer) => {
    const seen = { at: 'x', error_at: '', kind: 'behind' as const }
    const outcome = pushOutcome(answer, seen)
    expect(outcome.kind).toBe('failed')
    expect(outcome.kind === 'failed' && outcome.error).toBeInstanceOf(Error)
    expect(outcome.kind === 'failed' && outcome.seen).toBe(seen)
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

describe('pushSeen', () => {
  const facts = (p: SessionPush | null, head = A, ahead: number | null = 2) => ({ head, ahead, push: p })

  it("records loom's last push time, its latest failure time and the status kind", () => {
    expect(pushSeen(facts(push({ head: B, at: 't1', error_at: 't0' })))).toEqual({ at: 't1', error_at: 't0', kind: 'behind' })
    expect(pushSeen(facts(push({ head: A, at: 't1' })))).toEqual({ at: 't1', error_at: '', kind: 'pushed' })
  })

  it('is null without push state or without facts', () => {
    expect(pushSeen(facts(null))).toBeNull()
    expect(pushSeen(null)).toBeNull()
  })
})

describe('pushFailureShown', () => {
  const facts = (p: SessionPush | null, head = A, ahead: number | null = 2) => ({ head, ahead, push: p })
  const failedSeeing = (p: SessionPush | null, head = A) => ({ kind: 'failed' as const, error: new Error('x'), seen: pushSeen(facts(p, head)) })
  const earlier = push({ head: B, at: '2026-12-15T09:59:00Z' })

  it('shows the failure of a loom without push state, which has no other report of it', () => {
    expect(pushFailureShown(failedSeeing(null), facts(null))).toBe(true)
  })

  it("shows it while loom's push state is as it was when the failure was recorded", () => {
    expect(pushFailureShown(failedSeeing(earlier), facts(earlier))).toBe(true)
    expect(pushFailureShown(failedSeeing(push()), facts(push()))).toBe(true)
  })

  it('drops it once loom pushed after it', () => {
    expect(pushFailureShown(failedSeeing(earlier), facts(push({ head: B, at: '2026-12-15T10:01:00Z' })))).toBe(false)
  })

  it('drops it once loom reports a later failure of its own, which its status line then says', () => {
    const failing = push({ head: B, at: earlier.at, error: 'rejected', error_at: '2026-12-15T10:00:00Z' })
    expect(pushFailureShown(failedSeeing(earlier), facts(failing))).toBe(false)
    expect(pushFailureShown(failedSeeing(failing), facts({ ...failing, error_at: '2026-12-15T10:02:00Z' }))).toBe(false)
  })

  it('keeps it beside a failure of loom that was already there', () => {
    const failing = push({ head: B, at: earlier.at, error: 'rejected', error_at: '2026-12-15T09:58:00Z' })
    expect(pushFailureShown(failedSeeing(failing), facts(failing))).toBe(true)
  })

  it('drops it once the status turns pushed', () => {
    expect(pushFailureShown(failedSeeing(earlier, B + 'x'), facts(earlier, B))).toBe(false)
  })

  it('keeps a failure recorded while the status already read pushed', () => {
    const pushed = push({ head: A, at: '2026-12-15T09:59:00Z' })
    expect(pushFailureShown(failedSeeing(pushed), facts(pushed))).toBe(true)
  })

  it("compares loom's times only with loom's own, so a skewed clock on either side changes nothing", () => {
    const future = push({ head: B, at: '2099-01-01T00:00:00Z', error_at: '2098-01-01T00:00:00Z' })
    expect(pushFailureShown(failedSeeing(future), facts(future))).toBe(true)
    const past = push({ head: B, at: '1999-01-01T00:00:00Z' })
    expect(pushFailureShown(failedSeeing(future), facts(past))).toBe(false)
  })

  it('keeps it when the status moves away from pushed with no new push or failure, such as on a new commit', () => {
    const pushed = push({ head: A, at: '2026-12-15T09:59:00Z' })
    expect(pushFailureShown(failedSeeing(pushed), facts(pushed, B))).toBe(true)
    expect(pushFailureShown(failedSeeing(pushed), facts(pushed, B, 0))).toBe(true)
  })

  it('reads a failure recorded with no push state as a snapshot of none, so a later loom failure drops it', () => {
    const unseen = { kind: 'failed' as const, error: new Error('x'), seen: null }
    expect(pushFailureShown(unseen, facts(push({ head: B, at: earlier.at, error: 'rejected', error_at: '2026-12-15T10:00:00Z' })))).toBe(false)
    expect(pushFailureShown(unseen, facts(null))).toBe(true)
  })
})
