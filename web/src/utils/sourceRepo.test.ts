import { describe, it, expect } from 'vitest'
import { hasPendingSync, syncErrorI18nKey, selectableRepos, safeRepoHref, repoHost } from './sourceRepo'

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
