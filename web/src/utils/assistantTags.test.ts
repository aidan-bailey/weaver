import { describe, expect, it } from 'vitest'
import type { AssistantTagResult } from '@/api/assistantTypes'
import {
  TAG_KIND_ORDER,
  TAG_QUERY_MAX,
  addTagPick,
  applyTagPick,
  countedTags,
  labelIndex,
  orderTagResults,
  storedFromResult,
  tagKeyAction,
  tagResultsCurrent,
  tagQuery,
  tagRowKey,
  tagSegments,
} from './assistantTags'

describe('constants', () => {
  it('pins the popup limits and kind order', () => {
    expect(TAG_QUERY_MAX).toBe(64)
    expect(TAG_KIND_ORDER).toEqual(['work_item', 'project', 'milestone', 'namespace', 'repository', 'memories'])
  })
})

describe('tagQuery', () => {
  it('opens at a leading @ and after whitespace or (', () => {
    expect(tagQuery('@', 1)).toEqual({ start: 0, query: '' })
    expect(tagQuery('see @AD', 7)).toEqual({ start: 4, query: 'AD' })
    expect(tagQuery('(@loo', 5)).toEqual({ start: 1, query: 'loo' })
  })

  it('stays shut inside words, after whitespace, past 64 chars, and before the @', () => {
    expect(tagQuery('ada@example.com', 15)).toBeNull()
    expect(tagQuery('@AD x', 5)).toBeNull()
    expect(tagQuery('@' + 'a'.repeat(65), 66)).toBeNull()
    expect(tagQuery('x @AD', 1)).toBeNull()
  })

  it('allows exactly 64 characters after the @', () => {
    expect(tagQuery('@' + 'a'.repeat(64), 65)).toEqual({ start: 0, query: 'a'.repeat(64) })
  })

  it('reads only up to the caret and treats a newline as whitespace', () => {
    expect(tagQuery('@ADEVT-22 rest', 3)).toEqual({ start: 0, query: 'AD' })
    expect(tagQuery('line\n@lo', 8)).toEqual({ start: 5, query: 'lo' })
    expect(tagQuery('@AD\nx', 5)).toBeNull()
  })
})

describe('applyTagPick', () => {
  it('replaces the typed token with the label and a space, dropping one following space', () => {
    expect(applyTagPick('hi @ad more', 3, 6, '@ADEVT-22')).toEqual({ text: 'hi @ADEVT-22 more', caret: 13 })
    expect(applyTagPick('@adx', 0, 3, '@ADEVT')).toEqual({ text: '@ADEVT ', caret: 7 })
  })

  it('keeps a following newline', () => {
    expect(applyTagPick('@ad\nnext', 0, 3, '@ADEVT')).toEqual({ text: '@ADEVT \nnext', caret: 7 })
  })
})

describe('labels', () => {
  const t = (label: string) => ({ label })

  it('counts a label only when the next character is not a letter, digit, -, _, : or /', () => {
    expect(labelIndex('see @ADEVT-22.', '@ADEVT-22')).toBe(4)
    expect(labelIndex('@ADEVT-22', '@ADEVT')).toBe(-1)
    expect(labelIndex('@personal/ADEVT-22', '@personal')).toBe(-1)
    expect(labelIndex('@loom:memories', '@loom')).toBe(-1)
    expect(labelIndex('@ADEVT-22 and @ADEVT', '@ADEVT')).toBe(14)
  })

  it('counts a label at the end of the text and never an empty one', () => {
    expect(labelIndex('x @A', '@A')).toBe(2)
    expect(labelIndex('abc', '')).toBe(-1)
  })

  it('keeps counted tags in order of first appearance', () => {
    expect(countedTags('@B then @A', [t('@A'), t('@C'), t('@B')])).toEqual([t('@B'), t('@A')])
  })

  it('does not count a label that only stands inside a longer label with a space', () => {
    const sprint = t('@ADEVT:Sprint')
    const sprint2 = t('@ADEVT:Sprint 2')
    expect(countedTags('@ADEVT:Sprint 2 ', [sprint, sprint2])).toEqual([sprint2])
    expect(countedTags('@ADEVT:Sprint 2 and @ADEVT:Sprint ', [sprint, sprint2])).toEqual([sprint2, sprint])
  })

  it('does not count a label that only stands inside a longer non-ASCII label', () => {
    const short = t('@ADEVT:リリ')
    const long = t('@ADEVT:リリース')
    expect(countedTags('@ADEVT:リリース ', [short, long])).toEqual([long])
  })

  it('lets the last pick of a label win', () => {
    const a = { kind: 'namespace', label: '@weaver', title: 'ns', ref: { kind: 'namespace', namespace: 'weaver' } } as const
    const b = { kind: 'repository', label: '@weaver', title: 'repo', ref: { kind: 'repository', repository_id: 'r' } } as const
    expect(addTagPick([a], b)).toEqual([b])
  })

  it('appends a pick with a new label', () => {
    const a = { kind: 'project', label: '@A', title: 'a', ref: { kind: 'project' } } as const
    const b = { kind: 'project', label: '@B', title: 'b', ref: { kind: 'project' } } as const
    expect(addTagPick([a], b)).toEqual([a, b])
  })
})

