import { describe, expect, it } from 'vitest'
import type { AssistantAgentDetail, AssistantAgentOptions } from '@/api/assistantAgentTypes'
import {
  PERMISSION_MODES,
  UNATTENDED_RULES,
  agentCreateBody,
  agentKeyOk,
  agentPatch,
  agentPlaces,
  defaultToolSet,
  draftFromAgent,
  draftProblems,
  draftsEqual,
  effortOptions,
  instructionsMaxBytes,
  isServerRouteKey,
  newAgentDraft,
  permissionModes,
  placeKeys,
  ruleLabelKeys,
  sessionToolSets,
  suggestAgentKey,
  toolSetSplit,
  withPlace,
  type AgentDraft,
} from './assistantAgents'

// The options read's shape (GET /admin/assistant-agents/options), with the
// assistant set first as the server lists it.
const OPTIONS: AssistantAgentOptions = {
  tool_sets: [
    {
      name: 'assistant',
      tools: [
        { name: 'get_items', kind: 'read', asks: false },
        { name: 'update_items', kind: 'write', asks: true },
        { name: 'delete', kind: 'delete', asks: true },
      ],
    },
    {
      name: 'reader',
      tools: [
        { name: 'get_items', kind: 'read', asks: false },
        { name: 'find_items', kind: 'read', asks: false },
      ],
    },
  ],
  unattended_rules: ['off', 'read_only', 'standard'],
  icons: ['sparkles', 'pen-tool', 'search'],
  instructions_max_bytes: 65536,
  places: ['chat', 'session'],
  session_tool_sets: ['agent'],
  permission_modes: ['default', 'manual', 'acceptEdits', 'plan', 'auto', 'dontAsk', 'bypassPermissions'],
  session_instructions_max_bytes: 16384,
}

// What an API that predates session agents sends.
const OLD_OPTIONS: AssistantAgentOptions = {
  tool_sets: OPTIONS.tool_sets,
  unattended_rules: OPTIONS.unattended_rules,
  icons: OPTIONS.icons,
  instructions_max_bytes: 65536,
}

const LIMITS = { creating: true, maxBytes: 65536 }

function agent(over: Partial<AssistantAgentDetail> = {}): AssistantAgentDetail {
  return {
    place: 'chat',
    account: null,
    permission_mode: null,
    key: 'explainer',
    name: 'Explainer',
    description: 'Answers questions',
    icon: 'search',
    builtin: false,
    tool_set: 'reader',
    unattended_rule: 'off',
    model: null,
    effort: null,
    instructions_default: false,
    created_at: '2026-12-14T00:00:00Z',
    updated_at: '2026-12-14T00:00:00Z',
    instructions: 'Explain things.',
    ...over,
  }
}

describe('agentKeyOk', () => {
  it('takes what the server takes', () => {
    for (const k of ['a', '0', 'code-reviewer', 'a'.repeat(64), 'a-']) expect(agentKeyOk(k)).toBe(true)
  })

  it('refuses the rest and the reserved keys', () => {
    for (const k of ['', '-a', 'A', 'a_b', 'a b', 'a'.repeat(65), 'é', 'assistant', 'new', 'options', 'designer', 'planner']) {
      expect(agentKeyOk(k)).toBe(false)
    }
  })
})

describe('suggestAgentKey', () => {
  it.each([
    ['Code Reviewer', 'code-reviewer'],
    ['  Café — Ünïcode!  ', 'cafe-unicode'],
    ['日本語', ''],
    ['a'.repeat(70), 'a'.repeat(64)],
    ['x'.repeat(63) + ' y', 'x'.repeat(63)],
  ])('%s → %s', (name, key) => expect(suggestAgentKey(name)).toBe(key))
})

