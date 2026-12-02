import { describe, it, expect } from 'vitest'
import { hasPendingSync, syncErrorI18nKey, selectableRepos, safeRepoHref, repoHost, diffRepoSelection, itemRepoOptions } from './sourceRepo'

describe('hasPendingSync', () => {
  it('is true only while some repository waits for a sync', () => {
    expect(hasPendingSync([])).toBe(false)
    expect(hasPendingSync([{ sync_status: 'ok' }, { sync_status: 'error' }])).toBe(false)
    expect(hasPendingSync([{ sync_status: 'ok' }, { sync_status: 'pending' }])).toBe(true)
  })
})

describe('syncErrorI18nKey', () => {
  it('maps a failed sync to its errors.* key', () => {
    expect(syncErrorI18nKey({ sync_status: 'error', sync_error: 'repo_not_found' })).toBe('errors.repo_not_found')
  })

  it('is null when the sync did not fail or carries no key', () => {
    expect(syncErrorI18nKey({ sync_status: 'ok', sync_error: 'repo_not_found' })).toBeNull()
    expect(syncErrorI18nKey({ sync_status: 'error', sync_error: null })).toBeNull()
  })
})

describe('selectableRepos', () => {
  const a = { id: '1', name: 'zeta/api' }
  const b = { id: '2', name: 'acme/web' }
  const c = { id: '3', name: 'Acme/cli' }

  it('drops excluded repositories and sorts by name', () => {
    expect(selectableRepos([a, b, c], [{ id: '2' }]).map((r) => r.id)).toEqual(['3', '1'])
  })

  it('returns everything when nothing is excluded', () => {
    expect(selectableRepos([a, b], [])).toHaveLength(2)
  })
})

describe('safeRepoHref', () => {
  it('keeps http(s) URLs and neutralizes anything else', () => {
    expect(safeRepoHref('https://github.com/acme/api')).toBe('https://github.com/acme/api')
    expect(safeRepoHref('HTTP://git.example.com/a/b')).toBe('HTTP://git.example.com/a/b')
    expect(safeRepoHref('javascript:alert(1)')).toBe('#')
    expect(safeRepoHref('')).toBe('#')
  })
})

describe('repoHost', () => {
  it('returns the host, or empty for an unparseable URL', () => {
    expect(repoHost('https://git.example.com:8443/team/repo')).toBe('git.example.com:8443')
    expect(repoHost('not a url')).toBe('')
  })
})

describe('diffRepoSelection', () => {
  it('splits a change into the ids to link and to unlink', () => {
    expect(diffRepoSelection(['a', 'b'], ['b', 'c'])).toEqual({ link: ['c'], unlink: ['a'] })
  })

  it('is empty when nothing changed, and handles select-all and clear', () => {
    expect(diffRepoSelection(['a'], ['a'])).toEqual({ link: [], unlink: [] })
    expect(diffRepoSelection([], ['a', 'b'])).toEqual({ link: ['a', 'b'], unlink: [] })
    expect(diffRepoSelection(['a', 'b'], [])).toEqual({ link: [], unlink: ['a', 'b'] })
  })
})

describe('itemRepoOptions', () => {
  it('merges assigned and linked repositories once, sorted by name', () => {
    const shared = { id: '1', name: 'beta/api' }
    const unassigned = { id: '2', name: 'alpha/web' }
    const other = { id: '3', name: 'gamma/cli' }
    expect(itemRepoOptions([shared, other], [shared, unassigned]).map((r) => r.id)).toEqual(['2', '1', '3'])
  })
})
