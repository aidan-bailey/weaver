import { describe, it, expect } from 'vitest'
import type { GitHubAppRepo } from '@/api/githubApp'
import {
  filterAppRepos,
  installationStatusColor,
  isInstallReturn,
  showAppNotFoundHint,
  ungrantedNamespaces,
  withoutInstallReturn,
} from './githubApp'

const repo = (full_name: string): GitHubAppRepo => ({
  full_name, url: `https://github.com/${full_name}`, description: '', private: false, archived: false, registered: false,
})

describe('filterAppRepos', () => {
  it('filters by full name, case-insensitively, and sorts', () => {
    const repos = [repo('acme/web'), repo('Acme/API'), repo('other/api')]
    expect(filterAppRepos(repos, '').map((r) => r.full_name)).toEqual(['Acme/API', 'acme/web', 'other/api'])
    expect(filterAppRepos(repos, ' API ').map((r) => r.full_name)).toEqual(['Acme/API', 'other/api'])
    expect(filterAppRepos(repos, 'zzz')).toEqual([])
  })
})

describe('ungrantedNamespaces', () => {
  it('drops granted namespaces and sorts by name', () => {
    const all = [
      { slug: 'b', display_name: 'Beta' },
      { slug: 'a', display_name: 'alpha' },
      { slug: 'c', display_name: 'Gamma' },
    ]
    expect(ungrantedNamespaces(all, [{ slug: 'c', name: 'Gamma' }]).map((n) => n.slug)).toEqual(['a', 'b'])
  })
})

describe('showAppNotFoundHint', () => {
  it('is true only for a not-found sync on an App-covered repository', () => {
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'error', sync_error: 'repo_not_found' })).toBe(true)
    expect(showAppNotFoundHint({ auth: 'none', sync_status: 'error', sync_error: 'repo_not_found' })).toBe(false)
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'error', sync_error: 'repo_rate_limited' })).toBe(false)
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'ok', sync_error: null })).toBe(false)
    expect(showAppNotFoundHint({ sync_status: 'error', sync_error: 'repo_not_found' })).toBe(false)
  })
})

describe('install return marker', () => {
  it('detects and strips github_app=installed', () => {
    const params = new URLSearchParams('github_app=installed&tab=x')
    expect(isInstallReturn(params)).toBe(true)
    expect(isInstallReturn(new URLSearchParams('github_app=other'))).toBe(false)
    const stripped = withoutInstallReturn(params)
    expect(stripped.toString()).toBe('tab=x')
    expect(params.get('github_app')).toBe('installed') // input left unchanged
  })
})

describe('installationStatusColor', () => {
  it('maps each status to a badge color', () => {
    expect(installationStatusColor('active')).toBe('green')
    expect(installationStatusColor('suspended')).toBe('yellow')
    expect(installationStatusColor('removed')).toBe('gray')
  })
})