describe('draftProblems', () => {
  const ok: AgentDraft = { ...newAgentDraft(OPTIONS, 'chat'), key: 'k', name: 'N', description: 'D' }

  it('passes a good draft', () => {
    expect(draftProblems(ok, LIMITS)).toEqual({})
  })

  it('checks the key only when creating', () => {
    expect(draftProblems({ ...ok, key: 'new' }, LIMITS).key?.key).toBe('errors.assistant_agent_key_invalid')
    expect(draftProblems({ ...ok, key: 'new' }, { ...LIMITS, creating: false }).key).toBeUndefined()
  })

  it('counts the name in characters, trimmed, on one line', () => {
    expect(draftProblems({ ...ok, name: ' ' + 'é'.repeat(40) + ' ' }, LIMITS).name).toBeUndefined()
    expect(draftProblems({ ...ok, name: 'é'.repeat(41) }, LIMITS).name).toEqual({
      key: 'errors.assistant_agent_name_invalid',
      params: { max: 40 },
    })
    expect(draftProblems({ ...ok, name: '   ' }, LIMITS).name).toBeDefined()
    expect(draftProblems({ ...ok, description: 'a\nb' }, LIMITS).description).toEqual({
      key: 'errors.assistant_agent_description_invalid',
      params: { max: 200 },
    })
  })

  it('counts instructions in UTF-8 bytes', () => {
    const euro = '€'.repeat(21845) // 65,535 bytes
    expect(draftProblems({ ...ok, instructions: euro + 'a' }, LIMITS).instructions).toBeUndefined()
    expect(draftProblems({ ...ok, instructions: euro + 'é' }, LIMITS).instructions).toEqual({
      key: 'errors.assistant_agent_instructions_too_large',
      params: { max: 65536 },
    })
  })

  describe('a session agent', () => {
    const session: AgentDraft = { ...newAgentDraft(OPTIONS, 'session'), key: 'k', name: 'N', description: 'D', instructions: 'Do it.' }

    it('passes a good draft', () => {
      expect(draftProblems(session, LIMITS)).toEqual({})
    })

    it('needs instructions, which white space is not, where a chat agent needs none', () => {
      const required = { key: 'errors.assistant_agent_instructions_required' }
      expect(draftProblems({ ...session, instructions: '' }, LIMITS).instructions).toEqual(required)
      expect(draftProblems({ ...session, instructions: ' \n\t ' }, LIMITS).instructions).toEqual(required)
      expect(draftProblems({ ...ok, instructions: '' }, LIMITS).instructions).toBeUndefined()
    })

    it('counts the instructions against its own limit: 16384 bytes pass, 16385 do not', () => {
      expect(draftProblems({ ...session, instructions: 'a'.repeat(16384) }, LIMITS).instructions).toBeUndefined()
      expect(draftProblems({ ...session, instructions: 'a'.repeat(16385) }, LIMITS).instructions).toEqual({
        key: 'errors.assistant_agent_instructions_too_large',
        params: { max: 16384 },
      })
      // a chat agent keeps the chat limit
      expect(draftProblems({ ...ok, instructions: 'a'.repeat(16385) }, LIMITS).instructions).toBeUndefined()
    })

    it('takes the session limit the options carry', () => {
      const limits = { ...LIMITS, sessionMaxBytes: 10 }
      expect(draftProblems({ ...session, instructions: 'a'.repeat(11) }, limits).instructions?.params).toEqual({ max: 10 })
      expect(draftProblems({ ...session, instructions: 'a'.repeat(10) }, limits).instructions).toBeUndefined()
    })

    it('limits the account to 64 bytes on one line', () => {
      const bad = { key: 'errors.assistant_agent_account_invalid', params: { max: 64 } }
      expect(draftProblems({ ...session, account: 'a'.repeat(64) }, LIMITS).account).toBeUndefined()
      expect(draftProblems({ ...session, account: 'é'.repeat(32) }, LIMITS).account).toBeUndefined()
      expect(draftProblems({ ...session, account: 'a'.repeat(65) }, LIMITS).account).toEqual(bad)
      expect(draftProblems({ ...session, account: 'é'.repeat(33) }, LIMITS).account).toEqual(bad)
      expect(draftProblems({ ...session, account: 'a\nb' }, LIMITS).account).toEqual(bad)
      expect(draftProblems({ ...session, account: '' }, LIMITS).account).toBeUndefined()
    })
  })

  it('takes the limit it is given', () => {
    expect(draftProblems({ ...ok, instructions: 'abc' }, { ...LIMITS, maxBytes: 2 }).instructions?.params).toEqual({ max: 2 })
  })
})

