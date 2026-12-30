import { describe, expect, it, vi } from 'vitest'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import type {
  AssistantSkillInput,
  AssistantSkillsInEffect,
  AssistantSkillSummary,
  AssistantSkillVersion,
} from '@/api/assistantSkillTypes'
import {
  SKILL_MAX_BODY_BYTES,
  SKILL_MAX_DESCRIPTION,
  SKILL_NAME_PATTERN,
  applySkillPick,
  parseSkillToken,
  pickerEntries,
  pickerQuery,
  previousVersion,
  skillContextFor,
  skillFormErrors,
  utf8Bytes,
} from './assistantSkills'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

describe('constants and utf8Bytes', () => {
  it('pins the server limits', () => {
    expect(SKILL_MAX_BODY_BYTES).toBe(16384)
    expect(SKILL_MAX_DESCRIPTION).toBe(200)
    expect(SKILL_NAME_PATTERN.test('a')).toBe(true)
    expect(SKILL_NAME_PATTERN.test('-a')).toBe(false)
    expect(SKILL_NAME_PATTERN.test('a'.repeat(64))).toBe(true)
    expect(SKILL_NAME_PATTERN.test('a'.repeat(65))).toBe(false)
  })

  it('counts UTF-8 bytes, not characters', () => {
    expect(utf8Bytes('abc')).toBe(3)
    expect(utf8Bytes('é')).toBe(2)
    expect(utf8Bytes('€')).toBe(3)
    expect(utf8Bytes('😀')).toBe(4)
  })
})

describe('parseSkillToken', () => {
  it('reads a shared skill', () => {
    expect(parseSkillToken('/new-item fix it')).toEqual({ token: 'new-item', personal: false, name: 'new-item' })
    expect(parseSkillToken('/x')).toEqual({ token: 'x', personal: false, name: 'x' })
  })

  it('reads a personal skill', () => {
    expect(parseSkillToken('/me:notes hi')).toEqual({ token: 'me:notes', personal: true, name: 'notes' })
  })

  it('ends the token at a newline or a tab', () => {
    expect(parseSkillToken('/x\nmore')).toEqual({ token: 'x', personal: false, name: 'x' })
    expect(parseSkillToken('/x\tdo it')).toEqual({ token: 'x', personal: false, name: 'x' })
  })

  it('ignores leading whitespace, like the server', () => {
    expect(parseSkillToken('  /x go')?.token).toBe('x')
  })

  it('treats paths, punctuation and mid-text slashes as plain text', () => {
    expect(parseSkillToken('/etc/hosts x')).toBeNull()
    expect(parseSkillToken('/new-item, x')).toBeNull()
    expect(parseSkillToken('hi /x')).toBeNull()
    expect(parseSkillToken('/')).toBeNull()
    expect(parseSkillToken('')).toBeNull()
  })

  it('does not treat a non-ASCII space as the end of the token', () => {
    expect(parseSkillToken('/x\u00a0go')).toBeNull()
  })
})

describe('pickerQuery', () => {
  it('opens on a lone slash and narrows as the person types', () => {
    expect(pickerQuery('/', 1)).toBe('')
    expect(pickerQuery('/ne', 3)).toBe('ne')
    expect(pickerQuery('/me:no', 6)).toBe('me:no')
  })

  it('closes once whitespace follows the token', () => {
    expect(pickerQuery('/new-item ', 10)).toBeNull()
    expect(pickerQuery('/new-item\n', 10)).toBeNull()
  })

  it('stays closed when the slash is not the first character', () => {
    expect(pickerQuery('hi /x', 5)).toBeNull()
  })

  it('stays closed when the caret is before the slash', () => {
    expect(pickerQuery('/x', 0)).toBeNull()
  })

  it('follows the caret inside the token', () => {
    expect(pickerQuery('/new', 2)).toBe('n')
  })

  it('closes for a token the server would not read', () => {
    expect(pickerQuery('/etc/h', 6)).toBeNull()
    expect(pickerQuery('/ne,', 4)).toBeNull()
  })

  it('opens while a request is already typed after the caret', () => {
    expect(pickerQuery('/ne fix it', 3)).toBe('ne')
  })

  it("goes by the characters another chat's names may hold", () => {
    expect(pickerQuery('/my_c', 5)).toBeNull()
    expect(pickerQuery('/my_c', 5, /[A-Za-z0-9_:-]/)).toBe('my_c')
    expect(pickerQuery('/my.c', 5, /[A-Za-z0-9_:-]/)).toBeNull()
  })
})

