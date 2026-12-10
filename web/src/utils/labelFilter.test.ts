import { describe, it, expect } from 'vitest'
import type { Label } from '@/api/labelTypes'
import {
  clearLabelFilter,
  cycleLabel,
  findFilterLabel,
  isUuidShaped,
  labelFilterCount,
  labelFilterMode,
  labelRowState,
  labelMatchMode,
  pruneLabelFilter,
  rememberedLabelMode,
  setLabelFilterMode,
  showLabelFilterSummary,
  setLabelLists,
} from './labelFilter'

const A = '11111111-1111-4111-8111-111111111111'
const B = '22222222-2222-4222-8222-222222222222'
const C = '33333333-3333-4333-8333-333333333333'

describe('labelRowState', () => {
  it('reads the list an id is in', () => {
    expect(labelRowState({}, A)).toBe('off')
    expect(labelRowState({ labels_all: [A] }, A)).toBe('include')
    expect(labelRowState({ labels_any: [A] }, A)).toBe('include')
    expect(labelRowState({ labels_none: [A] }, A)).toBe('exclude')
    expect(labelRowState({ labels_all: [B], labels_none: [C] }, A)).toBe('off')
  })
})

describe('labelFilterMode', () => {
  it('is all with no include, any with only an any list, mixed with both', () => {
    expect(labelFilterMode({})).toBe('all')
    expect(labelFilterMode({ labels_none: [A] })).toBe('all')
    expect(labelFilterMode({ labels_all: [A] })).toBe('all')
    expect(labelFilterMode({ labels_any: [A] })).toBe('any')
    expect(labelFilterMode({ labels_all: [A], labels_any: [B] })).toBe('mixed')
  })
})

describe('cycleLabel', () => {
  it('goes off, include, exclude, off', () => {
    const included = cycleLabel({}, A)
    expect(included).toEqual({ labels_all: [A] })
    const excluded = cycleLabel(included, A)
    expect(excluded).toEqual({ labels_none: [A] })
    expect(cycleLabel(excluded, A)).toEqual({})
  })

  it('removes an emptied list instead of leaving []', () => {
    const next = cycleLabel({ labels_all: [A] }, A)
    expect(next).not.toHaveProperty('labels_all')
    const cleared = cycleLabel({ labels_none: [A] }, A)
    expect(Object.keys(cleared)).toEqual([])
  })

  it('puts an include in the any list in mode any', () => {
    expect(cycleLabel({ labels_any: [A] }, B)).toEqual({ labels_any: [A, B] })
  })

  it('puts an include in the all list in mode mixed', () => {
    expect(cycleLabel({ labels_all: [A], labels_any: [B] }, C)).toEqual({ labels_all: [A, C], labels_any: [B] })
  })

  it('moves an included label out of its include list when it is excluded', () => {
    expect(cycleLabel({ labels_any: [A, B], labels_none: [C] }, A)).toEqual({ labels_any: [B], labels_none: [C, A] })
  })

  it('does not mutate its input', () => {
    const input = { labels_all: [A] }
    cycleLabel(input, A)
    expect(input).toEqual({ labels_all: [A] })
  })
})

describe('setLabelFilterMode', () => {
  it('moves every included entry to the chosen list and leaves the excluded ones', () => {
    expect(setLabelFilterMode({ labels_all: [A, B], labels_none: [C] }, 'any')).toEqual({ labels_any: [A, B], labels_none: [C] })
    expect(setLabelFilterMode({ labels_any: [A, B] }, 'all')).toEqual({ labels_all: [A, B] })
  })

  it('merges both lists of a mixed filter without duplicates', () => {
    expect(setLabelFilterMode({ labels_all: [A, B], labels_any: [B, C] }, 'all')).toEqual({ labels_all: [A, B, C] })
    expect(setLabelFilterMode({ labels_all: [A, B], labels_any: [B, C] }, 'any')).toEqual({ labels_any: [A, B, C] })
  })

  it('changes nothing when there is no include', () => {
    expect(setLabelFilterMode({ labels_none: [A] }, 'any')).toEqual({ labels_none: [A] })
  })
})

describe('pruneLabelFilter', () => {
  it('drops UUID-shaped entries that are not known labels and keeps names', () => {
    const lists = { labels_all: [A, B, 'tests'], labels_none: [B] }
    expect(pruneLabelFilter(lists, new Set([A]))).toEqual({ labels_all: [A, 'tests'] })
  })

  it('keeps a name even when it looks nothing like a known id', () => {
    expect(pruneLabelFilter({ labels_any: ['weaver/api'] }, new Set())).toEqual({ labels_any: ['weaver/api'] })
  })

  it('returns an empty filter for an empty one', () => {
    expect(pruneLabelFilter({}, new Set([A]))).toEqual({})
  })
})