describe('newAgentDraft and defaultToolSet', () => {
  it('starts off, on the first set that never asks, with the first icon', () => {
    expect(newAgentDraft(OPTIONS, 'chat')).toEqual({
      place: 'chat',
      account: '',
      permission_mode: '',
      key: '',
      name: '',
      description: '',
      icon: 'sparkles',
      instructions: '',
      tool_set: 'reader',
      unattended_rule: 'off',
      model: '',
      effort: '',
    })
  })

  it('falls back to the first set when every set asks, and to nothing with none', () => {
    expect(defaultToolSet({ ...OPTIONS, tool_sets: [OPTIONS.tool_sets[0]] })).toBe('assistant')
    expect(defaultToolSet({ ...OPTIONS, tool_sets: [] })).toBe('')
    expect(newAgentDraft({ ...OPTIONS, icons: [] }, 'chat').icon).toBe('')
  })
})

describe('newAgentDraft for a session agent, withPlace and the places', () => {
  it('takes the first session tool set, the rule off and no account or permission mode', () => {
    const d = newAgentDraft(OPTIONS, 'session')
    expect(d).toMatchObject({ place: 'session', tool_set: 'agent', unattended_rule: 'off', account: '', permission_mode: '' })
    expect(newAgentDraft(OPTIONS, 'chat').place).toBe('chat')
  })

  it('moves a draft to another place, rebuilding the place-bound fields and keeping the typed ones', () => {
    const typed: AgentDraft = {
      ...newAgentDraft(OPTIONS, 'chat'),
      key: 'k',
      name: 'N',
      description: 'D',
      icon: 'search',
      instructions: 'I',
      model: 'opus',
      effort: 'high',
      tool_set: 'assistant',
      unattended_rule: 'standard',
    }
    const session = withPlace(typed, 'session', OPTIONS)
    expect(session).toEqual({
      ...typed,
      place: 'session',
      tool_set: 'agent',
      unattended_rule: 'off',
      account: '',
      permission_mode: '',
    })
    const back = withPlace({ ...session, account: 'work', permission_mode: 'auto' }, 'chat', OPTIONS)
    expect(back).toMatchObject({ place: 'chat', tool_set: 'reader', unattended_rule: 'off', account: '', permission_mode: '', name: 'N' })
    expect(withPlace(typed, 'chat', OPTIONS)).toBe(typed)
  })

  it('reads the options an older API lacks as the constants', () => {
    expect(agentPlaces(OPTIONS)).toEqual(['chat', 'session'])
    expect(agentPlaces(OLD_OPTIONS)).toEqual(['chat'])
    expect(sessionToolSets(OLD_OPTIONS)).toEqual(['agent'])
    expect(permissionModes(OLD_OPTIONS)).toBe(PERMISSION_MODES)
    expect(PERMISSION_MODES).toEqual(OPTIONS.permission_modes)
    expect(instructionsMaxBytes(OLD_OPTIONS, 'session')).toBe(16384)
    expect(instructionsMaxBytes(OLD_OPTIONS, 'chat')).toBe(65536)
    expect(instructionsMaxBytes({ ...OPTIONS, session_instructions_max_bytes: 100 }, 'session')).toBe(100)
    expect(newAgentDraft(OLD_OPTIONS, 'session').tool_set).toBe('agent')
  })
})

describe('draftFromAgent', () => {
  it('reads an unset model and effort as empty', () => {
    expect(draftFromAgent(agent())).toEqual({
      place: 'chat',
      account: '',
      permission_mode: '',
      key: 'explainer',
      name: 'Explainer',
      description: 'Answers questions',
      icon: 'search',
      instructions: 'Explain things.',
      tool_set: 'reader',
      unattended_rule: 'off',
      model: '',
      effort: '',
    })
    expect(draftFromAgent(agent({ model: 'opus', effort: 'high' }))).toMatchObject({ model: 'opus', effort: 'high' })
  })

  it("reads a session agent's account and permission mode, and an old API's agent as a chat agent", () => {
    expect(draftFromAgent(agent({ place: 'session', account: 'work', permission_mode: 'plan' }))).toMatchObject({
      place: 'session',
      account: 'work',
      permission_mode: 'plan',
    })
    const old = agent() as Partial<AssistantAgentDetail>
    delete old.place
    delete old.account
    delete old.permission_mode
    expect(draftFromAgent(old as AssistantAgentDetail)).toMatchObject({ place: 'chat', account: '', permission_mode: '' })
  })
})