describe('pickerEntries', () => {
  const s = (name: string, scope: AssistantSkillSummary['scope'], description = 'd'): AssistantSkillSummary => ({
    id: `${scope}-${name}`,
    scope,
    name,
    description,
    version: 1,
  })
  const skills: AssistantSkillsInEffect = {
    shared: [s('review', 'project'), s('new-item', 'global', 'Make a new item'), s('triage', 'namespace', 'Sort the new queue')],
    personal: [s('notes', 'user'), s('new-draft', 'user')],
  }

  it('lists everything for an empty query: shared then personal, each sorted by name', () => {
    expect(pickerEntries(skills, '').map((e) => e.command)).toEqual([
      '/new-item',
      '/review',
      '/triage',
      '/me:new-draft',
      '/me:notes',
    ])
  })

  it('marks the group and scope of each entry', () => {
    const entries = pickerEntries(skills, '')
    expect(entries[0]).toEqual({
      command: '/new-item',
      scope: 'global',
      description: 'Make a new item',
      group: 'shared',
    })
    expect(entries[3]).toMatchObject({ command: '/me:new-draft', scope: 'user', group: 'personal' })
  })

  it('lists name-prefix matches before matches only in the description', () => {
    expect(pickerEntries(skills, 'ne').map((e) => e.command)).toEqual(['/new-item', '/me:new-draft', '/triage'])
  })

  it('lists only personal entries for the me: prefix', () => {
    expect(pickerEntries(skills, 'me:').map((e) => e.command)).toEqual(['/me:new-draft', '/me:notes'])
    expect(pickerEntries(skills, 'me:no').map((e) => e.command)).toEqual(['/me:notes'])
  })

  it('lists personal skills for a query that is a prefix of the me: marker', () => {
    const mine: AssistantSkillsInEffect = { shared: [s('review', 'project')], personal: [s('notes', 'user')] }
    expect(pickerEntries(mine, 'me').map((e) => e.command)).toEqual(['/me:notes'])
    expect(pickerEntries(mine, 'm').map((e) => e.command)).toEqual(['/me:notes'])
    // Shared skills match on their own name only.
    expect(pickerEntries({ shared: [s('team', 'project', 'd')], personal: [] }, 'me')).toEqual([])
  })

  it('matches case-insensitively and returns nothing for no match', () => {
    expect(pickerEntries(skills, 'REV').map((e) => e.command)).toEqual(['/review'])
    expect(pickerEntries(skills, 'zzz')).toEqual([])
  })
})

describe('applySkillPick', () => {
  it('replaces a partial token and adds a space', () => {
    expect(applySkillPick('/ne', '/new-item')).toEqual({ text: '/new-item ', caret: 10 })
  })

  it('keeps the rest of the text after the token', () => {
    expect(applySkillPick('/ne fix the login\nthen test', '/new-item')).toEqual({
      text: '/new-item fix the login\nthen test',
      caret: 10,
    })
  })

  it('consumes exactly one following space or tab', () => {
    expect(applySkillPick('/ne  two', '/new-item').text).toBe('/new-item  two')
    expect(applySkillPick('/ne\tgo', '/new-item').text).toBe('/new-item go')
    expect(applySkillPick('/ne\n\tgo', '/new-item').text).toBe('/new-item \n\tgo')
  })

  it('gives the command and a space, caret at the end, for an empty rest', () => {
    expect(applySkillPick('/', '/me:notes')).toEqual({ text: '/me:notes ', caret: 10 })
    expect(applySkillPick('/me:no ', '/me:notes')).toEqual({ text: '/me:notes ', caret: 10 })
  })

  it("replaces the whole name in another chat's characters", () => {
    expect(applySkillPick('/my_co now', '/my_command', /[A-Za-z0-9_:-]/)).toEqual({ text: '/my_command now', caret: 12 })
  })
})

describe('skillContextFor', () => {
  const item: AssistantItemRef = { namespace: 'acme', project_key: 'ADEVT', number: 7 }
  const itemTab: AssistantTab = {
    id: 'c1',
    kind: 'item',
    agent: ASSISTANT_AGENT,
    item: { ...item, display_id: 'ADEVT-7', title: 't' },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '',
    created_at: '2026-01-01T00:00:00Z',
  }
  const generalTab: AssistantTab = { ...itemTab, kind: 'general', item: undefined }

  it('uses the item of an item tab', () => {
    expect(skillContextFor(itemTab, null, null, false)).toEqual({ namespace: 'acme', projectKey: 'ADEVT' })
  })

  it('uses the draft when no conversation exists yet', () => {
    expect(skillContextFor(undefined, item, null, false)).toEqual({ namespace: 'acme', projectKey: 'ADEVT' })
  })

  it('gives General with dropped context nothing', () => {
    expect(skillContextFor(generalTab, null, { namespace: 'acme', project_key: 'ADEVT' }, true)).toEqual({})
  })

  it('gives General the page context', () => {
    expect(skillContextFor(generalTab, null, { namespace: 'acme', project_key: 'ADEVT' }, false)).toEqual({
      namespace: 'acme',
      projectKey: 'ADEVT',
    })
  })

  it('gives General on a namespace page the namespace only', () => {
    expect(skillContextFor(generalTab, null, { namespace: 'acme' }, false)).toEqual({ namespace: 'acme' })
  })

  it('gives General with no page context nothing', () => {
    expect(skillContextFor(generalTab, null, null, false)).toEqual({})
    expect(skillContextFor(undefined, null, null, false)).toEqual({})
  })
})

