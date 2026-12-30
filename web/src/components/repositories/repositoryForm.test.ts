import { describe, expect, it } from 'vitest'
import type { SourceRepo } from '@/api/repositories'
import { buildUpdateRepoInput, type RepositoryFormValues } from './repositoryForm'

const repo: SourceRepo = {
  id: 'r1', namespace_id: 'n1', name: 'acme/api', url: 'https://github.com/acme/api', provider: 'github',
  has_token: true, full_name: 'acme/api', description: null, default_branch: 'main', visibility: null,
  archived: null, stars: null, sync_status: 'ok', sync_error: null, last_synced_at: null,
  loom_workspace: 'ws-a', code_intelligence: false, code_graph: false, clone_url: null, created_at: '', updated_at: '',
}

const unchanged: RepositoryFormValues = {
  name: 'acme/api', token: '', clearToken: false, loomWorkspace: 'ws-a', codeIntelligence: false, codeGraph: false,
}
const showAll = { loom: true, codeIntelligence: true, codeGraph: true }

describe('buildUpdateRepoInput', () => {
  it('sends nothing for an unchanged form', () => {
    expect(buildUpdateRepoInput(repo, unchanged, showAll)).toEqual({})
  })

  it('sends only code_intelligence when the switch is flipped on', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, codeIntelligence: true }, showAll)).toEqual({ code_intelligence: true })
  })

  it('sends code_intelligence false when it is flipped off', () => {
    const on = { ...repo, code_intelligence: true }
    expect(buildUpdateRepoInput(on, { ...unchanged, codeIntelligence: false }, showAll)).toEqual({ code_intelligence: false })
  })

  it('never sends code_intelligence when the switch is hidden, even if the value differs', () => {
    const input = buildUpdateRepoInput(repo, { ...unchanged, codeIntelligence: true }, { loom: true, codeIntelligence: false, codeGraph: true })
    expect(input).toEqual({})
    expect('code_intelligence' in input).toBe(false)
  })

  it('sends only code_graph when the switch is flipped on', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, codeGraph: true }, showAll)).toEqual({ code_graph: true })
  })

  it('sends code_graph false when it is flipped off', () => {
    const on = { ...repo, code_graph: true }
    expect(buildUpdateRepoInput(on, { ...unchanged, codeGraph: false }, showAll)).toEqual({ code_graph: false })
  })

  it('sends nothing for a code graph switch left on', () => {
    const on = { ...repo, code_graph: true }
    expect(buildUpdateRepoInput(on, { ...unchanged, codeGraph: true }, showAll)).toEqual({})
  })

  it('never sends code_graph when the switch is hidden, even if the value differs', () => {
    const input = buildUpdateRepoInput(repo, { ...unchanged, codeGraph: true }, { loom: true, codeIntelligence: true, codeGraph: false })
    expect(input).toEqual({})
    expect('code_graph' in input).toBe(false)
  })

  it('sends a trimmed name only when it changed', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, name: '  renamed  ' }, showAll)).toEqual({ name: 'renamed' })
    expect(buildUpdateRepoInput(repo, { ...unchanged, name: ' acme/api ' }, showAll)).toEqual({})
  })

  it('sends a trimmed token, and ignores a blank one', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, token: '  ghp_x  ' }, showAll)).toEqual({ token: 'ghp_x' })
    expect(buildUpdateRepoInput(repo, { ...unchanged, token: '   ' }, showAll)).toEqual({})
  })

  it('removes the token with an empty string, ahead of a typed one', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, clearToken: true }, showAll)).toEqual({ token: '' })
    expect(buildUpdateRepoInput(repo, { ...unchanged, clearToken: true, token: 'ghp_x' }, showAll)).toEqual({ token: '' })
  })

  it('sends the loom workspace when it changed, and null to unmap it', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, loomWorkspace: 'ws-b' }, showAll)).toEqual({ loom_workspace: 'ws-b' })
    expect(buildUpdateRepoInput(repo, { ...unchanged, loomWorkspace: '' }, showAll)).toEqual({ loom_workspace: null })
  })

  it('treats an unmapped repository as the empty workspace', () => {
    const unmapped = { ...repo, loom_workspace: null }
    expect(buildUpdateRepoInput(unmapped, { ...unchanged, loomWorkspace: '' }, showAll)).toEqual({})
    expect(buildUpdateRepoInput(unmapped, { ...unchanged, loomWorkspace: 'ws-b' }, showAll)).toEqual({ loom_workspace: 'ws-b' })
  })

  it('never sends the loom workspace when loom is hidden', () => {
    expect(buildUpdateRepoInput(repo, { ...unchanged, loomWorkspace: 'ws-b' }, { loom: false, codeIntelligence: true, codeGraph: true })).toEqual({})
  })

  it('combines several changes', () => {
    expect(
      buildUpdateRepoInput(repo, { ...unchanged, name: 'x', loomWorkspace: '', codeIntelligence: true }, showAll),
    ).toEqual({ name: 'x', loom_workspace: null, code_intelligence: true })
  })
})