describe('draftsEqual', () => {
  it('compares every field', () => {
    const d = draftFromAgent(agent())
    expect(draftsEqual(d, { ...d })).toBe(true)
    expect(draftsEqual(d, { ...d, effort: 'low' })).toBe(false)
    expect(draftsEqual(d, { ...d, instructions: d.instructions + ' ' })).toBe(false)
  })
  it('sees a changed account and permission mode', () => {
    const d = draftFromAgent(agent({ place: 'session', account: 'work', permission_mode: 'plan' }))
    expect(draftsEqual(d, { ...d, account: 'home' })).toBe(false)
    expect(draftsEqual(d, { ...d, account: '' })).toBe(false)
    expect(draftsEqual(d, { ...d, permission_mode: 'auto' })).toBe(false)
    expect(draftsEqual(d, { ...d, account: 'work ', permission_mode: ' plan' })).toBe(true)
  })
  it('compares name, description and model trimmed, as a save sends them', () => {
    const d = draftFromAgent(agent())
    expect(draftsEqual(d, { ...d, name: d.name + ' ' })).toBe(true)
    expect(draftsEqual(d, { ...d, description: ' ' + d.description })).toBe(true)
    expect(draftsEqual(d, { ...d, model: d.model + '  ' })).toBe(true)
    expect(agentPatch(d, { ...d, name: d.name + ' ', model: d.model + ' ' }, false)).toEqual({})
    expect(draftsEqual(d, { ...d, name: d.name + ' x' })).toBe(false)
  })
})

describe('effortOptions', () => {
  it('adds an effort this build does not list, and nothing for a listed or unset one', () => {
    const known = ['low', 'high']
    expect(effortOptions(known, 'ultra')).toEqual(['low', 'high', 'ultra'])
    expect(effortOptions(known, 'high')).toBe(known)
    expect(effortOptions(known, '')).toBe(known)
  })
})

describe('agentCreateBody', () => {
  it('trims the lines and leaves out an unset model and effort', () => {
    const d: AgentDraft = { ...newAgentDraft(OPTIONS, 'chat'), key: 'k', name: ' N ', description: ' D ', instructions: ' I ' }
    expect(agentCreateBody(d)).toEqual({
      place: 'chat',
      key: 'k',
      name: 'N',
      description: 'D',
      icon: 'sparkles',
      instructions: ' I ',
      tool_set: 'reader',
      unattended_rule: 'off',
    })
    expect(agentCreateBody({ ...d, model: ' opus ', effort: 'high' })).toMatchObject({ model: 'opus', effort: 'high' })
  })

  it("sends a session draft's place, account and permission mode, and a chat draft's neither", () => {
    const s = newAgentDraft(OPTIONS, 'session')
    expect(agentCreateBody({ ...s, account: ' work ', permission_mode: 'auto' })).toMatchObject({
      place: 'session',
      tool_set: 'agent',
      account: 'work',
      permission_mode: 'auto',
    })
    const unset = agentCreateBody(s)
    expect(unset).toMatchObject({ place: 'session' })
    expect(unset).not.toHaveProperty('account')
    expect(unset).not.toHaveProperty('permission_mode')
    const chat = agentCreateBody({ ...newAgentDraft(OPTIONS, 'chat'), account: 'work', permission_mode: 'auto' })
    expect(chat).not.toHaveProperty('account')
    expect(chat).not.toHaveProperty('permission_mode')
  })
})

