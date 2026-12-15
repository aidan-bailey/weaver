// Holds the web app's tool-name rules to mcp/toolset.json, the one list of the
// MCP server's tools (each with its kind and the sets it belongs to). mcp/ is
// its own Go module, outside this package.
import { describe, expect, it } from 'vitest'
import { isReadTool, NO_ASK_WRITE_TOOLS } from './assistantRefresh'
import { BATCH_TOOLS } from './approvalBatch'
import { SAVE_TRANSITION_ACTIONS } from './transitionActionApproval'
import { SAVE_WORKFLOW } from './workflowApproval'

type Tool = { name: string; kind: string; sets: string[]; no_ask?: boolean }

// Read with import.meta.glob, never an import statement: the web image build
// (docker/Dockerfile.web) type-checks this file with only web/ in its build
// context, where an import of a file outside web/ does not resolve and fails
// the build. A glob that matches nothing gives no tools, which the first test
// catches.
const files = import.meta.glob<{ tools: Tool[] }>('../../../mcp/toolset.json', {
  eager: true,
  import: 'default',
})
const tools: Tool[] = Object.values(files)[0]?.tools ?? []
const names = tools.map((t) => t.name)

describe('mcp/toolset.json against the web app', () => {
  it('lists tools of the four known kinds', () => {
    expect(tools.length).toBeGreaterThan(0)
    for (const tool of tools) {
      expect(['read', 'write', 'delete', 'local'], tool.name).toContain(tool.kind)
    }
  })

  it('the read prefixes classify every tool as its kind says', () => {
    for (const tool of tools) {
      expect(isReadTool(tool.name), `${tool.name} is ${tool.kind}`).toBe(tool.kind === 'read')
      expect(isReadTool(`mcp__weaver__${tool.name}`), tool.name).toBe(tool.kind === 'read')
    }
  })

  it('every tool name an approval card keys on exists', () => {
    for (const name of [SAVE_TRANSITION_ACTIONS, SAVE_WORKFLOW, ...BATCH_TOOLS]) {
      expect(names, name).toContain(name)
    }
  })

  // The sets the assistant runner starts chats on: runnerSets in mcp/toolset.go.
  const runnerSets = ['assistant', 'reader', 'author']

  it('every write and delete tool a runner set can call, bar the no-ask ones, has an approval card, and no other tool does', () => {
    const asks = tools
      .filter((t) => t.sets.some((s) => runnerSets.includes(s)) && (t.kind === 'write' || t.kind === 'delete') && !t.no_ask)
      .map((t) => t.name)
      .sort()
    expect([SAVE_TRANSITION_ACTIONS, SAVE_WORKFLOW, ...BATCH_TOOLS].sort()).toEqual(asks)
  })

  it('the no-ask write tools of the file are the ones the web app knows, and only write tools carry the mark', () => {
    const noAsk = tools.filter((t) => t.no_ask)
    for (const tool of noAsk) expect(tool.kind, tool.name).toBe('write')
    expect(noAsk.map((t) => t.name).sort()).toEqual([...NO_ASK_WRITE_TOOLS].sort())
  })
})
