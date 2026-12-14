import { describe, expect, it } from 'vitest'
import { whereaboutsParts } from './agentWhereabouts'

const fmt = (iso: string) => `D(${iso})`
const H = 'abcdef0123456789abcdef0123456789abcdef01'
const P = '1111111222222233333334444444555555566666'
const AT = '2026-12-14T10:00:00Z'

const row = (over: Partial<Parameters<typeof whereaboutsParts>[0]> = {}): Parameters<typeof whereaboutsParts>[0] => ({
  ended_at: AT, head: H, ahead: null, landed: null, pushed: null, merged_at: null, ...over,
})
const live = { ended_at: null }
const land = (head: string) => ({ base: 'main', head, at: AT })

describe('whereaboutsParts', () => {
  it('says an ended session at ahead 0 with no land is on the base branch', () => {
    expect(whereaboutsParts(row({ ahead: 0 }), fmt)).toEqual([{ key: 'agent.where.onBase', params: { head: 'abcdef0' } }])
  })

  it('says nothing for a live session at ahead 0 with no land', () => {
    expect(whereaboutsParts(row({ ...live, ahead: 0 }), fmt)).toEqual([])
  })

  it('says landed at ahead 0 with a land, live or ended', () => {
    const want = [{ key: 'agent.where.landed', params: { base: 'main', head: 'abcdef0' } }]
    expect(whereaboutsParts(row({ ahead: 0, landed: land(H) }), fmt)).toEqual(want)
    expect(whereaboutsParts(row({ ...live, ahead: 0, landed: land(H) }), fmt)).toEqual(want)
  })

  it('counts later commits after a land at an older head', () => {
    expect(whereaboutsParts(row({ ahead: 2, landed: land(P) }), fmt)).toEqual([
      { key: 'agent.where.landedBehind', params: { base: 'main', head: '1111111', count: 2 } },
    ])
  })

  it('says landed, with the landed head, when ahead is unknown', () => {
    expect(whereaboutsParts(row({ ahead: null, landed: land(P) }), fmt)).toEqual([
      { key: 'agent.where.landed', params: { base: 'main', head: '1111111' } },
    ])
  })

  it('says pushed when the pushed head is the head', () => {
    expect(whereaboutsParts(row({ pushed: { at: AT, head: H } }), fmt)).toEqual([
      { key: 'agent.where.pushed', params: { head: 'abcdef0' } },
    ])
  })

  it('words a push of an older head by whether the session has ended', () => {
    const pushed = { at: AT, head: P }
    expect(whereaboutsParts(row({ pushed }), fmt)).toEqual([{ key: 'agent.where.pushedThenEnded', params: { head: '1111111' } }])
    expect(whereaboutsParts(row({ ...live, pushed }), fmt)).toEqual([{ key: 'agent.where.pushedThenLive', params: { head: '1111111' } }])
  })

  it('gives the date of a push whose head is unknown', () => {
    expect(whereaboutsParts(row({ pushed: { at: AT, head: null } }), fmt)).toEqual([
      { key: 'agent.where.pushedOn', params: { date: `D(${AT})` } },
    ])
  })

  it('joins the land part, then the push part', () => {
    expect(whereaboutsParts(row({ ahead: 2, landed: land(P), pushed: { at: AT, head: H } }), fmt)).toEqual([
      { key: 'agent.where.landedBehind', params: { base: 'main', head: '1111111', count: 2 } },
      { key: 'agent.where.pushed', params: { head: 'abcdef0' } },
    ])
  })

  it('reports lost commits of an ended session with no land or push, and nothing for a live one', () => {
    expect(whereaboutsParts(row({ ahead: 3 }), fmt)).toEqual([{ key: 'agent.where.lost', params: { count: 3 } }])
    expect(whereaboutsParts(row({ ...live, ahead: 3 }), fmt)).toEqual([])
  })

  it('never reports a merged branch lost', () => {
    expect(whereaboutsParts(row({ ahead: 3, merged_at: AT }), fmt)).toEqual([])
  })

  it('says nothing when ahead is unknown and there is no land or push', () => {
    expect(whereaboutsParts(row({ ahead: null }), fmt)).toEqual([])
  })

  it('shows only the land at ahead 0 even when there was a push', () => {
    expect(whereaboutsParts(row({ ahead: 0, landed: land(H), pushed: { at: AT, head: H } }), fmt)).toEqual([
      { key: 'agent.where.landed', params: { base: 'main', head: 'abcdef0' } },
    ])
  })

  it('says pushed, never lost, for an ended session whose pushed head is the head and is ahead', () => {
    expect(whereaboutsParts(row({ ahead: 2, pushed: { at: AT, head: H } }), fmt)).toEqual([
      { key: 'agent.where.pushed', params: { head: 'abcdef0' } },
    ])
  })

  it('counts later commits after a land on a live session', () => {
    expect(whereaboutsParts(row({ ...live, ahead: 2, landed: land(P) }), fmt)).toEqual([
      { key: 'agent.where.landedBehind', params: { base: 'main', head: '1111111', count: 2 } },
    ])
  })

  it('gives the date of a push with an unknown head on a live session', () => {
    expect(whereaboutsParts(row({ ...live, ahead: 2, pushed: { at: AT, head: null } }), fmt)).toEqual([
      { key: 'agent.where.pushedOn', params: { date: `D(${AT})` } },
    ])
  })

  it('joins a land and a push in that order when ahead is unknown', () => {
    expect(whereaboutsParts(row({ ahead: null, landed: land(P), pushed: { at: AT, head: H } }), fmt)).toEqual([
      { key: 'agent.where.landed', params: { base: 'main', head: '1111111' } },
      { key: 'agent.where.pushed', params: { head: 'abcdef0' } },
    ])
  })

  it('says nothing for an ended session at ahead 0 with no head and no land', () => {
    expect(whereaboutsParts(row({ ahead: 0, head: null }), fmt)).toEqual([])
  })
})
