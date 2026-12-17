import { describe, it, expect } from 'vitest'
import type { AssistantTab } from '@/api/assistantTypes'
import type { MyAgentSession } from '@/api/agentSessions'
import { agentChats, agentsInScope, agentChatStatus, chatsInProject, chatsInScope, isAgentChat, waitingAgentChatCount } from './agentChats'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

const tab = (id: string, over: Partial<AssistantTab> = {}): AssistantTab => ({
  id,
  kind: 'item',
  agent: { key: 'designer', name: 'Designer', icon: 'compass' },
  item: { namespace: 'default', project_key: 'ADEVT', number: 1, display_id: 'ADEVT-1', title: 't' },
  turn_in_flight: false,
  awaiting_approval: false,
  last_active_at: '2026-12-15T09:00:00Z',
  created_at: '2026-12-15T09:00:00Z',
  attention: null,
  ...over,
})

describe('agentChats', () => {
  it('keeps item chats of any agent but the Assistant, by key', () => {
    expect(isAgentChat(tab('d'))).toBe(true)
    expect(isAgentChat(tab('a', { agent: { ...ASSISTANT_AGENT, name: 'Helper' } }))).toBe(false)
    expect(isAgentChat(tab('n', { agent: { key: 'designer', name: 'Assistant' } }))).toBe(true)
    expect(isAgentChat(tab('g', { kind: 'general', item: undefined }))).toBe(false)
  })

  it('reads the status', () => {
    const asks = { verdict: 'needs_you', gist: 'g', at: '2026-12-15T12:40:00Z' } as const
    expect(agentChatStatus(tab('1', { awaiting_approval: true, turn_in_flight: true }))).toBe('needs_you')
    expect(agentChatStatus(tab('2', { attention: asks }))).toBe('needs_you')
    expect(agentChatStatus(tab('3', { attention: asks, turn_in_flight: true }))).toBe('working')
    expect(agentChatStatus(tab('4', { attention: { ...asks, verdict: 'done' } }))).toBe('done')
    expect(agentChatStatus(tab('5', { attention: { ...asks, verdict: 'stopped' } }))).toBe('idle')
    expect(agentChatStatus(tab('6'))).toBe('idle')
  })

  it('counts the agent chats that wait for an answer, not the Assistant\'s, finished ones or working ones', () => {
    const asks = { verdict: 'needs_you', gist: 'g', at: '2026-12-15T12:40:00Z' } as const
    const t = [
      tab('approval', { awaiting_approval: true }),
      tab('asks', { attention: asks }),
      tab('assistant-asks', { agent: { key: 'assistant', name: 'Helper' }, attention: asks }),
      tab('finished', { attention: { ...asks, verdict: 'done' } }),
      tab('working', { attention: asks, turn_in_flight: true }),
      tab('idle'),
    ]
    expect(waitingAgentChatCount(t)).toBe(2)
  })

  it('has no count for no waiting agent chat, an empty list or no list', () => {
    expect(waitingAgentChatCount([tab('idle'), tab('g', { kind: 'general', item: undefined, awaiting_approval: true })])).toBeUndefined()
    expect(waitingAgentChatCount([])).toBeUndefined()
    expect(waitingAgentChatCount(undefined)).toBeUndefined()
  })

  it('orders by status, then oldest first, dropping other chats', () => {
    const t = [
      tab('idle-old', { created_at: '2026-12-15T08:00:00Z' }),
      tab('work', { turn_in_flight: true }),
      tab('ask-new', { awaiting_approval: true, created_at: '2026-12-15T11:00:00Z' }),
      tab('ask-old', { awaiting_approval: true, created_at: '2026-12-15T07:00:00Z' }),
      tab('asst', { agent: ASSISTANT_AGENT, awaiting_approval: true }),
    ]
    expect(agentChats(t).map((x) => x.id)).toEqual(['ask-old', 'ask-new', 'work', 'idle-old'])
  })

  it('scopes to a project and to a global scope', () => {
    const mine = tab('m')
    const other = tab('o', { item: { namespace: 'acme', project_key: 'ADEVT', number: 1, display_id: 'ADEVT-1', title: 't' } })
    const web = tab('w', { item: { namespace: 'acme', project_key: 'WEB', number: 2, display_id: 'WEB-2', title: 't' } })
    expect(chatsInProject([mine, other, web], 'default', 'ADEVT')).toEqual([mine])
    expect(chatsInScope([mine, other, web], {})).toEqual([mine, other, web])
    expect(chatsInScope([mine, other, web], { namespace: ['acme'] })).toEqual([other, web])
    expect(chatsInScope([mine, other, web], { project: ['acme/WEB'] })).toEqual([web])
  })
})

describe('agentsInScope', () => {
  const agent = (namespace_slug: string, project_key: string) => ({ namespace_slug, project_key }) as MyAgentSession
  const mine = agent('default', 'ADEVT')
  const other = agent('acme', 'API')
  const web = agent('acme', 'WEB')

  it('narrows by namespace, by namespace/project, and keeps all for an empty scope', () => {
    expect(agentsInScope([mine, other, web], {})).toEqual([mine, other, web])
    expect(agentsInScope([mine, other, web], { namespace: [], project: [] })).toEqual([mine, other, web])
    expect(agentsInScope([mine, other, web], { namespace: ['acme'] })).toEqual([other, web])
    expect(agentsInScope([mine, other, web], { project: ['acme/WEB'] })).toEqual([web])
  })
})
