import { describe, it, expect } from 'vitest'
import {
  ACTION_TYPES, CONTEXT_FIELDS, PLACEHOLDERS, MAX_PROMPT_LENGTH, POLICIES_BY_TYPE,
  defaultPolicy, policyAfterTypeChange, usesSession, skillNameError, actionContinuesBranch, actionTakesSkill, agentError, runContentError, SKILL_NAME_PATTERN, promptRequired, promptLength, tokenizePrompt, validatePrompt, promptError,
  placeholdersUsed, untickedContextFields, insertPlaceholder, moveId, droppedTransitions, dropWarnings, promptSummary, postOutputTaken, actionAllowsHomeRepo, agentPayload, defaultAgentKey, selectedAgent,
  runsAgentChat, defaultPolicyOf, actionTakesAgent, agentToSend, agentPatch, startAgentOptions, actionAgentsFor, agentOfType, agentBody,
} from './transitionActions'

describe('rule tables', () => {
  it('match the server lists in api/internal/model/transition_action.go', () => {
    expect(ACTION_TYPES).toEqual(['start_session', 'prompt_session', 'end_session', 'run_agent'])
    expect(CONTEXT_FIELDS).toEqual(['title', 'description', 'comments', 'repositories', 'relations', 'labels', 'sub_items'])
    expect(PLACEHOLDERS).toEqual([...CONTEXT_FIELDS, 'display_id', 'type', 'status', 'priority', 'complexity', 'from_status', 'to_status', 'project_key', 'url'])
    expect(MAX_PROMPT_LENGTH).toBe(20000)
    expect(POLICIES_BY_TYPE).toEqual({
      start_session: ['new', 'reuse_or_new'],
      prompt_session: ['reuse', 'reuse_or_new'],
      end_session: ['end'],
      run_agent: ['item_chat'],
    })
  })

  it('defaults the policy and keeps it across type changes only when still allowed', () => {
    expect(defaultPolicy('start_session')).toBe('reuse_or_new')
    expect(defaultPolicy('prompt_session')).toBe('reuse_or_new')
    expect(defaultPolicy('end_session')).toBe('end')
    expect(defaultPolicy('run_agent')).toBe('item_chat')
    expect(policyAfterTypeChange('run_agent', 'new')).toBe('item_chat')
    expect(policyAfterTypeChange('start_session', 'item_chat')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('prompt_session', 'reuse_or_new')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('prompt_session', 'new')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('start_session', 'reuse')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('start_session', 'end')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('end_session', 'new')).toBe('end')
  })

  it('requires a prompt for start and prompt actions only', () => {
    expect(promptRequired('start_session')).toBe(true)
    expect(promptRequired('prompt_session')).toBe(true)
    expect(promptRequired('end_session')).toBe(false)
    expect(promptRequired('run_agent')).toBe(false)
  })

  it('uses an agent session for every type but run_agent', () => {
    expect(ACTION_TYPES.filter((type) => !usesSession(type))).toEqual(['run_agent'])
  })
})

describe('defaultPolicyOf', () => {
  it('is the type default for a known type', () => {
    expect(defaultPolicyOf('run_agent')).toBe('item_chat')
    expect(defaultPolicyOf('end_session')).toBe('end')
    expect(defaultPolicyOf('start_session')).toBe('reuse_or_new')
  })
  it.each(['weird', 'constructor', 'toString', '__proto__', ''])('is undefined for %j', (type) => {
    expect(defaultPolicyOf(type)).toBeUndefined()
  })
})

describe('runsAgentChat', () => {
  it('is true for run_agent and its deprecated alias', () => {
    expect(runsAgentChat('run_agent')).toBe(true)
    expect(runsAgentChat('run_assistant_skill')).toBe(true)
  })
  it.each(['start_session', 'prompt_session', 'end_session', 'weird'])('is false for %s', (type) => {
    expect(runsAgentChat(type)).toBe(false)
  })
})