describe('tagSegments', () => {
  const item = { kind: 'work_item', label: '@ADEVT-22', path: '/p/projects/ADEVT/items/22', ref: { kind: 'work_item' } } as const
  const project = { kind: 'project', label: '@ADEVT', path: '/p/projects/ADEVT', ref: { kind: 'project' } } as const
  const nopath = { kind: 'repository', label: '@loom', ref: { kind: 'repository' } } as const

  it('links counted labels with a path, longest first, and leaves the rest as text', () => {
    expect(tagSegments('a @ADEVT-22 b @ADEVT c @loom', [project, item, nopath])).toEqual([
      { text: 'a ' },
      { text: '@ADEVT-22', tag: item },
      { text: ' b ' },
      { text: '@ADEVT', tag: project },
      { text: ' c @loom' },
    ])
  })

  it('links every occurrence of a label', () => {
    expect(tagSegments('@ADEVT,@ADEVT', [project])).toEqual([
      { text: '@ADEVT', tag: project },
      { text: ',' },
      { text: '@ADEVT', tag: project },
    ])
  })

  it('links only the longer label when a shorter one stands inside it, spaces and CJK included', () => {
    const sprint = { kind: 'milestone', label: '@ADEVT:Sprint', path: '/m/1', ref: { kind: 'milestone' } } as const
    const sprint2 = { kind: 'milestone', label: '@ADEVT:Sprint 2', path: '/m/2', ref: { kind: 'milestone' } } as const
    expect(tagSegments('go @ADEVT:Sprint 2 now', [sprint, sprint2])).toEqual([
      { text: 'go ' },
      { text: '@ADEVT:Sprint 2', tag: sprint2 },
      { text: ' now' },
    ])
    const short = { kind: 'milestone', label: '@ADEVT:リリ', path: '/m/3', ref: { kind: 'milestone' } } as const
    const long = { kind: 'milestone', label: '@ADEVT:リリース', path: '/m/4', ref: { kind: 'milestone' } } as const
    expect(tagSegments('@ADEVT:リリース', [short, long])).toEqual([{ text: '@ADEVT:リリース', tag: long }])
  })

  it('returns plain text when nothing links, and nothing for empty text', () => {
    expect(tagSegments('no tags', [item])).toEqual([{ text: 'no tags' }])
    expect(tagSegments('', [item])).toEqual([])
  })
})

describe('orderTagResults', () => {
  it('groups by kind in TAG_KIND_ORDER, keeping the server order inside a kind', () => {
    const r = (kind: AssistantTagResult['kind'], label: string): AssistantTagResult => ({
      kind,
      label,
      title: label,
      ref: { kind },
    })
    const n1 = r('namespace', '@n1')
    const w1 = r('work_item', '@w1')
    const r1 = r('repository', '@r1')
    const w2 = r('work_item', '@w2')
    const m1 = r('memories', '@m1')
    expect(orderTagResults([n1, w1, r1, w2, m1])).toEqual([w1, w2, n1, r1, m1])
  })

  const row = (kind: AssistantTagResult['kind'], label: string): AssistantTagResult => ({ kind, label, title: label, ref: { kind } })

  it('puts a kind whose label is exactly what was typed first', () => {
    const w1 = row('work_item', '@ADEVT-12')
    const w2 = row('work_item', '@ADEVT-31')
    const repo = row('repository', '@weaver')
    const mem = row('memories', '@weaver:memories')
    // Items whose titles mention "weaver" no longer push the weaver repository down.
    expect(orderTagResults([w1, w2, repo, mem], 'weaver')).toEqual([repo, w1, w2, mem])
    expect(orderTagResults([w1, w2, repo, mem], 'WEAVER')).toEqual([repo, w1, w2, mem])
    // A prefix is not exact: the usual order holds.
    expect(orderTagResults([w1, w2, repo, mem], 'weav')).toEqual([w1, w2, repo, mem])
    expect(orderTagResults([w1, w2, repo, mem], '')).toEqual([w1, w2, repo, mem])
  })

  it('counts a namespace-qualified label or query as exact', () => {
    const w1 = row('work_item', '@ADEVT-1')
    const project = row('project', '@personal/ADEVT')
    expect(orderTagResults([w1, project], 'ADEVT')).toEqual([project, w1])
    expect(orderTagResults([w1, row('project', '@ADEVT')], 'personal/ADEVT')).toEqual([row('project', '@ADEVT'), w1])
    expect(orderTagResults([w1, project], 'personal/ADEVT')).toEqual([project, w1])
  })

  it('keeps TAG_KIND_ORDER among several exact kinds, and the server order inside each', () => {
    const ns = row('namespace', '@loom')
    const repo = row('repository', '@loom')
    const w1 = row('work_item', '@LOOM-3')
    const w2 = row('work_item', '@LOOM-4')
    expect(orderTagResults([w1, w2, ns, repo], 'loom')).toEqual([ns, repo, w1, w2])
  })
})

