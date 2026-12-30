import { describe, expect, it } from 'vitest'
import type { CodeGraphGroup, CodeGraphLink, GraphNode, OutlineGroup } from '@/api/codeGraph'
import {
  codeGraphPath,
  codeGraphRefetchInterval,
  counted,
  drawnGroups,
  drawnLinks,
  groupCanvas,
  groupsCanvas,
  isCodeGraphFailure,
  leavesOutGroups,
  leftOutOfGroup,
  nodePlace,
  readGraphAddress,
  type GraphAddress,
  type Pair,
} from './codeGraph'

const group = (id: string, size: number): OutlineGroup => ({ id, name: `${id}()`, place: 'pkg', size, top: [] })
/** `count` groups of `size` members each. */
const groups = (count: number, size: number, prefix = `s${size}`) => Array.from({ length: count }, (_, i) => group(`${prefix}_${i}`, size))
const places = (count: number) => new Set(Array.from({ length: count }, (_, i) => i))

describe('drawnGroups', () => {
  it('draws every group when there are 150, however small', () => {
    expect(drawnGroups([...groups(149, 10), ...groups(1, 1)])).toEqual(places(150))
  })

  it('leaves out the groups of nine when there are 151 and 150 have ten', () => {
    expect(drawnGroups([...groups(150, 10), ...groups(1, 9)])).toEqual(places(150))
  })

  it('draws the 150 largest when fewer have ten members', () => {
    expect(drawnGroups(groups(151, 9))).toEqual(places(150))
    expect(drawnGroups([...groups(1, 400), ...groups(199, 3)])).toEqual(places(150))
  })

  it('draws every group of ten and more when there are over 150 of them', () => {
    expect(drawnGroups([...groups(160, 10), ...groups(40, 9)])).toEqual(places(160))
  })

  it('draws nothing of nothing', () => {
    expect(drawnGroups([])).toEqual(new Set())
  })
})

describe('drawnLinks', () => {
  it("drops a group's fourth line, unless it is among the other end's first three", () => {
    const strongest: Pair[] = [[0, 1, 9], [0, 2, 8], [0, 3, 7]]
    // Group 4's only line, so its strongest.
    expect(drawnLinks([...strongest, [0, 4, 1]], places(5))).toEqual([...strongest, [0, 4, 1]])
    // Group 4 has three stronger lines of its own now.
    const others: Pair[] = [[4, 5, 6], [4, 6, 5], [4, 7, 4]]
    expect(drawnLinks([...strongest, ...others, [0, 4, 1]], places(8))).toEqual([...strongest, ...others])
  })

  it('counts a line to a group that is not drawn for nobody', () => {
    const links: Pair[] = [[0, 5, 9], [0, 1, 8], [0, 2, 7], [0, 3, 6]]
    // Each of 1, 2 and 3 has three stronger lines elsewhere, so only group 0's own first three count.
    const busy: Pair[] = [1, 2, 3].flatMap((g): Pair[] => [[g, 6, 20], [g, 7, 20], [g, 8, 20]])
    const drawn = new Set([0, 1, 2, 3, 6, 7, 8])
    expect(drawnLinks([...busy, ...links], drawn).filter(([a]) => a === 0)).toEqual([[0, 1, 8], [0, 2, 7], [0, 3, 6]])
  })

  it("keeps the API's order among equal lines", () => {
    const equal: Pair[] = [[0, 1, 2], [0, 2, 2], [0, 3, 2], [0, 4, 2]]
    const busy: Pair[] = [[4, 5, 3], [4, 6, 3], [4, 7, 3]]
    expect(drawnLinks([...busy, ...equal], places(8))).toEqual([...busy, [0, 1, 2], [0, 2, 2], [0, 3, 2]])
  })
})

describe('what an answer leaves out', () => {
  const outline = (all: number, sent: number) => ({ counts: { files: 0, functions: 0, definitions: 0, links: 0, guesses: 0, groups: all }, groups: groups(sent, 3) })
  const answer = (size: number, sent: number, truncated: boolean) => ({
    group: { id: 'a', name: 'a()', place: 'pkg', size },
    nodes: Array.from({ length: sent }, (_, i): GraphNode => ({ id: `n${i}`, name: `n${i}()`, path: 'a.go', line: 3, kind: 'function', links: 2 })),
    truncated,
  })

  it('is groups only when the graph has more than were sent', () => {
    expect(leavesOutGroups(outline(3, 2))).toBe(true)
    expect(leavesOutGroups(outline(2, 2))).toBe(false)
  })

  it('is members when the group has more than were sent, whatever else was cut', () => {
    expect(leftOutOfGroup(answer(3, 2, true))).toBe('members')
  })

  it('is links when a cut answer has every member', () => {
    expect(leftOutOfGroup(answer(2, 2, true))).toBe('links')
  })

  it('is nothing when the answer is whole', () => {
    expect(leftOutOfGroup(answer(2, 2, false))).toBeNull()
  })
})