describe('skillNameError', () => {
  it('allows a blank skill name on the run type, and on every other type', () => {
    expect(skillNameError('run_agent', '')).toBeNull()
    expect(skillNameError('run_agent', '   ')).toBeNull()
    expect(skillNameError('start_session', '')).toBeNull()
    expect(skillNameError('end_session', 'Not A Skill')).toBeNull()
  })

  it('checks a start-session name too, and no other type', () => {
    expect(skillNameError('start_session', 'Implement')).toBe('admin.workflowActions.skillNameInvalid')
    expect(skillNameError('start_session', 'implement')).toBeNull()
    expect(skillNameError('prompt_session', 'Implement')).toBeNull()
  })

  it.each(['Bad/', 'Triage', 'me:triage', '/triage', '-triage', 'tri age', 'a'.repeat(65)])('rejects %j', (name) => {
    expect(skillNameError('run_agent', name)).toBe('admin.workflowActions.skillNameInvalid')
  })

  it.each(['triage', 'a', '0-review', 'a'.repeat(64)])('accepts %j', (name) => {
    expect(skillNameError('run_agent', name)).toBeNull()
    expect(SKILL_NAME_PATTERN.test(name)).toBe(true)
  })
})

describe('agentError', () => {
  it('needs an agent on the run type only', () => {
    expect(agentError('run_agent', ' ')).toBe('errors.transition_action_agent_required')
    expect(agentError('run_agent', '')).toBe('errors.transition_action_agent_required')
    expect(agentError('run_agent', 'assistant')).toBeNull()
    expect(agentError('start_session', '')).toBeNull()
  })
})

describe('actionTakesAgent', () => {
  it('requires an agent on run_agent, allows one on start_session and takes none elsewhere', () => {
    expect(actionTakesAgent('run_agent')).toBe('required')
    expect(actionTakesAgent('start_session')).toBe('optional')
    expect(actionTakesAgent('prompt_session')).toBe('none')
    expect(actionTakesAgent('end_session')).toBe('none')
  })
})

describe('agentToSend', () => {
  it('sends the chosen agent for run_agent, the chosen agent or null for start_session, and null otherwise', () => {
    expect(agentToSend('run_agent', 'assistant')).toBe('assistant')
    expect(agentToSend('start_session', '')).toBeNull()
    expect(agentToSend('start_session', 'implementer')).toBe('implementer')
    expect(agentToSend('prompt_session', 'implementer')).toBeNull()
    expect(agentToSend('end_session', 'implementer')).toBeNull()
  })
})

describe('agentPatch', () => {
  it('sends an empty string to clear the agent a start_session had, since null leaves it unchanged', () => {
    expect(agentPatch('start_session', 'implementer', '')).toBe('')
  })

  it('sends null for a start_session that had no agent and has none', () => {
    expect(agentPatch('start_session', null, '')).toBeNull()
  })

  it('sends the chosen key for a start_session, changed or not', () => {
    expect(agentPatch('start_session', 'implementer', 'reviewer')).toBe('reviewer')
    expect(agentPatch('start_session', null, 'reviewer')).toBe('reviewer')
  })

  it('follows agentToSend on the other types', () => {
    expect(agentPatch('run_agent', 'assistant', 'planner')).toBe('planner')
    expect(agentPatch('end_session', 'implementer', '')).toBeNull()
    expect(agentPatch('prompt_session', 'implementer', 'implementer')).toBeNull()
  })
})