describe('agentPatch', () => {
  const base = draftFromAgent(agent({ model: 'opus' }))

  it('sends nothing for an unchanged draft', () => {
    expect(agentPatch(base, { ...base }, false)).toEqual({})
  })

  it('sends only what changed', () => {
    expect(agentPatch(base, { ...base, instructions: 'New text.' }, false)).toEqual({ instructions: 'New text.' })
    expect(agentPatch(base, { ...base, tool_set: 'assistant', unattended_rule: 'read_only' }, false)).toEqual({
      tool_set: 'assistant',
      unattended_rule: 'read_only',
    })
  })

  it('sends a cleared model as empty, which clears it', () => {
    expect(agentPatch(base, { ...base, model: '' }, false)).toEqual({ model: '' })
  })

  it('compares and sends the lines trimmed', () => {
    const named = { ...base, name: 'Y' }
    expect(agentPatch(named, { ...named, name: ' X ' }, false)).toEqual({ name: 'X' })
    expect(agentPatch(named, { ...named, name: ' Y ' }, false)).toEqual({})
  })

  it('never sends the place', () => {
    expect(agentPatch(base, { ...base, name: 'X' }, false)).not.toHaveProperty('place')
    expect(agentPatch(base, { ...base, place: 'session' }, false)).not.toHaveProperty('place')
  })

  describe('a session agent', () => {
    const session = draftFromAgent(agent({ place: 'session', tool_set: 'agent', account: 'work', permission_mode: 'plan' }))

    it('sends nothing for an unchanged draft', () => {
      expect(agentPatch(session, { ...session }, false)).toEqual({})
    })

    it('sends a changed account and permission mode, and an emptied one as empty', () => {
      expect(agentPatch(session, { ...session, account: '' }, false)).toEqual({ account: '' })
      expect(agentPatch(session, { ...session, account: ' home ', permission_mode: 'auto' }, false)).toEqual({
        account: 'home',
        permission_mode: 'auto',
      })
      expect(agentPatch(session, { ...session, permission_mode: '' }, false)).toEqual({ permission_mode: '' })
    })

    it('never sends the unattended rule', () => {
      expect(agentPatch(session, { ...session, unattended_rule: 'standard', name: 'Y' }, false)).toEqual({ name: 'Y' })
    })
  })

  it("sends a chat agent's draft no account or permission mode", () => {
    expect(agentPatch(base, { ...base, account: 'work', permission_mode: 'auto' }, false)).toEqual({})
  })

  it("never sends a built-in's tool set or rule", () => {
    const builtin = draftFromAgent(agent({ key: 'assistant', builtin: true, tool_set: 'assistant', unattended_rule: 'standard' }))
    expect(agentPatch(builtin, { ...builtin, tool_set: 'reader', unattended_rule: 'off', name: 'Helper' }, true)).toEqual({
      name: 'Helper',
    })
  })
})

describe('toolSetSplit', () => {
  it('splits the tools that ask from the rest, in the options order', () => {
    expect(toolSetSplit(OPTIONS.tool_sets[0])).toEqual({ noAsk: ['get_items'], asks: ['update_items', 'delete'] })
    expect(toolSetSplit(OPTIONS.tool_sets[1])).toEqual({ noAsk: ['get_items', 'find_items'], asks: [] })
  })
})

describe('ruleLabelKeys', () => {
  it('names the label and description of every known rule', () => {
    for (const rule of UNATTENDED_RULES) {
      expect(ruleLabelKeys(rule)).toEqual({
        label: `assistantAgents.rule.${rule}.label`,
        description: `assistantAgents.rule.${rule}.description`,
      })
    }
  })

  it('has words for the own_item rule', () => {
    expect(ruleLabelKeys('own_item')).toEqual({
      label: 'assistantAgents.rule.own_item.label',
      description: 'assistantAgents.rule.own_item.description',
    })
  })

  it('knows nothing of a rule a newer server added', () => {
    expect(ruleLabelKeys('designer')).toBeNull()
  })
})

describe('isServerRouteKey', () => {
  it('is true for the admin route that the API serves under the agent path', () => {
    expect(isServerRouteKey('options')).toBe(true)
  })
  it('is false for a real agent, built-in or custom, and for a key that is only reserved for creating', () => {
    for (const k of ['designer', 'planner', 'assistant', 'code-reviewer', 'new', 'Options', '']) {
      expect(isServerRouteKey(k)).toBe(false)
    }
  })
})

describe('placeKeys', () => {
  it('names the label and description keys of each place', () => {
    expect(placeKeys('chat')).toEqual({ label: 'assistantAgents.place.chat', description: 'assistantAgents.place.chatDescription' })
    expect(placeKeys('session')).toEqual({
      label: 'assistantAgents.place.session',
      description: 'assistantAgents.place.sessionDescription',
    })
  })
})