describe('groupsCanvas', () => {
  it('draws a group as a dot weighted by its size and a pair as a line that names its links', () => {
    const outline = { groups: [group('a', 13), group('b', 8)], group_links: [[0, 1, 9]] as Pair[] }
    expect(groupsCanvas(outline)).toEqual({
      entities: [{ id: 'a', name: 'a()', weight: 13 }, { id: 'b', name: 'b()', weight: 8 }],
      facts: [{ id: 'a|b', source_entity_id: 'a', target_entity_id: 'b', relation: '9', status: 'current' }],
    })
  })

  it('draws neither a small group nor a line to it', () => {
    const outline = { groups: [...groups(150, 10), group('small', 9)], group_links: [[0, 150, 9], [0, 1, 1]] as Pair[] }
    const canvas = groupsCanvas(outline)
    expect(canvas.entities).toHaveLength(150)
    expect(canvas.facts.map((f) => f.id)).toEqual(['s10_0|s10_1'])
  })
})

describe('groupCanvas', () => {
  const node = (id: string, name: string): GraphNode => ({ id, name, path: 'a.go', line: 3, kind: 'function', links: 2 })
  const answer = (links: CodeGraphLink[]): Pick<CodeGraphGroup, 'nodes' | 'links'> => ({
    nodes: [node('a', 'a()'), node('constructor', 'constructor()')],
    links,
  })

  it('draws the members, without a weight, and the links between them', () => {
    expect(groupCanvas(answer([{ from: 1, to: 0, relation: 'calls', guess: false }]))).toEqual({
      entities: [{ id: 'a', name: 'a()' }, { id: 'constructor', name: 'constructor()' }],
      facts: [{ id: 'constructor|a', source_entity_id: 'constructor', target_entity_id: 'a', relation: 'calls', status: 'current' }],
    })
  })

  it('marks a guess and draws it paler', () => {
    const [fact] = groupCanvas(answer([{ from: 0, to: 1, relation: 'dispatches_to', guess: true }])).facts
    expect(fact).toMatchObject({ relation: '~dispatches_to', status: 'older' })
  })
})

describe('the address', () => {
  const base = '/d/projects/X/repositories/1'
  const read = (path: string) => readGraphAddress(new URL(path, 'http://weaver').searchParams)

  it('gives back what it was made of', () => {
    const address: GraphAddress = { group: 'web_price_list_é&#', node: 'web_é_pricelist', draw: true }
    expect(read(codeGraphPath(base, address))).toEqual(address)
    expect(read(codeGraphPath(base, { group: 'a' }))).toEqual({ group: 'a', node: '', draw: false })
    expect(read(codeGraphPath(base, { node: 'a' }))).toEqual({ group: '', node: 'a', draw: false })
  })

  it('has no query for the whole graph', () => {
    expect(codeGraphPath(base)).toBe(`${base}/graph`)
    expect(codeGraphPath(base, { group: '', node: '', draw: false })).toBe(`${base}/graph`)
    expect(read(codeGraphPath(base))).toEqual({ group: '', node: '', draw: false })
  })

  it('drops draw without a group', () => {
    expect(codeGraphPath(base, { node: 'a', draw: true })).toBe(`${base}/graph?node=a`)
    expect(read(`${base}/graph?node=a&draw=1`)).toEqual({ group: '', node: 'a', draw: false })
  })
})

describe('nodePlace', () => {
  it('is the path with the line, and the path alone for a file', () => {
    expect(nodePlace({ path: 'cmd/main.go', line: 12 })).toBe('cmd/main.go:12')
    expect(nodePlace({ path: 'cmd/main.go', line: 0 })).toBe('cmd/main.go')
  })
})

describe('counted', () => {
  it('writes the number as the language does and keeps the count for the plural', () => {
    expect(counted(15363, 'en')).toEqual({ count: 15363, replace: { count: '15,363' } })
    expect(counted(15363, 'de').replace.count).toBe('15.363')
  })
})

describe('codeGraphRefetchInterval', () => {
  const failures = [
    'code_graph_extractor_missing',
    'code_graph_extractor_blocked',
    'code_graph_extractor_version',
    'code_graph_timeout',
    'code_graph_too_large',
    'code_graph_extract_failed',
  ]

  it('asks every 15 seconds while the graph is being built', () => {
    expect(codeGraphRefetchInterval(undefined, 'code_graph_not_ready')).toBe(15_000)
  })

  it.each(failures)('asks every minute after %s', (key) => {
    expect(isCodeGraphFailure(key)).toBe(true)
    expect(codeGraphRefetchInterval(undefined, key)).toBe(60_000)
  })

  it('asks every minute while the graph is behind', () => {
    expect(codeGraphRefetchInterval({ behind: true }, undefined)).toBe(60_000)
  })

  it('does not ask again otherwise', () => {
    expect(codeGraphRefetchInterval({ behind: false }, undefined)).toBe(false)
    expect(codeGraphRefetchInterval(undefined, undefined)).toBe(false)
    expect(codeGraphRefetchInterval(undefined, 'code_graph_off')).toBe(false)
    expect(codeGraphRefetchInterval({ behind: true }, 'code_graph_off')).toBe(false)
    expect(codeGraphRefetchInterval(undefined, 'mirror_unavailable')).toBe(false)
    expect(isCodeGraphFailure('code_graph_off')).toBe(false)
    expect(isCodeGraphFailure(undefined)).toBe(false)
  })
})