describe('startAgentOptions', () => {
  const agents = [{ key: 'implementer', name: 'Implementer' }, { key: 'reviewer', name: 'Reviewer' }]

  it('lists the no-agent choice, then the session agents', () => {
    expect(startAgentOptions(agents, '', 'No agent')).toEqual([
      { key: '', name: 'No agent' },
      { key: 'implementer', name: 'Implementer' },
      { key: 'reviewer', name: 'Reviewer' },
    ])
  })

  it('has only the no-agent choice without session agents', () => {
    expect(startAgentOptions([], '', 'No agent')).toEqual([{ key: '', name: 'No agent' }])
  })

  it('keeps an action\'s own agent the list lacks, last, under its key', () => {
    expect(startAgentOptions(agents, 'gone', 'No agent').map((o) => o.key)).toEqual(['', 'implementer', 'reviewer', 'gone'])
    expect(startAgentOptions(agents, 'gone', 'No agent')[3]).toEqual({ key: 'gone', name: 'gone' })
  })

  it('does not repeat an agent the list has', () => {
    expect(startAgentOptions(agents, 'reviewer', 'No agent')).toHaveLength(3)
  })
})

describe('a new action\'s agents', () => {
  it('hold none for every type, so a run_agent form shows the options\' first agent (selectedAgent)', () => {
    for (const type of ACTION_TYPES) {
      expect(actionAgentsFor(type, null)).toEqual({ runAgent: '', startAgent: '' })
    }
    expect(selectedAgent(actionAgentsFor('start_session', null).runAgent, [{ key: 'assistant' }])).toBe('assistant')
  })

  it('make a create form of the default start_session send no agent', () => {
    const { startAgent } = actionAgentsFor('start_session', null)
    expect(agentToSend('start_session', startAgent)).toBeNull()
    expect(startAgentOptions([], startAgent, 'No agent').map((o) => o.key)).toEqual([''])
  })
})

// The form keeps a run agent and a start agent and changes neither on a type change, so what a type's
// select shows and a save sends is agentOfType / agentBody of the form's two fields.
describe('the form\'s agents across type changes', () => {
  it('starts an edited action with its agent in its own type\'s field and none in the other', () => {
    expect(actionAgentsFor('run_agent', 'planner')).toEqual({ runAgent: 'planner', startAgent: '' })
    expect(actionAgentsFor('start_session', 'implementer')).toEqual({ runAgent: '', startAgent: 'implementer' })
    expect(actionAgentsFor('start_session', null)).toEqual({ runAgent: '', startAgent: '' })
    expect(actionAgentsFor('prompt_session', null)).toEqual({ runAgent: '', startAgent: '' })
    expect(actionAgentsFor('run_agent', null).runAgent).toBe('')
  })

  it('keeps a run action\'s agent through a prompt_session and back', () => {
    const agents = actionAgentsFor('run_agent', 'planner')
    expect(agentOfType('prompt_session', agents)).toBe('')
    expect(agentOfType('run_agent', agents)).toBe('planner')
  })

  it('keeps a start action\'s agent through a run_agent and back, and shows the run select the options\' first meanwhile', () => {
    const agents = actionAgentsFor('start_session', 'implementer')
    expect(agentOfType('run_agent', agents)).toBe('')
    expect(selectedAgent(agentOfType('run_agent', agents), [{ key: 'assistant' }])).toBe('assistant')
    expect(agentOfType('start_session', agents)).toBe('implementer')
  })

  it('shows a new action (a start with no agent) the options\' first when it becomes a run_agent', () => {
    const agents = actionAgentsFor('start_session', null)
    expect(agentOfType('start_session', agents)).toBe('')
    expect(selectedAgent(agentOfType('run_agent', agents), [{ key: 'assistant' }])).toBe('assistant')
  })

  it('carries neither kind of agent into the other kind\'s select', () => {
    const agents = { runAgent: 'planner', startAgent: 'implementer' }
    expect(agentOfType('run_agent', agents)).toBe('planner')
    expect(agentOfType('start_session', agents)).toBe('implementer')
  })
})