describe('skillFormErrors', () => {
  const valid: AssistantSkillInput = { name: 'new-item', description: 'Make an item', body: 'Do it.' }

  it('accepts a valid input', () => {
    expect(skillFormErrors(valid)).toEqual({})
  })

  it('flags a bad name', () => {
    expect(skillFormErrors({ ...valid, name: 'Bad' })).toEqual({ name: 'errors.assistant_skill_name_invalid' })
    expect(skillFormErrors({ ...valid, name: '' })).toEqual({ name: 'errors.assistant_skill_name_invalid' })
  })

  it('flags the reserved name', () => {
    expect(skillFormErrors({ ...valid, name: 'me' })).toEqual({ name: 'errors.assistant_skill_name_reserved' })
  })

  it('flags a description that is empty, too long, blank or has a control character', () => {
    const key = { description: 'errors.assistant_skill_description_invalid' }
    expect(skillFormErrors({ ...valid, description: '' })).toEqual(key)
    expect(skillFormErrors({ ...valid, description: 'x'.repeat(201) })).toEqual(key)
    expect(skillFormErrors({ ...valid, description: '   ' })).toEqual(key)
    expect(skillFormErrors({ ...valid, description: 'a\nb' })).toEqual(key)
    expect(skillFormErrors({ ...valid, description: 'x'.repeat(200) })).toEqual({})
  })

  it('counts description runes, not UTF-16 units', () => {
    expect(skillFormErrors({ ...valid, description: '😀'.repeat(200) })).toEqual({})
    expect(skillFormErrors({ ...valid, description: '😀'.repeat(201) })).toEqual({
      description: 'errors.assistant_skill_description_invalid',
    })
  })

  it('flags a blank body', () => {
    expect(skillFormErrors({ ...valid, body: '  \n ' })).toEqual({ body: 'errors.assistant_skill_body_required' })
  })

  it('flags a body over the byte limit', () => {
    expect(skillFormErrors({ ...valid, body: 'é'.repeat(8193) })).toEqual({
      body: 'errors.assistant_skill_body_too_long',
    })
    expect(skillFormErrors({ ...valid, body: 'é'.repeat(8192) })).toEqual({})
  })

  it('reports every field at once', () => {
    expect(skillFormErrors({ name: 'X', description: '', body: '' })).toEqual({
      name: 'errors.assistant_skill_name_invalid',
      description: 'errors.assistant_skill_description_invalid',
      body: 'errors.assistant_skill_body_required',
    })
  })
})

describe('previousVersion', () => {
  const v = (version: number): AssistantSkillVersion => ({
    version,
    name: 'x',
    description: 'd',
    restored_from: null,
    edited_by: null,
    edited_by_name: null,
    edited_at: '',
  })
  const versions = [v(3), v(2), v(1)]

  it('finds the next older version', () => {
    expect(previousVersion(versions, 3)).toBe(2)
    expect(previousVersion(versions, 2)).toBe(1)
  })

  it('has none before the first version or for an unknown one', () => {
    expect(previousVersion(versions, 1)).toBeNull()
    expect(previousVersion(versions, 9)).toBeNull()
  })
})

describe('query keys', () => {
  it('share a root so one invalidation reaches the picker too', async () => {
    // The hooks module imports the axios client, which reads localStorage at
    // load; Vitest runs without a DOM, so give it an empty one.
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })
    try {
      const { ASSISTANT_SKILLS_KEY, assistantSkillsKey, skillsInEffectKey } = await import(
        '@/hooks/useAssistantSkills'
      )
      expect(skillsInEffectKey('a', 'B')[0]).toBe(ASSISTANT_SKILLS_KEY[0])
      expect(assistantSkillsKey({ scope: 'user' })[0]).toBe(ASSISTANT_SKILLS_KEY[0])
      expect(assistantSkillsKey({ scope: 'project', namespace: 'a', projectKey: 'B' })[0]).toBe(
        ASSISTANT_SKILLS_KEY[0],
      )
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
