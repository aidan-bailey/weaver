import { describe, expect, it } from 'vitest'
import { Sparkles } from 'lucide-react'
import { agentIcon, agentLabel, FALLBACK_AGENT_ICON } from './agentIcons'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

// Read with import.meta.glob, never an import statement: the web image build
// (docker/Dockerfile.web) type-checks this file with only web/ in its build
// context, where an import of a file outside web/ does not resolve. A glob that
// matches nothing gives no source, which the first test catches.
const files = import.meta.glob<string>('../../../api/internal/assistant/agents.go', {
  eager: true,
  query: '?raw',
  import: 'default',
})
const source = Object.values(files)[0] ?? ''
const block = /var AgentIcons = \[\]string\{([^}]*)\}/.exec(source)?.[1] ?? ''
const names = [...block.matchAll(/"([^"]+)"/g)].map((m) => m[1])

describe('agentIcon', () => {
  it('reads AgentIcons from agents.go', () => {
    expect(names).toHaveLength(12)
    expect(names).toContain('sparkles')
  })

  it('maps every icon an agent can have', () => {
    const icons = names.map((n) => agentIcon(n))
    for (const [i, icon] of icons.entries()) expect(icon, names[i]).not.toBe(FALLBACK_AGENT_ICON)
    expect(new Set(icons).size).toBe(names.length)
  })

  it('maps sparkles to Sparkles', () => {
    expect(agentIcon('sparkles')).toBe(Sparkles)
  })

  it('falls back for an unknown, empty or missing name', () => {
    expect(agentIcon('rocket')).toBe(FALLBACK_AGENT_ICON)
    expect(agentIcon('')).toBe(FALLBACK_AGENT_ICON)
    expect(agentIcon(undefined)).toBe(FALLBACK_AGENT_ICON)
    expect(agentIcon('bot')).toBe(FALLBACK_AGENT_ICON)
    expect(agentIcon('toString')).toBe(FALLBACK_AGENT_ICON)
  })
})

describe('agentLabel', () => {
  it('shows the Assistant under its default name as the translated title', () => {
    expect(agentLabel(ASSISTANT_AGENT, 'Asistente')).toBe('Asistente')
  })

  // The web's copy of the default name must be the one the Go built-in ships with, or a translated UI
  // shows the Assistant's name in English.
  it("knows the built-in Assistant's name in agents.go as the default", () => {
    const builtin = /Key:\s+AgentKeyAssistant,\s+Name:\s+"([^"]+)"/.exec(source)?.[1]
    expect(builtin).toBeTruthy()
    expect(agentLabel({ ...ASSISTANT_AGENT, name: builtin! }, 'Asistente')).toBe('Asistente')
  })

  it('shows a renamed Assistant as typed', () => {
    expect(agentLabel({ ...ASSISTANT_AGENT, name: 'Helper' }, 'Asistente')).toBe('Helper')
  })

  it('shows another agent as typed, even named Assistant', () => {
    expect(agentLabel({ key: 'reader', name: 'Assistant' }, 'Asistente')).toBe('Assistant')
  })
})
