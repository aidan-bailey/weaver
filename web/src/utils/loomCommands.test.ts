import { describe, expect, it } from 'vitest'
import type { LoomCommand } from '@/api/loomTypes'
import { commandEntries, isLoomCommand } from './loomCommands'

describe('isLoomCommand', () => {
  // The cases of TestAgentSessionHandler_Send_CommandTakesNoMode (api/internal/handler/agent_session_test.go): the API
  // applies the same rule to the same text.
  it.each([
    [' /compact now', true],
    ['/plugin:skill_name-2', true],
    ['/clear\nand more', true],
    ['/tmp/x is broken', false],
    ['/ compact', false],
    ['/', false],
    ['fix /compact', false],
    ['/' + 'a'.repeat(128), true],
    ['/' + 'a'.repeat(129), false],
    ['/usr/bin', false],
    ['/a_b:c', true],
    ['/ x', false],
  ])('%j: %s', (text, command) => {
    expect(isLoomCommand(text)).toBe(command)
  })
})

describe('commandEntries', () => {
  const command = (name: string, extra: Partial<LoomCommand> = {}): LoomCommand => ({
    name,
    description: 'd',
    source: 'user',
    plugin: '',
    args: 'optional',
    runnable: true,
    refusal: '',
    ...extra,
  })
  const names = (list: LoomCommand[], query = '') => commandEntries(list, query, 'needs an argument').map((e) => e.command)

  it("lists the commands a chat may run, in loom's order", () => {
    const list = [command('review'), command('help', { runnable: false, refusal: 'no' }), command('compact')]
    expect(names(list)).toEqual(['/review', '/compact'])
  })

  it('lists a name once, as its first', () => {
    const list = [command('review', { description: 'one' }), command('review', { description: 'two' })]
    expect(commandEntries(list, '', '')).toEqual([{ command: '/review', description: 'one' }])
  })

  it('puts the names that start with the query before those that hold it, or whose description does', () => {
    const list = [
      command('tidy', { description: 'Compact the notes' }),
      command('plugin:compact'),
      command('Compact'),
      command('clear'),
      command('compare'),
    ]
    expect(names(list, 'comp')).toEqual(['/Compact', '/compare', '/tidy', '/plugin:compact'])
    expect(names(list, 'COMPACT')).toEqual(['/Compact', '/tidy', '/plugin:compact'])
    expect(names(list, 'zzz')).toEqual([])
  })

  it('puts the typed name first, before the names it starts', () => {
    const list = [command('review-pr'), command('Reviewer'), command('review'), command('tidy', { description: 'Review it' })]
    expect(names(list, 'review')).toEqual(['/review', '/review-pr', '/Reviewer', '/tidy'])
    expect(names(list, 'REVIEW')[0]).toBe('/review')
    // Of two that differ in their letters' case alone, the one typed.
    expect(names([command('Tidy'), command('tidy')], 'tidy')).toEqual(['/tidy', '/Tidy'])
  })

  it("offers nothing for the whole name of a command a chat may not run, so that loom's refusal shows", () => {
    const list = [command('context-map'), command('context', { runnable: false }), command('compact', { description: 'Free context' })]
    expect(names(list, 'context')).toEqual([])
    expect(names(list, 'Context')).toEqual([])
    expect(names(list, 'contex')).toEqual(['/context-map', '/compact'])
  })

  it('marks what matches only elsewhere in its name or in its description', () => {
    const list = [command('plugin:cost'), command('usage', { description: 'What it cost' }), command('costs')]
    const loose = (query: string) => commandEntries(list, query, '').map((e) => [e.command, e.loose ?? false])
    expect(loose('cost')).toEqual([['/costs', false], ['/plugin:cost', true], ['/usage', true]])
    expect(loose('')).toEqual([['/plugin:cost', false], ['/usage', false], ['/costs', false]])
  })

  it('notes a command that needs an argument', () => {
    const list = [command('model', { args: 'required' }), command('clear', { args: 'none' })]
    expect(commandEntries(list, '', 'needs an argument')).toEqual([
      { command: '/model', description: 'd', note: 'needs an argument' },
      { command: '/clear', description: 'd' },
    ])
  })
})
