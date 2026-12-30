import { describe, expect, it } from 'vitest'
import { isLoomCommand } from './loomCommands'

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
  ])('%j: %s', (text, command) => {
    expect(isLoomCommand(text)).toBe(command)
  })
})