describe('labelFilterCount', () => {
  it('counts entries across the three lists', () => {
    expect(labelFilterCount({})).toBe(0)
    expect(labelFilterCount({ labels_all: [A, B], labels_any: [C], labels_none: [A] })).toBe(4)
  })
})

describe('clearLabelFilter and setLabelLists', () => {
  it('clears the three lists and keeps the other fields', () => {
    const cleared = clearLabelFilter({ type: ['bug'], labels_all: [A], labels_none: [B] })
    expect(cleared).toEqual({ type: ['bug'] })
    expect(JSON.stringify(cleared)).toBe('{"type":["bug"]}')
  })

  it('replaces all three lists, unsetting the ones the new value lacks', () => {
    const next = setLabelLists({ type: ['bug'], labels_all: [A], labels_none: [B] }, { labels_any: [C] })
    expect(next).toEqual({ type: ['bug'], labels_any: [C] })
    expect(next.labels_all).toBeUndefined()
    expect(next.labels_none).toBeUndefined()
  })
})

describe('isUuidShaped', () => {
  it('accepts a UUID in either case and rejects a name', () => {
    expect(isUuidShaped(A)).toBe(true)
    expect(isUuidShaped(A.toUpperCase())).toBe(true)
    expect(isUuidShaped('bug')).toBe(false)
    expect(isUuidShaped('weaver/api')).toBe(false)
  })
})

describe('findFilterLabel', () => {
  const label = (over: Partial<Label>): Label => ({
    id: A, name: 'bug', color: '#dc2626', description: '', scope: 'project', item_count: 0,
    can_manage: false, created_at: '', updated_at: '', ...over,
  })
  const labels = [label({}), label({ id: B, name: 'api', scope: 'repository', repository_id: 'r1', repository_name: 'weaver' })]

  it('finds a label by id', () => {
    expect(findFilterLabel(labels, B)?.name).toBe('api')
  })

  it('finds a label by name, bare or qualified, ignoring case', () => {
    expect(findFilterLabel(labels, 'BUG')?.id).toBe(A)
    expect(findFilterLabel(labels, 'weaver/api')?.id).toBe(B)
  })

  it('is undefined for an entry no label answers to', () => {
    expect(findFilterLabel(labels, C)).toBeUndefined()
    expect(findFilterLabel(labels, 'nope')).toBeUndefined()
  })
})

describe('showLabelFilterSummary', () => {
  it('shows an active filter whenever the page passes labels, even an empty or still-loading list', () => {
    expect(showLabelFilterSummary(true, { labels_all: [A] })).toBe(true)
    expect(showLabelFilterSummary(true, { labels_none: ['wontfix'] })).toBe(true)
  })

  it('shows nothing for an empty filter', () => {
    expect(showLabelFilterSummary(true, {})).toBe(false)
    expect(showLabelFilterSummary(true, { labels_all: [] })).toBe(false)
  })

  it('shows nothing on a page that passes no labels, as the queue and the watchlist', () => {
    expect(showLabelFilterSummary(false, { labels_all: [A] })).toBe(false)
  })
})

describe('rememberedLabelMode', () => {
  it('follows the lists while something is included', () => {
    expect(rememberedLabelMode({ labels_any: [A] }, 'all')).toBe('any')
    expect(rememberedLabelMode({ labels_all: [A] }, 'any')).toBe('all')
  })

  it('keeps the last mode once the last included entry is gone', () => {
    expect(rememberedLabelMode({}, 'any')).toBe('any')
    expect(rememberedLabelMode({ labels_none: [A] }, 'any')).toBe('any')
    expect(rememberedLabelMode({}, 'all')).toBe('all')
  })

  it('files a mixed filter under all, which is where its next include goes', () => {
    expect(rememberedLabelMode({ labels_all: [A], labels_any: [B] }, 'any')).toBe('all')
  })
})

describe('labelMatchMode', () => {
  it('is the lists mode while something is included and the remembered one otherwise', () => {
    expect(labelMatchMode({ labels_any: [A] }, 'all')).toBe('any')
    expect(labelMatchMode({ labels_all: [A], labels_any: [B] }, 'all')).toBe('mixed')
    expect(labelMatchMode({}, 'any')).toBe('any')
    expect(labelMatchMode({ labels_none: [A] }, 'any')).toBe('any')
  })
})