describe('agentBody', () => {
  const both = { runAgent: 'planner', startAgent: 'implementer' }

  it('sends each type\'s own agent on a create, and none for a prompt or end', () => {
    expect(agentBody('run_agent', both, null)).toBe('planner')
    expect(agentBody('start_session', both, null)).toBe('implementer')
    expect(agentBody('start_session', { ...both, startAgent: '' }, null)).toBeNull()
    expect(agentBody('prompt_session', both, null)).toBeNull()
    expect(agentBody('end_session', both, null)).toBeNull()
  })

  it('sends no agent for a prompt_session or end_session on an update, whatever the form holds', () => {
    expect(agentBody('prompt_session', both, { previous: 'planner' })).toBeNull()
    expect(agentBody('end_session', both, { previous: null })).toBeNull()
  })

  it('sends \'\' for an edited start that had an agent and now has none, null if it had none', () => {
    const none = { ...both, startAgent: '' }
    expect(agentBody('start_session', none, { previous: 'implementer' })).toBe('')
    expect(agentBody('start_session', none, { previous: null })).toBeNull()
  })

  it('sends the run agent for an edited run_agent and the start agent for an edited start', () => {
    expect(agentBody('run_agent', both, { previous: 'assistant' })).toBe('planner')
    expect(agentBody('start_session', both, { previous: 'reviewer' })).toBe('implementer')
  })

  it('does not send a start action\'s agent when it becomes a run_agent', () => {
    // As the form saves it: the run agent is the one selected (the options' first, as none was chosen), never the start agent.
    const stored = { action_type: 'start_session' as const, agent: 'implementer' }
    const form = actionAgentsFor('start_session', 'implementer')
    const agents = { ...form, runAgent: selectedAgent(form.runAgent, [{ key: 'assistant' }]) }
    expect(agentPayload(stored, 'run_agent', agents)).toBe('assistant')
  })
})

describe('runContentError', () => {
  it('needs a skill, a prompt or both on the run type, and nothing on any other', () => {
    const key = 'errors.transition_action_run_needs_skill_or_prompt'
    expect(runContentError('run_agent', '', '  ')).toBe(key)
    expect(runContentError('run_agent', ' ', '')).toBe(key)
    expect(runContentError('run_agent', 'triage', '')).toBeNull()
    expect(runContentError('run_agent', '', 'Look at {{title}}')).toBeNull()
    expect(runContentError('run_agent', 'triage', 'Focus')).toBeNull()
    expect(runContentError('start_session', '', '')).toBeNull()
    expect(runContentError('end_session', '', '')).toBeNull()
  })
})

describe('promptLength', () => {
  it('counts code points, as the server counts runes', () => {
    expect(promptLength('abc')).toBe(3)
    expect(promptLength('a😀b')).toBe(3)
  })
})

describe('tokenizePrompt', () => {
  it.each([
    ['', []],
    ['plain text', [{ kind: 'text', value: 'plain text' }]],
    ['a {b} c', [{ kind: 'text', value: 'a {b} c' }]],
    ['{{ title }} and {{\tdisplay_id\n}}', [
      { kind: 'placeholder', name: 'title' }, { kind: 'text', value: ' and ' }, { kind: 'placeholder', name: 'display_id' },
    ]],
    ['style=\\{{color: red\\}}', [{ kind: 'text', value: 'style={{color: red}}' }]],
    ['\\{{ {{title}} \\}}', [
      { kind: 'text', value: '{{ ' }, { kind: 'placeholder', name: 'title' }, { kind: 'text', value: ' }}' },
    ]],
    ['\\}}}', [{ kind: 'text', value: '}}}' }]],
    ['a\\b \\{ \\}', [{ kind: 'text', value: 'a\\b \\{ \\}' }]],
    ['{{title}}}', [{ kind: 'placeholder', name: 'title' }, { kind: 'text', value: '}' }]],
    ['{{nope}}', [{ kind: 'placeholder', name: 'nope' }]],
  ])('splits %j as the server does', (prompt, tokens) => {
    expect(tokenizePrompt(prompt)).toEqual(tokens)
  })

  it.each(['stray }} here', 'open {{title', '{{a{b}}', '{{{title}}}', '{}}', '\\{{title}}'])(
    'refuses %j',
    (prompt) => {
      expect(tokenizePrompt(prompt)).toBeNull()
    },
  )
})