describe('storedFromResult', () => {
  it('keeps kind, label, path and ref only', () => {
    const ref = { kind: 'work_item', namespace: 'p', project_key: 'ADEVT', number: 22 } as const
    expect(
      storedFromResult({ kind: 'work_item', label: '@ADEVT-22', title: 'T', subtitle: 's', path: '/x', ref }),
    ).toEqual({ kind: 'work_item', label: '@ADEVT-22', path: '/x', ref })
  })

  it('omits an absent path', () => {
    const out = storedFromResult({ kind: 'memories', label: '@loom:memories', title: 'm', ref: { kind: 'memories' } })
    expect('path' in out).toBe(false)
  })
})

describe('tagResultsCurrent', () => {
  const landed = { isPending: false, isPlaceholderData: false }

  it('is true once the search for the typed query has landed', () => {
    expect(tagResultsCurrent('ADEVT-22', 'ADEVT-22', landed)).toBe(true)
    expect(tagResultsCurrent('', '', landed)).toBe(true)
  })

  it('is false while the debounce has not caught up with the text', () => {
    expect(tagResultsCurrent('ADEVT-22', 'ADEVT-2', landed)).toBe(false)
    expect(tagResultsCurrent('', null, landed)).toBe(false)
  })

  it('is false while the fetch is pending or the rows are a previous query kept on screen', () => {
    expect(tagResultsCurrent('a', 'a', { isPending: true, isPlaceholderData: false })).toBe(false)
    expect(tagResultsCurrent('a', 'a', { isPending: false, isPlaceholderData: true })).toBe(false)
  })

  it('is false with no popup open', () => {
    expect(tagResultsCurrent(null, null, landed)).toBe(false)
  })
})

describe('tagKeyAction', () => {
  it('picks the active row once the rows are current', () => {
    expect(tagKeyAction(true, 3, false)).toBe('pick')
  })

  it('holds Enter and Tab while the rows are not current, with or without stale rows', () => {
    expect(tagKeyAction(false, 0, false)).toBe('hold')
    expect(tagKeyAction(false, 3, false)).toBe('hold')
  })

  it('passes the key on when the current search found nothing', () => {
    expect(tagKeyAction(true, 0, false)).toBe('pass')
  })

  it('passes the key on after a failed search', () => {
    expect(tagKeyAction(false, 0, true)).toBe('pass')
    expect(tagKeyAction(true, 2, true)).toBe('pass')
  })
})

describe('tagRowKey', () => {
  it('differs for two rows that share a label but not an entity', () => {
    const row = (id: string): AssistantTagResult => ({
      kind: 'repository',
      label: '@weaver/loom',
      title: 'loom',
      ref: { kind: 'repository', repository_id: id },
    })
    expect(tagRowKey(row('a'))).not.toBe(tagRowKey(row('b')))
    expect(tagRowKey(row('a'))).toBe(tagRowKey(row('a')))
  })

  it('differs by kind for the same ids', () => {
    const repo: AssistantTagResult = { kind: 'repository', label: '@x', title: 'x', ref: { kind: 'repository', repository_id: 'r' } }
    const mem: AssistantTagResult = { kind: 'memories', label: '@x:memories', title: 'x', ref: { kind: 'memories', repository_id: 'r' } }
    expect(tagRowKey(repo)).not.toBe(tagRowKey(mem))
  })
})
