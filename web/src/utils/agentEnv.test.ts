import { describe, expect, it } from 'vitest'
import type { AgentEnvCandidate, AgentEnvOption, AgentEnvVar } from '@/api/agentEnvTypes'
import type { TFunction } from 'i18next'
import {
  agentEnvFormError,
  agentEnvOwnerText,
  agentEnvPatch,
  agentEnvSelection,
  defaultsRows,
  sameNames,
  sortedToggle,
  toggleAgentEnvPick,
} from './agentEnv'

const plain: AgentEnvVar = { name: 'URL', secret: false, value: 'https://a', created_at: '', updated_at: '' }
const secret: AgentEnvVar = { name: 'TOKEN', secret: true, created_at: '', updated_at: '' }

describe('agentEnvFormError', () => {
  it('refuses a name that is not an identifier', () => {
    expect(agentEnvFormError({ name: '1A', value: 'x', secret: true })).toBe('agentEnv.form.nameInvalid')
    expect(agentEnvFormError({ name: 'A-B', value: 'x', secret: true })).toBe('agentEnv.form.nameInvalid')
    expect(agentEnvFormError({ name: '', value: 'x', secret: true })).toBe('agentEnv.form.nameInvalid')
  })

  it('refuses a name over 128 bytes', () => {
    expect(agentEnvFormError({ name: 'A'.repeat(129), value: 'x', secret: true })).toBe('agentEnv.form.nameTooLong')
    expect(agentEnvFormError({ name: 'A'.repeat(128), value: 'x', secret: true })).toBeNull()
  })

  it('counts a value in bytes, not characters', () => {
    // 4,097 two-byte characters are 8,194 bytes.
    expect(agentEnvFormError({ name: 'A', value: 'é'.repeat(4097), secret: false })).toBe('agentEnv.form.valueTooLong')
    expect(agentEnvFormError({ name: 'A', value: 'é'.repeat(4096), secret: false })).toBeNull()
  })

  it('refuses a control character in a value, and allows the empty value', () => {
    expect(agentEnvFormError({ name: 'A', value: 'a\nb', secret: true })).toBe('agentEnv.form.valueInvalid')
    expect(agentEnvFormError({ name: 'A', value: 'a\tb', secret: true })).toBe('agentEnv.form.valueInvalid')
    expect(agentEnvFormError({ name: 'A', value: 'a\u0085b', secret: true })).toBe('agentEnv.form.valueInvalid')
    expect(agentEnvFormError({ name: 'A', value: '', secret: true })).toBeNull()
  })

  it('asks for a value when a secret is turned plain, since the stored one is never shown', () => {
    expect(agentEnvFormError({ name: 'TOKEN', value: '', secret: false }, secret)).toBe('agentEnv.form.revealNeedsValue')
    expect(agentEnvFormError({ name: 'TOKEN', value: 'v', secret: false }, secret)).toBeNull()
    expect(agentEnvFormError({ name: 'TOKEN', value: '', secret: true }, secret)).toBeNull()
    expect(agentEnvFormError({ name: 'URL', value: '', secret: false }, plain)).toBeNull()
  })
})

describe('agentEnvPatch', () => {
  it('is empty for an unchanged plain variable', () => {
    expect(agentEnvPatch(plain, { name: 'URL', value: 'https://a', secret: false })).toEqual({})
  })

  it('sends only the name for a renamed secret with an empty value', () => {
    expect(agentEnvPatch(secret, { name: 'NEW', value: '', secret: true })).toEqual({ name: 'NEW' })
  })

  it('sends the new value of a secret, and nothing for the empty one', () => {
    expect(agentEnvPatch(secret, { name: 'TOKEN', value: 'n', secret: true })).toEqual({ value: 'n' })
    expect(agentEnvPatch(secret, { name: 'TOKEN', value: '', secret: true })).toEqual({})
  })

  it('sends the value with a secret turned plain', () => {
    expect(agentEnvPatch(secret, { name: 'TOKEN', value: 'v', secret: false })).toEqual({ secret: false, value: 'v' })
  })

  it('sends only the flag with a plain variable turned secret', () => {
    expect(agentEnvPatch(plain, { name: 'URL', value: 'https://a', secret: true })).toEqual({ secret: true })
  })

  it('sends a plain variable emptied', () => {
    expect(agentEnvPatch(plain, { name: 'URL', value: '', secret: false })).toEqual({ value: '' })
  })
})