describe('validatePrompt', () => {
  it.each([
    'plain text',
    'single {braces} are text',
    '{{title}}',
    '{{ title }} and {{\tdisplay_id\n}}',
    'Work on {{display_id}}: {{title}}',
    'JSX style=\\{{color: red\\}} for {{title}}',
    '{{ \t\n\r\f\vtitle\v }}',
  ])('accepts %j', (prompt) => {
    expect(validatePrompt(prompt)).toBeNull()
  })

  it.each([
    ['{{}}', ''],
    ['{{ nope }}', 'nope'],
    ['{{Title}}', 'Title'],
    ['style={{color: red}}', 'color: red'],
    ['{{nope}} {{also}}', 'nope'],
    ['{{title\\}}', 'title\\'],
    ['{{title\u0085}}', 'title\u0085'],
    ['{{\ufefftitle}}', '\ufefftitle'],
  ])('flags %j as the unknown placeholder %j', (prompt, name) => {
    expect(validatePrompt(prompt)).toEqual({ kind: 'unknown', name })
  })

  it.each(['stray }} here', 'open {{title', '{{a{b}}', '{{ti}tle}}', '{{{title}}}', '{{title}} }}', '\\{{title}}'])(
    'flags %j as malformed',
    (prompt) => {
      expect(validatePrompt(prompt)).toEqual({ kind: 'malformed' })
    },
  )
})

describe('promptError', () => {
  it('needs a non-blank prompt for start and prompt actions', () => {
    expect(promptError('start_session', '')).toEqual({ kind: 'required' })
    expect(promptError('prompt_session', '  \n ')).toEqual({ kind: 'required' })
    expect(promptError('end_session', '')).toBeNull()
    expect(promptError('end_session', '   ')).toBeNull()
  })

  it('checks the length, in code points, before placeholders', () => {
    expect(promptError('end_session', 'a'.repeat(20000))).toBeNull()
    expect(promptError('end_session', 'a'.repeat(20001))).toEqual({ kind: 'too_long' })
    expect(promptError('start_session', '😀'.repeat(20000))).toBeNull()
    expect(promptError('start_session', '{{nope}}' + 'a'.repeat(20000))).toEqual({ kind: 'too_long' })
  })

  it('reports placeholder problems', () => {
    expect(promptError('start_session', '{{nope}}')).toEqual({ kind: 'unknown', name: 'nope' })
    expect(promptError('end_session', 'x }}')).toEqual({ kind: 'malformed' })
  })
})

describe('placeholders and context fields', () => {
  it('lists the known placeholders used, once each, in first-use order', () => {
    expect(placeholdersUsed('{{title}} {{ comments }} {{title}} {{nope}} {{url}}')).toEqual(['title', 'comments', 'url'])
  })

  it('skips escaped braces, and finds nothing in a malformed prompt', () => {
    expect(placeholdersUsed('\\{{comments\\}} {{title}}')).toEqual(['title'])
    expect(placeholdersUsed('{{title}} }}')).toEqual([])
  })

  it('finds context-field placeholders that are not ticked', () => {
    expect(untickedContextFields('{{title}} {{ comments }} {{url}}', ['title'])).toEqual(['comments'])
    expect(untickedContextFields('{{url}} {{display_id}}', [])).toEqual([])
  })

  it('inserts a placeholder at the cursor or over the selection', () => {
    expect(insertPlaceholder('Work on ', 8, 8, 'display_id')).toEqual({ text: 'Work on {{display_id}}', cursor: 22 })
    expect(insertPlaceholder('Hello NAME!', 6, 10, 'title')).toEqual({ text: 'Hello {{title}}!', cursor: 15 })
  })
})

