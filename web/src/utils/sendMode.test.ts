import { describe, expect, it } from 'vitest'
import { CHAT_SEND_MODES, defaultSendMode, parseSendMode, sendModeForKey, type ChatSendMode } from './sendMode'

const key = (k: string, mods: { shiftKey?: boolean; ctrlKey?: boolean; metaKey?: boolean } = {}) => ({
  key: k,
  shiftKey: false,
  ctrlKey: false,
  metaKey: false,
  ...mods,
})

describe('parseSendMode', () => {
  it.each(CHAT_SEND_MODES)('keeps %s', (mode) => {
    expect(parseSendMode(mode)).toBe(mode)
  })

  it.each(['soon', null, 42])('reads %s as next_step', (value) => {
    expect(parseSendMode(value)).toBe('next_step')
  })
})

describe('defaultSendMode', () => {
  it('takes the stored mode when the chat offers it', () => {
    expect(defaultSendMode('when_finished', CHAT_SEND_MODES)).toBe('when_finished')
  })

  it('takes next_step when the stored mode is not offered', () => {
    expect(defaultSendMode('now', ['next_step', 'when_finished'])).toBe('next_step')
  })

  it('takes the first offered mode when neither is offered', () => {
    expect(defaultSendMode('now', ['when_finished'])).toBe('when_finished')
  })

  it('reads an unreadable preference as next_step', () => {
    expect(defaultSendMode(null, CHAT_SEND_MODES)).toBe('next_step')
  })
})

describe('sendModeForKey', () => {
  const withoutNow: ChatSendMode[] = ['next_step', 'when_finished']

  it('sends Enter in the default mode', () => {
    expect(sendModeForKey(key('Enter'), 'when_finished', CHAT_SEND_MODES)).toBe('when_finished')
  })

  it('leaves Shift+Enter to the field', () => {
    expect(sendModeForKey(key('Enter', { shiftKey: true }), 'next_step', CHAT_SEND_MODES)).toBeNull()
  })

  it('sends Ctrl+Enter and Cmd+Enter as now', () => {
    expect(sendModeForKey(key('Enter', { ctrlKey: true }), 'next_step', CHAT_SEND_MODES)).toBe('now')
    expect(sendModeForKey(key('Enter', { metaKey: true }), 'next_step', CHAT_SEND_MODES)).toBe('now')
  })

  it('sends Ctrl+Enter in the default mode where now is not offered', () => {
    expect(sendModeForKey(key('Enter', { ctrlKey: true }), 'when_finished', withoutNow)).toBe('when_finished')
  })

  it('ignores any other key', () => {
    expect(sendModeForKey(key('a'), 'next_step', CHAT_SEND_MODES)).toBeNull()
    expect(sendModeForKey(key('a', { ctrlKey: true }), 'next_step', CHAT_SEND_MODES)).toBeNull()
  })
})