describe('sortedToggle', () => {
  it('adds a name in order, and removes one that is there', () => {
    expect(sortedToggle(['B'], 'A')).toEqual(['A', 'B'])
    expect(sortedToggle(['B'], 'B')).toEqual([])
  })

  it('does not change its input', () => {
    const list = ['B']
    sortedToggle(list, 'A')
    expect(list).toEqual(['B'])
  })
})

describe('sameNames', () => {
  it('ignores order', () => {
    expect(sameNames(['A', 'B'], ['B', 'A'])).toBe(true)
  })

  it('tells different lists apart', () => {
    expect(sameNames(['A'], ['A', 'B'])).toBe(false)
    expect(sameNames(['A', 'B'], ['A', 'C'])).toBe(false)
  })
})

describe('defaultsRows', () => {
  const cand = (over: Partial<AgentEnvCandidate>): AgentEnvCandidate => ({
    name: 'A', secret: false, owner: 'namespace', overridden: false, ...over,
  })

  it('makes one row per name, gathering the owners that define it', () => {
    const rows = defaultsRows(
      [cand({ name: 'B' }), cand({ name: 'A' }), cand({ name: 'A', owner: 'project', project_key: 'P', secret: true })],
      [],
      [],
    )
    expect(rows.map((r) => r.name)).toEqual(['A', 'B'])
    expect(rows[0].owners).toEqual([{ owner: 'namespace' }, { owner: 'project', projectKey: 'P' }])
    expect(rows[0].secret).toBe(true)
  })

  it('carries the overridden flag', () => {
    expect(defaultsRows([cand({ overridden: true })], [], [])[0].overridden).toBe(true)
  })

  it('adds a stored name no candidate defines, as missing', () => {
    const rows = defaultsRows([cand({ name: 'A' })], ['GONE', 'A'], [])
    expect(rows.map((r) => [r.name, r.missing])).toEqual([['A', false], ['GONE', true]])
  })

  it('does not call a stored name missing when the repository defines it itself', () => {
    const rows = defaultsRows([], ['OWN'], ['OWN'])
    expect(rows).toEqual([{ name: 'OWN', secret: false, owners: [{ owner: 'repository' }], overridden: false, missing: false }])
  })
})

const opt = (name: string, def: boolean): AgentEnvOption => ({ name, secret: false, owner: 'project', default: def })
const options = [opt('A', false), opt('B', true), opt('C', true)]

describe('agentEnvSelection', () => {
  it('is the default names, in the options order, until the user picks', () => {
    expect(agentEnvSelection(options, null)).toEqual(['B', 'C'])
  })

  it('keeps the picks that are options, in the options order', () => {
    expect(agentEnvSelection(options, ['Z', 'B'])).toEqual(['B'])
    expect(agentEnvSelection(options, ['C', 'A'])).toEqual(['A', 'C'])
  })

  it('is empty for an empty pick list, which is not the defaults', () => {
    expect(agentEnvSelection(options, [])).toEqual([])
  })
})

describe('toggleAgentEnvPick', () => {
  it('adds a name and keeps the options order', () => {
    expect(toggleAgentEnvPick(['B'], 'A', options)).toEqual(['A', 'B'])
  })

  it('removes a name that is picked', () => {
    expect(toggleAgentEnvPick(['B'], 'B', options)).toEqual([])
  })

  it('ignores a name that is not an option', () => {
    expect(toggleAgentEnvPick(['B'], 'Z', options)).toEqual(['B'])
  })
})

describe('agentEnvOwnerText', () => {
  const EN: Record<string, string> = {
    'agentEnv.owner.namespace': 'Namespace',
    'agentEnv.owner.project': 'Project {{key}}',
    'agentEnv.owner.repository': 'Repository',
  }
  const t = ((key: string, vars?: Record<string, string>) =>
    (EN[key] ?? key).replace(/\{\{(\w+)\}\}/g, (_, v: string) => vars?.[v] ?? '')) as unknown as TFunction

  it('names each owner kind', () => {
    expect(agentEnvOwnerText(t, 'namespace')).toBe('Namespace')
    expect(agentEnvOwnerText(t, 'project', 'PROJ')).toBe('Project PROJ')
    expect(agentEnvOwnerText(t, 'repository')).toBe('Repository')
  })

  it('ignores a project key on the other kinds, and tolerates a missing one', () => {
    expect(agentEnvOwnerText(t, 'namespace', 'PROJ')).toBe('Namespace')
    expect(agentEnvOwnerText(t, 'project')).toBe('Project ')
  })
})