describe('moveId', () => {
  it('moves one id and leaves the input alone', () => {
    const ids = ['a', 'b', 'c']
    expect(moveId(ids, 0, 1)).toEqual(['b', 'a', 'c'])
    expect(moveId(ids, 2, -1)).toEqual(['a', 'c', 'b'])
    expect(moveId(ids, 0, -1)).toEqual(['a', 'b', 'c'])
    expect(moveId(ids, 2, 1)).toEqual(['a', 'b', 'c'])
    expect(ids).toEqual(['a', 'b', 'c'])
  })
})

describe('dropped transitions', () => {
  const original = [
    { id: 't1', from_status: 'open', to_status: 'in_progress' },
    { id: 't2', from_status: 'in_progress', to_status: 'in_review' },
    { id: 't3', from_status: 'in_review', to_status: 'done' },
  ]

  it('finds the transitions whose from→to pair no draft keeps', () => {
    // a status unticked: its transitions are gone from the drafts
    expect(droppedTransitions(original, [original[0]]).map((t) => t.id)).toEqual(['t2', 't3'])
    // a row's "to" changed: the old pair is dropped though the row remains
    const changed = [{ from_status: 'open', to_status: 'done' }, original[1], original[2]]
    expect(droppedTransitions(original, changed).map((t) => t.id)).toEqual(['t1'])
    // same pairs in another order: nothing dropped
    expect(droppedTransitions(original, [...original].reverse())).toEqual([])
  })

  it('warns for dropped transitions with actions, or whose count is unknown', () => {
    const drafts = [original[0]]
    expect(dropWarnings(original, drafts, { t1: 2, t2: 0, t3: undefined })).toEqual([
      { transition: original[2], count: null },
    ])
    expect(dropWarnings(original, drafts, { t1: 2, t2: 1, t3: 3 })).toEqual([
      { transition: original[1], count: 1 },
      { transition: original[2], count: 3 },
    ])
    expect(dropWarnings(original, original, { t1: 2, t2: 1, t3: 3 })).toEqual([])
  })
})

describe('promptSummary', () => {
  it('is empty for no prompt, an empty prompt or an all-blank one', () => {
    expect(promptSummary(null)).toBe('')
    expect(promptSummary('')).toBe('')
    expect(promptSummary('  \n \n')).toBe('')
  })

  it('is the first non-blank line, trimmed', () => {
    expect(promptSummary('Work on {{title}}\nmore')).toBe('Work on {{title}}')
    expect(promptSummary('\n  \n  Work on {{title}}  \nmore')).toBe('Work on {{title}}')
  })
})

describe('actionAllowsHomeRepo', () => {
  it('is true only for a checked start_session action', () => {
    expect(actionAllowsHomeRepo('start_session', true)).toBe(true)
    expect(actionAllowsHomeRepo('start_session', false)).toBe(false)
    expect(actionAllowsHomeRepo('prompt_session', true)).toBe(false)
    expect(actionAllowsHomeRepo('end_session', true)).toBe(false)
    expect(actionAllowsHomeRepo('run_agent', true)).toBe(false)
  })
})

describe('postOutputTaken', () => {
  const posting = { id: 'a', post_output_as_comment: true }
  const quiet = { id: 'b', post_output_as_comment: false }

  it('is false when no action posts', () => {
    expect(postOutputTaken([], null)).toBe(false)
    expect(postOutputTaken([quiet], null)).toBe(false)
  })

  it('is true when another action posts, whether adding or editing', () => {
    expect(postOutputTaken([posting, quiet], null)).toBe(true)
    expect(postOutputTaken([posting, quiet], 'b')).toBe(true)
  })

  it('ignores the action being edited', () => {
    expect(postOutputTaken([posting, quiet], 'a')).toBe(false)
  })
})

describe('actionContinuesBranch', () => {
  it('sends the switch for a start-session action only', () => {
    expect(actionContinuesBranch('start_session', true)).toBe(true)
    expect(actionContinuesBranch('start_session', false)).toBe(false)
    expect(actionContinuesBranch('prompt_session', true)).toBe(false)
    expect(actionContinuesBranch('end_session', true)).toBe(false)
    expect(actionContinuesBranch('run_agent', true)).toBe(false)
  })
})

