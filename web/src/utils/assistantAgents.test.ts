import { describe, expect, it } from 'vitest'
import type { AssistantAgentDetail, AssistantAgentOptions } from '@/api/assistantAgentTypes'
import {
  UNATTENDED_RULES,
  agentCreateBody,
  agentKeyOk,
  agentPatch,
  defaultToolSet,
  draftFromAgent,
  draftProblems,
  draftsEqual,
  effortOptions,
  isServerRouteKey,
  newAgentDraft,
  ruleLabelKeys,
  suggestAgentKey,
  toolSetSplit,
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
}

const LIMITS = { creating: true, maxBytes: 65536 }

function agent(over: Partial<AssistantAgentDetail> = {}): AssistantAgentDetail {
  return {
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
  const ok: AgentDraft = { ...newAgentDraft(OPTIONS), key: 'k', name: 'N', description: 'D' }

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

  it('takes the limit it is given', () => {
    expect(draftProblems({ ...ok, instructions: 'abc' }, { ...LIMITS, maxBytes: 2 }).instructions?.params).toEqual({ max: 2 })
  })
})

describe('newAgentDraft and defaultToolSet', () => {
  it('starts off, on the first set that never asks, with the first icon', () => {
    expect(newAgentDraft(OPTIONS)).toEqual({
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
    expect(newAgentDraft({ ...OPTIONS, icons: [] }).icon).toBe('')
  })
})

describe('draftFromAgent', () => {
  it('reads an unset model and effort as empty', () => {
    expect(draftFromAgent(agent())).toEqual({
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
})

describe('draftsEqual', () => {
  it('compares every field', () => {
    const d = draftFromAgent(agent())
    expect(draftsEqual(d, { ...d })).toBe(true)
    expect(draftsEqual(d, { ...d, effort: 'low' })).toBe(false)
    expect(draftsEqual(d, { ...d, instructions: d.instructions + ' ' })).toBe(false)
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
    const d: AgentDraft = { ...newAgentDraft(OPTIONS), key: 'k', name: ' N ', description: ' D ', instructions: ' I ' }
    expect(agentCreateBody(d)).toEqual({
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