describe('actionTakesSkill', () => {
  it('is true for the run and start types only', () => {
    expect(actionTakesSkill('start_session')).toBe(true)
    expect(actionTakesSkill('run_agent')).toBe(true)
    expect(actionTakesSkill('prompt_session')).toBe(false)
    expect(actionTakesSkill('end_session')).toBe(false)
  })
})

describe('agentPayload', () => {
  const stored = { action_type: 'run_agent', agent: 'reviewer' } as const
  const run = (runAgent: string) => ({ runAgent, startAgent: '' })

  it('omits an agent that is unchanged from the stored run_agent action', () => {
    expect(agentPayload(stored, 'run_agent', run('reviewer'))).toBeUndefined()
  })

  it('sends an agent changed from the stored one', () => {
    expect(agentPayload(stored, 'run_agent', run('assistant'))).toBe('assistant')
  })

  it('clears the agent when the type changes away from run_agent', () => {
    // A start with no agent clears with '', as agentPatch sends; another type sends null.
    expect(agentPayload(stored, 'start_session', run('reviewer'))).toBe('')
    expect(agentPayload(stored, 'end_session', run(''))).toBeNull()
  })

  it('sends the agent when the type changes to run_agent', () => {
    expect(agentPayload({ action_type: 'start_session', agent: null }, 'run_agent', run('assistant'))).toBe('assistant')
  })

  it('sends no agent for an action that is not and does not become a type that takes one', () => {
    expect(agentPayload({ action_type: 'start_session', agent: null }, 'prompt_session', run('assistant'))).toBeNull()
  })

  it('omits a start_session action\'s unchanged agent, and sends a changed one', () => {
    const start = { action_type: 'start_session', agent: 'implementer' } as const
    expect(agentPayload(start, 'start_session', { runAgent: '', startAgent: 'implementer' })).toBeUndefined()
    expect(agentPayload(start, 'start_session', { runAgent: '', startAgent: 'reviewer' })).toBe('reviewer')
    expect(agentPayload(start, 'start_session', { runAgent: '', startAgent: '' })).toBe('')
    expect(agentPayload({ action_type: 'start_session', agent: null }, 'start_session', { runAgent: '', startAgent: '' })).toBeUndefined()
  })

  it('sends the agent of a new run_agent action and none for a new start without one', () => {
    expect(agentPayload(null, 'run_agent', run('assistant'))).toBe('assistant')
    expect(agentPayload(null, 'start_session', run('assistant'))).toBeNull()
  })
})

describe('defaultAgentKey', () => {
  it('takes the first agent the options list, the Assistant when it is listed first', () => {
    expect(defaultAgentKey([{ key: 'assistant' }, { key: 'reviewer' }])).toBe('assistant')
    expect(defaultAgentKey([{ key: 'reviewer' }, { key: 'assistant' }])).toBe('reviewer')
  })

  it('does not name the Assistant when its unattended rule is off and it is not listed', () => {
    expect(defaultAgentKey([{ key: 'reviewer' }])).toBe('reviewer')
  })

  it('names no agent when the options list none or have not loaded', () => {
    expect(defaultAgentKey([])).toBe('')
    expect(defaultAgentKey(undefined)).toBe('')
  })
})

describe('selectedAgent', () => {
  const options = [{ key: 'assistant' }, { key: 'reviewer' }]

  it('keeps a chosen agent, even one the options no longer list', () => {
    expect(selectedAgent('reviewer', options)).toBe('reviewer')
    expect(selectedAgent('gone', options)).toBe('gone')
  })

  it('falls back to the default while none is chosen, and to none with no options', () => {
    expect(selectedAgent('', options)).toBe('assistant')
    expect(selectedAgent('', undefined)).toBe('')
  })

  it('leaves a blocked save for a run_agent action with no agent', () => {
    expect(agentError('run_agent', selectedAgent('', []))).toBe('errors.transition_action_agent_required')
  })
})
